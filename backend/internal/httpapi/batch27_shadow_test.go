package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"noc-isp/backend/internal/store"
)

type fakeBatch27Store struct {
	calls int
	out   store.ShadowOutcome27
	err   error
}

func (f *fakeBatch27Store) RunShadow27(_ context.Context, in store.ShadowInput27) (store.ShadowOutcome27, error) {
	f.calls++
	return f.out, f.err
}

const b27Body = `{"input":{"phone":"6282222222222","text":"halo CANARY27"},` +
	`"sender":{"kind":"guest"},"session":{"state":"idle","data":{},"history":[],"pinFailed":0,` +
	`"pinLockedUntil":null,"pausedUntil":null,"updatedAt":"2026-12-01T03:00:00.000Z"},` +
	`"now":"2026-12-01T03:00:00.000Z","config":{"brand":"NETSI","paymentInfo":"","packageInfo":""},` +
	`"legacy":{"action":"reply","text":"halo","session":{"state":"greeted","data":{},"history":[],` +
	`"pinFailed":0,"pinLockedUntil":null,"pausedUntil":null,"updatedAt":"2026-12-01T03:00:00.000Z"}}}`

func newB27Handler(t *testing.T, enabled bool, guardStore *fakeGuardStore) (http.Handler, *fakeBatch27Store, *bytes.Buffer) {
	t.Helper()
	guard, _ := newTestGuard(t, guardStore)
	fake := &fakeBatch27Store{out: store.ShadowOutcome27{Same: true, Effects: []string{"facts"}}}
	buf := &bytes.Buffer{}
	h := NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard:  guard, Batch27: fake, Batch27ShadowEnabled: enabled,
	})
	return h, fake, buf
}

func b27Do(h http.Handler, method, body, auth string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/internal/bot/shadow", strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBatch27ShadowFlagOff404(t *testing.T) {
	h, fake, _ := newB27Handler(t, false, batch8GuardStore())
	rec := b27Do(h, "POST", b27Body, sessionJWT("admin-1"),
		map[string]string{"Origin": guardTestOrigin, "Content-Type": "application/json"})
	if rec.Code != 404 || fake.calls != 0 {
		t.Fatalf("flag mati = %d calls=%d, want 404/0", rec.Code, fake.calls)
	}
}

func TestBatch27ShadowGuardAndOK(t *testing.T) {
	h, fake, buf := newB27Handler(t, true, batch8GuardStore())
	jsonH := map[string]string{"Origin": guardTestOrigin, "Content-Type": "application/json"}
	if rec := b27Do(h, "POST", b27Body, "", nil); rec.Code != 401 {
		t.Errorf("anon = %d, want 401", rec.Code)
	}
	if rec := b27Do(h, "POST", "{rusak", sessionJWT("user-1"), jsonH); rec.Code != 403 {
		t.Errorf("user tanpa cpe:manage (body rusak) = %d, want 403 guard sebelum body", rec.Code)
	}
	rec := b27Do(h, "POST", b27Body, sessionJWT("admin-1"), jsonH)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"same":true`) {
		t.Fatalf("admin = %d %s", rec.Code, rec.Body)
	}
	if fake.calls != 1 {
		t.Fatalf("calls=%d want 1", fake.calls)
	}
	// Api-key read ditolak mutasi sebelum body.
	guardStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	h2, fake2, _ := newB27Handler(t, true, guardStore)
	if rec := b27Do(h2, "POST", "{rusak", token, nil); rec.Code != 403 ||
		!strings.Contains(rec.Body.String(), "READ_ONLY_API_KEY") || fake2.calls != 0 {
		t.Errorf("api-key read = %d %s calls=%d", rec.Code, rec.Body, fake2.calls)
	}
	// Api-key read-write admin (jalur gateway tap) lolos tanpa Origin.
	guardStore, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	h3, _, _ := newB27Handler(t, true, guardStore)
	if rec := b27Do(h3, "POST", b27Body, token, map[string]string{"Content-Type": "application/json"}); rec.Code != 200 {
		t.Errorf("api-key rw admin = %d %s", rec.Code, rec.Body)
	}
	// Validasi + cap + method.
	if rec := b27Do(h, "POST", `{"input":{"phone":"abc"}}`, sessionJWT("admin-1"), jsonH); rec.Code != 422 {
		t.Errorf("validasi = %d, want 422", rec.Code)
	}
	if rec := b27Do(h, "POST", strings.Repeat("x", batch27ShadowCap+1), sessionJWT("admin-1"), jsonH); rec.Code != 413 {
		t.Errorf("cap = %d, want 413", rec.Code)
	}
	if rec := b27Do(h, "GET", "", sessionJWT("admin-1"), jsonH); rec.Code != 405 {
		t.Errorf("GET = %d, want 405", rec.Code)
	}
	// Payload ketat P1-2: field asing (termasuk messageId yang sudah
	// dibuang dari payload tap), legacy.action bebas (canary log),
	// Content-Type bukan JSON, sender customer tanpa UUID/role sah,
	// state/data/history di luar batas — semua 422, store tidak dipanggil.
	callsBefore := fake.calls
	strict := []struct {
		name, body string
		headers    map[string]string
	}{
		{"unknown-field", strings.Replace(b27Body, `"text":"halo CANARY27"`, `"text":"halo","asing":1`, 1), jsonH},
		{"messageId-asing", strings.Replace(b27Body, `"text":"halo CANARY27"`, `"text":"halo","messageId":"mid-canary-27"`, 1), jsonH},
		{"legacy-action-bebas", strings.Replace(b27Body, `"action":"reply"`, `"action":"CANARY-ACTION-27"`, 1), jsonH},
		{"content-type", b27Body, map[string]string{"Origin": guardTestOrigin, "Content-Type": "text/plain"}},
		{"customer-tanpa-uuid", strings.Replace(b27Body, `"sender":{"kind":"guest"}`, `"sender":{"kind":"customer","customerId":"bukan-uuid","role":"primary"}`, 1), jsonH},
		{"customer-role-bebas", strings.Replace(b27Body, `"sender":{"kind":"guest"}`, `"sender":{"kind":"customer","customerId":"11111111-1111-4111-8111-111111111111","role":"CANARY-ROLE"}`, 1), jsonH},
		{"state-bebas", strings.Replace(b27Body, `"state":"idle"`, `"state":"CANARY-STATE"`, 1), jsonH},
		{"data-kunci-asing", strings.Replace(b27Body, `"data":{}`, `"data":{"asing":"x"}`, 1), jsonH},
		{"nama-panjang", strings.Replace(b27Body, `"text":"halo CANARY27"`, `"text":"halo","name":"`+strings.Repeat("n", 101)+`"`, 1), jsonH},
		{"trailing", b27Body + `{}`, jsonH},
	}
	for _, tc := range strict {
		if rec := b27Do(h, "POST", tc.body, sessionJWT("admin-1"), tc.headers); rec.Code != 422 {
			t.Errorf("ketat %s = %d, want 422 (%s)", tc.name, rec.Code, rec.Body)
		}
	}
	if fake.calls != callsBefore {
		t.Errorf("payload ketat memanggil store: calls %d -> %d", callsBefore, fake.calls)
	}
	// Canary nomor/teks/legacy.action bebas nol masuk log.
	log := buf.String()
	for _, canary := range []string{"6282222222222", "CANARY27", "mid-canary-27", "CANARY-ACTION-27", "CANARY-ROLE", "CANARY-STATE"} {
		if strings.Contains(log, canary) {
			t.Errorf("canary %q bocor ke log: %s", canary, log)
		}
	}
}
