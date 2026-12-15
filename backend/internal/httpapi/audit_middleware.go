package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"noc-isp/backend/internal/audit"
)

// AuditOptions mengatur satu pemakaian WithAudit/WithAuditRequired.
type AuditOptions struct {
	// Action adalah nama aksi audit (wajib; kosong panic saat konstruksi).
	Action string
	// Target bawaan; kosong berarti r.URL.Path (tanpa query). Target
	// disanitasi audit.SanitizeTarget sebelum disimpan.
	Target string
	// Detail bawaan dari pemanggil; disanitasi dan dilengkapi
	// method/actorType/requestId oleh audit.BuildEntry.
	Detail map[string]any
	// MaxBufferBytes adalah batas buffer WithAuditRequired. <= 0 berarti
	// bawaan 1 MiB. Diabaikan WithAudit (pass-through).
	MaxBufferBytes int64
}

const defaultAuditBufferCap = 1 << 20 // 1 MiB

type auditAnnotation struct {
	target string
	detail map[string]any
	set    bool
}

type auditAnnotationKey struct{}

// AnnotateAudit menimpa target dan/atau detail audit dari dalam handler,
// mengalahkan AuditOptions. Target kosong dan detail nil tidak menimpa.
// Tanpa middleware audit di rantai, panggilan ini tidak berpengaruh.
//
// Detail disalin (salinan dangkal map terluar) saat AnnotateAudit
// dipanggil, jadi mutasi map pemanggil sesudahnya tidak mengubah yang
// diaudit. Anotasi hanya aman dari satu goroutine handler: handler yang
// menulis dari banyak goroutine wajib menyinkronkan sendiri, dan map
// bersarang di dalam detail tidak boleh dimutasi bersamaan dengan
// selesainya handler.
func AnnotateAudit(ctx context.Context, target string, detail map[string]any) {
	ann, ok := ctx.Value(auditAnnotationKey{}).(*auditAnnotation)
	if !ok || ann == nil {
		return
	}
	if target != "" {
		ann.target = target
	}
	if detail != nil {
		copied := make(map[string]any, len(detail))
		for key, value := range detail {
			copied[key] = value
		}
		ann.detail = copied
	}
	ann.set = true
}

// auditEntry menyusun entry terpercaya dari aktor di context. Error
// berarti aktor tidak ada atau detail tidak bisa disanitasi; keduanya
// kegagalan audit.
func (g *Guard) auditEntry(r *http.Request, opts AuditOptions, ann *auditAnnotation) (audit.Entry, error) {
	actor, ok := ActorFromContext(r.Context())
	if !ok {
		return audit.Entry{}, fmt.Errorf("aktor tidak ada di context")
	}
	target := opts.Target
	detail := opts.Detail
	if ann != nil && ann.set {
		if ann.target != "" {
			target = ann.target
		}
		if ann.detail != nil {
			detail = ann.detail
		}
	}
	if target == "" {
		target = r.URL.Path
	}
	// Salin dangkal agar mutasi map AuditOptions bersama tidak balapan
	// dengan sanitasi permintaan ini.
	copied := make(map[string]any, len(detail))
	for key, value := range detail {
		copied[key] = value
	}
	return audit.BuildEntry(actor.UserID, opts.Action, target, copied,
		r.Method, string(actor.Type),
		RequestIDFromContext(r.Context()), actor.APIKeyID)
}

func (g *Guard) logAuditFailure(opts AuditOptions, err error) {
	// Hanya kelas error: pesan error bisa memuat detail data/secret.
	g.logger.Error("audit gagal dicatat",
		"action", opts.Action, "errorClass", fmt.Sprintf("%T", err))
}

func checkAuditOptions(opts AuditOptions) {
	if opts.Action == "" {
		panic("httpapi: AuditOptions.Action kosong")
	}
}

// requireActorInContext menegakkan urutan komposisi wajib: guard di luar,
// audit di dalam. Bila aktor belum ada saat middleware audit mulai
// (WithAudit/WithAuditRequired dipasang di luar guard), permintaan
// ditolak 500 INTERNAL_ERROR SEBELUM handler berjalan — mutasi tidak
// pernah jalan tanpa audit, dan tidak senyap.
func (g *Guard) requireActorInContext(w http.ResponseWriter, r *http.Request, opts AuditOptions) bool {
	if _, ok := ActorFromContext(r.Context()); ok {
		return true
	}
	g.logAuditFailure(opts, fmt.Errorf("aktor tidak ada di context: urutan komposisi audit di luar guard"))
	// Guard belum berjalan: pasang header guard sendiri.
	w.Header().Set("Cache-Control", "private, no-store")
	if w.Header().Get("X-Request-Id") == "" {
		w.Header().Set("X-Request-Id", newRequestID())
	}
	writeGuardInternalError(w)
	return false
}

