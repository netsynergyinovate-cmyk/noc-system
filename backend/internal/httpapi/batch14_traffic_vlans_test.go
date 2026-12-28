package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"noc-isp/backend/internal/store"
)

type fakeTrafficVlansStore struct {
	err    error
	ranges []string
}

func (f *fakeTrafficVlansStore) TrafficVlans(_ context.Context, rangeID string) (*store.Obj, error) {
	f.ranges = append(f.ranges, rangeID)
	if f.err != nil {
		return nil, f.err
	}
	data := store.NewObj()
	data.Set("mode", "live")
	data.Set("range", rangeID)
	data.Set("items", []*store.Obj{})
	return data, nil
}

func newBatch14Fixture(t *testing.T, guardStore *fakeGuardStore) (http.Handler, *fakeTrafficVlansStore, *fakeRecorder) {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeTrafficVlansStore{}
	h := NewHandler(Options{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:        guard,
		TrafficVlans: fake,
	})
	return h, fake, recorder
}

func batch14Do(h http.Handler, method, target, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Origin", guardTestOrigin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBatch14GuardMatrix(t *testing.T) {
	h, _, recorder := newBatch14Fixture(t, batch8GuardStore())
	if rec := batch14Do(h, "GET", "/api/traffic/vlans", ""); rec.Code != 401 {
		t.Errorf("anon = %d, want 401", rec.Code)
	}
	// Sesi-saja persis legacy (Q): role apa pun lolos GET menulis.
	for _, uid := range []string{"user-1", "kosong", "admin-1"} {
		rec := batch14Do(h, "GET", "/api/traffic/vlans?range=1h", sessionJWT(uid))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
			!strings.Contains(rec.Body.String(), `"range":"1h"`) {
			t.Errorf("%s = %d %s", uid, rec.Code, rec.Body)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
			t.Errorf("Cache-Control = %q", cc)
		}
	}
	if rec := batch14Do(h, "GET", "/api/traffic/vlans", sessionJWT("banned")); rec.Code != 401 {
		t.Errorf("banned = %d, want 401", rec.Code)
	}
	if len(recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(recorder.entries))
	}
	// Api-key read + read-write lolos GET persis legacy.
	for _, access := range []string{"read", "read-write"} {
		fake, token := apiKeyStore(access, rolePtr("user"), nil)
		h2, _, _ := newBatch14Fixture(t, fake)
		if rec := batch14Do(h2, "GET", "/api/traffic/vlans", token); rec.Code != 200 {
			t.Errorf("api-key %s = %d %s", access, rec.Code, rec.Body)
		}
	}
	// Stub 405 Allow GET, HEAD; HEAD dilayani GET.
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		rec := batch14Do(h, method, "/api/traffic/vlans", sessionJWT("admin-1"))
		if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s = %d Allow=%q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	if rec := batch14Do(h, "HEAD", "/api/traffic/vlans", sessionJWT("user-1")); rec.Code != 200 {
		t.Errorf("HEAD = %d", rec.Code)
	}
}

func TestBatch14RangeNormalization(t *testing.T) {
	h, fake, _ := newBatch14Fixture(t, batch8GuardStore())
	cases := map[string]string{
		"/api/traffic/vlans":                   "live",
		"/api/traffic/vlans?range=5m":          "live",
		"/api/traffic/vlans?range=":            "live",
		"/api/traffic/vlans?range=LIVE":        "live",
		"/api/traffic/vlans?range=30d":         "live",
		"/api/traffic/vlans?range=live":        "live",
		"/api/traffic/vlans?range=1h":          "1h",
		"/api/traffic/vlans?range=6h":          "6h",
		"/api/traffic/vlans?range=24h":         "24h",
		"/api/traffic/vlans?range=7d":          "7d",
		"/api/traffic/vlans?range=1h&range=7d": "1h", // pertama menang
		"/api/traffic/vlans?range=6h&asing=1":  "6h",
	}
	for target, want := range cases {
		fake.ranges = nil
		rec := batch14Do(h, "GET", target, sessionJWT("user-1"))
		if rec.Code != 200 || len(fake.ranges) != 1 || fake.ranges[0] != want {
			t.Errorf("%s = %d ranges=%v want %s", target, rec.Code, fake.ranges, want)
		}
	}
	// Error store (query OLT/PON/router) = 500 persis legacy.
	fake.err = errors.New("db gagal")
	rec := batch14Do(h, "GET", "/api/traffic/vlans", sessionJWT("user-1"))
	code, _ := errorCode(t, rec)
	if rec.Code != 500 || code != "INTERNAL_ERROR" ||
		!strings.Contains(rec.Body.String(), "Something went wrong. Try again.") {
		t.Errorf("error = %d %s", rec.Code, rec.Body)
	}
}

// Rentang arsip rollup 1 menit: 12h/3d dikenal, tidak jatuh ke live.
func TestNormalizeVlanRangeRollup(t *testing.T) {
	for _, r := range []string{"live", "1h", "6h", "12h", "24h", "3d", "7d"} {
		if got := normalizeVlanRange(r); got != r {
			t.Fatalf("normalizeVlanRange(%q) = %q", r, got)
		}
	}
	if got := normalizeVlanRange("asing"); got != "live" {
		t.Fatalf("range asing = %q, mau live", got)
	}
}
