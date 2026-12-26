package store

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 26 PostgreSQL sungguhan: payment-methods CRUD
// urutan, kasir upsert isi-kosong vs overwrite +
// duplikat batal + timpa null, payment-proof partial
// review lalu gabungan verified ujung-ke-ujung (trigger
// Kasir mock 1x, cache paid/lunas/Active, wa_receipts,
// wa_outbox PNG, refresh fake), replay imageHash nol
// pelunasan/trigger/antre kedua, waiting_name + sesi
// proof_name, sync-kasir claimId tetap trigger walau
// paid + tanpa claimId dilewati, audit_log nol baris
// baru 6/6. Dilewati tanpa TEST_DATABASE_URL (gerbang
// PG efemeral nol SKIP). Fixture sintetis, Kasir mock
// httptest, nol WA/Kasir/RunsNet asli. Lintas legacy:
// baris tulisan Go dibaca query bentuk legacy
// (kolom/jsonb) di tes ini; harness legacy hidup tidak
// ada di tes Go (batas dicatat laporan).

func TestBatch26PaymentPG(t *testing.T) {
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
	short := suffix[len(suffix)-8:]
	userID := "b26user" + short
	code := "b26cust" + short
	phone := "62812" + short
	phone2 := "62813" + short
	inv := "INV-B26-" + short
	kasirID := "kasir-b26-" + short
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	hashOf := func(label string) string {
		sum := sha256.Sum256([]byte(label + suffix))
		return hex.EncodeToString(sum[:])
	}

	var mu sync.Mutex
	triggers := 0
	var lastSecret string
	var lastBody map[string]any
	kasir := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var parsed map[string]any
			_ = json.Unmarshal(body, &parsed)
			mu.Lock()
			triggers++
			lastSecret = r.Header.Get("x-noc-secret")
			lastBody = parsed
			mu.Unlock()
			invCode := inv
			if list, ok := parsed["invoices"].([]any); ok &&
				len(list) > 0 {
				if first, ok := list[0].(map[string]any); ok {
					invCode, _ = first["code"].(string)
				}
			}
			_, _ = w.Write([]byte(fmt.Sprintf(
				`{"ok":true,"allPaid":true,"results":`+
					`[{"invoiceCode":%q,`+
					`"runsnetStatus":"success"}]}`, invCode)))
		}))
	t.Cleanup(kasir.Close)
	triggerCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return triggers
	}

	env := map[string]string{
		"KASIR_API_URL":        kasir.URL,
		"KASIR_WEBHOOK_SECRET": "secret-sintetis-b26",
		"BOT_BRAND":            "NET.SI Sintetis",
		"INVOICE_PUBLIC_URL":   "https://example.test",
		"BETTER_AUTH_URL":      "https://example.test",
		"BETTER_AUTH_SECRET":   "secret-sintetis-b26-32-karakter!!",
	}
	base := NewBatch24Store(pool,
		"secret-sintetis-b26-32-karakter!!",
		RunsnetEnvConfig{})
	base.Now = func() time.Time { return now }
	st := NewBatch26Store(NewBatch25Store(base))
	st.Env = func(k string) string { return env[k] }
	st.Now = func() time.Time { return now }
	var refreshMu sync.Mutex
	var refreshed []string
	st.Refresh = func(_ context.Context, c string) {
		refreshMu.Lock()
		refreshed = append(refreshed, c)
		refreshMu.Unlock()
	}

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture %.40s: %v", sql, err)
		}
	}
	scalar := func(sql string, args ...any) string {
		t.Helper()
		var v *string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatalf("scalar %.40s: %v", sql, err)
		}
		if v == nil {
			return "<null>"
		}
		return *v
	}
	count := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("count %.40s: %v", sql, err)
		}
		return n
	}
	cleanup := func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM wa_outbox WHERE phone IN ($1,$2)`,
			phone, phone2)
		_, _ = pool.Exec(ctx,
			`DELETE FROM wa_receipts WHERE code=$1`, inv)
		_, _ = pool.Exec(ctx,
			`DELETE FROM bot_payment_claims
			 WHERE phone IN ($1,$2)`, phone, phone2)
		_, _ = pool.Exec(ctx,
			`DELETE FROM bot_sessions WHERE phone IN ($1,$2)`,
			phone, phone2)
		_, _ = pool.Exec(ctx,
			`DELETE FROM bot_phones WHERE phone IN ($1,$2)`,
			phone, phone2)
		_, _ = pool.Exec(ctx,
			`DELETE FROM kasir_registrations
			 WHERE kasir_id LIKE $1`, "kasir-b26-%"+short)
		_, _ = pool.Exec(ctx,
			`DELETE FROM payment_methods WHERE name LIKE $1`,
			"%"+short)
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_invoices WHERE cust_id=$1`,
			code)
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_customers WHERE cust_id=$1`,
			code)
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username LIKE $1`,
			code+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM routers WHERE host=$1`,
			"b26-"+short+".example.test")
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`,
			userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	auditBefore := count(`SELECT count(*) FROM audit_log`)

	exec(`INSERT INTO "user" (id, name, email, role)
		VALUES ($1,'Admin Sintetis',$2,'admin')`,
		userID, userID+"@example.test")
	var routerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ('Router Sintetis',$1,'sintetis','sintetis')
		RETURNING id::text`,
		"b26-"+short+".example.test").Scan(&routerID); err != nil {
		t.Fatalf("router: %v", err)
	}
	var customerID string
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, billing_status)
		VALUES ('Pelanggan Sintetis B26',$1,$2,'isolir')
		RETURNING id::text`,
		code+"@domain", routerID).Scan(&customerID); err != nil {
		t.Fatalf("customer: %v", err)
	}
	exec(`INSERT INTO bot_phones (phone, customer_id, role)
		VALUES ($1,$2,'primary')`, phone, customerID)
	exec(`INSERT INTO runsnet_customers
		(cust_id, name, service_profile, status, connectivity)
		VALUES ($1,'Pelanggan Sintetis B26','Paket 20 Mbps',
		'Isolir','Tidak Terhubung')`, code)
	exec(`INSERT INTO runsnet_invoices
		(invoice_code, cust_id, cust_name, periode, due_date,
		amount, remaining_amount, status)
		VALUES ($1,$2,'Pelanggan Sintetis B26','2026-12-01',
		'2026-12-10',250000,250000,'unpaid')`, inv, code)

	// Payment-methods CRUD + urutan created_at.
	acct := "1234567890"
	acctName := "SINTETIS PENERIMA BERSAMA"
	bank, err := st.CreatePaymentMethod26(ctx,
		PaymentMethodInput26{Kind: "bank",
			Name:          "Bank Sintetis " + short,
			AccountNumber: &acct, AccountName: &acctName})
	if err != nil || bank.CreatedAt == nil {
		t.Fatalf("create bank: %+v %v", bank, err)
	}
	tunai, err := st.CreatePaymentMethod26(ctx,
		PaymentMethodInput26{Kind: "tunai",
			Name: "Tunai Sintetis " + short})
	if err != nil {
		t.Fatalf("create tunai: %v", err)
	}
	methods, err := st.ListPaymentMethods26(ctx)
	if err != nil {
		t.Fatalf("list methods: %v", err)
	}
	bankAt, tunaiAt := -1, -1
	for i, m := range methods {
		if m.ID == bank.ID {
			bankAt = i
			if m.CreatedAt != nil {
				t.Errorf("list tidak boleh memuat createdAt")
			}
		}
		if m.ID == tunai.ID {
			tunaiAt = i
		}
	}
	if bankAt < 0 || tunaiAt < 0 || bankAt > tunaiAt {
		t.Fatalf("urutan methods bank=%d tunai=%d",
			bankAt, tunaiAt)
	}
	if ok, err := st.DeletePaymentMethod26(ctx, tunai.ID); err != nil || !ok {
		t.Fatalf("delete tunai: %v %v", ok, err)
	}
	if ok, err := st.DeletePaymentMethod26(ctx, tunai.ID); err != nil || ok {
		t.Fatalf("delete ulang harus false: %v %v", ok, err)
	}

	// Kasir upsert: isi lokasi/alamat kosong cocok PPPoE
	// beda kapital/domain.
	lat, lng := -3.8, 102.2
	addr := "Alamat Sintetis " + short
	pppoe := strings.ToUpper(code)
	price := int64(250000)
	res, err := st.UpsertKasirCustomers26(ctx,
		[]KasirCustomer26{{KasirID: kasirID,
			Name: "Pelanggan Sintetis B26", Address: &addr,
			Price: &price, PppoeUsername: &pppoe,
			Latitude: &lat, Longitude: &lng}})
	if err != nil || res.Received != 1 ||
		res.FilledLocation != 1 || res.FilledAddress != 1 ||
		res.Overwritten != 0 {
		t.Fatalf("kasir isi kosong: %+v %v", res, err)
	}
	// Kirim ulang nilai beda tanpa overwrite: registrasi
	// ditimpa (termasuk null), customer tidak berubah.
	addr2 := "Alamat Lain " + short
	lat2, lng2 := -3.9, 102.3
	res, err = st.UpsertKasirCustomers26(ctx,
		[]KasirCustomer26{{KasirID: kasirID,
			Name: "Pelanggan Sintetis B26", Address: &addr2,
			PppoeUsername: &pppoe,
			Latitude:      &lat2, Longitude: &lng2}})
	if err != nil || res.FilledLocation != 0 ||
		res.FilledAddress != 0 {
		t.Fatalf("kasir ulang: %+v %v", res, err)
	}
	if got := scalar(`SELECT address FROM customers
		WHERE id=$1`, customerID); got != addr {
		t.Errorf("alamat customer berubah tanpa overwrite: %s", got)
	}
	if got := scalar(`SELECT price::text
		FROM kasir_registrations WHERE kasir_id=$1`,
		kasirID); got != "<null>" {
		t.Errorf("price registrasi harus ditimpa null: %s", got)
	}
	// Overwrite menimpa tanpa syarat kosong.
	res, err = st.UpsertKasirCustomers26(ctx,
		[]KasirCustomer26{{KasirID: kasirID,
			Name: "Pelanggan Sintetis B26", Address: &addr2,
			PppoeUsername: &pppoe, Latitude: &lat2,
			Longitude: &lng2, Overwrite: true}})
	if err != nil || res.Overwritten != 1 {
		t.Fatalf("kasir overwrite: %+v %v", res, err)
	}
	if got := scalar(`SELECT address FROM customers
		WHERE id=$1`, customerID); got != addr2 {
		t.Errorf("alamat overwrite: %s", got)
	}
	// Duplikat kasirId se-panggilan error + batal.
	dupID := kasirID + "-dup"
	if _, err := st.UpsertKasirCustomers26(ctx,
		[]KasirCustomer26{
			{KasirID: dupID, Name: "Satu"},
			{KasirID: dupID, Name: "Dua"}}); err == nil {
		t.Fatalf("duplikat kasirId harus error")
	}
	if n := count(`SELECT count(*) FROM kasir_registrations
		WHERE kasir_id=$1`, dupID); n != 0 {
		t.Errorf("duplikat batal harus nol baris: %d", n)
	}

	// Payment-proof partial: nominal kurang -> review,
	// nol trigger/antre.
	paidAt := "2026-12-20T16:00"
	read := func(amount int64, ref string) ReceiptRead26 {
		return ReceiptRead26{Success: true, Amount: &amount,
			RecipientName:    "SINTETIS PENERIMA",
			RecipientAccount: "****7890",
			Bank:             "Bank Sintetis",
			Reference:        ref, PaidAt: &paidAt}
	}
	reply, err := st.HandlePaymentProof26(ctx, ProofInput26{
		Phone: phone, ImageHash: hashOf("partial"),
		Read: read(150000, "TRX"+short+"1")}, userID)
	if err != nil || !reply.Done ||
		!strings.Contains(reply.Text, "kurang") ||
		reply.AdminNotice == nil {
		t.Fatalf("proof partial: %+v %v", reply, err)
	}
	if triggerCount() != 0 {
		t.Fatalf("partial tidak boleh trigger")
	}
	if got := scalar(`SELECT status FROM bot_payment_claims
		WHERE image_hash=$1`, hashOf("partial")); got != "review" {
		t.Fatalf("klaim partial status: %s", got)
	}

	// Gabungan partial + bukti kedua pas -> verified.
	reply, err = st.HandlePaymentProof26(ctx, ProofInput26{
		Phone: phone, ImageHash: hashOf("pelunas"),
		Read: read(100000, "TRX"+short+"2")}, userID)
	if err != nil || !reply.Done ||
		!strings.Contains(reply.Text, "tercatat lunas") {
		t.Fatalf("proof gabungan: %+v %v", reply, err)
	}
	if triggerCount() != 1 {
		t.Fatalf("trigger harus 1x: %d", triggerCount())
	}
	mu.Lock()
	secretOK := lastSecret == "secret-sintetis-b26"
	amountOK := lastBody["amount"] == float64(250000)
	actionOK := lastBody["action"] == "noc-verified-payment"
	mu.Unlock()
	if !secretOK || !amountOK || !actionOK {
		t.Errorf("trigger header/body salah")
	}
	if n := count(`SELECT count(*) FROM bot_payment_claims
		WHERE phone=$1 AND status='verified'`, phone); n != 2 {
		t.Errorf("klaim verified gabungan: %d", n)
	}
	// Lintas legacy: jsonb read + invoice_codes terbaca.
	if got := scalar(`SELECT read->>'bank'
		FROM bot_payment_claims WHERE image_hash=$1`,
		hashOf("pelunas")); got != "Bank Sintetis" {
		t.Errorf("read jsonb legacy: %s", got)
	}
	if got := scalar(`SELECT status || ':' ||
		remaining_amount::int::text FROM runsnet_invoices
		WHERE invoice_code=$1`, inv); got != "paid:0" {
		t.Errorf("cache invoice: %s", got)
	}
	if got := scalar(`SELECT billing_status FROM customers
		WHERE id=$1`, customerID); got != "lunas" {
		t.Errorf("billing customer: %s", got)
	}
	if got := scalar(`SELECT status || '/' || connectivity
		FROM runsnet_customers WHERE cust_id=$1`,
		code); got != "Active/Terhubung" {
		t.Errorf("runsnet customer: %s", got)
	}
	if got := scalar(`SELECT kind FROM wa_receipts
		WHERE code=$1`, inv); got != "transfer" {
		t.Errorf("wa_receipts: %s", got)
	}
	var caption, media, ref, createdBy string
	if err := pool.QueryRow(ctx, `SELECT text, media_base64,
		ref, created_by FROM wa_outbox WHERE phone=$1`,
		phone).Scan(&caption, &media, &ref,
		&createdBy); err != nil {
		t.Fatalf("wa_outbox: %v", err)
	}
	pngBytes, derr := base64.StdEncoding.DecodeString(media)
	if derr != nil || len(pngBytes) < 8 ||
		string(pngBytes[1:4]) != "PNG" ||
		!strings.Contains(caption, "LUNAS") ||
		!strings.HasPrefix(ref, "proof:") ||
		createdBy != userID {
		t.Errorf("antre WA struk salah: caption=%.40s ref=%s",
			caption, ref)
	}
	// Refresh fake terpanggil latar belakang.
	deadline := time.Now().Add(2 * time.Second)
	for {
		refreshMu.Lock()
		n := len(refreshed)
		refreshMu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	refreshMu.Lock()
	if len(refreshed) == 0 || refreshed[0] != code {
		t.Errorf("refresh fake: %v", refreshed)
	}
	refreshMu.Unlock()

	// Replay imageHash sama nomor beda: nol pelunasan/
	// trigger/antre kedua, balas status lama.
	claimsBefore := count(`SELECT count(*)
		FROM bot_payment_claims WHERE phone IN ($1,$2)`,
		phone, phone2)
	reply, err = st.HandlePaymentProof26(ctx, ProofInput26{
		Phone: phone2, ImageHash: hashOf("pelunas"),
		Read: read(100000, "TRX"+short+"2")}, userID)
	if err != nil || !reply.Done ||
		!strings.Contains(reply.Text, "sudah kami terima") ||
		!strings.Contains(reply.Text, "terverifikasi") ||
		reply.AdminNotice != nil {
		t.Fatalf("replay: %+v %v", reply, err)
	}
	if triggerCount() != 1 ||
		count(`SELECT count(*) FROM wa_outbox
			WHERE phone IN ($1,$2)`, phone, phone2) != 1 ||
		count(`SELECT count(*) FROM bot_payment_claims
			WHERE phone IN ($1,$2)`, phone, phone2) != claimsBefore {
		t.Errorf("replay menimbulkan efek kedua")
	}

	// Sync-kasir claimId: tetap trigger walau paid.
	claimID := scalar(`SELECT id::text
		FROM bot_payment_claims WHERE image_hash=$1`,
		hashOf("pelunas"))
	items, err := st.SyncVerifiedClaims26(ctx, &claimID)
	if err != nil || len(items) != 1 || !items[0].Result.OK {
		t.Fatalf("sync claimId: %+v %v", items, err)
	}
	if triggerCount() != 2 {
		t.Fatalf("sync claimId trigger: %d", triggerCount())
	}
	// Tanpa claimId: klaim paid semua dilewati.
	items, err = st.SyncVerifiedClaims26(ctx, nil)
	if err != nil {
		t.Fatalf("sync tanpa claimId: %v", err)
	}
	for _, item := range items {
		if item.ClaimID == claimID {
			t.Errorf("klaim paid harus dilewati sync massal")
		}
	}
	if triggerCount() != 2 {
		t.Errorf("sync massal trigger ulang: %d",
			triggerCount())
	}

	// Waiting_name: nomor belum terikat + sesi proof_name.
	name := "Sintetis"
	reply, err = st.HandlePaymentProof26(ctx, ProofInput26{
		Phone: phone2, Name: &name,
		ImageHash: hashOf("waiting"),
		Read:      read(250000, "TRX"+short+"3")}, userID)
	if err != nil || reply.Done ||
		!strings.Contains(reply.Text, "belum terdaftar") {
		t.Fatalf("waiting_name: %+v %v", reply, err)
	}
	if got := scalar(`SELECT status FROM bot_payment_claims
		WHERE image_hash=$1`, hashOf("waiting")); got != "waiting_name" {
		t.Errorf("status waiting: %s", got)
	}
	if got := scalar(`SELECT state || ':' ||
		(data->>'tries') FROM bot_sessions WHERE phone=$1`,
		phone2); got != "proof_name:0" {
		t.Errorf("sesi proof_name: %s", got)
	}

	// Audit nol baris baru persis legacy 6/6.
	if after := count(`SELECT count(*) FROM audit_log`); after != auditBefore {
		t.Errorf("audit_log berubah %d -> %d",
			auditBefore, after)
	}
}
