package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 24 PostgreSQL sungguhan: overview/history/sync
// Reader+longgar, invoice-wa log+planner (jam kirim,
// H-3 billingCycle, paid lookback, bukti terverifikasi,
// dedup nomor/sudah terkirim), runsnet 6 tab DB + logs,
// settings tanpa secret, customer-live login/detail
// palsu lokal (nol RunsNet asli), mismatch Map.
// Dilewati tanpa TEST_DATABASE_URL (gerbang PG efemeral
// nol SKIP). Fixture sintetis semua.

func TestBatch24BillingPG(t *testing.T) {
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
	custID := "b24cust" + short
	invReminder := "INV-B24-R-" + short
	invPaid := "INV-B24-P-" + short
	invProved := "INV-B24-V-" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC) // 10.00 WIB

	// Server RunsNet palsu lokal untuk customer-live.
	var logins, details atomic.Int32
	liveSrv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/login.php":
				w.Header().Set("Set-Cookie", "PHPSESSID=sesi-sintetis; Path=/")
				_, _ = w.Write([]byte("login sintetis"))
			case r.URL.Path == "/view/control/bagan_login.php":
				logins.Add(1)
				_ = r.ParseForm()
				if r.Form.Get("username") != "akun-sintetis@example.test" {
					t.Errorf("username login palsu salah")
				}
				w.Header().Set("Set-Cookie", "PHPSESSID=sesi-sintetis; Path=/")
				_, _ = w.Write([]byte("ok"))
			case strings.HasSuffix(r.URL.Path, "pelanggan_detail.php"):
				details.Add(1)
				if r.URL.Query().Get("data1") != custID {
					t.Errorf("data1 detail salah")
				}
				html := `<dl><dt>IP Address</dt><dd>192.0.2.24</dd>` +
					`<dt>MAC Address</dt><dd>AA:BB:CC:DD:EE:FF</dd>` +
					`<dt>Last Login</dt><dd>2026-12-20 09:00</dd>` +
					`<dt>Session Time</dt><dd>1 jam</dd>` +
					`<dt>Password PPPoE</dt><dd>CANARY24-SANDI</dd>` +
					`<dt>No HP</dt><dd>6281111111111</dd></dl>` +
					`<span class="pld-badge-soft"><i></i>Aktif</span>`
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{"data_a": html}})
			default:
				http.NotFound(w, r)
			}
		}))
	t.Cleanup(liveSrv.Close)

	deviceSecret := "secret-sintetis-b24-32-karakter!!"
	st := NewBatch24Store(pool, deviceSecret, RunsnetEnvConfig{})
	st.Now = func() time.Time { return now }

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture %s: %v", sql[:40], err)
		}
	}
	var routerID, customerID, runID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ($1,'192.0.2.24','admin-b24','enc-sintetis')
		RETURNING id::text`, "Router B24 "+short).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, is_online, billing_status)
		VALUES ('Pelanggan B24',$1,$2::uuid,true,'lunas')
		RETURNING id::text`, custID+"@runsnet.id", routerID).
		Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO billing_sync_runs
		(started_at, finished_at, status, invoices_total,
		 matched_exact, matched_normalized, unmatched_unknown,
		 unmatched_duplicate, unmatched_ambiguous,
		 customers_without_invoice, statuses_changed)
		VALUES ($1,$2,'success',3,2,0,1,0,0,1,0)
		RETURNING id::text`,
		now.Add(-2*time.Hour), now.Add(-2*time.Hour+time.Minute)).
		Scan(&runID); err != nil {
		t.Fatalf("insert run success: %v", err)
	}
	exec(`INSERT INTO billing_sync_runs
		(started_at, finished_at, status, error_message)
		VALUES ($1,$2,'failed','gagal sintetis b24')`,
		now.Add(-time.Hour), now.Add(-time.Hour+time.Minute))
	exec(`INSERT INTO billing_status
		(customer_id, status, invoice_ref, match_kind, billing_name, run_id)
		VALUES ($1::uuid,'lunas',$2,'exact',$3,$4::uuid)`,
		customerID, invPaid, custID, runID)
	exec(`INSERT INTO billing_mismatches
		(run_id, invoice_name, invoice_ref, invoice_status, reason)
		VALUES ($1::uuid,'asing-b24','INV-B24-X','isolir','unknown')`,
		runID)
	exec(`INSERT INTO bot_phones (phone, customer_id, role)
		VALUES ('6281111111111',$1::uuid,'primary')`, customerID)
	exec(`INSERT INTO runsnet_customers
		(cust_id, name, service_profile, active_date, status,
		 raw_json, ip_address, phone, synced_at)
		VALUES ($1,'Pelanggan B24','Paket Sintetis','2026-11-22',
		 'Active','["b24"]','192.0.2.24','081222222222',$2)`,
		custID, now.Add(-time.Hour))
	for _, inv := range []struct {
		code, status string
		amount       string
		remaining    string
	}{
		{invReminder, "unpaid", "123.40", "123.40"},
		{invPaid, "paid", "250000.00", "0.00"},
		{invProved, "unpaid", "100000.00", "100000.00"},
	} {
		exec(`INSERT INTO runsnet_invoices
			(invoice_code, cust_id, cust_name, periode, due_date,
			 amount, remaining_amount, status, synced_at)
			VALUES ($1,$2,'Pelanggan B24','2026-12-01','2026-12-22',
			 $3::numeric,$4::numeric,$5,$6)`,
			inv.code, custID, inv.amount, inv.remaining,
			inv.status, now.Add(-time.Hour))
	}
	exec(`INSERT INTO runsnet_payments
		(payment_code, invoice_code, cust_id, cust_name, periode,
		 pay_date, amount, method, synced_at)
		VALUES ($1,$2,$3,'Pelanggan B24','2026-12-01',
		 '2026-12-19',250000.00,'Transfer',$4)`,
		"PAY-B24-"+short, invPaid, custID, now.Add(-time.Hour))
	exec(`INSERT INTO bot_invoice_notices (invoice_code, kind, phone, sent_at)
		VALUES ($1,'paid','6281111111111',$2)`,
		invPaid, now.Add(-30*time.Minute))
	exec(`INSERT INTO bot_invoice_notices (invoice_code, kind, phone, sent_at)
		VALUES ($1,'reminder','6283333333333',$2)`,
		"INV-B24-HILANG-"+short, now.Add(-20*time.Minute))
	exec(`INSERT INTO bot_payment_claims
		(phone, customer_id, status, image_hash, read, invoice_codes)
		VALUES ('6281111111111',$1::uuid,'verified',$2,'{}'::jsonb,$3::jsonb)`,
		customerID, "hash-b24-"+short,
		fmt.Sprintf(`[%q]`, invProved))
	exec(`INSERT INTO payment_methods (kind, name, account_number)
		VALUES ('bank','Bank Sintetis B24','000111222')`)
	exec(`INSERT INTO bot_settings (key, value) VALUES ('send_hours','8-20')
		ON CONFLICT (key) DO UPDATE SET value='8-20'`)
	exec(`INSERT INTO runsnet_sync_logs
		(status, customers_count, invoices_count, payments_count,
		 started_at, completed_at)
		VALUES ('success',1,3,1,$1,$2)`,
		now.Add(-time.Hour), now.Add(-59*time.Minute))
	var credID string
	if err := pool.QueryRow(ctx, `INSERT INTO billing_credentials
		(url, username, target, password_enc, is_active, updated_at)
		VALUES ($1,'akun-sintetis@example.test',NULL,$2,true,$3)
		RETURNING id::text`, liveSrv.URL,
		encryptCredentialForTest(t, "sandi-sintetis-b24", deviceSecret),
		now).Scan(&credID); err != nil {
		t.Fatalf("insert credential: %v", err)
	}
	t.Cleanup(func() {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM billing_credentials WHERE id=$1::uuid`, []any{credID}},
			{`DELETE FROM runsnet_sync_logs WHERE started_at=$1`, []any{now.Add(-time.Hour)}},
			{`DELETE FROM bot_settings WHERE key='send_hours'`, nil},
			{`DELETE FROM payment_methods WHERE name='Bank Sintetis B24'`, nil},
			{`DELETE FROM bot_payment_claims WHERE image_hash=$1`, []any{"hash-b24-" + short}},
			{`DELETE FROM bot_invoice_notices WHERE invoice_code LIKE $1`, []any{"%B24%" + short}},
			{`DELETE FROM runsnet_payments WHERE cust_id=$1`, []any{custID}},
			{`DELETE FROM runsnet_invoices WHERE cust_id=$1`, []any{custID}},
			{`DELETE FROM runsnet_customers WHERE cust_id=$1`, []any{custID}},
			{`DELETE FROM bot_phones WHERE customer_id=$1::uuid`, []any{customerID}},
			{`DELETE FROM billing_mismatches WHERE run_id=$1::uuid`, []any{runID}},
			{`DELETE FROM billing_status WHERE customer_id=$1::uuid`, []any{customerID}},
			{`DELETE FROM billing_sync_runs WHERE id=$1::uuid`, []any{runID}},
			{`DELETE FROM billing_sync_runs WHERE error_message='gagal sintetis b24'`, nil},
			{`DELETE FROM customers WHERE id=$1::uuid`, []any{customerID}},
			{`DELETE FROM routers WHERE id=$1::uuid`, []any{routerID}},
		} {
			_, _ = pool.Exec(ctx, q.sql, q.args...)
		}
	})

	// Overview/history/sync.
	ov, err := st.Overview24(ctx, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("Overview24: %v", err)
	}
	foundRow, foundUnmatched := false, false
	for _, row := range ov.Rows {
		if row.CustomerID == customerID && row.Match == "exact" &&
			row.Status == "lunas" {
			foundRow = true
		}
	}
	for _, u := range ov.Unmatched {
		if u.PPPoEUsername == "asing-b24" && u.Reason == "unknown" {
			foundUnmatched = true
		}
	}
	if !foundRow || !foundUnmatched {
		t.Errorf("overview row=%v unmatched=%v", foundRow, foundUnmatched)
	}
	runs, total, err := st.History24(ctx, 24, 0)
	if err != nil || total < 2 || len(runs) < 2 {
		t.Fatalf("History24 total=%d len=%d err=%v", total, len(runs), err)
	}
	syncState, err := st.SyncState24(ctx, now.Unix())
	if err != nil || len(syncState.Runs) < 2 ||
		syncState.Runs[0].Status != "failed" ||
		syncState.Runs[0].Error == nil ||
		*syncState.Runs[0].Error != "gagal sintetis b24" ||
		syncState.NextRunAt != (now.Unix()/3600+1)*3600+300 {
		t.Fatalf("SyncState24 = %+v err=%v", syncState, err)
	}

	// Invoice WA: sent + pending planner.
	wa, err := st.InvoiceWA24(ctx, now)
	if err != nil {
		t.Fatalf("InvoiceWA24: %v", err)
	}
	sentPaid, sentHilang := false, false
	for _, s := range wa.Sent {
		if s.InvoiceCode == invPaid && s.Amount != nil &&
			string(*s.Amount) == "250000" && s.CustName != nil {
			sentPaid = true
		}
		if strings.HasPrefix(s.InvoiceCode, "INV-B24-HILANG") &&
			s.Amount == nil && s.CustName == nil {
			sentHilang = true
		}
	}
	pendingKeys := map[string]bool{}
	for _, p := range wa.Pending {
		pendingKeys[p.InvoiceCode+"|"+p.Kind+"|"+p.Phone] = true
		if p.InvoiceCode == invProved {
			t.Errorf("invoice bukti terverifikasi ikut pending")
		}
	}
	// Reminder due billingCycle 2026-12-22 (H+2): dua nomor.
	// Paid payDate 2026-12-19: bot phone sudah terkirim
	// dikeluarkan, nomor RunsNet tetap pending.
	for _, want := range []string{
		invReminder + "|reminder|6281222222222",
		invReminder + "|reminder|6281111111111",
		invPaid + "|paid|6281222222222",
	} {
		if !pendingKeys[want] {
			t.Errorf("pending %s tidak ada; pending=%v", want, wa.Pending)
		}
	}
	if pendingKeys[invPaid+"|paid|6281111111111"] {
		t.Errorf("paid sudah terkirim ikut pending lagi")
	}
	if !sentPaid || !sentHilang {
		t.Errorf("sent paid=%v hilang=%v sent=%v", sentPaid, sentHilang, wa.Sent)
	}
	// Di luar jam kirim pending kosong.
	waNight, err := st.InvoiceWA24(ctx,
		time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)) // 01.00 WIB
	if err != nil || len(waNight.Pending) != 0 {
		t.Errorf("pending malam = %v err=%v", waNight.Pending, err)
	}

	// Runsnet tab DB + logs.
	overview, err := st.RunsnetOverview24(ctx, "2026-12")
	if err != nil || overview.SelectedPeriod != "2026-12" ||
		overview.Invoices.Total < 3 || overview.LastSync == nil {
		t.Fatalf("RunsnetOverview24 = %+v err=%v", overview, err)
	}
	customers, err := st.RunsnetCustomers24(ctx, 5000, 0, "Active")
	if err != nil {
		t.Fatalf("RunsnetCustomers24: %v", err)
	}
	foundCust := false
	for _, c := range customers {
		if c.CustID == custID && c.RawJSON != nil {
			foundCust = true
		}
	}
	invoices, err := st.RunsnetInvoices24(ctx, 5000, 0, "2026-12", "unpaid")
	if err != nil {
		t.Fatalf("RunsnetInvoices24: %v", err)
	}
	foundInv := false
	for _, inv := range invoices {
		if inv.InvoiceCode == invReminder &&
			string(inv.Amount) == "123.4" {
			foundInv = true
		}
		if inv.CustID == custID && inv.Status == "paid" {
			t.Errorf("filter unpaid memuat paid")
		}
	}
	payments, err := st.RunsnetPayments24(ctx, 5000, 0, "2026-12")
	if err != nil || len(payments) == 0 {
		t.Fatalf("RunsnetPayments24 len=%d err=%v", len(payments), err)
	}
	delinquent, err := st.RunsnetDelinquent24(ctx, "2026-12")
	if err != nil {
		t.Fatalf("RunsnetDelinquent24: %v", err)
	}
	foundDel := false
	for _, d := range delinquent {
		if d.CustID == custID && d.UnpaidCount == 2 &&
			len(d.Invoices) == 2 {
			foundDel = true
		}
	}
	detail, err := st.RunsnetDetail24(ctx, custID)
	if err != nil || detail.Customer == nil ||
		len(detail.Invoices) != 3 || len(detail.Payments) != 1 {
		t.Fatalf("RunsnetDetail24 = %+v err=%v", detail, err)
	}
	detailAsing, err := st.RunsnetDetail24(ctx, "asing-b24")
	if err != nil || detailAsing.Customer != nil {
		t.Errorf("detail asing = %+v err=%v", detailAsing, err)
	}
	logs, err := st.RunsnetLogs24(ctx)
	if err != nil || len(logs) == 0 || logs[0].Status == "" {
		t.Fatalf("RunsnetLogs24 len=%d err=%v", len(logs), err)
	}
	if !foundCust || !foundInv || !foundDel {
		t.Errorf("runsnet cust=%v inv=%v del=%v", foundCust, foundInv, foundDel)
	}

	// Settings database tanpa secret; env kosong tanpa fallback.
	settings, err := st.RunsnetSettings24(ctx)
	if err != nil || settings.Source != "database" ||
		settings.URL != liveSrv.URL || settings.Target != "" ||
		!settings.HasPassword || settings.UpdatedAt == nil {
		t.Fatalf("RunsnetSettings24 = %+v err=%v", settings, err)
	}
	rawSettings, _ := json.Marshal(settings)
	if strings.Contains(string(rawSettings), "sandi-sintetis") {
		t.Errorf("secret settings bocor: %s", rawSettings)
	}

	// Customer-live palsu: parse 8 field, cache sesi,
	// asing nol login, invalid throw.
	live, err := st.RunsnetLive24(ctx, custID)
	if err != nil || live == nil || live.IPAddress == nil ||
		*live.IPAddress != "192.0.2.24" ||
		live.StatusLayanan == nil || *live.StatusLayanan != "Aktif" {
		t.Fatalf("RunsnetLive24 = %+v err=%v", live, err)
	}
	rawLive, _ := json.Marshal(live)
	if strings.Contains(string(rawLive), "CANARY24") ||
		strings.Contains(string(rawLive), "6281111111111") {
		t.Errorf("sandi/kontak live bocor: %s", rawLive)
	}
	if _, err := st.RunsnetLive24(ctx, custID); err != nil {
		t.Fatalf("live kedua: %v", err)
	}
	if logins.Load() != 1 || details.Load() != 2 {
		t.Errorf("cache sesi login=%d detail=%d, want 1/2",
			logins.Load(), details.Load())
	}
	asing, err := st.RunsnetLive24(ctx, "asing-b24")
	if err != nil || asing != nil || logins.Load() != 1 {
		t.Errorf("live asing = %v err=%v login=%d", asing, err, logins.Load())
	}
	if _, err := st.RunsnetLive24(ctx, "ada spasi"); !errors.Is(err, ErrInvalidCustID24) {
		t.Errorf("live invalid err = %v", err)
	}

	// Mismatch Map urutan sisip + update tak pindah + hapus.
	st.SetMismatch24(MismatchRecord24{
		MismatchKey: "k1", Action: "ignore",
		ResolvedBy: "Operator", ResolvedAt: "2026-12-20T01:00:00.000Z"})
	st.SetMismatch24(MismatchRecord24{
		MismatchKey: "k2", Action: "manual_match",
		ResolvedBy: "Operator", ResolvedAt: "2026-12-20T01:00:00.000Z"})
	st.SetMismatch24(MismatchRecord24{
		MismatchKey: "k1", Action: "manual_match",
		ResolvedBy: "Operator", ResolvedAt: "2026-12-20T02:00:00.000Z"})
	list := st.ListMismatches24()
	if len(list) != 2 || list[0].MismatchKey != "k1" ||
		list[0].Action != "manual_match" || st.GetMismatch24("asing") != nil {
		t.Errorf("mismatch map = %v", list)
	}
	if !st.DeleteMismatch24("k1") || st.DeleteMismatch24("k1") ||
		len(st.ListMismatches24()) != 1 {
		t.Errorf("mismatch delete gagal")
	}
}

