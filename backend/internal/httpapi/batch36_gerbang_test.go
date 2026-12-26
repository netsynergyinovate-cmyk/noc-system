package httpapi

// Regresi gerbang korpus Batch 36: query duplikat
// pertama-menang (searchParams.get), pesan zod
// Infinity + format batas, error remote non-string
// diteruskan, pesan JSON rusak V8.

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBatch36GerbangKorpus(t *testing.T) {
	r := httptest.NewRequest("GET",
		"/api/deploy/history?status=gagal&status=berhasil", nil)
	if got := queryFirst36(r)["status"]; got != "gagal" {
		t.Errorf("queryFirst status = %q, mau gagal", got)
	}
	if got := queryLast36(r)["status"]; got != "berhasil" {
		t.Errorf("queryLast status = %q, mau berhasil", got)
	}
	_, issues := validateMarkers36(map[string]string{"limit": "Infinity"})
	if len(issues) != 1 || !strings.Contains(issues[0].Message,
		"expected number, received Infinity") {
		t.Errorf("limit Infinity issues = %+v", issues)
	}
	_, issues = validateMarkers36(map[string]string{"offset": "1000001"})
	if len(issues) != 1 || !strings.Contains(issues[0].Message,
		"<=1000000") {
		t.Errorf("offset besar issues = %+v", issues)
	}
	if v, ok := remoteError36([]byte(`{"error":{"kode":"X"}}`)); !ok || v == nil {
		t.Errorf("remoteError objek = %v %v", v, ok)
	}
	if v, ok := remoteError36([]byte(`{"error":42}`)); !ok || v != float64(42) {
		t.Errorf("remoteError angka = %v %v", v, ok)
	}
	if _, ok := remoteError36([]byte(`{"error":""}`)); ok {
		t.Error("remoteError kosong harus fallback")
	}
	if got := jsJSONError36([]byte("{rusak")); got !=
		"Expected property name or '}' in JSON at position 1 (line 1 column 2)" {
		t.Errorf("jsJSONError = %q", got)
	}
	if got := jsNumber36("-0x10"); got == got {
		t.Errorf("jsNumber -0x10 = %v, mau NaN", got)
	}
}
