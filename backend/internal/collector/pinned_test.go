package collector

import (
	"context"
	"net"
	"net/http"
	"testing"
)

// Preflight pinned (Galang P1 Batch 21): transport REST
// Proxy nil + redirect ditolak; poller tanpa PinnedIP
// tidak berubah.
func TestPinnedClientTransportProxyNilRedirectRejected(t *testing.T) {
	c, err := NewClient(Target{
		RouterID: "preflight", BaseURL: "http://router.test:8080",
		Protocol: "rest", Username: "admin", Password: "x",
		PinnedIP: net.ParseIP("127.0.0.1"),
		DialTCP: func(context.Context, net.IP, int) (net.Conn, error) {
			return nil, net.ErrClosed
		},
	}, DefaultHTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport pinned = %T", c.http.Transport)
	}
	if tr.Proxy != nil {
		t.Errorf("transport pinned Proxy tidak nil (proxy-env bisa memindahkan tujuan)")
	}
	if c.http.CheckRedirect == nil ||
		c.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Errorf("redirect pinned tidak ditolak ErrUseLastResponse")
	}
	plain, err := NewClient(Target{
		RouterID: "poller", BaseURL: "http://10.0.0.1",
		Protocol: "rest", Username: "admin", Password: "x",
	}, DefaultHTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	if plain.pinnedIP != nil || plain.http.CheckRedirect != nil {
		t.Errorf("klien poller ikut berubah pinned")
	}
}
