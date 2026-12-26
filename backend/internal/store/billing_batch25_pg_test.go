package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/collector"
)

// Batch 25 PostgreSQL sungguhan: mismatch Map bersama
// Batch24 (tulis terbaca baca, urutan, hapus), settings
// insert/update/password-kosong/enkripsi AES-GCM format
// legacy terbaca balik, test login palsu, sync penuh
// mock upstream (scrape/upsert/customers/sessions/log,
// idempoten, kunci sedang-berjalan, gagal sebagian nol
// save). Dilewati tanpa TEST_DATABASE_URL (gerbang PG
// efemeral nol SKIP). Fixture sintetis, nol RunsNet asli.

func TestBatch25BillingPG(t *testing.T) {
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
	custA := "b25cust" + short
	custB := "b25lain" + short
	invA := "INV-B25-A-" + short
	invB := "INV-B25-B-" + short
	payA := "PAY-B25-A-" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	var failInvoice atomic.Bool
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			page := func(rows [][]any, total int) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"recordsFiltered": total, "data": rows})
			}
			switch {
			case r.URL.Path == "/login.php":
				w.Header().Set("Set-Cookie",
					"PHPSESSID=sesi-sintetis; Path=/")
				_, _ = w.Write([]byte("login sintetis"))
			case r.URL.Path == "/view/control/bagan_login.php":
				logins.Add(1)
				_ = r.ParseForm()
				if r.Form.Get("username") != "akun-sintetis" {
					t.Errorf("username login palsu salah")
				}
				w.Header().Set("Set-Cookie",
					"PHPSESSID=sesi-sintetis; Path=/")
				_, _ = w.Write([]byte("ok"))
			case strings.HasSuffix(r.URL.Path, "pelanggan.php"):
				_ = r.ParseForm()
				if r.Form.Get("start") != "0" {
					page([][]any{}, 2)
					return
				}
				page([][]any{
					{"", custA, "Pelanggan B25 Baru", "Paket 10",
						"", "Prepaid", "2026-01-01", "2026-01-02",
						"2027-01-02", "Terhubung", "Isolir"},
					{"", custB, "Pelanggan B25 Lain", "Paket 20",
						"", "Postpaid", "2026-02-01", "2026-02-02",
						"2027-02-02", "Tidak Terhubung", "Active"},
				}, 2)
			case strings.HasSuffix(r.URL.Path, "invoice.php"):
				if failInvoice.Load() {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_ = r.ParseForm()
				if r.Form.Get("length") == "1" {
					page([][]any{{"", invA}}, 2)
					return
				}
				if r.Form.Get("start") != "0" {
					page([][]any{}, 2)
					return
				}
				page([][]any{
					{"", invA, custA, "Pelanggan B25 Baru",
						"2026-12-01", "2026-12-25", "250000",
						"125000", "Agen Sintetis", "",
						`<a href="https://example.test/inv.pdf">x</a>`},
					{"", invB, custB, "Pelanggan B25 Lain",
						"2026-12-01", "2026-12-25", "100000",
						"0", "Agen Sintetis", "", ""},
				}, 2)
			case strings.HasSuffix(r.URL.Path, "payment.php"):
				_ = r.ParseForm()
				if r.Form.Get("start") != "0" {
					page([][]any{}, 1)
					return
				}
				page([][]any{
					{"", payA, invA, custA, "Pelanggan B25 Baru",
						"2026-12-01", "2026-12-19", "125000",
						"Transfer", "Agen Sintetis", "Operator"},
				}, 1)
			case strings.HasSuffix(r.URL.Path, "pelanggan_detail.php"):
				html := `<dl><dt>IP Address</dt><dd>192.0.2.25</dd>` +
					`<dt>MAC Address</dt><dd>AA:BB:CC:DD:EE:25</dd>` +
					`<dt>Password PPPoE</dt><dd>CANARY25-SANDI</dd>` +
					`<dt>No HP</dt><dd>081111111111</dd></dl>`
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{"data_a": html}})
			default:
				http.NotFound(w, r)
			}
		}))
	t.Cleanup(srv.Close)

	deviceSecret := "secret-sintetis-b25-32-karakter!!"
	env := RunsnetEnvConfig{
		URL: srv.URL, Username: "akun-sintetis",
		Password: "sandi-sintetis", Target: "TARGET-B25",
	}
	base := NewBatch24Store(pool, deviceSecret, env)
	base.Now = func() time.Time { return now }
	st := NewBatch25Store(base)
	if st.Base24() != base {
		t.Fatalf("store bersama bukan instance sama")
	}

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture %.40s: %v", sql, err)
		}
	}
	// Bersihkan sisa run sebelumnya yang bertabrakan.
	exec(`DELETE FROM runsnet_payments
		WHERE cust_id IN ($1,$2) OR payment_code=$3`,
		custA, custB, payA)
	exec(`DELETE FROM runsnet_invoices
		WHERE cust_id IN ($1,$2) OR invoice_code IN ($3,$4)`,
		custA, custB, invA, invB)
	exec(`DELETE FROM runsnet_customers WHERE cust_id IN ($1,$2)`,
		custA, custB)
	exec(`DELETE FROM billing_credentials
		WHERE username LIKE 'akun-b25-%'`)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_payments
			WHERE cust_id IN ($1,$2) OR payment_code=$3`,
			custA, custB, payA)
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_invoices
			WHERE cust_id IN ($1,$2) OR invoice_code IN ($3,$4)`,
			custA, custB, invA, invB)
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_customers WHERE cust_id IN ($1,$2)`,
			custA, custB)
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username=$1`,
			custA+"@runsnet.id")
		_, _ = pool.Exec(ctx,
			`DELETE FROM billing_credentials
			WHERE username LIKE 'akun-b25-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`,
			"b25-user-"+short)
	})

	// OperatorName: name, email fallback, absen Petugas.
	exec(`INSERT INTO "user" (id, name, email, email_verified,
		role, created_at, updated_at)
		VALUES ($1,'Operator B25',$2,true,'admin',now(),now())`,
		"b25-user-"+short, "b25-"+short+"@example.test")
	if got := st.OperatorName25(ctx, "b25-user-"+short, false); got != "Operator B25" {
		t.Errorf("OperatorName = %q", got)
	}
	if got := st.OperatorName25(ctx, "tidak-ada-"+short, false); got != "Petugas" {
		t.Errorf("OperatorName absen = %q", got)
	}

	// Nama kosong: sesi JWT = id, api-key = email persis legacy.
	exec(`INSERT INTO "user" (id, name, email, email_verified,
		role, created_at, updated_at)
		VALUES ($1,'',$2,true,'user',now(),now())
		ON CONFLICT (id) DO NOTHING`,
		"b25-kosong-"+short, "b25-kosong-"+short+"@example.test")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`,
			"b25-kosong-"+short)
	})
	if got := st.OperatorName25(ctx, "b25-kosong-"+short, false); got != "b25-kosong-"+short {
		t.Errorf("OperatorName sesi nama kosong = %q", got)
	}
	if got := st.OperatorName25(ctx, "b25-kosong-"+short, true); got != "b25-kosong-"+short+"@example.test" {
		t.Errorf("OperatorName api-key nama kosong = %q", got)
	}

	// Mismatch Map bersama: tulis Batch25 terbaca Batch24.
	notes := "catatan"
	st.ResolveMismatch25(MismatchRecord24{
		MismatchKey: "kunci-b25-a", Action: "ignore",
		Notes: &notes, ResolvedBy: "Operator B25",
		ResolvedAt: "2026-12-20T03:00:00.000Z"})
	st.ResolveMismatch25(MismatchRecord24{
		MismatchKey: "kunci-b25-b", Action: "investigate",
		ResolvedBy: "Operator B25",
		ResolvedAt: "2026-12-20T03:01:00.000Z"})
	st.ResolveMismatch25(MismatchRecord24{
		MismatchKey: "kunci-b25-a", Action: "manual_pair",
		ResolvedBy: "Operator B25",
		ResolvedAt: "2026-12-20T03:02:00.000Z"})
	list := base.ListMismatches24()
	if len(list) != 2 || list[0].MismatchKey != "kunci-b25-a" ||
		list[0].Action != "manual_pair" ||
		base.GetMismatch24("kunci-b25-b") == nil {
		t.Fatalf("Map bersama = %+v", list)
	}
	if !st.ClearMismatch25("kunci-b25-a") ||
		st.ClearMismatch25("kunci-b25-a") ||
		base.GetMismatch24("kunci-b25-a") != nil {
		t.Fatalf("clear Map bersama gagal")
	}

	// Settings: belum ada baris aktif sintetis ini mungkin
	// bertabrakan baris aktif lain di DB efemeral segar
	// (migrasi saja, kosong). Insert pertama password
	// kosong tanpa env gagal; dengan password tersimpan
	// terenkripsi format legacy.
	noEnv := NewBatch25Store(NewBatch24Store(pool, deviceSecret,
		RunsnetEnvConfig{}))
	noEnv.base.Now = func() time.Time { return now }
	var activeBefore int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM
		billing_credentials WHERE is_active=true`).
		Scan(&activeBefore); err != nil {
		t.Fatalf("count credentials: %v", err)
	}
	if activeBefore == 0 {
		if _, err := noEnv.SaveRunsnetSettings25(ctx,
			RunsnetSettingsInput25{
				URL: srv.URL, Username: "akun-b25-" + short,
				Target: "TARGET-B25"}); err == nil {
			t.Fatalf("insert password kosong tanpa env harus gagal")
		}
	}
	pw := "sandi-sintetis-b25"
	saved, err := st.SaveRunsnetSettings25(ctx,
		RunsnetSettingsInput25{
			URL: srv.URL, Username: "akun-b25-" + short,
			Password: &pw, Target: "TARGET-B25"})
	if err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if saved.Source != "database" || !saved.HasPassword ||
		saved.Username != "akun-b25-"+short {
		t.Fatalf("saved = %+v", saved)
	}
	var enc string
	if err := pool.QueryRow(ctx, `SELECT password_enc FROM
		billing_credentials WHERE username=$1
		ORDER BY updated_at DESC LIMIT 1`,
		"akun-b25-"+short).Scan(&enc); err != nil {
		t.Fatalf("baca password_enc: %v", err)
	}
	if strings.Contains(enc, pw) ||
		len(strings.Split(enc, ":")) != 3 {
		t.Fatalf("password_enc bukan format legacy")
	}
	plain, err := collector.DecryptCredential(enc, deviceSecret)
	if err != nil || plain != pw {
		t.Fatalf("dekripsi lintas = %q %v", plain, err)
	}
	// Update password kosong mempertahankan ciphertext.
	if _, err := st.SaveRunsnetSettings25(ctx,
		RunsnetSettingsInput25{
			URL: srv.URL, Username: "akun-b25-" + short,
			Target: "TARGET-B25"}); err != nil {
		t.Fatalf("update settings kosong: %v", err)
	}
	var enc2 string
	if err := pool.QueryRow(ctx, `SELECT password_enc FROM
		billing_credentials WHERE username=$1
		ORDER BY updated_at DESC LIMIT 1`,
		"akun-b25-"+short).Scan(&enc2); err != nil {
		t.Fatalf("baca password_enc 2: %v", err)
	}
	if enc2 != enc {
		t.Fatalf("password kosong mengubah ciphertext")
	}

	// Test login palsu: config DB username akun-b25 bukan
	// akun-sintetis, jadi pakai store env saja (pool sama
	// tetapi baris DB menang) — hapus baris sintetis dulu
	// agar env yang dipakai, lalu buktikan tepat login.
	exec(`DELETE FROM billing_credentials WHERE username=$1`,
		"akun-b25-"+short)
	invoices, target, err := st.TestRunsnet25(ctx)
	if err != nil || invoices != int64(2) || target != "TARGET-B25" {
		t.Fatalf("TestRunsnet = %v %q %v", invoices, target, err)
	}

	// Fixture customers + invoice konflik cust_id lama.
	var routerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ($1,$2,'admin-b25','enc-sintetis')
		RETURNING id::text`, "Router B25 "+short,
		"b25-"+short+".example.test").
		Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`,
			routerID)
	})
	exec(`INSERT INTO customers (name, pppoe_username, router_id,
		is_online, billing_status)
		VALUES ('Nama Lama',$1,$2::uuid,true,'lunas')`,
		custA+"@runsnet.id", routerID)
	exec(`INSERT INTO runsnet_invoices (invoice_code, cust_id,
		cust_name, amount, remaining_amount, status)
		VALUES ($1,'cust-lama-b25','Nama Lama',1,1,'unpaid')`, invA)
	// M1 Dewi: payment konflik cust_id lama dipertahankan
	// persis legacy, kolom lain tetap diperbarui sync.
	exec(`INSERT INTO runsnet_payments (payment_code,
		cust_id, cust_name, amount)
		VALUES ($1,'cust-lama-b25','Nama Lama',1)`, payA)

	steps := []SyncStepEvent25{}
	summary, err := st.SyncRunsnet25(ctx,
		func(e SyncStepEvent25) { steps = append(steps, e) })
	if err != nil {
		t.Fatalf("sync: %v steps=%+v", err, steps)
	}
	if summary.CustomersCount != 2 || summary.InvoicesCount != 2 ||
		summary.PaymentsCount != 1 || summary.SessionRead != 2 ||
		summary.SessionTotal != 2 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(steps) != 12 || steps[0].Step != "login" ||
		steps[11].Step != "sessions" || steps[11].Status != "done" {
		t.Fatalf("steps = %+v", steps)
	}
	// NDJSON detail: login+save done tanpa detail (nil,
	// kunci absen persis legacy), customers berdetail.
	for _, e := range steps {
		if e.Status != "done" {
			continue
		}
		switch e.Step {
		case "login", "save":
			if e.Detail != nil {
				t.Fatalf("detail %s done = %q, mau nil",
					e.Step, *e.Detail)
			}
		case "customers":
			if e.Detail == nil || *e.Detail != "2 pelanggan" {
				t.Fatalf("detail customers = %+v", e.Detail)
			}
		}
	}
	var custName, billingStatus, ip, phone string
	if err := pool.QueryRow(ctx, `SELECT name, billing_status
		FROM customers WHERE pppoe_username=$1`,
		custA+"@runsnet.id").Scan(&custName, &billingStatus); err != nil {
		t.Fatalf("baca customers: %v", err)
	}
	if custName != "Pelanggan B25 Baru" || billingStatus != "isolir" {
		t.Fatalf("customers = %q %q", custName, billingStatus)
	}
	if err := pool.QueryRow(ctx, `SELECT ip_address, phone
		FROM runsnet_customers WHERE cust_id=$1`, custA).
		Scan(&ip, &phone); err != nil {
		t.Fatalf("baca sessions: %v", err)
	}
	if ip != "192.0.2.25" || phone != "6281111111111" {
		t.Fatalf("sessions = %q %q", ip, phone)
	}
	var invCust, invStatus, amount string
	if err := pool.QueryRow(ctx, `SELECT cust_id, status,
		amount::text FROM runsnet_invoices WHERE invoice_code=$1`,
		invA).Scan(&invCust, &invStatus, &amount); err != nil {
		t.Fatalf("baca invoice: %v", err)
	}
	if invCust != "cust-lama-b25" || invStatus != "partial" ||
		amount != "250000.00" {
		t.Fatalf("invoice konflik = %q %q %q", invCust, invStatus, amount)
	}
	// file_url: href terisi tersimpan; sel href absen
	// (mock invoice B) NULL persis legacy, href="" saja
	// yang string kosong (korpus gerbang + unit hrefAttr25).
	var fileA, fileB *string
	if err := pool.QueryRow(ctx, `SELECT file_url
		FROM runsnet_invoices WHERE invoice_code=$1`,
		invA).Scan(&fileA); err != nil {
		t.Fatalf("baca file_url A: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT file_url
		FROM runsnet_invoices WHERE invoice_code=$1`,
		invB).Scan(&fileB); err != nil {
		t.Fatalf("baca file_url B: %v", err)
	}
	if fileA == nil || *fileA != "https://example.test/inv.pdf" ||
		fileB != nil {
		t.Fatalf("file_url = %v %v", fileA, fileB)
	}
	// M1: payment konflik cust_id lama, sisanya baru.
	var payCust, payName, payAmount string
	var payInvoice *string
	if err := pool.QueryRow(ctx, `SELECT cust_id, cust_name,
		amount::text, invoice_code FROM runsnet_payments
		WHERE payment_code=$1`, payA).
		Scan(&payCust, &payName, &payAmount, &payInvoice); err != nil {
		t.Fatalf("baca payment: %v", err)
	}
	if payCust != "cust-lama-b25" ||
		payName != "Pelanggan B25 Baru" ||
		payAmount != "125000.00" ||
		payInvoice == nil || *payInvoice != invA {
		t.Fatalf("payment konflik = %q %q %q %v",
			payCust, payName, payAmount, payInvoice)
	}
	var logStatus string
	var logCustomers int
	if err := pool.QueryRow(ctx, `SELECT status, customers_count
		FROM runsnet_sync_logs ORDER BY started_at DESC,
		completed_at DESC LIMIT 1`).Scan(&logStatus, &logCustomers); err != nil {
		t.Fatalf("baca log: %v", err)
	}
	if logStatus != "success" || logCustomers != 2 {
		t.Fatalf("log = %q %d", logStatus, logCustomers)
	}

	// Kunci sedang berjalan: nol log baru.
	var logsBefore int
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM runsnet_sync_logs`).Scan(&logsBefore)
	st.syncMu.Lock()
	st.syncRunning = true
	st.syncMu.Unlock()
	if _, err := st.SyncRunsnet25(ctx, nil); err == nil ||
		!strings.Contains(err.Error(), "sedang berjalan") {
		t.Fatalf("sync terkunci = %v", err)
	}
	st.syncMu.Lock()
	st.syncRunning = false
	st.syncMu.Unlock()
	var logsAfter int
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM runsnet_sync_logs`).Scan(&logsAfter)
	if logsAfter != logsBefore {
		t.Fatalf("log bertambah saat terkunci %d -> %d",
			logsBefore, logsAfter)
	}

	// Gagal invoice: log error, save tidak jalan (nama
	// customers tetap hasil sync sebelumnya, bukan parsial
	// baru — buktikan lewat log + error step).
	failInvoice.Store(true)
	steps = nil
	if _, err := st.SyncRunsnet25(ctx,
		func(e SyncStepEvent25) { steps = append(steps, e) }); err == nil {
		t.Fatalf("sync gagal invoice harus error")
	}
	failInvoice.Store(false)
	foundErr := false
	for _, e := range steps {
		if e.Step == "invoices" && e.Status == "error" {
			foundErr = true
		}
		if e.Step == "save" {
			t.Fatalf("save jalan sesudah gagal: %+v", steps)
		}
	}
	if !foundErr {
		t.Fatalf("step error invoices absen: %+v", steps)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM
		runsnet_sync_logs ORDER BY started_at DESC,
		completed_at DESC LIMIT 1`).Scan(&logStatus); err != nil {
		t.Fatalf("baca log error: %v", err)
	}
	if logStatus != "error" {
		t.Fatalf("log gagal = %q", logStatus)
	}
	if logins.Load() < 3 {
		t.Fatalf("login palsu = %d", logins.Load())
	}
}

// hrefAttr25: href="" string kosong, absen/bukan string nil
// persis extractAttr legacy (file_url NULL vs "").
func TestBatch25HrefAttr(t *testing.T) {
	if got := hrefAttr25(`<a href="">x</a>`); got == nil || *got != "" {
		t.Errorf("href kosong = %v", got)
	}
	if got := hrefAttr25(""); got != nil {
		t.Errorf("href absen = %q, mau nil", *got)
	}
	if got := hrefAttr25(nil); got != nil {
		t.Errorf("href nil = %q, mau nil", *got)
	}
	if got := hrefAttr25(`<a href="https://uji.local/a.pdf">x</a>`); got == nil || *got != "https://uji.local/a.pdf" {
		t.Errorf("href url = %v", got)
	}
}
