package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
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

// Regresi redaksi log unbind (temuan drill gerbang Batch 17): log
// sukses/mismatch tidak memuat olt id maupun MAC mentah; respons utuh.
func TestOltUnbindLogRedactsOltAndMac(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, http.StatusOK},
		{fmt.Errorf("%w: slot 2/8 berisi AA:BB:CC:DD:EE:FF", olt.ErrUnbindMismatch), http.StatusConflict},
	} {
		fakeUnbindOnce.Do(func() {
			olt.Register("fake-unbind", func(olt.Config) (olt.Driver, error) { return fakeUnbindDriver{}, nil })
		})
		fakeUnbindMu.Lock()
		fakeUnbindErr, fakeUnbindGot = tc.err, nil
		fakeUnbindMu.Unlock()
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))
		h := newAPIHarness(t)
		q := &fakeOltQuerier{row: []string{"127.0.0.1:0", "fake-unbind", "NOCApp", mustEncryptForTest(t, "rahasia-olt", testDeviceSecret)}}
		h.handler = NewHandler(Options{
			Logger:         logger,
			Data:           h.mgr,
			Verifier:       h.tokens,
			AllowedOrigins: []string{apiOrigin},
			OltBind:        NewOltBindAPI(q, testDeviceSecret, 1, &fakeBindStoreOlt{}, logger),
		})
		tk, _ := h.tokens.IssueWithPerms("u", []string{"cpe:manage"}, time.Now(), time.Minute)
		rec := doBody(h, http.MethodPost, "/api/v1/olts/olt-1/onus/2/8/unbind", tk, `{"mac":"C0:51:5C:18:47:93"}`)
		if rec.Code != tc.want {
			t.Fatalf("err=%v status %d want %d", tc.err, rec.Code, tc.want)
		}
		for _, canary := range []string{"olt-1", "C0:51:5C:18:47:93", "AA:BB:CC:DD:EE:FF"} {
			if strings.Contains(buf.String(), canary) {
				t.Fatalf("log unbind memuat %q: %s", canary, buf.String())
			}
		}
	}
}

func TestLogPathV1OltsRedacted(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/olts/olt-1/onus/2/8/unbind":   "/api/v1/olts/{id}/onus/{pon}/{onu}/unbind",
		"/api/v1/olts/olt-1/onus/2/8/reboot":   "/api/v1/olts/{id}/onus/{pon}/{onu}/reboot",
		"/api/v1/olts/olt-1/onu-names":         "/api/v1/olts/{id}/onu-names",
		"/api/olts/olt-1/onus/2/8/description": "/api/olts/{id}/onus/{pon}/{onu}/description",
	} {
		if got := logPath(path); got != want {
			t.Errorf("logPath(%q) = %q, want %q", path, got, want)
		}
	}
}