// WithAudit adalah audit gagal-aman pass-through: respons handler
// diteruskan apa adanya, dan hanya status final 2xx yang dicatat
// sesudahnya (insert dengan context WithoutCancel, timeout 2 detik).
// Status 1xx diteruskan dan tidak menentukan audit; status final yang
// menentukan. Kegagalan insert ditelan dan hanya dicatat kelas error-nya
// di log.
//
// Komposisi wajib guard di luar, audit di dalam (lihat requireActorInContext).
func (g *Guard) WithAudit(opts AuditOptions) func(http.Handler) http.Handler {
	checkAuditOptions(opts)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !g.requireActorInContext(w, r, opts) {
				return
			}
			ann := &auditAnnotation{}
			r = r.WithContext(context.WithValue(r.Context(), auditAnnotationKey{}, ann))
			recorder := &auditStatusWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(recorder, r)
			if !is2xx(recorder.status) {
				return
			}
			entry, err := g.auditEntry(r, opts, ann)
			if err != nil {
				g.logAuditFailure(opts, err)
				return
			}
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
			defer cancel()
			if err := g.audit.Record(ctx, entry); err != nil {
				g.logAuditFailure(opts, err)
			}
		})
	}
}

// auditStatusWriter mencatat status FINAL sambil meneruskan segalanya,
// termasuk status 1xx (mis. 103 Early Hints diteruskan, lalu status final
// berikutnya yang menentukan audit), Hijack, dan Flush lewat
// ResponseController.
type auditStatusWriter struct {
	http.ResponseWriter
	status        int
	wroteFinal    bool
	wroteInformal bool
}

