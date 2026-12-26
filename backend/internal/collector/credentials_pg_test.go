package collector

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 19 PostgreSQL sungguhan: ciphertext hasil EncryptCredential Go
// ditulis ke kolom nyata empat tabel (routers, olts, ont_web_settings,
// billing_credentials), dibaca balik dan didekripsi persis; baris format
// legacy (vektor hasil Node, fixture sintetis) dibaca Go. Kolom ont NULL
// dibedakan dari plaintext "" terenkripsi. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral: nol SKIP target).
func TestBatch19EncryptCredentialPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	t.Cleanup(pool.Close)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	secret := "b19-pg-secret-sintetis-32-byte!!" // tepat 32 byte, sintetis
	if len(secret) != 32 {
		t.Fatalf("fixture secret harus 32 byte")
	}

	plains := map[string]string{
		"routers":             "canary-router-b19-🔐",
		"olts":                "canary-olt-b19",
		"ont_web_settings":    "canary-ont-b19",
		"billing_credentials": "canary-billing-b19",
	}
	encs := map[string]string{}
	for table, plain := range plains {
		enc, err := EncryptCredential(plain, secret)
		if err != nil {
			t.Fatalf("%s encrypt: %v", table, err)
		}
		if strings.Contains(enc, plain) || !b19Format.MatchString(enc) {
			t.Fatalf("%s ciphertext tidak sah/bocor", table)
		}
		encs[table] = enc
	}
	emptyEnc, err := EncryptCredential("", secret)
	if err != nil {
		t.Fatalf("encrypt kosong: %v", err)
	}

	var routerID, oltID, billingID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status, protocol)
		VALUES ($1,$2,'admin-b19',$3,'aktif','rest') RETURNING id::text`,
		"Router B19 "+suffix, "192.0.2.19", encs["routers"]).Scan(&routerID); err != nil {
		t.Fatalf("insert routers: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO olts
		(name, host, brand, driver, username, password_enc, status)
		VALUES ($1,$2,'sintetis','sintetis','admin-b19',$3,'aktif') RETURNING id::text`,
		"OLT B19 "+suffix, "192.0.2.20", encs["olts"]).Scan(&oltID); err != nil {
		t.Fatalf("insert olts: %v", err)
	}
	// ont_web_settings singleton id='default': simpan nilai lama untuk
	// dipulihkan, lalu upsert. acs = ciphertext Go, web = "" terenkripsi,
	// zimlink = NULL (harus tetap NULL, bukan ciphertext kosong).
	var oldACSURL string
	var oldACS, oldWeb, oldZim *string
	hadOnt := true
	err = pool.QueryRow(ctx, `SELECT acs_url, acs_password_enc, web_password_enc, zimlink_password_enc
		FROM ont_web_settings WHERE id='default'`).Scan(&oldACSURL, &oldACS, &oldWeb, &oldZim)
	if err != nil {
		hadOnt = false
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ont_web_settings
		(id, acs_url, acs_password_enc, web_password_enc, zimlink_password_enc)
		VALUES ('default','http://192.0.2.21:7547',$1,$2,NULL)
		ON CONFLICT (id) DO UPDATE SET acs_url=EXCLUDED.acs_url,
			acs_password_enc=EXCLUDED.acs_password_enc,
			web_password_enc=EXCLUDED.web_password_enc,
			zimlink_password_enc=NULL`,
		encs["ont_web_settings"], emptyEnc); err != nil {
		t.Fatalf("upsert ont_web_settings: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO billing_credentials
		(url, username, password_enc) VALUES ($1,'admin-b19',$2) RETURNING id::text`,
		"https://billing-b19-"+suffix+".example.test", encs["billing_credentials"]).Scan(&billingID); err != nil {
		t.Fatalf("insert billing_credentials: %v", err)
	}
	// Baris format legacy: vektor dihasilkan Node crypto setara
	// encryption-core.ts (fixture sintetis, secret sama, plaintext
	// "legacy-pg-b19-🔐"), ditulis sebagai baris routers kedua.
	legacyCipher := "ziF/5CVr54YOJPrA:R/0OZolwJqPsISEQ+9a1xg==:HbNjWtucHWlcGDy/cZysj5BK"
	var legacyRouterID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status, protocol)
		VALUES ($1,$2,'admin-b19-legacy',$3,'aktif','rest') RETURNING id::text`,
		"Router Legacy B19 "+suffix, "192.0.2.22", legacyCipher).Scan(&legacyRouterID); err != nil {
		t.Fatalf("insert routers legacy: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id IN ($1::uuid,$2::uuid)`, routerID, legacyRouterID)
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE id=$1::uuid`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM billing_credentials WHERE id=$1::uuid`, billingID)
		if hadOnt {
			_, _ = pool.Exec(ctx, `UPDATE ont_web_settings SET acs_url=$1,
				acs_password_enc=$2, web_password_enc=$3, zimlink_password_enc=$4
				WHERE id='default'`, oldACSURL, oldACS, oldWeb, oldZim)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM ont_web_settings WHERE id='default'`)
		}
	})

	readBack := []struct {
		table, query, id, plain string
	}{
		{"routers", `SELECT password_enc FROM routers WHERE id=$1::uuid`, routerID, plains["routers"]},
		{"olts", `SELECT password_enc FROM olts WHERE id=$1::uuid`, oltID, plains["olts"]},
		{"billing_credentials", `SELECT password_enc FROM billing_credentials WHERE id=$1::uuid`, billingID, plains["billing_credentials"]},
	}
	for _, rb := range readBack {
		var stored string
		if err := pool.QueryRow(ctx, rb.query, rb.id).Scan(&stored); err != nil {
			t.Fatalf("%s baca balik: %v", rb.table, err)
		}
		if stored != encs[rb.table] {
			t.Fatalf("%s ciphertext tersimpan berubah", rb.table)
		}
		got, err := DecryptCredential(stored, secret)
		if err != nil || got != rb.plain {
			t.Fatalf("%s dekripsi balik got %q err %v", rb.table, got, err)
		}
	}
	// ont: acs persis, web "" terenkripsi terbaca "", zimlink NULL tetap NULL.
	var acs, web, zim *string
	if err := pool.QueryRow(ctx, `SELECT acs_password_enc, web_password_enc, zimlink_password_enc
		FROM ont_web_settings WHERE id='default'`).Scan(&acs, &web, &zim); err != nil {
		t.Fatalf("ont baca balik: %v", err)
	}
	if acs == nil || *acs != encs["ont_web_settings"] {
		t.Fatalf("ont acs ciphertext berubah")
	}
	if got, err := DecryptCredential(*acs, secret); err != nil || got != plains["ont_web_settings"] {
		t.Fatalf("ont acs dekripsi got %q err %v", got, err)
	}
	if web == nil || *web != emptyEnc {
		t.Fatalf("ont web harus ciphertext plaintext kosong, bukan NULL")
	}
	if got, err := DecryptCredential(*web, secret); err != nil || got != "" {
		t.Fatalf("ont web dekripsi got %q err %v, mau kosong", got, err)
	}
	if zim != nil {
		t.Fatalf("ont zimlink NULL berubah jadi %q", *zim)
	}
	// Legacy Node-format row dibaca Go persis.
	var storedLegacy string
	if err := pool.QueryRow(ctx, `SELECT password_enc FROM routers WHERE id=$1::uuid`,
		legacyRouterID).Scan(&storedLegacy); err != nil {
		t.Fatalf("legacy baca balik: %v", err)
	}
	if got, err := DecryptCredential(storedLegacy, secret); err != nil || got != "legacy-pg-b19-🔐" {
		t.Fatalf("legacy dekripsi got %q err %v", got, err)
	}
}
