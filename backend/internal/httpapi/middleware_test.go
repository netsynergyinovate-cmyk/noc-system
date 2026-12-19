package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A1 security Batch 6: id customers bisa PPPoE username (PII sintetis
// di tes ini); log request tidak boleh memuatnya. Literal utuh, rute
// lain tidak diubah.
func TestLogPathRedactsCustomersID(t *testing.T) {
	const canary = "canary-pppoe-sintetis@uji"
	cases := []struct{ in, want string }{
		{"/api/customers/" + canary, "/api/customers/{id}"},
		{"/api/customers/" + canary + "/detail", "/api/customers/{id}/detail"},
		{"/api/customers/" + canary + "/location", "/api/customers/{id}/location"},
		{"/api/customers/" + canary + "/onu", "/api/customers/{id}/onu"},
		{"/api/customers/" + canary + "/traffic", "/api/customers/{id}/traffic"},
		{"/api/customers/" + canary + "/evidence", "/api/customers/{id}/evidence"},
		{"/api/customers/" + canary + "/incident-series", "/api/customers/{id}/incident-series"},
		{"/api/customers/" + canary + "/bot-access", "/api/customers/{id}/bot-access"},
		{"/api/customers/" + canary + "/cpe/hosts", "/api/customers/{id}/cpe/hosts"},
		{"/api/customers/" + canary + "/cpe/tasks", "/api/customers/{id}/cpe/tasks"},
		{"/api/customers/" + canary + "/capture", "/api/customers/{id}/capture"},
		{"/api/customers/" + canary + "/", "/api/customers/{id}/"},
		// Suffix asing dibuang: potongan id terdekode %2F tidak bocor.
		{"/api/customers/canary-sintetis/rahasia-sintetis/detail", "/api/customers/{id}"},
		{"/api/customers/" + canary + "/asing", "/api/customers/{id}"},
		// Literal persis utuh; literal + suffix berarti id= literal itu.
		{"/api/customers/geocoded", "/api/customers/geocoded"},
		{"/api/customers/live-status", "/api/customers/live-status"},
		{"/api/customers/sync-billing-names", "/api/customers/sync-billing-names"},
		{"/api/customers/geocoded/detail", "/api/customers/{id}/detail"},
		// Di luar segmen id customers: tidak diubah.
		{"/api/customers", "/api/customers"},
		{"/api/customers/", "/api/customers/"},
		{"/api/devices/abc-123", "/api/devices/abc-123"},
		{"/api/notes/" + canary, "/api/notes/" + canary},
		{"/healthz", "/healthz"},
	}
	for _, c := range cases {
		if got := logPath(c.in); got != c.want {
			t.Errorf("logPath(%q) = %q, mau %q", c.in, got, c.want)
		}
	}
}

func TestLogRequestsCanaryUsernameAbsent(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	handler := logRequests(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, target := range []string{
		"/api/customers/canary-pppoe-sintetis@uji/detail?token=canary-query-sintetis",
		"/api/customers/canary-sintetis%2Frahasia-sintetis/detail",
		"/api/customers/live-status",
		"/api/devices/abc-123",
	} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
	}
	logged := buf.String()
	for _, canary := range []string{
		"canary-pppoe-sintetis", "canary-sintetis", "rahasia-sintetis",
		"canary-query-sintetis",
	} {
		if strings.Contains(logged, canary) {
			t.Errorf("log memuat canary %q:\n%s", canary, logged)
		}
	}
	for _, want := range []string{
		"path=/api/customers/{id}/detail",
		"path=/api/customers/{id} ",
		"path=/api/customers/live-status",
		"path=/api/devices/abc-123",
	} {
		if !strings.Contains(logged, want) {
			t.Errorf("log tidak memuat %q:\n%s", want, logged)
		}
	}
}

// C1 gerbang Batch 9: UUID layer peta tidak boleh mentah di log akses Go.
func TestBatch9LogPathRedactsPetaLayersID(t *testing.T) {
	cases := map[string]string{
		"/api/peta/layers/11111111-1111-4111-8111-111111111111":  "/api/peta/layers/{id}",
		"/api/peta/layers/11111111-1111-4111-8111-111111111111/": "/api/peta/layers/{id}/",
		"/api/peta/layers/abc/asing":                             "/api/peta/layers/{id}",
		"/api/peta/layers":                                       "/api/peta/layers",
		"/api/peta/layers/":                                      "/api/peta/layers/",
	}
	for in, want := range cases {
		if got := logPath(in); got != want {
			t.Errorf("logPath(%q) = %q, mau %q", in, got, want)
		}
	}
}
