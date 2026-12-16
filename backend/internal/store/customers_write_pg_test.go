package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 7 wajib menjalankannya PG efemeral nol SKIP.
// Semua nilai fixture sintetis (bukan PII asli).
func TestCustomersWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	userID := "uji7-user-" + suffix
	deviceSecret := "secret-sintetis-uji7-32-karakter!"
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s := NewCustomersWriteStore(pool, deviceSecret, RunsnetEnvConfig{})
	s.pullSleep = func(context.Context, time.Duration) error { return nil }

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture %q: %v", query, err)
		}
	}
	exec(`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
	      VALUES ($1, 'Uji Write', $2, false, 'admin', now(), now())`,
		userID, userID+"@uji.local")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM audit_log WHERE target LIKE $1 OR user_id = $2`,
			"%"+suffix+"%", userID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM billing_credentials WHERE username LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_customers WHERE cust_id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`,
			"%"+short+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	var routerID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO routers (name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1, $2, 'admin', 'enc', 'aktif', -2.5, 101.2) RETURNING id::text`,
		"Router Uji7 "+suffix, "10.8."+short[:2]+"."+short[2:4]).
		Scan(&routerID); err != nil {
		t.Fatal(err)
	}
	pppoeA := "titik.tujuh." + suffix + "@uji"
	pppoeC := "tanpakoord." + suffix + "@uji"
	var custA, custB, custC string
	insertCust := func(dst *string, name, pppoe string, lat, lng any) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			INSERT INTO customers (name, pppoe_username, router_id,
				latitude, longitude, billing_status)
			VALUES ($1,$2,$3::uuid,$4,$5,'lunas')
			RETURNING id::text`,
			name, pppoe, routerID, lat, lng).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	insertCust(&custA, "Tujuh Sintetis "+suffix, pppoeA, -2.521, 101.221)
	// Ambigu: PPPoE B = UUID A (suffix tidak ikut, dibersihkan manual).
	if err := pool.QueryRow(ctx, `
		INSERT INTO customers (name, pppoe_username, router_id, billing_status)
		VALUES ($1,$2,$3::uuid,'lunas') RETURNING id::text`,
		"Ambigu Sintetis "+suffix, custA, routerID).Scan(&custB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id = $1::uuid`, custB)
	})
	insertCust(&custC, "Tanpa Koordinat "+suffix, pppoeC, nil, nil)

	auditCount := func(action, target string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM audit_log
			WHERE action = $1 AND target = $2`, action, target).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Update via PPPoE ber-titik: DB membulatkan >6 desimal,
	// audit newCoordinates mentah + prevCoordinates lama.
	updated, err := s.UpdateCustomerLocation(ctx, pppoeA,
		-5.123456789, 105.987654321, userID, now)
	if err != nil || updated == nil || updated.ID != custA ||
		updated.Latitude != -5.123457 || updated.Longitude != 105.987654 {
		t.Fatalf("update pppoe = %+v, %v", updated, err)
	}
	var detailRaw []byte
	if err := pool.QueryRow(ctx, `
		SELECT detail FROM audit_log
		WHERE action = 'update_customer_location' AND target = $1
		ORDER BY created_at DESC LIMIT 1`,
		"customer:"+pppoeA).Scan(&detailRaw); err != nil {
		t.Fatal(err)
	}
	var detail struct {
		CustomerName    string      `json:"customerName"`
		PPPoEUsername   string      `json:"pppoeUsername"`
		PrevCoordinates [2]*float64 `json:"prevCoordinates"`
		NewCoordinates  [2]float64  `json:"newCoordinates"`
	}
	if err := json.Unmarshal(detailRaw, &detail); err != nil ||
		detail.PPPoEUsername != pppoeA ||
		detail.PrevCoordinates[0] == nil || *detail.PrevCoordinates[0] != -2.521 ||
		detail.NewCoordinates[0] != -5.123456789 {
		t.Fatalf("audit detail = %s, %v", detailRaw, err)
	}
	// Ambigu UUID A vs PPPoE B: cocok-UUID menang (A yang berubah).
	updated, err = s.UpdateCustomerLocation(ctx, custA, -6, 106, userID, now)
	if err != nil || updated == nil || updated.ID != custA {
		t.Fatalf("update ambigu = %+v, %v", updated, err)
	}
	var latB *float64
	if err := pool.QueryRow(ctx,
		`SELECT latitude::float8 FROM customers WHERE id = $1::uuid`,
		custB).Scan(&latB); err != nil || latB != nil {
		t.Fatalf("B ikut berubah lat=%v err=%v", latB, err)
	}
	if got := auditCount("update_customer_location", "customer:"+custA); got != 1 {
		t.Fatalf("audit update uuid = %d, mau 1", got)
	}
	// Tidak ketemu nil; audit gagal (aktor FK hilang) ditelan.
	if missing, err := s.UpdateCustomerLocation(ctx,
		"hilang."+suffix+"@uji", -5, 105, userID, now); err != nil || missing != nil {
		t.Fatalf("update hilang = %+v, %v", missing, err)
	}
	if _, err := s.UpdateCustomerLocation(ctx, pppoeC,
		-5, 105, "aktor-hilang-"+suffix, now); err != nil {
		t.Fatalf("audit lokasi fail-open harus ditelan: %v", err)
	}

	// Clear + ulang clear tetap sukses, audit tiap kali, detail
	// hanya customerName (koordinat lama tidak dicatat).
	for i := 0; i < 2; i++ {
		cleared, err := s.ClearCustomerLocation(ctx, pppoeA, userID, now)
		if err != nil || cleared == nil || cleared.ID != custA {
			t.Fatalf("clear %d = %+v, %v", i, cleared, err)
		}
	}
	var latA *float64
	if err := pool.QueryRow(ctx,
		`SELECT latitude::float8 FROM customers WHERE id = $1::uuid`,
		custA).Scan(&latA); err != nil || latA != nil {
		t.Fatalf("lat sesudah clear = %v, %v", latA, err)
	}
	if got := auditCount("clear_customer_location", "customer:"+pppoeA); got != 2 {
		t.Fatalf("audit clear = %d, mau 2", got)
	}
	if missing, err := s.ClearCustomerLocation(ctx,
		"hilang."+suffix+"@uji", userID, now); err != nil || missing != nil {
		t.Fatalf("clear hilang = %+v, %v", missing, err)
	}

	// Bot-access: primary + 2 member created_at sama (tiebreak
	// phone), hapus primary -> member phone terkecil naik.
	phonePrimary := "62817" + short + "9"
	phoneMember1 := "62817" + short + "1"
	phoneMember2 := "62817" + short + "2"
	exec(`INSERT INTO bot_phones (phone, customer_id, role, created_at)
	      VALUES ($1,$2::uuid,'primary',now()),
	             ($3,$2::uuid,'member',now()),
	             ($4,$2::uuid,'member',now())`,
		phonePrimary, custA, phoneMember2, phoneMember1)
	removed, err := s.RemoveBotPhone(ctx, custA, phonePrimary, userID)
	if err != nil || !removed {
		t.Fatalf("hapus primary = %v, %v", removed, err)
	}
	roles := map[string]string{}
	rows, err := pool.Query(ctx,
		`SELECT phone, role FROM bot_phones WHERE customer_id = $1::uuid`, custA)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var phone, role string
		if err := rows.Scan(&phone, &role); err != nil {
			t.Fatal(err)
		}
		roles[phone] = role
	}
	rows.Close()
	if roles[phoneMember1] != "primary" || roles[phoneMember2] != "member" ||
		len(roles) != 2 {
		t.Fatalf("promosi = %v", roles)
	}
	if got := auditCount("bot_phone_removed", custA); got != 1 {
		t.Fatalf("audit bot = %d, mau 1", got)
	}
	// Ulang hapus + nomor tak terdaftar: false.
	if removed, err := s.RemoveBotPhone(ctx, custA, phonePrimary, userID); err != nil || removed {
		t.Fatalf("ulang hapus = %v, %v", removed, err)
	}
	// Audit gagal (aktor FK hilang): error, nomor tetap terhapus.
	if _, err := s.RemoveBotPhone(ctx, custA, phoneMember2,
		"aktor-hilang-"+suffix); err == nil {
		t.Fatal("audit bot gagal harus error (tidak fail-open)")
	}
	var left int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM bot_phones WHERE phone = $1`,
		phoneMember2).Scan(&left); err != nil || left != 0 {
		t.Fatalf("nomor sesudah audit gagal left=%d err=%v", left, err)
	}

	// Capture audit: sah tercatat, id non-UUID/hilang ditelan.
	s.CaptureAuditAttempt(ctx, userID, custA, 15)
	s.CaptureAuditAttempt(ctx, userID, "bukan-uuid", 15)
	s.CaptureAuditAttempt(ctx, userID,
		"99999999-9999-4999-8999-999999999999", 15)
	var captureAudits int
	var reason string
	if err := pool.QueryRow(ctx, `
		SELECT count(*), max(reason) FROM browsing_access_audit
		WHERE customer_id = $1::uuid AND user_id = $2`,
		custA, userID).Scan(&captureAudits, &reason); err != nil ||
		captureAudits != 1 ||
		reason != "Menjalankan inspeksi tangkapan langsung pelanggan selama 15 detik" {
		t.Fatalf("capture audit n=%d reason=%q err=%v", captureAudits, reason, err)
	}

	// pullFresh tanpa config DB/env gagal (belum ada credential).
	if err := s.PullFreshRunsnet(ctx, now); err == nil {
		t.Fatal("pullFresh tanpa config harus gagal")
	}

	// Fake RunsNet + credential DB terenkripsi: pull upsert lalu
	// sync nama. Phone/ip lama tidak disentuh upsert.
	custIDRunsnet := "CUST7" + suffix
	exec(`INSERT INTO runsnet_customers
	      (cust_id, name, status, phone, ip_address)
	      VALUES ($1, 'Nama Lama', 'Active', $2, '10.9.9.9')`,
		custIDRunsnet, "62819"+short+"1")
	// Pelanggan core cocok cust_id lewat PPPoE sebelum @.
	pppoeSync := custIDRunsnet + "@uji"
	var custSync string
	insertCust(&custSync, "Nama Core Lama "+suffix, pppoeSync, nil, nil)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username = $1`, pppoeSync)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login.php":
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sesi-pg"})
		case "/view/control/bagan_login.php":
			_ = r.ParseForm()
			if r.Form.Get("password") != "sandi-sintetis-pg" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sesi-pg"})
		case "/view/model/previewc/query/pelanggan.php":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"recordsFiltered": 1,
				"data": [][]any{runsnetRow(custIDRunsnet,
					"Nama RunsNet "+suffix, "Isolir")}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	exec(`INSERT INTO billing_credentials
	      (url, username, target, password_enc, is_active)
	      VALUES ($1,$2,'TARGET-PG',$3,true)`,
		server.URL, "operator-"+suffix+"@sintetis.local",
		encryptCredentialForTest(t, "sandi-sintetis-pg", deviceSecret))
	if err := s.PullFreshRunsnet(ctx, now); err != nil {
		t.Fatalf("pullFresh config DB: %v", err)
	}
	var rnName, rnStatus, rnPhone, rnIP string
	if err := pool.QueryRow(ctx, `
		SELECT name, status, phone, ip_address FROM runsnet_customers
		WHERE cust_id = $1`, custIDRunsnet).
		Scan(&rnName, &rnStatus, &rnPhone, &rnIP); err != nil ||
		rnName != "Nama RunsNet "+suffix || rnStatus != "Isolir" ||
		rnPhone != "62819"+short+"1" || rnIP != "10.9.9.9" {
		t.Fatalf("upsert = %s/%s/%s/%s err=%v",
			rnName, rnStatus, rnPhone, rnIP, err)
	}
	result, err := s.SyncBillingNames(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	foundSync := false
	for _, u := range result.UpdatedCustomers {
		if u.ID == custSync && u.NewName == "Nama RunsNet "+suffix &&
			u.BillingStatus == "isolir" {
			foundSync = true
		}
	}
	if !foundSync {
		t.Fatalf("sync sesudah pull tidak memuat pelanggan: %+v", result)
	}
}

// encryptCredentialForTest meniru encryptCredential legacy:
// AES-256-GCM base64 "iv:tag:ciphertext", kunci normalizeKey sama
// collector (32 byte apa adanya, selain itu SHA-256).
func encryptCredentialForTest(t *testing.T, plain, secret string) string {
	t.Helper()
	key := []byte(secret)
	if len(key) != 32 {
		sum := sha256.Sum256(key)
		key = sum[:]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		t.Fatal(err)
	}
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	tag := sealed[len(sealed)-gcm.Overhead():]
	enc := sealed[:len(sealed)-gcm.Overhead()]
	return base64.StdEncoding.EncodeToString(iv) + ":" +
		base64.StdEncoding.EncodeToString(tag) + ":" +
		base64.StdEncoding.EncodeToString(enc)
}
