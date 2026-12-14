package httpapi

import (
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"

	"noc-isp/backend/internal/auth"
)

// Login Developer lewat Tailscale Serve.
//
// Identitas hanya dipercaya bila SEMUA syarat terpenuhi:
//  1. TAILSCALE_SERVE_TRUSTED=1 di env server (operator menyatakan backend
//     hanya menerima header identitas dari Tailscale Serve lokal).
//  2. RemoteAddr loopback: Tailscale Serve meneruskan request dari mesin
//     yang sama, jadi header Tailscale-User-* tidak bisa dipalsukan dari
//     internet/LAN yang mengakses backend langsung.
//  3. Header Tailscale-User-Login ada dan masuk allowlist
//     TAILSCALE_DEVELOPER_LOGINS (dipisah koma, tidak peka huruf).
//
// Funnel TIDAK mengirim header identitas pengguna, jadi jalur ini hanya
// bekerja lewat Serve di tailnet, bukan lewat Funnel publik. Request
// Funnel ditandai header Tailscale-Funnel-Request dan ditolak terang-
// terangan sebelum cek lain, supaya konfigurasi Funnel yang keliru
// (mis. meneruskan header identitas) tidak pernah menjadi login.
func tailscaleDeveloperLogin(r *http.Request) (login, name string, ok bool) {
	if _, funnel := r.Header["Tailscale-Funnel-Request"]; funnel {
		return "", "", false
	}
	if strings.TrimSpace(os.Getenv("TAILSCALE_SERVE_TRUSTED")) != "1" {
		return "", "", false
	}
	ip := requestRemoteIP(r)
	if ip == nil || !isTrustedServeProxy(ip) {
		return "", "", false
	}
	login = strings.TrimSpace(r.Header.Get("Tailscale-User-Login"))
	if login == "" || !isGithubDeveloper(os.Getenv("TAILSCALE_DEVELOPER_LOGINS"), login) {
		return "", "", false
	}
	name = strings.TrimSpace(r.Header.Get("Tailscale-User-Name"))
	if name == "" {
		name = login
	}
	return login, name, true
}

// isTrustedServeProxy: loopback selalu tepercaya. Bila backend berjalan di
// container dan Tailscale Serve di host meneruskan lewat bridge Docker,
// operator dapat mendaftarkan IP gateway bridge itu di
// TAILSCALE_SERVE_TRUSTED_PROXY_IPS (dipisah koma). Alamat lain ditolak.
func isTrustedServeProxy(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	for _, item := range strings.Split(os.Getenv("TAILSCALE_SERVE_TRUSTED_PROXY_IPS"), ",") {
		if trusted := net.ParseIP(strings.TrimSpace(item)); trusted != nil && trusted.Equal(ip) {
			return true
		}
	}
	return false
}

func (a *AuthAPI) handleTailscaleLogin(w http.ResponseWriter, r *http.Request) {
	// Redirect selalu relatif same-origin: login ini hanya bekerja lewat
	// Tailscale Serve pada origin yang sama dengan frontend, dan cookie
	// sesi host-only harus berlaku di origin itu. X-Forwarded-Host tidak
	// pernah dipakai — header itu bisa dikirim klien mana pun sebelum
	// auth dan menjadi open redirect ke host asing.
	login, name, ok := tailscaleDeveloperLogin(r)
	if !ok {
		slog.Warn("login tailscale ditolak", "remote", r.RemoteAddr,
			"login_header", r.Header.Get("Tailscale-User-Login") != "")
		http.Redirect(w, r, "/sign-in?error=tailscale_not_allowed", http.StatusTemporaryRedirect)
		return
	}
	if a.users == nil {
		http.Redirect(w, r, "/sign-in?error=database_unavailable", http.StatusTemporaryRedirect)
		return
	}
	email := ""
	if strings.Contains(login, "@") {
		email = login
	}
	u, err := a.users.FindOrCreateDeveloperOAuthUser(r.Context(), "tailscale", strings.ToLower(login), email, name)
	if err != nil {
		slog.Warn("login tailscale gagal", "login", login, "err", err)
		http.Redirect(w, r, "/sign-in?error=tailscale_failed", http.StatusTemporaryRedirect)
		return
	}
	if u.IsBanned() {
		http.Redirect(w, r, "/sign-in?error=user_banned", http.StatusTemporaryRedirect)
		return
	}
	token, err := auth.GenerateJWT(u.ID, u.Role)
	if err != nil {
		http.Redirect(w, r, "/sign-in?error=internal_error", http.StatusTemporaryRedirect)
		return
	}
	setSessionCookie(w, r, token)
	slog.Info("login tailscale developer berhasil", "login", login)
	http.Redirect(w, r, "/auth/callback", http.StatusTemporaryRedirect)
}
