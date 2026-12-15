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

// --- Regresi putaran perbaikan Batch 1 ---

func TestBuildDetailEUnmarshalable(t *testing.T) {
	if _, err := BuildDetailE(map[string]any{"kanal": make(chan int)},
		"POST", "session", "req-1", ""); err == nil {
		t.Error("BuildDetailE detail chan tanpa error, want kegagalan audit")
	}
	out := BuildDetail(map[string]any{"kanal": make(chan int)}, "POST", "session", "req-1", "")
	if out["detail"] != Redacted || out["method"] != "POST" || out["requestId"] != "req-1" {
		t.Errorf("BuildDetail gagal marshal = %v", out)
	}
}

func TestSanitizeEntryTrustedPreservesSystemAndResanitizes(t *testing.T) {
	uuid := "6f1b2c3d-0000-4000-8000-000000000001"
	entry, err := BuildEntry("user-1", "router.buat", "/api/routers?token=x",
		map[string]any{"nama": "R1"}, "POST", "api-key", uuid, uuid)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if entry.Target != "/api/routers" {
		t.Errorf("target terpercaya = %q, want tanpa query", entry.Target)
	}
	// Mutasi map sesudah BuildEntry: secret disisipkan dan identitas
	// sistem dipalsukan; sanitasi ulang harus menangkap keduanya.
	entry.Detail["password"] = "sandi-sisipan"
	entry.Detail["requestId"] = "palsu"
	entry.Detail["apiKeyId"] = "palsu"
	entry.Target = "/router/Bearer abcdefghij"
	out, err := SanitizeEntry(entry)
	if err != nil {
		t.Fatalf("SanitizeEntry: %v", err)
	}
	if out.Detail["password"] != Redacted || out.Detail["nama"] != "R1" {
		t.Errorf("sanitasi ulang terpercaya = %v", out.Detail)
	}
	if out.Detail["requestId"] != uuid || out.Detail["apiKeyId"] != uuid ||
		out.Detail["method"] != "POST" || out.Detail["actorType"] != "api-key" {
		t.Errorf("injeksi sistem rusak/palsu: %v", out.Detail)
	}
	if out.Target != Redacted {
		t.Errorf("target mutasi = %q, want [REDACTED]", out.Target)
	}
}

func TestSanitizeEntryRawCannotWriteSecretOrForgeSystem(t *testing.T) {
	uuid := "6f1b2c3d-0000-4000-8000-000000000001"
	raw := Entry{
		UserID: "user-1",
		Action: "router.buat",
		Target: "/api/routers?token=rahasia",
		Detail: map[string]any{
			"nama": "R1", "password": "sandi", "psk": "psk",
			"method": "DELETE", "actorType": "session",
			"requestId": uuid, "apiKeyId": uuid,
			"struct": struct {
				Token string `json:"token"`
			}{Token: "x"},
		},
	}
	out, err := SanitizeEntry(raw)
	if err != nil {
		t.Fatalf("SanitizeEntry mentah: %v", err)
	}
	if out.Target != "/api/routers" {
		t.Errorf("target mentah = %q", out.Target)
	}
	if out.Detail["nama"] != "R1" || out.Detail["password"] != Redacted || out.Detail["psk"] != Redacted {
		t.Errorf("detail mentah = %v", out.Detail)
	}
	for _, key := range []string{"method", "actorType", "requestId", "apiKeyId"} {
		if _, ok := out.Detail[key]; ok {
			t.Errorf("kunci sistem mentah %q tidak dibuang: %v", key, out.Detail)
		}
	}
	st, ok := out.Detail["struct"].(map[string]any)
	if !ok || st["token"] != Redacted {
		t.Errorf("struct mentah = %#v", out.Detail["struct"])
	}
	// Detail mentah tak bisa marshal: error, bukan tulisan mentah.
	if _, err := SanitizeEntry(Entry{Detail: map[string]any{"kanal": make(chan int)}}); err == nil {
		t.Error("SanitizeEntry mentah chan tanpa error")
	}
}
