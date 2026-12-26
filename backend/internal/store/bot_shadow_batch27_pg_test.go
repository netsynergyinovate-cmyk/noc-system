package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/botengine"
)

// Batch 27 PG efemeral asli: migrasi 0059 tabel dedupe, klaim konkuren
// tepat satu pemilik, id sama beda nomor, replay sesudah done, lepas
// klaim sesudah error, rebut lease basi, cleanup retensi 30 hari, shadow
// nol tulis (sesi/phones/audit/outbox/cpe_tasks utuh) + efek recording.
// Fixture sintetis saja.
func TestBatch27ShadowDedupePG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-8:]
	phone := "62812" + short
	phone2 := "62813" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	st := NewBatch27ShadowStore(NewBatch26Store(NewBatch25Store(
		NewBatch24Store(pool, "secret-sintetis-b27-32-karakter!!", RunsnetEnvConfig{}))))

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture %.50s: %v", sql, err)
		}
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("count %.50s: %v", sql, err)
		}
		return n
	}

	// Migrasi 0059 terpasang (run.sh menjalankan migrate repo).
	if n := count(`SELECT count(*) FROM information_schema.tables WHERE table_name='bot_inbound_dedupe'`); n != 1 {
		t.Fatalf("tabel bot_inbound_dedupe tidak ada")
	}

	// 20 klaim konkuren hash sama = tepat 1 pemilik.
	hash := DedupeHash27(phone, "mid-"+short)
	type claimRes struct {
		token string
		ok    bool
	}
	wins := make(chan claimRes, 20)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, ok, err := st.ClaimDedupe27(ctx, hash, now)
			if err != nil {
				t.Error(err)
			}
			wins <- claimRes{token, ok}
		}()
	}
	wg.Wait()
	close(wins)
	won := 0
	ownerToken := ""
	for r := range wins {
		if r.ok {
			won++
			ownerToken = r.token
		}
	}
	if won != 1 || len(ownerToken) != 32 {
		t.Fatalf("klaim konkuren menang=%d token=%q want 1/32hex", won, ownerToken)
	}
	// Id sama beda nomor = klaim lain, jalan.
	if _, ok, err := st.ClaimDedupe27(ctx, DedupeHash27(phone2, "mid-"+short), now); err != nil || !ok {
		t.Fatalf("beda nomor ok=%v err=%v", ok, err)
	}
	// Teks sama id beda = jalan (anti hash-teks).
	if _, ok, err := st.ClaimDedupe27(ctx, DedupeHash27(phone, "mid-lain-"+short), now); err != nil || !ok {
		t.Fatalf("id beda ok=%v err=%v", ok, err)
	}
	// Selesai -> replay ditolak (mute di Next).
	if applied, err := st.CompleteDedupe27(ctx, hash, ownerToken, "reply"); err != nil || !applied {
		t.Fatalf("complete pemilik applied=%v err=%v", applied, err)
	}
	if _, ok, _ := st.ClaimDedupe27(ctx, hash, now.Add(time.Minute)); ok {
		t.Fatal("replay sesudah done harus ditolak")
	}
	// Error sesudah klaim: lepas -> retry boleh klaim lagi.
	hash2 := DedupeHash27(phone, "mid-error-"+short)
	token2, ok, _ := st.ClaimDedupe27(ctx, hash2, now)
	if !ok {
		t.Fatal("klaim awal gagal")
	}
	if applied, err := st.ReleaseDedupe27(ctx, hash2, token2); err != nil || !applied {
		t.Fatalf("release pemilik applied=%v err=%v", applied, err)
	}
	if _, ok, _ := st.ClaimDedupe27(ctx, hash2, now); !ok {
		t.Fatal("retry sesudah lepas harus bisa")
	}
	// Lease basi: processing >15 menit direbut tepat satu.
	hash3 := DedupeHash27(phone, "mid-basi-"+short)
	oldToken := strings.Repeat("a", 32)
	exec(`INSERT INTO bot_inbound_dedupe (dedupe_hash, owner_token, status, claimed_at) VALUES ($1,$2,'processing',$3)`,
		hash3, oldToken, now.Add(-16*time.Minute))
	wins2 := make(chan claimRes, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, ok, err := st.ClaimDedupe27(ctx, hash3, now)
			if err != nil {
				t.Error(err)
			}
			wins2 <- claimRes{token, ok}
		}()
	}
	wg.Wait()
	close(wins2)
	won = 0
	stealerToken := ""
	for r := range wins2 {
		if r.ok {
			won++
			stealerToken = r.token
		}
	}
	if won != 1 || stealerToken == "" || stealerToken == oldToken {
		t.Fatalf("rebut lease menang=%d token perebut=%q", won, stealerToken)
	}
	// M1 fencing: pemilik lama selesai/error belakangan TIDAK boleh
	// menandai done / menghapus klaim perebut yang masih processing.
	if applied, err := st.CompleteDedupe27(ctx, hash3, oldToken, "reply"); err != nil || applied {
		t.Fatalf("complete pemilik lama applied=%v err=%v, want false", applied, err)
	}
	if applied, err := st.ReleaseDedupe27(ctx, hash3, oldToken); err != nil || applied {
		t.Fatalf("release pemilik lama applied=%v err=%v, want false", applied, err)
	}
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe
		WHERE dedupe_hash=$1 AND owner_token=$2 AND status='processing'`, hash3, stealerToken); n != 1 {
		t.Fatal("klaim perebut rusak oleh pemilik lama")
	}
	if _, ok, _ := st.ClaimDedupe27(ctx, hash3, now.Add(time.Minute)); ok {
		t.Fatal("duplikat saat perebut processing harus ditolak")
	}
	if applied, err := st.CompleteDedupe27(ctx, hash3, stealerToken, "reply"); err != nil || !applied {
		t.Fatalf("complete perebut applied=%v err=%v", applied, err)
	}
	if applied, err := st.ReleaseDedupe27(ctx, hash3, oldToken); err != nil || applied {
		t.Fatalf("release pemilik lama sesudah done applied=%v err=%v", applied, err)
	}
	// Retensi: baris >30 hari dibersihkan oportunistik saat klaim berikutnya.
	hashOld := DedupeHash27(phone, "mid-tua-"+short)
	exec(`INSERT INTO bot_inbound_dedupe (dedupe_hash, owner_token, status, action, claimed_at, completed_at)
		VALUES ($1,$2,'done','reply',$3,$3)`, hashOld, strings.Repeat("b", 32), now.Add(-31*24*time.Hour))
	if _, ok, _ := st.ClaimDedupe27(ctx, DedupeHash27(phone, "mid-baru-"+short), now); !ok {
		t.Fatal("klaim baru gagal")
	}
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe WHERE dedupe_hash=$1`, hashOld); n != 0 {
		t.Fatal("baris retensi lama tidak dibersihkan")
	}
	// Nol PII mentah di tabel: hash saja.
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe WHERE dedupe_hash LIKE '%'||$1||'%'`, phone); n != 0 {
		t.Fatal("nomor mentah tersimpan di dedupe")
	}

	// Shadow nol tulis: fixture pelanggan + sesi, jalankan tagihan + wifi_confirm.
	var routerID, customerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers (name, host, username, password_enc)
		VALUES ('Router Sintetis B27',$1,'sintetis','sintetis') RETURNING id::text`,
		"b27-"+short+".example.test").Scan(&routerID); err != nil {
		t.Fatalf("router: %v", err)
	}
	code := "b27cust" + short
	if err := pool.QueryRow(ctx, `INSERT INTO customers (name, pppoe_username, router_id, billing_status, is_online, optical_power)
		VALUES ('Pelanggan Sintetis B27',$1,$2,'lunas',true,-20) RETURNING id::text`,
		code+"@domain", routerID).Scan(&customerID); err != nil {
		t.Fatalf("customer: %v", err)
	}
	exec(`INSERT INTO bot_phones (phone, customer_id, role) VALUES ($1,$2,'primary')`, phone, customerID)
	exec(`INSERT INTO runsnet_invoices (invoice_code, cust_id, cust_name, periode, due_date, amount, remaining_amount, status)
		VALUES ($1,$2,'Pelanggan Sintetis B27','Des 2026','2026-12-10',150000,150000,'unpaid')`,
		"INV-B27-"+short, code)
	exec(`INSERT INTO bot_sessions (phone, state, data, history, updated_at)
		VALUES ($1,'idle','{}','[]',$2)`, phone, now)

	snapshot := func() [5]int {
		return [5]int{
			count(`SELECT count(*) FROM bot_sessions WHERE phone=$1 AND state='idle'`, phone),
			count(`SELECT count(*) FROM bot_phones WHERE phone=$1`, phone),
			count(`SELECT count(*) FROM audit_log WHERE target=$1`, customerID),
			count(`SELECT count(*) FROM wa_outbox WHERE phone=$1`, phone),
			count(`SELECT count(*) FROM cpe_tasks WHERE customer_id=$1`, customerID),
		}
	}
	before := snapshot()
	mkInput := func(text, state string, data map[string]string) ShadowInput27 {
		var in ShadowInput27
		in.Input.Phone = phone
		in.Input.Text = text
		in.Sender = botengine.Sender{Kind: "customer", CustomerID: customerID, Role: "primary"}
		in.Session = botengine.Session{State: state, Data: data, UpdatedAt: now}
		in.Now = now
		in.Config = botengine.Config{Brand: "NETSI", PaymentInfo: "Transfer BCA 123"}
		in.Legacy = botengine.Result{Action: "mute", Session: in.Session}
		return in
	}
	out, err := st.RunShadow27(ctx, mkInput("cek tagihan", "idle", map[string]string{}))
	if err != nil {
		t.Fatalf("shadow tagihan: %v", err)
	}
	foundFacts := false
	for _, e := range out.Effects {
		if e == "facts" {
			foundFacts = true
		}
	}
	if !foundFacts {
		t.Fatalf("shadow tagihan effects=%v, want facts", out.Effects)
	}
	// Efek changeWifi hanya recording mock.
	hashPass := (&botengine.RecordingDeps{}).Hash("sandi12345")
	out2, err := st.RunShadow27(ctx, mkInput("sandi12345", "wifi_confirm",
		map[string]string{"ssid": "", "passHash": hashPass}))
	if err != nil {
		t.Fatalf("shadow wifi: %v", err)
	}
	foundWifi := false
	for _, e := range out2.Effects {
		if e == "changeWifi" {
			foundWifi = true
		}
	}
	if !foundWifi {
		t.Fatalf("shadow wifi effects=%v, want changeWifi", out2.Effects)
	}
	if after := snapshot(); after != before {
		t.Fatalf("shadow menulis: sebelum %v sesudah %v", before, after)
	}
	// Guest halo: legacy dibangun engine yang sama -> same.
	guestDeps := &botengine.RecordingDeps{Cfg: botengine.Config{Brand: "NETSI"}}
	legacy, err := botengine.RunBot(botengine.Input{
		Phone: phone2, Text: "halo", Sender: botengine.Sender{Kind: "guest"},
		Session: botengine.IdleSession(now), Now: now,
	}, guestDeps)
	if err != nil {
		t.Fatal(err)
	}
	var gin ShadowInput27
	gin.Input.Phone = phone2
	gin.Input.Text = "halo"
	gin.Sender = botengine.Sender{Kind: "guest"}
	gin.Session = botengine.IdleSession(now)
	gin.Now = now
	gin.Config = botengine.Config{Brand: "NETSI"}
	gin.Legacy = legacy
	gout, err := st.RunShadow27(ctx, gin)
	if err != nil || !gout.Same {
		t.Fatalf("shadow guest same=%v diff=%v err=%v", gout.Same, gout.DiffFields, err)
	}

	// M2 bind pertama: DB sudah keadaan sesudah efek legacy (primary
	// terdaftar), tetapi preReads pra-keputusan phones=[] membuat shadow
	// mengambil cabang nomor-utama yang sama dengan legacy.
	bindDeps := &botengine.RecordingDeps{
		Cfg: botengine.Config{Brand: "NETSI"},
		FindCustomerFn: func(string) (string, string, bool, error) {
			return customerID, "Pelanggan Sintetis B27", true, nil
		},
		ListPhonesFn:   func(string) ([]botengine.PhoneEntry, error) { return nil, nil },
		AddPhoneResult: &botengine.PhoneChange{OK: true, Role: "primary"},
	}
	bindSession := botengine.Session{State: "bind_id", Data: map[string]string{}, UpdatedAt: now}
	bindLegacy, err := botengine.RunBot(botengine.Input{
		Phone: phone2, Text: code, Sender: botengine.Sender{Kind: "guest"},
		Session: bindSession, Now: now,
	}, bindDeps)
	if err != nil {
		t.Fatal(err)
	}
	var bin ShadowInput27
	bin.Input.Phone = phone2
	bin.Input.Text = code
	bin.Sender = botengine.Sender{Kind: "guest"}
	bin.Session = bindSession
	bin.Now = now
	bin.Config = botengine.Config{Brand: "NETSI"}
	bin.Legacy = bindLegacy
	// Tanpa preReads: baca hidup sesudah efek -> bind_wait, selisih (bukti M2).
	if out, err := st.RunShadow27(ctx, bin); err != nil || out.Same {
		t.Fatalf("bind tanpa preReads same=%v err=%v, want selisih", out.Same, err)
	}
	bin.PreReads = &PreReads27{}
	bin.PreReads.Phones = append(bin.PreReads.Phones, struct {
		CustomerID string                 `json:"customerId"`
		Phones     []botengine.PhoneEntry `json:"phones"`
	}{CustomerID: customerID, Phones: []botengine.PhoneEntry{}})
	bout, err := st.RunShadow27(ctx, bin)
	if err != nil || !bout.Same {
		t.Fatalf("bind pertama preReads same=%v diff=%v err=%v", bout.Same, bout.DiffFields, err)
	}

	// M2 IZINKAN: sesi bind_wait target sudah dibersihkan legacy di DB,
	// preReads pending pra-keputusan membuat shadow menyetujui yang sama.
	target := "62814" + short
	izDeps := &botengine.RecordingDeps{
		Cfg:              botengine.Config{Brand: "NETSI"},
		PendingRequestFn: func(string) (*string, error) { return &customerID, nil },
	}
	izLegacy, err := botengine.RunBot(botengine.Input{
		Phone: phone, Text: "IZINKAN " + target,
		Sender:  botengine.Sender{Kind: "customer", CustomerID: customerID, Role: "primary"},
		Session: botengine.IdleSession(now), Now: now,
	}, izDeps)
	if err != nil {
		t.Fatal(err)
	}
	var iin ShadowInput27
	iin.Input.Phone = phone
	iin.Input.Text = "IZINKAN " + target
	iin.Sender = botengine.Sender{Kind: "customer", CustomerID: customerID, Role: "primary"}
	iin.Session = botengine.IdleSession(now)
	iin.Now = now
	iin.Config = botengine.Config{Brand: "NETSI"}
	iin.Legacy = izLegacy
	if out, err := st.RunShadow27(ctx, iin); err != nil || out.Same {
		t.Fatalf("izinkan tanpa preReads same=%v err=%v, want selisih", out.Same, err)
	}
	iin.PreReads = &PreReads27{}
	iin.PreReads.Pending = append(iin.PreReads.Pending, struct {
		Phone      string  `json:"phone"`
		CustomerID *string `json:"customerId"`
	}{Phone: target, CustomerID: &customerID})
	iout, err := st.RunShadow27(ctx, iin)
	if err != nil || !iout.Same {
		t.Fatalf("izinkan preReads same=%v diff=%v err=%v", iout.Same, iout.DiffFields, err)
	}

	// M3 lastProof cermin unpaidOf: invoice pertama cust_id persis sudah
	// dilunasi bukti verified (RunsNet belum paid), invoice kedua cust_id
	// KAPITAL. Gap bukti review Rp300rb hanya terhadap sisa Rp150rb ->
	// lebih Rp150.000. Tanpa pengecualian verified gap nil (pas 2 bulan),
	// tanpa lower cust_id daftar kosong gap nil.
	exec(`INSERT INTO runsnet_invoices (invoice_code, cust_id, cust_name, periode, due_date, amount, remaining_amount, status)
		VALUES ($1,$2,'Pelanggan Sintetis B27','Jan 2027','2027-01-10',150000,150000,'unpaid')`,
		"INV-B27B-"+short, strings.ToUpper(code))
	exec(`INSERT INTO bot_payment_claims (phone, customer_id, status, amount, image_hash, read, reasons, invoice_codes, created_at)
		VALUES ($1,$2,'verified',150000,$3,'{}','[]',$4::jsonb,$5)`,
		phone, customerID, strings.Repeat("c", 64), `["INV-B27-`+short+`"]`, now.Add(-2*time.Hour))
	exec(`INSERT INTO bot_payment_claims (phone, customer_id, status, amount, image_hash, read, reasons, invoice_codes, created_at)
		VALUES ($1,$2,'review',300000,$3,'{}',$4::jsonb,'[]',$5)`,
		phone, customerID, strings.Repeat("d", 64),
		`["nominal Rp300.000 tidak sama dengan tagihan"]`, now.Add(-time.Hour))
	facts, err := st.facts27(ctx, customerID, now)
	if err != nil || facts == nil || facts.LastProof == nil {
		t.Fatalf("facts lastProof err=%v facts=%+v", err, facts)
	}
	if !strings.Contains(facts.LastProof.Note, "lebih Rp150.000") {
		t.Fatalf("lastProof note=%q, want lebih Rp150.000 (unpaidOf verified+lower)", facts.LastProof.Note)
	}
	if after := snapshot(); after != before {
		t.Fatalf("shadow M2/M3 menulis: sebelum %v sesudah %v", before, after)
	}
}
