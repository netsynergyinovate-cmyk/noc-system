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
	// Target bawaan; kosong berarti r.URL.Path (tanpa query).
	Target string
	// Detail bawaan dari pemanggil; disanitasi dan dilengkapi
	// method/actorType/requestId oleh audit.BuildDetail.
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
func AnnotateAudit(ctx context.Context, target string, detail map[string]any) {
	ann, ok := ctx.Value(auditAnnotationKey{}).(*auditAnnotation)
	if !ok || ann == nil {
		return
	}
	if target != "" {
		ann.target = target
	}
	if detail != nil {
		ann.detail = detail
	}
	ann.set = true
}

func (g *Guard) auditEntry(r *http.Request, opts AuditOptions, ann *auditAnnotation) (audit.Entry, bool) {
	actor, ok := ActorFromContext(r.Context())
	if !ok {
		return audit.Entry{}, false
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
	return audit.Entry{
		UserID: actor.UserID,
		Action: opts.Action,
		Target: target,
		Detail: audit.BuildDetail(detail, r.Method, string(actor.Type),
			RequestIDFromContext(r.Context()), actor.APIKeyID),
	}, true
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

// WithAudit adalah audit gagal-aman pass-through: respons handler diteruskan
// apa adanya, dan hanya status 2xx yang dicatat sesudahnya (insert dengan
// context WithoutCancel, timeout 2 detik). Kegagalan insert ditelan dan
// hanya dicatat kelas error-nya di log.
func (g *Guard) WithAudit(opts AuditOptions) func(http.Handler) http.Handler {
	checkAuditOptions(opts)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ann := &auditAnnotation{}
			r = r.WithContext(context.WithValue(r.Context(), auditAnnotationKey{}, ann))
			recorder := &auditStatusWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(recorder, r)
			if recorder.status < 200 || recorder.status >= 300 {
				return
			}
			entry, ok := g.auditEntry(r, opts, ann)
			if !ok {
				g.logAuditFailure(opts, fmt.Errorf("aktor tidak ada di context"))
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

// auditStatusWriter mencatat status pertama sambil meneruskan segalanya,
// termasuk Hijack/Flush lewat ResponseController.
type auditStatusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *auditStatusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *auditStatusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.wroteHeader = true
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

func (w *auditStatusWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *auditStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// WithAuditRequired adalah audit wajib dengan buffering (batas bawaan
// 1 MiB): respons 2xx baru diteruskan ke klien sesudah insert audit
// berhasil (timeout 5 detik, WithoutCancel). Insert gagal atau body
// melewati batas -> 500 INTERNAL_ERROR tanpa membocorkan body/header
// handler. Status non-2xx diteruskan tanpa audit. Writer yang dilihat
// handler sengaja tanpa Flusher/Hijacker/Unwrap.
func (g *Guard) WithAuditRequired(opts AuditOptions) func(http.Handler) http.Handler {
	checkAuditOptions(opts)
	capBytes := opts.MaxBufferBytes
	if capBytes <= 0 {
		capBytes = defaultAuditBufferCap
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ann := &auditAnnotation{}
			r = r.WithContext(context.WithValue(r.Context(), auditAnnotationKey{}, ann))
			buffer := &auditBufferWriter{
				header: w.Header().Clone(),
				status: http.StatusOK,
				cap:    capBytes,
			}
			next.ServeHTTP(buffer, r)

			if buffer.overflow {
				// Mutasi 2xx tetap diaudit walau responsnya tidak bisa
				// diteruskan; kegagalan audit tidak mengubah 500 ini.
				if is2xx(buffer.status) {
					g.recordRequired(r, opts, ann)
				}
				writeGuardInternalError(w)
				return
			}
			if is2xx(buffer.status) {
				if err := g.recordRequired(r, opts, ann); err != nil {
					writeGuardInternalError(w)
					return
				}
			}
			buffer.flushTo(w, RequestIDFromContext(r.Context()))
		})
	}
}

func is2xx(status int) bool { return status >= 200 && status < 300 }

// recordRequired menginsert audit wajib; error dikembalikan ke pemanggil
// (yang menjawab 500) dan kelasnya dicatat di log.
func (g *Guard) recordRequired(r *http.Request, opts AuditOptions, ann *auditAnnotation) error {
	entry, ok := g.auditEntry(r, opts, ann)
	if !ok {
		err := fmt.Errorf("aktor tidak ada di context")
		g.logAuditFailure(opts, err)
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := g.audit.Record(ctx, entry); err != nil {
		g.logAuditFailure(opts, err)
		return err
	}
	return nil
}

// auditBufferWriter menampung header/status/body sampai audit diputuskan.
// Hanya Header/Write/WriteHeader: tanpa Flusher, Hijacker, dan Unwrap.
type auditBufferWriter struct {
	header      http.Header
	status      int
	wroteHeader bool
	body        bytes.Buffer
	cap         int64
	overflow    bool
}

func (w *auditBufferWriter) Header() http.Header { return w.header }

func (w *auditBufferWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
}

func (w *auditBufferWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.overflow {
		if int64(w.body.Len())+int64(len(p)) > w.cap {
			w.overflow = true
			w.body.Reset()
		} else {
			w.body.Write(p)
		}
	}
	// Handler selalu melihat tulisan berhasil; keputusan 500 diambil
	// middleware sesudah handler selesai.
	return len(p), nil
}

func (w *auditBufferWriter) flushTo(dst http.ResponseWriter, requestID string) {
	header := dst.Header()
	for key := range header {
		delete(header, key)
	}
	for key, values := range w.header {
		header[key] = append([]string(nil), values...)
	}
	// Semua respons guard: cache privat dan requestId yang sama.
	header.Set("Cache-Control", "private, no-store")
	if requestID != "" {
		header.Set("X-Request-Id", requestID)
	}
	dst.WriteHeader(w.status)
	_, _ = dst.Write(w.body.Bytes())
}
