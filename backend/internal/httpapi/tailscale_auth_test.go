package httpapi

import (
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
