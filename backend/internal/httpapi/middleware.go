package httpapi

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// secureHeaders mencegah browser menebak tipe konten dan menyimpan respons API.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder mencatat kode status yang ditulis handler.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Hijack meneruskan pengambilalihan koneksi (upgrade WebSocket). gorilla/websocket
// memeriksa http.Hijacker langsung pada ResponseWriter, bukan lewat Unwrap.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil {
		r.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

// Unwrap membuat http.ResponseController bisa menjangkau ResponseWriter aslinya.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// logPath meredaksi segmen {id} rute customers: id sah berupa PPPoE
// username (PII), jadi log hanya memuat templatnya. Rute literal
// geocoded/live-status/sync-billing-names utuh; path di luar awalan
// /api/customers/ tidak diubah. Suffix sesudah id hanya dipertahankan
// bila subrute customers yang dikenal — suffix asing dibuang agar
// potongan id (mis. username ber-%2F yang terdekode jadi "/") tidak
// ikut tercatat sebagian.
func logPath(path string) string {
	// Batch 28: segmen {code} reminder/image diredaksi
	// (ID pelanggan/invoice PII); literal notices/
	// candidates/stats utuh, suffix asing dibuang.
	if rest, ok := strings.CutPrefix(path,
		"/api/bot/customers/"); ok && rest != "" {
		if strings.HasSuffix(rest, "/reminder") {
			return "/api/bot/customers/{code}/reminder"
		}
		return "/api/bot/customers/{code}"
	}
	if rest, ok := strings.CutPrefix(path,
		"/api/bot/invoices/"); ok && rest != "" &&
		rest != "notices" {
		if strings.HasSuffix(rest, "/image") {
			return "/api/bot/invoices/{code}/image"
		}
		return "/api/bot/invoices/{code}"
	}
	// Batch 26 (P2-2 Galang): segmen {id}
	// payment-methods diredaksi penuh sama proxy
	// Next (id karangan pemanggil DELETE bisa
	// memuat canary/PII); daftar tanpa id utuh,
	// suffix asing sesudah id ikut dibuang.
	if rest, ok := strings.CutPrefix(path,
		"/api/payment-methods/"); ok && rest != "" {
		return "/api/payment-methods/{id}"
	}
	// Batch 24 (P2-6): segmen {key} mismatch billing
	// diredaksi penuh (key bisa mengkode pelanggan/
	// invoice, bentuk ter-encode pun mudah di-decode);
	// suffix asing sesudah key ikut dibuang, daftar
	// /api/billing/mismatches tanpa key tetap utuh.
	if rest, ok := strings.CutPrefix(path,
		"/api/billing/mismatches/"); ok && rest != "" {
		return "/api/billing/mismatches/{key}"
	}
	// Batch 16+17: segmen {id} routers/olts/onus/cpe diredaksi
	// (id perangkat/pelanggan PII), termasuk jalur legacy
	// v1 routers/{id}/read|measure|service yang dipakai
	// loadPppSessions Next (temuan drill: routerId mentah
	// di log); literal resources/health/preflight/
	// critical-optics/stale/config/tasks tetap; suffix hanya
	// subrute dikenal, ponIndex angka tetap informatif.
	for _, spec := range []struct {
		prefix   string
		literals []string
		suffixes []string
	}{
		{"/api/routers/", []string{"resources", "discover", "test",
			"source-ip", "bootstrap/inspect", "bootstrap/prepare",
			"bootstrap/apply"},
			[]string{"pppoe", "queues", "service", "ping", "test"}},
		{"/api/olts/", []string{"critical-optics", "discover-port", "test"},
			[]string{"onus", "optical", "pon", "onu-changes",
				"sync-names", "ping", "test", "match"}},
		{"/api/onus/", []string{"stale"}, []string{"map", "unbind"}},
		{"/api/cpe/", []string{"config", "tasks", "test"},
			[]string{"detail", "reboot", "wifi", "secrets"}},
		{"/api/v1/routers/", []string{"health", "preflight"},
			[]string{"read", "measure", "service"}},
		{"/api/v1/olts/", nil, []string{"onu-names"}},
	} {
		rest, ok := strings.CutPrefix(path, spec.prefix)
		if !ok || rest == "" {
			continue
		}
		for _, lit := range spec.literals {
			if rest == lit {
				return path
			}
		}
		_, suffix, has := strings.Cut(rest, "/")
		if !has {
			return spec.prefix + "{id}"
		}
		// Batch 17: olts/{id}/onus/{pon}/{onu}/{aksi} ->
		// templat teredaksi, aksi literal tetap informatif.
		if strings.HasPrefix(suffix, "onus/") {
			parts := strings.Split(suffix, "/")
			if len(parts) == 4 {
				switch parts[3] {
				case "description", "reboot", "tr069-bind", "unbind":
					return spec.prefix + "{id}/onus/{pon}/{onu}/" + parts[3]
				}
			}
			return spec.prefix + "{id}/onus"
		}
		if strings.HasPrefix(suffix, "pon/") {
			return spec.prefix + "{id}/pon/{ponIndex}"
		}
		for _, known := range spec.suffixes {
			if strings.TrimSuffix(suffix, "/") == known {
				return spec.prefix + "{id}/" + suffix
			}
		}
		return spec.prefix + "{id}"
	}
	// Batch 33: segmen {id} api-keys diredaksi (id kunci
	// tidak masuk log, sama proxy Next).
	if rest, ok := strings.CutPrefix(path, "/api/api-keys/"); ok && rest != "" {
		return "/api/api-keys/{id}"
	}
	// Batch 15: segmen {runId} diagnostics diredaksi (korelasi
	// run/pelanggan), termasuk jalur legacy v1 existing
	// (temuan drill gerbang: runId mentah di log v1); literal
	// policy/compare/auto tetap informatif, suffix hanya
	// attach yang dikenal. Log-saja, respons tidak berubah.
	for _, spec := range []struct {
		prefix   string
		literals []string
	}{
		{"/api/anomalies/diagnostics/", []string{"policy", "compare"}},
		{"/api/v1/diagnostics/", []string{"policy", "auto"}},
	} {
		rest, ok := strings.CutPrefix(path, spec.prefix)
		if !ok || rest == "" {
			continue
		}
		literal := false
		for _, lit := range spec.literals {
			if rest == lit {
				literal = true
			}
		}
		if literal {
			continue
		}
		if _, suffix, has := strings.Cut(rest, "/"); has {
			if strings.TrimSuffix(suffix, "/") == "attach" {
				return spec.prefix + "{runId}/" + suffix
			}
			return spec.prefix + "{runId}"
		}
		return spec.prefix + "{runId}"
	}
	// Batch 22: segmen {id} anomali diredaksi (korelasi
	// alert/pelanggan, sama proxy Next); literal detect/
	// customer-incidents/diagnostics tetap informatif,
	// suffix asing dibuang penuh.
	if rest, ok := strings.CutPrefix(path, "/api/anomalies/"); ok &&
		rest != "" && rest != "detect" &&
		rest != "customer-incidents" && rest != "diagnostics" &&
		!strings.HasPrefix(rest, "diagnostics/") {
		return "/api/anomalies/{id}"
	}
	// Batch 23: segmen {id} alerts diredaksi; literal
	// whatsapp/resend tetap, suffix hanya handle/notify/
	// ticket yang dikenal, suffix asing dibuang penuh.
	if rest, ok := strings.CutPrefix(path, "/api/alerts/"); ok &&
		rest != "" && rest != "whatsapp/resend" {
		if _, suffix, has := strings.Cut(rest, "/"); has {
			switch strings.TrimSuffix(suffix, "/") {
			case "handle", "notify", "ticket":
				return "/api/alerts/{id}/" + suffix
			}
		}
		return "/api/alerts/{id}"
	}
	// Batch 12: segmen bersarang peta routes + undo diredaksi
	// penuh; literal snap tetap informatif.
	if rest, ok := strings.CutPrefix(path, "/api/peta/routes/"); ok &&
		rest != "" && rest != "snap" {
		if _, suffix, has := strings.Cut(rest, "/"); has {
			if suffix == "segments" || suffix == "segments/" {
				return "/api/peta/routes/{id}/segments"
			}
			if strings.HasPrefix(suffix, "segments/") {
				return "/api/peta/routes/{id}/segments/{segmentId}"
			}
			return "/api/peta/routes/{id}"
		}
		return "/api/peta/routes/{id}"
	}
	if rest, ok := strings.CutPrefix(path, "/api/peta/undo/"); ok &&
		rest != "" {
		return "/api/peta/undo/{id}"
	}
	// Batch 8: segmen {id} map/peta (PPPoE/nama perangkat PII)
	// diredaksi; suffix hanya subrute dikenal, query tidak dilog.
	for _, spec := range []struct {
		prefix   string
		literals []string
		suffixes []string
	}{
		{"/api/map/customers/", []string{"viewport"},
			[]string{"location"}},
		{"/api/map/drawing-layers/", nil, nil},
		{"/api/map/infrastructure/", nil, []string{"location", "parent"}},
		{"/api/map/cables/", []string{"waypoints", "zoom"}, nil},
		{"/api/map/routes/", []string{"connect"}, []string{"tail"}},
		{"/api/peta/customers/", nil, []string{"detail", "traffic"}},
		{"/api/peta/devices/", nil, []string{"olt", "location", "parent", "port"}},
		// Batch 9: UUID layer peta diredaksi seperti id drawing.
		{"/api/peta/layers/", nil, nil},
	} {
		rest, ok := strings.CutPrefix(path, spec.prefix)
		if !ok || rest == "" {
			continue
		}
		literal := false
		for _, lit := range spec.literals {
			if rest == lit {
				literal = true
			}
		}
		if literal {
			return path
		}
		_, suffix, hasSuffix := strings.Cut(rest, "/")
		if !hasSuffix {
			return spec.prefix + "{id}"
		}
		if suffix == "" {
			return spec.prefix + "{id}/"
		}
		for _, known := range spec.suffixes {
			if strings.TrimSuffix(suffix, "/") == known {
				return spec.prefix + "{id}/" + suffix
			}
		}
		return spec.prefix + "{id}"
	}
	const prefix = "/api/customers/"
	rest, ok := strings.CutPrefix(path, prefix)
	if !ok || rest == "" {
		return path
	}
	switch rest {
	case "geocoded", "live-status", "sync-billing-names":
		return path
	}
	_, suffix, hasSuffix := strings.Cut(rest, "/")
	if !hasSuffix {
		return prefix + "{id}"
	}
	if suffix == "" {
		return prefix + "{id}/"
	}
	switch strings.TrimSuffix(suffix, "/") {
	case "detail", "location", "onu", "traffic", "evidence",
		"incident-series", "bot-access", "cpe/hosts", "cpe/tasks",
		"capture":
		return prefix + "{id}/" + suffix
	}
	return prefix + "{id}"
}

// logRequests mencatat satu baris per permintaan. Query string sengaja tidak
// dicatat karena bisa memuat token; path lewat logPath (redaksi id customers).
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		logger.Info("request",
			"method", r.Method,
			"path", logPath(r.URL.Path),
			"status", recorder.status,
			"duration", time.Since(started).String(),
		)
	})
}
