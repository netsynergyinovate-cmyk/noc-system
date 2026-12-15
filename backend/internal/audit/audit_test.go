package audit

import "testing"

func TestBuildDetailInjectsAfterSanitize(t *testing.T) {
	uuid := "6f1b2c3d-0000-4000-8000-000000000001"
	out := BuildDetail(map[string]any{
		"method":    "DELETE", // palsu dari pemanggil: dibuang
		"actorType": "session",
		"requestId": "palsu",
		"apiKeyId":  "palsu",
		"nama":      "Budi",
		"password":  "sandi",
		"uuid":      uuid, // dari pemanggil: teredaksi pola 32+
	}, "POST", "api-key", uuid, uuid)

	if out["method"] != "POST" || out["actorType"] != "api-key" {
		t.Errorf("method/actorType = %v/%v", out["method"], out["actorType"])
	}
	// requestId/apiKeyId UUID selamat karena disuntikkan pasca-sanitasi.
	if out["requestId"] != uuid || out["apiKeyId"] != uuid {
		t.Errorf("requestId/apiKeyId = %v/%v, want UUID utuh", out["requestId"], out["apiKeyId"])
	}
	if out["nama"] != "Budi" || out["password"] != Redacted || out["uuid"] != Redacted {
		t.Errorf("detail pemanggil = %v", out)
	}
}

func TestBuildDetailSessionHasNoAPIKeyID(t *testing.T) {
	out := BuildDetail(nil, "PUT", "session", "req-1", "kunci-1")
	if _, ok := out["apiKeyId"]; ok {
		t.Errorf("sesi tidak boleh punya apiKeyId: %v", out)
	}
	if out["method"] != "PUT" || out["actorType"] != "session" || out["requestId"] != "req-1" {
		t.Errorf("detail sesi = %v", out)
	}
	// api-key tanpa id juga tidak menyuntikkan apiKeyId kosong.
	out = BuildDetail(nil, "PUT", "api-key", "req-1", "")
	if _, ok := out["apiKeyId"]; ok {
		t.Errorf("apiKeyId kosong tidak boleh disuntikkan: %v", out)
	}
}
