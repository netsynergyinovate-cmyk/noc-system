package httpapi

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func tailscaleReq(remote, login string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/tailscale", nil)
	r.RemoteAddr = remote
	if login != "" {
		r.Header.Set("Tailscale-User-Login", login)
		r.Header.Set("Tailscale-User-Name", "Dev User")
	}
	return r
}

func TestTailscaleDeveloperLogin(t *testing.T) {
	t.Setenv("TAILSCALE_SERVE_TRUSTED", "1")
	t.Setenv("TAILSCALE_DEVELOPER_LOGINS", "dev@example.com, lain@example.com")

	if login, _, ok := tailscaleDeveloperLogin(tailscaleReq("127.0.0.1:1234", "Dev@Example.com")); !ok || login != "Dev@Example.com" {
		t.Fatalf("allowlist loopback harus lolos, dapat %q %v", login, ok)
	}
	// Header palsu dari alamat non-loopback harus ditolak.
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("203.0.113.9:1234", "dev@example.com")); ok {
		t.Fatal("header dari internet tidak boleh dipercaya")
	}
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("192.168.0.50:1234", "dev@example.com")); ok {
		t.Fatal("header dari LAN tidak boleh dipercaya")
	}
	// Di luar allowlist ditolak.
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("127.0.0.1:1234", "asing@example.com")); ok {
		t.Fatal("login di luar allowlist harus ditolak")
	}
	// Tanpa header identitas (mis. lewat Funnel) ditolak.
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("127.0.0.1:1234", "")); ok {
		t.Fatal("tanpa header Tailscale harus ditolak")
	}
}

func TestTailscaleDeveloperLoginTrustedBridgeProxy(t *testing.T) {
	t.Setenv("TAILSCALE_SERVE_TRUSTED", "1")
	t.Setenv("TAILSCALE_DEVELOPER_LOGINS", "dev@example.com")
	t.Setenv("TAILSCALE_SERVE_TRUSTED_PROXY_IPS", "10.0.5.1")
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("10.0.5.1:1234", "dev@example.com")); !ok {
		t.Fatal("gateway bridge Serve tepercaya harus lolos")
	}
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("10.0.5.99:1234", "dev@example.com")); ok {
		t.Fatal("alamat bridge lain harus ditolak")
	}
}

func TestTailscaleDeveloperLoginDisabledByDefault(t *testing.T) {
	t.Setenv("TAILSCALE_DEVELOPER_LOGINS", "dev@example.com")
	if _, _, ok := tailscaleDeveloperLogin(tailscaleReq("127.0.0.1:1234", "dev@example.com")); ok {
		t.Fatal("tanpa TAILSCALE_SERVE_TRUSTED=1 harus nonaktif")
	}
}

// --- Pengerasan redirect & cookie sesi (blocker keamanan PR #55) ---

// clearAuthOriginEnv mengosongkan semua env origin/proxy yang dibaca
// getFrontendURL/getBackendURL/setSessionCookie supaya tes tidak bergantung
// pada environment mesin yang menjalankan.
func clearAuthOriginEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"APP_URL", "NEXT_PUBLIC_APP_URL", "BETTER_AUTH_URL", "BACKEND_URL",
		"TRUSTED_PROXIES", "TAILSCALE_SERVE_TRUSTED_PROXY_IPS",
	} {
		t.Setenv(key, "")
	}
}

func authOriginReq(remote, host string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github", nil)
	r.RemoteAddr = remote
	r.Host = host
	return r
}

// X-Forwarded-Host dari klien tidak boleh menentukan tujuan redirect:
// open redirect ke host asing harus mustahil, dari alamat mana pun.
func TestGetFrontendAndBackendURLIgnoreForwardedHost(t *testing.T) {
	clearAuthOriginEnv(t)
	a := &AuthAPI{}
	for _, remote := range []string{"203.0.113.9:1234", "127.0.0.1:1234"} {
		r := authOriginReq(remote, "noc.example:8080")
		r.Header.Set("X-Forwarded-Host", "evil.example")
		r.Header.Set("X-Forwarded-Proto", "https")
		if got := a.getFrontendURL(r); got == "https://evil.example" || got == "http://evil.example" {
			t.Fatalf("remote %s: getFrontendURL memakai X-Forwarded-Host asing: %q", remote, got)
		}
		if got := a.getBackendURL(r); got == "https://evil.example" || got == "http://evil.example" {
			t.Fatalf("remote %s: getBackendURL memakai X-Forwarded-Host asing: %q", remote, got)
		}
	}
	// Tanpa env dan tanpa proxy tepercaya: skema http + Host permintaan.
	r := authOriginReq("203.0.113.9:1234", "noc.example:8080")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := a.getFrontendURL(r); got != "http://noc.example:8080" {
		t.Fatalf("getFrontendURL tak tepercaya = %q, mau http://noc.example:8080", got)
	}
	if got := a.getBackendURL(r); got != "http://noc.example:8080" {
		t.Fatalf("getBackendURL tak tepercaya = %q, mau http://noc.example:8080", got)
	}
}