func (w *auditStatusWriter) WriteHeader(status int) {
	if isInformational(status) {
		// 1xx bukan status final: teruskan, jangan kunci status audit.
		if !w.wroteFinal {
			w.wroteInformal = true
			w.ResponseWriter.WriteHeader(status)
		}
		return
	}
	if w.wroteFinal {
		return
	}
	w.wroteFinal = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if !w.wroteFinal {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *auditStatusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.wroteFinal = true
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

func (w *auditStatusWriter) Flush() {
	if w.wroteInformal && !w.wroteFinal {
		// Baru status informal (1xx) yang terkirim: mendelegasikan Flush
		// ke server nyata mengirim 200 implisit final, sehingga
		// WriteHeader final handler sesudahnya superfluous dan status
		// klien menyimpang dari status final yang menentukan audit.
		// Cukup kunci header guard di writer bawah (bila ada) tanpa
		// delegasi; status final masih boleh datang sesudahnya.
		if guard, ok := w.ResponseWriter.(interface{ forceHeaders() }); ok {
			guard.forceHeaders()
		}
		return
	}
	if !w.wroteFinal {
		// Flush tanpa status apa pun mengirim 200 implisit.
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *auditStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// isInformational melaporkan status 1xx selain 101 Switching Protocols,
// yang adalah status final.
func isInformational(status int) bool {
	return status >= 100 && status < 200 && status != http.StatusSwitchingProtocols
}

// WithAuditRequired adalah audit wajib dengan buffering (batas bawaan
// 1 MiB): respons final 2xx baru diteruskan ke klien sesudah insert audit
// berhasil (timeout 5 detik, WithoutCancel). Insert gagal atau body 2xx
// melewati batas -> 500 INTERNAL_ERROR tanpa membocorkan body/header
// handler, dan mutasi 2xx yang overflow tetap diaudit (kegagalan
// record-nya dicatat kelas error di log, tidak diabaikan).
//
// Status non-2xx diteruskan tanpa audit. Bila body non-2xx melewati
// batas buffer, respons beralih stream-through pada titik overflow:
// header (dengan header guard dipaksa) dan body ter-buffer ditulis, lalu
// sisa body disalin langsung — status dan isi handler utuh, tidak
// diam-diam menjadi 500. Status 1xx di-buffer dan diputar ulang sebelum
// status final saat flush/stream; audit berdasarkan status final.
// Writer yang dilihat handler sengaja tanpa Flusher/Hijacker/Unwrap.
//
// WithAuditRequired BUKAN atomik: handler (mutasi) sudah berjalan sebelum
// insert audit, jadi kegagalan audit sesudah mutasi tidak membatalkan
// mutasinya — klien hanya menerima 500. Mutasi yang wajib atomik dengan
// jejaknya harus menulis audit di dalam transaksi domainnya sendiri lewat
// audit.PGRecorder.RecordTx; jangan mengandalkan middleware ini untuk
// atomicity.
//
// Komposisi wajib guard di luar, audit di dalam (lihat requireActorInContext).
func (g *Guard) WithAuditRequired(opts AuditOptions) func(http.Handler) http.Handler {
	checkAuditOptions(opts)
	capBytes := opts.MaxBufferBytes
	if capBytes <= 0 {
		capBytes = defaultAuditBufferCap
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !g.requireActorInContext(w, r, opts) {
				return
			}
			ann := &auditAnnotation{}
			r = r.WithContext(context.WithValue(r.Context(), auditAnnotationKey{}, ann))
			buffer := &auditBufferWriter{
				header:    w.Header().Clone(),
				cap:       capBytes,
				dst:       w,
				requestID: RequestIDFromContext(r.Context()),
			}
			next.ServeHTTP(buffer, r)

			if buffer.streaming {
				// Non-2xx overflow sudah diteruskan utuh stream-through.
				return
			}
			if buffer.overflow {
				// Overflow hanya tersisa untuk 2xx (non-2xx streaming):
				// mutasi tetap diaudit walau responsnya tidak bisa
				// diteruskan, dan kegagalan record dicatat, tidak diabaikan.
				if is2xx(buffer.finalStatus()) {
					if err := g.recordRequired(r, opts, ann); err != nil {
						g.logAuditFailure(opts, err)
					}
				}
				writeGuardInternalError(w)
				return
			}
			if is2xx(buffer.finalStatus()) {
				if err := g.recordRequired(r, opts, ann); err != nil {
					g.logAuditFailure(opts, err)
					writeGuardInternalError(w)
					return
				}
			}
			buffer.flushTo(w)
		})
	}
}

func is2xx(status int) bool { return status >= 200 && status < 300 }

// recordRequired menginsert audit wajib; error dikembalikan ke pemanggil
// yang mencatat kelasnya di log (dan menjawab 500 bila respons belum
// diteruskan).
func (g *Guard) recordRequired(r *http.Request, opts AuditOptions, ann *auditAnnotation) error {
	entry, err := g.auditEntry(r, opts, ann)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	return g.audit.Record(ctx, entry)
}

// auditBufferWriter menampung header/status/body sampai audit diputuskan,
// kecuali body non-2xx yang melewati cap: saat itu ia beralih
// stream-through ke dst. Hanya Header/Write/WriteHeader: tanpa Flusher,
// Hijacker, dan Unwrap.
type auditBufferWriter struct {
	header    http.Header
	informal  []int
	status    int // status final; 0 berarti belum ada
	body      bytes.Buffer
	cap       int64
	overflow  bool // body 2xx melewati cap; body dibuang
	streaming bool // non-2xx overflow: sudah menulis ke dst
	dst       http.ResponseWriter
	requestID string
}

func (w *auditBufferWriter) Header() http.Header { return w.header }

// finalStatus adalah status final handler, atau 200 implisit bila handler
// hanya mengirim 1xx / tidak menulis status.
func (w *auditBufferWriter) finalStatus() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *auditBufferWriter) WriteHeader(status int) {
	if status < 100 || status > 999 {
		// Sama seperti net/http: kode di luar rentang adalah bug handler.
		panic(fmt.Sprintf("invalid WriteHeader code %v", status))
	}
	if w.streaming || w.status != 0 {
		return
	}
	if isInformational(status) {
		w.informal = append(w.informal, status)
		return
	}
	w.status = status
}

func (w *auditBufferWriter) Write(p []byte) (int, error) {
	if w.streaming {
		return w.dst.Write(p)
	}
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.overflow {
		// Body 2xx lewat cap dibuang; handler tetap melihat tulisan
		// berhasil dan keputusan 500 diambil sesudah handler selesai.
		return len(p), nil
	}
	if int64(w.body.Len())+int64(len(p)) > w.cap {
		if !is2xx(w.status) {
			// Non-2xx diketahui: stream-through, status dan body handler
			// diteruskan utuh, bukan diubah menjadi 500.
			w.startStreaming()
			return w.dst.Write(p)
		}
		w.overflow = true
		w.body.Reset()
		return len(p), nil
	}
	return w.body.Write(p)
}

// copyHeadersTo menyalin header ter-buffer ke dst dan memaksa header
// guard (Cache-Control private, no-store dan X-Request-Id server),
// menimpa apa pun yang handler pasang.
func (w *auditBufferWriter) copyHeadersTo(dst http.ResponseWriter) {
	header := dst.Header()
	for key := range header {
		delete(header, key)
	}
	for key, values := range w.header {
		header[key] = append([]string(nil), values...)
	}
	header.Set("Cache-Control", "private, no-store")
	if w.requestID != "" {
		header.Set("X-Request-Id", w.requestID)
	}
}

// startStreaming menulis header, status informal, status final, dan body
// ter-buffer ke dst; Write berikutnya langsung ke dst.
func (w *auditBufferWriter) startStreaming() {
	w.copyHeadersTo(w.dst)
	for _, status := range w.informal {
		w.dst.WriteHeader(status)
	}
	w.dst.WriteHeader(w.finalStatus())
	if w.body.Len() > 0 {
		_, _ = w.dst.Write(w.body.Bytes())
		w.body.Reset()
	}
	w.streaming = true
}

func (w *auditBufferWriter) flushTo(dst http.ResponseWriter) {
	if w.streaming {
		return
	}
	w.copyHeadersTo(dst)
	for _, status := range w.informal {
		dst.WriteHeader(status)
	}
	dst.WriteHeader(w.finalStatus())
	if w.body.Len() > 0 {
		_, _ = dst.Write(w.body.Bytes())
	}
}