// P2-6: wrapLive24 hanya meneruskan pesan allowlist
// persis; canary DB/dekripsi jadi generik, teks asli
// tidak masuk Error(), cause hanya untuk kelas log.
func TestBatch24LiveSafeAllowlist(t *testing.T) {
	for _, safe := range []string{
		"konfigurasi RunsNet belum lengkap",
		"Gagal mendapatkan session login dari RunsNet",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(fetch failed). Periksa koneksi internet server.",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(TimeoutError). Periksa koneksi internet server.",
	} {
		err := wrapLive24(errors.New(safe))
		if !errors.Is(err, ErrLiveUpstream24) {
			t.Errorf("wrap aman %q bukan sentinel", safe)
		}
		if msg, ok := LiveSafeMessage24(err); !ok || msg != safe {
			t.Errorf("LiveSafeMessage24(%q) = %q,%v", safe, msg, ok)
		}
	}
	for _, canary := range []string{
		"pq: CANARY24-DB billing_credentials host=db-sintetis",
		"DEVICE_SECRET kosong CANARY24-DEKRIPSI",
		"kata sandi terenkripsi tidak valid CANARY24-CIPHER",
		"konfigurasi RunsNet belum lengkap CANARY24-SUFFIX",
	} {
		cause := errors.New(canary)
		err := wrapLive24(cause)
		if strings.Contains(err.Error(), "CANARY24") {
			t.Errorf("canary masuk Error(): %v", err)
		}
		if msg, ok := LiveSafeMessage24(err); !ok ||
			msg != "Something went wrong. Try again." {
			t.Errorf("canary %q -> %q,%v, want generik", canary, msg, ok)
		}
		if !errors.Is(err, cause) {
			t.Errorf("cause canary tidak dipertahankan untuk kelas log")
		}
		// Gerbang handler juga menolak bungkus polos canary.
		plain := fmt.Errorf("%w: %s", ErrLiveUpstream24, canary)
		if _, ok := LiveSafeMessage24(plain); ok {
			t.Errorf("bungkus polos canary %q lolos allowlist", canary)
		}
	}
}