// X-Forwarded-Proto hanya dipercaya dari RemoteAddr tepercaya: loopback,
// IP/CIDR di TRUSTED_PROXIES, atau IP bridge Serve terdaftar.
func TestForwardedProtoOnlyFromTrustedProxy(t *testing.T) {
	clearAuthOriginEnv(t)
	a := &AuthAPI{}
	protoReq := func(remote string) *http.Request {
		r := authOriginReq(remote, "noc.example")
		r.Header.Set("X-Forwarded-Proto", "https")
		return r
	}
	if got := a.getFrontendURL(protoReq("127.0.0.1:1234")); got != "https://noc.example" {
		t.Fatalf("loopback + X-Forwarded-Proto https = %q, mau https://noc.example", got)
	}
	if got := a.getFrontendURL(protoReq("203.0.113.9:1234")); got != "http://noc.example" {
		t.Fatalf("publik + X-Forwarded-Proto https = %q, mau http://noc.example", got)
	}
	t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8, 172.17.0.1")
	if got := a.getBackendURL(protoReq("10.1.2.3:1234")); got != "https://noc.example" {
		t.Fatalf("CIDR TRUSTED_PROXIES = %q, mau https://noc.example", got)
	}
	if got := a.getBackendURL(protoReq("172.17.0.1:1234")); got != "https://noc.example" {
		t.Fatalf("IP TRUSTED_PROXIES = %q, mau https://noc.example", got)
	}
	if got := a.getBackendURL(protoReq("172.17.0.2:1234")); got != "http://noc.example" {
		t.Fatalf("di luar TRUSTED_PROXIES = %q, mau http://noc.example", got)
	}
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TAILSCALE_SERVE_TRUSTED_PROXY_IPS", "172.17.0.1")
	if got := a.getFrontendURL(protoReq("172.17.0.1:1234")); got != "https://noc.example" {
		t.Fatalf("bridge Serve terdaftar = %q, mau https://noc.example", got)
	}
}

// Env origin selalu menang atas header apa pun (dev split-port tetap jalan).
func TestAuthOriginEnvWinsOverHeaders(t *testing.T) {
	clearAuthOriginEnv(t)
	a := &AuthAPI{}
	t.Setenv("APP_URL", "https://app.example/")
	t.Setenv("BACKEND_URL", "https://api.example/")
	r := authOriginReq("203.0.113.9:1234", "noc.example:8080")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	r.Header.Set("X-Forwarded-Proto", "http")
	if got := a.getFrontendURL(r); got != "https://app.example" {
		t.Fatalf("APP_URL harus menang, dapat %q", got)
	}
	if got := a.getBackendURL(r); got != "https://api.example" {
		t.Fatalf("BACKEND_URL harus menang, dapat %q", got)
	}
}

