package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
)

type fakeBillingWAStore struct{ err error }

func (f fakeBillingWAStore) InvoiceWA(context.Context, time.Time) (store.BillingWAData, error) {
	if f.err != nil {
		return store.BillingWAData{}, f.err
	}
	name := "ANJAS"
	return store.BillingWAData{
		Sent: []store.BillingWAActivity{
			{ID: "notice:INV1|paid|62822", InvoiceCode: "INV1", Kind: "paid",
				Phone: "62822", CustName: &name, Status: "Terkirim"},
		},
		Pending: []store.BillingWAActivity{},
		Claims:  []store.BillingWAActivity{},
	}, nil
}

func billingWAHandler(t *testing.T, fake BillingWAStore) http.Handler {
	t.Helper()
	guard, _ := newTestGuard(t, adminStore())
	return NewHandler(Options{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:     guard,
		BillingWA: fake,
		Now:       func() time.Time { return guardTestNow },
	})
}

func TestBillingWAGuardBillingManage(t *testing.T) {
	h := billingWAHandler(t, fakeBillingWAStore{})
	// Tanpa sesi: ditolak guard.
	if rec := doRequest(h, http.MethodGet, "/api/billing/invoice-wa", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tanpa sesi = %d, mau 401: %s", rec.Code, rec.Body.String())
	}
	// Sesi user biasa tanpa billing:manage: ditolak.
	rec := doRequest(h, http.MethodGet, "/api/billing/invoice-wa", map[string]string{
		"Authorization": "Bearer " + sessionJWT("user-1"),
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa = %d, mau 403: %s", rec.Code, rec.Body.String())
	}
	// Admin (billing:manage): 200 bentuk {data:{sent,pending,claims}}.
	rec = doRequest(h, http.MethodGet, "/api/billing/invoice-wa", map[string]string{
		"Authorization": "Bearer " + sessionJWT("admin-1"),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin = %d, mau 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data store.BillingWAData `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if len(body.Data.Sent) != 1 || body.Data.Pending == nil || body.Data.Claims == nil {
		t.Fatalf("data = %+v, mau sent 1 + pending/claims array kosong", body.Data)
	}
	// Method lain: 405.
	rec = doRequest(h, http.MethodPost, "/api/billing/invoice-wa", map[string]string{
		"Authorization": "Bearer " + sessionJWT("admin-1"),
		"Origin":        guardTestOrigin,
	})
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d, mau 405: %s", rec.Code, rec.Body.String())
	}
}