// Minor Dewi: send_hours Number() JS persis, termasuk
// hex 0x8-20 = 8-20 (ParseFloat lama NaN).
func TestBatch24SendHoursJSNumberParity(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"", 0}, {" ", 0}, {"8", 8}, {" 20 ", 20},
		{"0x8", 8}, {"0X14", 20}, {"0b101", 5},
		{"0o10", 8}, {"08", 8}, {"8.", 8}, {".5", 0.5},
		{"1e1", 10}, {"Infinity", math.Inf(1)},
		{"-Infinity", math.Inf(-1)},
	}
	for _, tc := range cases {
		if got := jsNumberLoose24(tc.in); got != tc.want {
			t.Errorf("Number(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{
		"+0x8", "-0x8", "0x", "inf", "1_000", "8a", "NaN",
	} {
		if got := jsNumberLoose24(in); !math.IsNaN(got) {
			t.Errorf("Number(%q) = %v, want NaN", in, got)
		}
	}
}

// Minor Dewi: antre live berhenti saat ctx batal,
// slot bebas sesudah pemegang pertama melepas.
func TestBatch24LiveQueueCtxCancel(t *testing.T) {
	st := NewBatch24Store(nil, "", RunsnetEnvConfig{})
	release, err := st.acquireLive24(context.Background())
	if err != nil {
		t.Fatalf("acquire pertama: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := st.acquireLive24(ctx)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("antre batal err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("antre live tidak berhenti saat ctx batal")
	}
	release()
	release2, err := st.acquireLive24(context.Background())
	if err != nil {
		t.Fatalf("acquire sesudah release: %v", err)
	}
	release2()
	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := st.acquireLive24(cancelled); !errors.Is(
		err, context.Canceled) {
		t.Errorf("ctx sudah batal err = %v", err)
	}
}