// Redirect login Tailscale relatif same-origin: X-Forwarded-Host asing dan
// env origin tidak boleh membelokkannya ke host lain.
func TestHandleTailscaleLoginRedirectIgnoresForwardedHost(t *testing.T) {
	clearAuthOriginEnv(t)
	t.Setenv("APP_URL", "https://app.example")
	a := &AuthAPI{}

	// Jalur ditolak (tanpa TAILSCALE_SERVE_TRUSTED).
	r := tailscaleReq("203.0.113.9:1234", "dev@example.com")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	w := httptest.NewRecorder()
	a.handleTailscaleLogin(w, r)
	if loc := w.Header().Get("Location"); loc != "/sign-in?error=tailscale_not_allowed" {
		t.Fatalf("redirect ditolak = %q, mau /sign-in?error=tailscale_not_allowed", loc)
	}

	// Jalur lolos allowlist tetapi database tidak tersedia (users nil):
	// redirect sesudah auth pun harus relatif.
	t.Setenv("TAILSCALE_SERVE_TRUSTED", "1")
	t.Setenv("TAILSCALE_DEVELOPER_LOGINS", "dev@example.com")
	r = tailscaleReq("127.0.0.1:1234", "dev@example.com")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	w = httptest.NewRecorder()
	a.handleTailscaleLogin(w, r)
	if loc := w.Header().Get("Location"); loc != "/sign-in?error=database_unavailable" {
		t.Fatalf("redirect database_unavailable = %q, mau /sign-in?error=database_unavailable", loc)
	}
}

// Request Funnel (publik) tidak boleh pernah menjadi login developer,
// sekalipun header identitas ikut terkirim dan RemoteAddr loopback.
func TestTailscaleDeveloperLoginRejectsFunnelRequest(t *testing.T) {
	t.Setenv("TAILSCALE_SERVE_TRUSTED", "1")
	t.Setenv("TAILSCALE_DEVELOPER_LOGINS", "dev@example.com")
	for _, value := range []string{"?1", "1", ""} {
		r := tailscaleReq("127.0.0.1:1234", "dev@example.com")
		r.Header.Set("Tailscale-Funnel-Request", value)
		if _, _, ok := tailscaleDeveloperLogin(r); ok {
			t.Fatalf("Tailscale-Funnel-Request %q harus ditolak", value)
		}
	}
}

// Cookie sesi: Secure hanya bila skema efektif https; atribut lain tetap.
// HttpOnly sengaja belum dipasang (utang Pilihan A, lihat setSessionCookie):
// callback frontend masih membaca noc_token dari document.cookie.
func TestSetSessionCookieSecureOnlyOnHTTPS(t *testing.T) {
	clearAuthOriginEnv(t)
	cookieFor := func(r *http.Request) *http.Cookie {
		w := httptest.NewRecorder()
		setSessionCookie(w, r, "token-uji")
		for _, c := range w.Result().Cookies() {
			if c.Name == "noc_token" {
				return c
			}
		}
		t.Fatal("cookie noc_token tidak dipasang")
		return nil
	}
	checkCommon := func(c *http.Cookie) {
		t.Helper()
		if c.Value != "token-uji" || c.Path != "/" || c.MaxAge != 604800 ||
			c.SameSite != http.SameSiteLaxMode || c.HttpOnly {
			t.Fatalf("atribut cookie berubah: %+v", c)
		}
	}

	// HTTP polos (LAN/dev): tanpa Secure, kalau tidak login patah.
	c := cookieFor(authOriginReq("192.168.1.50:1234", "noc.local:8080"))
	checkCommon(c)
	if c.Secure {
		t.Fatal("cookie http tidak boleh Secure")
	}
	// X-Forwarded-Proto https dari alamat tak tepercaya tidak cukup.
	r := authOriginReq("203.0.113.9:1234", "noc.example")
	r.Header.Set("X-Forwarded-Proto", "https")
	if c := cookieFor(r); c.Secure {
		t.Fatal("X-Forwarded-Proto dari publik tidak boleh membuat cookie Secure")
	}
	// Di belakang Serve/proxy tepercaya (loopback): Secure.
	r = authOriginReq("127.0.0.1:1234", "host.ts.net")
	r.Header.Set("X-Forwarded-Proto", "https")
	c = cookieFor(r)
	checkCommon(c)
	if !c.Secure {
		t.Fatal("cookie https lewat proxy tepercaya harus Secure")
	}
	// TLS langsung ke backend: Secure.
	r = authOriginReq("203.0.113.9:1234", "noc.example")
	r.TLS = &tls.ConnectionState{}
	if c := cookieFor(r); !c.Secure {
		t.Fatal("cookie TLS langsung harus Secure")
	}
	// Origin env https (TLS diterminasi proxy yang tidak terdaftar): Secure.
	t.Setenv("BETTER_AUTH_URL", "https://noc.example")
	if c := cookieFor(authOriginReq("172.17.0.2:1234", "noc.example")); !c.Secure {
		t.Fatal("origin env https harus membuat cookie Secure")
	}
}
