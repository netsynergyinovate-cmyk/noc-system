package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
)

// Endpoint internal Fase 1: hanya untuk proxy tipis Next di belakang guard
// lama, dengan tiket perm khusus "fase1:proxy" yang tidak pernah diterbitkan
// untuk browser (tidak ada di REALTIME_PERMS). Path per path persis di luar
// /api/v1/ agar tidak bertabrakan dengan API eksternal/Serve.

const fase1ProxyPerm = "fase1:proxy"

type fase1Handler func(ctx context.Context, w http.ResponseWriter, r *http.Request, demo bool)

type fase1Route struct {
	path    string
	timeout time.Duration
	handle  fase1Handler
}

func registerFase1(mux *http.ServeMux, opts Options) {
	svc := opts.Fase1
	routes := []fase1Route{
		{"/internal/fase1/setup/status", 3 * time.Second, func(ctx context.Context, w http.ResponseWriter, _ *http.Request, demo bool) {
			data, err := svc.Setup(ctx, demo)
			if err != nil {
				fase1InternalError(opts, w, "/internal/fase1/setup/status", err)
				return
			}
			writeFase1JSON(w, http.StatusOK, map[string]any{"data": data})
		}},
		{"/internal/fase1/audit", 10 * time.Second, func(ctx context.Context, w http.ResponseWriter, r *http.Request, _ bool) {
			entries := svc.AuditEntries(ctx, parseAuditListQuery(r.URL.RawQuery))
			writeFase1JSON(w, http.StatusOK, struct {
				OK      bool               `json:"ok"`
				Entries []fase1.AuditEntry `json:"entries"`
				Data    []fase1.AuditEntry `json:"data"`
				Total   int                `json:"total"`
			}{OK: true, Entries: entries, Data: entries, Total: len(entries)})
		}},
		{"/internal/fase1/audit/export", 20 * time.Second, func(ctx context.Context, w http.ResponseWriter, r *http.Request, _ bool) {
			query, details := parseAuditExportQuery(r.URL.RawQuery)
			if len(details) > 0 {
				writeFase1Validation(w, details)
				return
			}
			rows, err := svc.AuditExportRows(ctx, query)
			if err != nil {
				fase1InternalError(opts, w, "/internal/fase1/audit/export", err)
				return
			}
			filename := "audit-log-" + strings.NewReplacer(":", "-", ".", "-").
				Replace(fase1.FormatISOms(svc.NowTime())) + ".csv"
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
			w.Header().Set("Cache-Control", "private, no-store")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("\uFEFF" + fase1.BuildAuditCSV(rows)))
		}},
		{"/internal/fase1/netflow/flows", 10 * time.Second, func(ctx context.Context, w http.ResponseWriter, r *http.Request, demo bool) {
			query, details := parseNetflowQuery(r.URL.RawQuery)
			if len(details) > 0 {
				writeFase1Validation(w, details)
				return
			}
			data, err := svc.NetflowFlows(ctx, demo, query)
			if err != nil {
				fase1InternalError(opts, w, "/internal/fase1/netflow/flows", err)
				return
			}
			writeFase1JSON(w, http.StatusOK, map[string]any{"data": data})
		}},
		{"/internal/fase1/netflow/history", 10 * time.Second, func(ctx context.Context, w http.ResponseWriter, r *http.Request, demo bool) {
			query, details := parseNetflowQuery(r.URL.RawQuery)
			if len(details) > 0 {
				writeFase1Validation(w, details)
				return
			}
			data, err := svc.NetflowHistory(ctx, demo, query)
			if err != nil {
				fase1InternalError(opts, w, "/internal/fase1/netflow/history", err)
				return
			}
			writeFase1JSON(w, http.StatusOK, map[string]any{"data": data})
		}},
		{"/internal/fase1/netflow/status", 10 * time.Second, func(ctx context.Context, w http.ResponseWriter, _ *http.Request, demo bool) {
			data, err := svc.NetflowStatus(ctx, demo)
			if err != nil {
				fase1InternalError(opts, w, "/internal/fase1/netflow/status", err)
				return
			}
			writeFase1JSON(w, http.StatusOK, map[string]any{"data": data})
		}},
		{"/internal/fase1/network/latency", 3 * time.Second, func(ctx context.Context, w http.ResponseWriter, _ *http.Request, _ bool) {
			writeFase1JSON(w, http.StatusOK, struct {
				OK   bool              `json:"ok"`
				Data fase1.LatencyData `json:"data"`
			}{OK: true, Data: svc.Latency(ctx)})
		}},
		{"/internal/fase1/dashboard/metrics", 10 * time.Second, func(ctx context.Context, w http.ResponseWriter, _ *http.Request, demo bool) {
			writeFase1JSON(w, http.StatusOK, map[string]any{"data": svc.Metrics(ctx, demo)})
		}},
		{"/internal/fase1/traffic/trend", 55 * time.Second, func(ctx context.Context, w http.ResponseWriter, r *http.Request, demo bool) {
			query, details := parseTrafficQuery(r.URL.RawQuery)
			if len(details) > 0 {
				writeFase1Validation(w, details)
				return
			}
			writeFase1JSON(w, http.StatusOK, map[string]any{"data": svc.Traffic(ctx, demo, query)})
		}},
	}
	for _, route := range routes {
		mux.HandleFunc(route.path, fase1Guard(opts, route))
	}
}

