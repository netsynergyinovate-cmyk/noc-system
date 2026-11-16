package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"noc-isp/backend/internal/olt"
)

var (
	fakeUnbindOnce sync.Once
	fakeUnbindMu   sync.Mutex
	fakeUnbindErr  error
	fakeUnbindGot  []string
)

type fakeUnbindDriver struct{ fakeDescDriver }

func (fakeUnbindDriver) Name() string { return "fake-unbind" }
func (fakeUnbindDriver) UnbindOnu(_ context.Context, ref olt.OnuRef, mac string) error {
	fakeUnbindMu.Lock()
	defer fakeUnbindMu.Unlock()
	fakeUnbindGot = append(fakeUnbindGot, mac)
	return fakeUnbindErr
}

func unbindHarness(t *testing.T, err error) *apiHarness {
	t.Helper()
	fakeUnbindOnce.Do(func() {
		olt.Register("fake-unbind", func(olt.Config) (olt.Driver, error) { return fakeUnbindDriver{}, nil })
	})
	fakeUnbindMu.Lock()
	fakeUnbindErr, fakeUnbindGot = err, nil
	fakeUnbindMu.Unlock()
	q := &fakeOltQuerier{row: []string{"127.0.0.1:0", "fake-unbind", "NOCApp", mustEncryptForTest(t, "rahasia-olt", testDeviceSecret)}}
	return newOltBindHarness(t, q, &fakeBindStoreOlt{}, 1)
}

func TestOltUnbindRequiresPermissionAndMac(t *testing.T) {
	h := unbindHarness(t, nil)
	path := "/api/v1/olts/olt-1/onus/2/8/unbind"
	body := `{"mac":"C0:51:5C:18:47:93"}`

	if rec := doBody(h, http.MethodPost, path, "", body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tanpa tiket: %d", rec.Code)
	}
	bad, _ := h.tokens.IssueWithPerms("u", []string{"router:read"}, time.Now(), time.Minute)
	if rec := doBody(h, http.MethodPost, path, bad, body); rec.Code != http.StatusForbidden {
		t.Fatalf("tanpa cpe:manage: %d", rec.Code)
	}
	good, _ := h.tokens.IssueWithPerms("u", []string{"cpe:manage"}, time.Now(), time.Minute)
	if rec := doBody(h, http.MethodPost, path, good, `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("tanpa mac: %d", rec.Code)
	}
	if rec := doBody(h, http.MethodPost, path, good, body); rec.Code != http.StatusOK {
		t.Fatalf("sah: %d %s", rec.Code, rec.Body.String())
	}
	fakeUnbindMu.Lock()
	defer fakeUnbindMu.Unlock()
	if len(fakeUnbindGot) != 1 || fakeUnbindGot[0] != "C0:51:5C:18:47:93" {
		t.Fatalf("driver menerima %v", fakeUnbindGot)
	}
}

func TestOltUnbindMapsDriverErrors(t *testing.T) {
	cases := map[error]int{
		olt.ErrOnuNotBound:    http.StatusConflict,
		olt.ErrUnbindMismatch: http.StatusConflict,
		olt.ErrUnbindOnline:   http.StatusConflict,
		olt.ErrUnbindRejected: http.StatusBadGateway,
		olt.ErrUnbindNotSaved: http.StatusBadGateway,
	}
	for e, want := range cases {
		h := unbindHarness(t, e)
		tk, _ := h.tokens.IssueWithPerms("u", []string{"cpe:manage"}, time.Now(), time.Minute)
		if rec := doBody(h, http.MethodPost, "/api/v1/olts/olt-1/onus/2/8/unbind", tk, `{"mac":"C0:51:5C:18:47:93"}`); rec.Code != want {
			t.Fatalf("%v: status %d, want %d", e, rec.Code, want)
		}
	}
}
