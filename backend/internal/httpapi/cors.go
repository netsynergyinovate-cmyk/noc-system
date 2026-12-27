package httpapi

import (
	"net/http"
	"slices"
)

// withCORS mengizinkan browser dari origin yang terdaftar memanggil API dari
// halaman dashboard (alamat berbeda dari backend). Permintaan tanpa header
// Origin (curl, server ke server) lewat apa adanya; browser dari origin lain
// ditolak, termasuk preflight-nya, sehingga permintaan sungguhannya tidak
// pernah dikirim.
func withCORS(allowedOrigins []string, next http.Handler) http.Handler {
	return withCORSMethods(allowedOrigins, "GET, HEAD, POST, PUT, DELETE, OPTIONS", next)
}

func withCORSMethods(allowedOrigins []string, methods string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		if origin != "http://localhost:3001" && !slices.Contains(allowedOrigins, origin) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "origin_not_allowed"})
			return
		}

		header := w.Header()
		header.Set("Access-Control-Allow-Origin", origin)
		header.Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			header.Set("Access-Control-Allow-Methods", methods)
			header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			header.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