// fase1Guard memeriksa tiket + perm fase1:proxy, method, lalu menjalankan
// handler dengan timeout grup dan mode demo dari header proxy.
func fase1Guard(opts Options, route fase1Route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, ok := verifyBearer(opts.Verifier, r)
		if !ok {
			writeFase1Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "Silakan masuk untuk melanjutkan.")
			return
		}
		if !identity.Can(fase1ProxyPerm) {
			writeFase1Error(w, http.StatusForbidden, "FORBIDDEN", "Akun Anda tidak dapat melakukan tindakan ini.")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeFase1Error(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method tidak diizinkan untuk endpoint ini.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), route.timeout)
		defer cancel()
		route.handle(ctx, w, r, opts.Fase1.Demo(r.Header.Get("X-Dashboard-Mode")))
	}
}

func fase1InternalError(opts Options, w http.ResponseWriter, path string, err error) {
	// Log hanya kelas error: tanpa query string, tiket, atau detail data.
	opts.Logger.Error("fase1 handler gagal", "path", path, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan. Silakan coba lagi.")
}

// writeFase1JSON menulis JSON Fase 1: Content-Type application/json tanpa
// charset (meniru Response.json), Cache-Control private no-store, dan
// tanpa escape HTML agar teks <, >, & tidak berubah bentuk.
func writeFase1JSON(w http.ResponseWriter, status int, body any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan. Silakan coba lagi.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

type fase1ErrorResponse struct {
	Error struct {
		Code    string             `json:"code"`
		Message string             `json:"message"`
		Details []validationDetail `json:"details,omitempty"`
	} `json:"error"`
}

func writeFase1Error(w http.ResponseWriter, status int, code, message string) {
	var body fase1ErrorResponse
	body.Error.Code = code
	body.Error.Message = message
	writeFase1JSON(w, status, body)
}

func writeFase1Validation(w http.ResponseWriter, details []validationDetail) {
	writeValidationWithMessage(w, "Periksa kembali field yang dikirim.", details)
}

// writeValidationWithMessage sama dengan writeFase1Validation tetapi
// pesan envelope dari pemanggil (Batch 3: pesan legacy
// "Check the supplied fields.").
func writeValidationWithMessage(w http.ResponseWriter, message string, details []validationDetail) {
	var body fase1ErrorResponse
	body.Error.Code = "VALIDATION_ERROR"
	body.Error.Message = message
	body.Error.Details = details
	writeFase1JSON(w, http.StatusUnprocessableEntity, body)
}
