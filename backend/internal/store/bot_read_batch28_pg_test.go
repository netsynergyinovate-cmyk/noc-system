package store

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 28 PostgreSQL sungguhan: 14 GET atas fixture
// sintetis (chats waiting/paused, reminder tanpa cek
// bukti terverifikasi, image PNG belum lunas tinggi
// dinamis + lunas + 404, notices jam kirim/sent/
// verified/dedupe nomor, outbox pending limit/urutan
// + stats, phones ambigu/tidak ada, candidates union,
// receipts verifyUrl, recipients router/odp, report
// JSON WIB + CSV escape formula, search wildcard/
// unpaid custId, sessions asc, settings env/rusak
// NaN->null), nol tulis (notices/outbox berulang
// pending sama, audit + hitungan tabel tetap).
// Dilewati tanpa TEST_DATABASE_URL (gerbang PG
// efemeral nol SKIP target). Mock/fixture saja.

func TestBatch28BotReadPG(t *testing.T) {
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
	userID := "b28user" + short
	code := "b28cust" + short
	codeB := "b28cand" + short
	codeC := "b28claim" + short
	phone1 := "62812" + short
	phone2 := "62813" + short
	phoneRunsnet := "0814" + short
	phoneRunsnetNorm := "62814" + short
	phoneB := "62815" + short
	phoneClaim := "62816" + short
	invUnpaid := "INV-B28-U-" + short
	invPaid := "INV-B28-P-" + short
	invProved := "INV-B28-V-" + short
	invOld := "INV-B28-O-" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC) // 10.00 WIB

	env := map[string]string{
		"BOT_BRAND":          "Brand Env Sintetis",
		"INVOICE_PUBLIC_URL": "https://example.test/",
		"BETTER_AUTH_URL":    "https://auth.example.test",
		"BETTER_AUTH_SECRET": "secret-sintetis-b28-32-karakter!!",
	}
	base := NewBatch24Store(pool, env["BETTER_AUTH_SECRET"],
		RunsnetEnvConfig{})
	base.Now = func() time.Time { return now }
	st26 := NewBatch26Store(NewBatch25Store(base))
	st26.Env = func(k string) string { return env[k] }
	st26.Now = func() time.Time { return now }
	st := NewBatch28Store(st26)
	st.Now = func() time.Time { return now }

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec %s: %v", sql[:min(60, len(sql))], err)
		}
	}
	count := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	// Bersihkan settings global fixture + pulihkan akhir.
	exec(`DELETE FROM bot_settings WHERE key IN ('brand','send_hours')`)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM bot_settings WHERE key IN ('brand','send_hours')`)
	})

	exec(`INSERT INTO "user" (id, name, email, role)
		VALUES ($1,'Admin Sintetis',$2,'admin')`,
		userID, userID+"@example.test")
	var routerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ('Router Sintetis B28',$1,'sintetis','sintetis')
		RETURNING id::text`,
		"b28-"+short+".example.test").Scan(&routerID); err != nil {
		t.Fatalf("router: %v", err)
	}
	mkCustomer := func(name, pppoe, odp, billing string, online bool) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO customers
			(name, pppoe_username, router_id, odp_name,
			 billing_status, is_online)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING id::text`,
			name, pppoe, routerID, odp, billing, online).
			Scan(&id); err != nil {
			t.Fatalf("customer %s: %v", name, err)
		}
		return id
	}
	custA := mkCustomer("Budi Sintetis", code+"@domain",
		"ODP-B28", "isolir", true)
	custB := mkCustomer("Calon Sintetis", codeB+"@domain",
		"ODP-B28", "lunas", false)
	custC := mkCustomer("Klaim Sintetis", codeC+"@domain",
		"ODP-LAIN", "lunas", false)
	_ = custB
	exec(`INSERT INTO bot_phones (phone, customer_id, role, created_at)
		VALUES ($1,$3,'primary',$4),($2,$3,'member',$4 + interval '1 minute')`,
		phone1, phone2, custA, now.Add(-time.Hour))
	exec(`INSERT INTO bot_sessions
		(phone, history, paused_until, updated_at)
		VALUES ($1,'[{"r":"b","t":"halo","at":"2026-12-20T02:00:00.000Z"},
			{"r":"u","t":"internet lag sintetis","at":"2026-12-20T02:30:00.000Z"}]'::jsonb,
			$2,$3),
		($4,'[]'::jsonb,$5,$6)`,
		phone1, now.Add(time.Hour), now.Add(-30*time.Minute),
		"62817"+short, now.Add(30*time.Minute), now.Add(-25*time.Hour))
	exec(`INSERT INTO payment_methods
		(kind, name, account_number, account_name, created_at)
		VALUES ('bank','Bank Sintetis B28','1234567890',
			'SINTETIS PENERIMA',$1),
		('tunai','Kantor Sintetis B28',NULL,NULL,$1 + interval '1 minute')`,
		now.Add(-time.Hour))
	exec(`INSERT INTO runsnet_customers
		(cust_id, name, service_profile, status, active_date, phone)
		VALUES ($1,'Budi Sintetis','Paket Sintetis 50 Mbps',
			'Active','2026-01-22',$2),
		($3,'Calon Sintetis','Paket Sintetis','Active',
			'2026-01-22',$4),
		($5,'Klaim Sintetis','Paket Sintetis','Active',
			'2026-01-22',NULL)`,
		code, phoneRunsnet, codeB, phoneB, codeC)
	exec(`INSERT INTO runsnet_invoices
		(invoice_code, cust_id, cust_name, periode, due_date,
		 amount, remaining_amount, status)
		VALUES ($1,$5,'Budi Sintetis','2026-12-01','2026-12-25',
			250000,250000,'unpaid'),
		($2,$5,'Budi Sintetis','2026-11-01','2026-11-25',
			200000,0,'paid'),
		($3,$5,'Budi Sintetis','2026-12-05','2026-12-27',
			300000,300000,'unpaid'),
		($4,$5,'Budi Sintetis','2026-10-01','2026-10-25',
			100000,100000,'unpaid')`,
		invUnpaid, invPaid, invProved, invOld, code)
	exec(`INSERT INTO runsnet_payments
		(payment_code, invoice_code, cust_id, cust_name,
		 pay_date, amount, method)
		VALUES ($1,$2,$3,'=Budi, Sintetis','2026-12-19',
			200000,'Transfer Sintetis'),
		($4,NULL,$3,'Budi Sintetis','2026-12-18',
			50000,'Tunai Sintetis')`,
		"PAY-B28-"+short, invPaid, code, "PAY-B28B-"+short)
	// Klaim verified: invoice proved dikeluarkan notices,
	// nomor klaim jadi candidate untuk custC.
	exec(`INSERT INTO bot_payment_claims
		(phone, customer_id, status, image_hash, read,
		 invoice_codes)
		VALUES ($1,$2,'verified',$3,'{}'::jsonb,$4::jsonb)`,
		phoneClaim, custC, strings.Repeat("a", 56)+short,
		`["`+invProved+`"]`)
	// Sudah terkirim: reminder unpaid ke nomor RunsNet.
	exec(`INSERT INTO bot_invoice_notices (invoice_code, kind, phone)
		VALUES ($1,'reminder',$2)`, invUnpaid, phoneRunsnetNorm)
	exec(`INSERT INTO wa_outbox
		(phone, text, media_base64, media_mime, file_name,
		 ref, status, error, created_by, created_at)
		VALUES ($1,'pesan sintetis satu',NULL,NULL,NULL,
			'ref-b28-1','pending',NULL,$3,$4),
		($2,NULL,'aGVsbG8=','image/png','bukti.png',
			'ref-b28-2','pending',NULL,$3,$4 + interval '1 minute'),
		($1,'sudah kirim',NULL,NULL,NULL,'ref-b28-3',
			'sent',NULL,$3,$5),
		($2,'gagal kirim',NULL,NULL,NULL,'ref-b28-4',
			'failed','gateway sintetis gagal',$3,$5),
		($1,'pending lama',NULL,NULL,NULL,'ref-b28-5',
			'pending',NULL,$3,$6)`,
		phone1, phone2, userID,
		now.Add(-time.Hour), now.Add(-26*time.Hour),
		now.Add(-48*time.Hour))
	exec(`INSERT INTO wa_receipts
		(code, kind, phone, cust_id, cust_name, amount,
		 paid_at, created_by, created_at)
		VALUES ($1,'transfer',$3,$4,'Budi Sintetis',200000,
			$5,$6,$5),
		($2,'cashier',$3,$4,'Budi Sintetis',250000,
			$7,$6,$7)`,
		"RCPT-B28-"+short, "RCPT-B28B-"+short, phone1, code,
		now.Add(-21*time.Hour), userID, now.Add(-time.Hour))
	exec(`INSERT INTO alerts
		(customer_id, type, severity, status, title, message,
		 started_at)
		VALUES ($1::uuid,'offline','warning','active',
			'Alert Sintetis B28','offline sintetis',$2)`,
		custA, now.Add(-21*time.Hour))

	auditBefore := count(`SELECT count(*) FROM audit_log`)
	noticesBefore := count(`SELECT count(*) FROM bot_invoice_notices`)
	outboxBefore := count(`SELECT count(*) FROM wa_outbox`)

	// Settings env fallback + jam bawaan.
	settings, err := st.BotSettings28(ctx)
	if err != nil || settings.Brand != "Brand Env Sintetis" ||
		settings.SendHours[0] == nil || *settings.SendHours[0] != 8 ||
		settings.SendHours[1] == nil || *settings.SendHours[1] != 20 {
		t.Fatalf("settings env = %+v %v", settings, err)
	}
	// Settings rusak: brand "" tersimpan menang, NaN->null.
	exec(`INSERT INTO bot_settings (key, value, updated_by)
		VALUES ('brand','',$1),('send_hours','abc-def',$1)`, userID)
	settings, err = st.BotSettings28(ctx)
	if err != nil || settings.Brand != "" ||
		settings.SendHours[0] != nil || settings.SendHours[1] != nil {
		t.Fatalf("settings rusak = %+v %v", settings, err)
	}
	// Jam rusak NaN: perbandingan JS false, notices jalan.
	// Kembalikan brand + jam sah untuk sisa tes.
	exec(`UPDATE bot_settings SET value='NET.SI Sintetis'
		WHERE key='brand'`)
	exec(`UPDATE bot_settings SET value='8-20'
		WHERE key='send_hours'`)

	// Chats: waiting + paused + nama, sesi 25 jam absen.
	chats, err := st.Chats28(ctx)
	if err != nil || len(chats) != 1 || chats[0].Phone != phone1 ||
		!chats[0].Waiting || !chats[0].Paused ||
		chats[0].Name == nil || *chats[0].Name != "Budi Sintetis" ||
		!strings.Contains(string(chats[0].Last), "internet lag") {
		t.Fatalf("chats = %+v %v", chats, err)
	}
	// Sessions asc: yang berakhir lebih dulu pertama.
	sessions, err := st.Sessions28(ctx)
	if err != nil || len(sessions) != 2 ||
		sessions[0].Phone != "62817"+short ||
		sessions[1].Phone != phone1 {
		t.Fatalf("sessions = %+v %v", sessions, err)
	}
	// Phones + tidak ada + regex service.
	phones, err := st.Phones28(ctx, strings.ToUpper(code))
	if err != nil || phones == nil || len(phones.Phones) != 2 ||
		phones.Phones[0].Role != "primary" {
		t.Fatalf("phones = %+v %v", phones, err)
	}
	if phones, err = st.Phones28(ctx, "tidakada"+short); err != nil || phones != nil {
		t.Fatalf("phones tidak ada = %+v %v", phones, err)
	}
	if phones, err = st.Phones28(ctx, "a@domain"); err != nil || phones != nil {
		t.Fatalf("phones regex = %+v %v", phones, err)
	}
	// Candidates union: B (RunsNet) + C (klaim), bukan A.
	candidates, err := st.Candidates28(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundB, foundC := false, false
	for _, c := range candidates {
		if c.Code == code {
			t.Errorf("candidate A tidak boleh: %+v", c)
		}
		if c.Code == codeB && c.Phone == phoneB {
			foundB = true
		}
		if c.Code == codeC && c.Phone == phoneClaim &&
			c.Status == "Bukti bayar" {
			foundC = true
		}
	}
	if !foundB || !foundC {
		t.Fatalf("candidates = %+v", candidates)
	}
	// Recipients odp + router: hanya primary A.
	odp := "ODP-B28"
	recipients, err := st.Recipients28(ctx, nil, &odp)
	if err != nil || len(recipients) != 1 ||
		recipients[0].Phone != phone1 {
		t.Fatalf("recipients odp = %+v %v", recipients, err)
	}
	recipients, err = st.Recipients28(ctx, &routerID, nil)
	if err != nil || len(recipients) != 1 {
		t.Fatalf("recipients router = %+v %v", recipients, err)
	}
	// Outbox pending terlama dulu + media, berulang sama.
	outbox, err := st.Outbox28(ctx)
	if err != nil || len(outbox) != 3 {
		t.Fatalf("outbox = %+v %v", outbox, err)
	}
	if outbox[0].Text == nil || *outbox[0].Text != "pending lama" ||
		outbox[2].MediaBase64 == nil {
		t.Fatalf("outbox urutan/media = %+v", outbox)
	}
	outbox2, _ := st.Outbox28(ctx)
	if len(outbox2) != len(outbox) || outbox2[0].ID != outbox[0].ID {
		t.Fatal("outbox berulang harus pending sama (nol klaim)")
	}
	stats, err := st.OutboxStats28(ctx)
	if err != nil || stats.PendingTotal != 3 ||
		stats.Last24h.Pending != 2 || stats.Last24h.Sent != 0 ||
		len(stats.Failed) != 1 ||
		stats.Failed[0].Error == nil {
		t.Fatalf("stats = %+v %v", stats, err)
	}
	// Notices: unpaid bot1+bot2 (RunsNet sent absen),
	// paid 3 nomor, proved absen, berulang sama.
	notices, err := st.Notices28(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, n := range notices {
		keys[n.InvoiceCode+"|"+n.Kind+"|"+n.Phone] = true
		if n.InvoiceCode == invProved {
			t.Errorf("proved tidak boleh notice: %+v", n)
		}
		if !strings.Contains(n.Caption, "Halo Kak Budi") {
			t.Errorf("caption = %s", n.Caption)
		}
	}
	for _, want := range []string{
		invUnpaid + "|reminder|" + phone1,
		invUnpaid + "|reminder|" + phone2,
		invPaid + "|paid|" + phoneRunsnetNorm,
		invPaid + "|paid|" + phone1,
		invPaid + "|paid|" + phone2,
	} {
		if !keys[want] {
			t.Errorf("notice absen %s dari %+v", want, notices)
		}
	}
	if keys[invUnpaid+"|reminder|"+phoneRunsnetNorm] {
		t.Error("notice sent harus absen")
	}
	notices2, _ := st.Notices28(ctx)
	if len(notices2) != len(notices) {
		t.Fatal("notices berulang harus sama (nol tanda)")
	}
	// Di luar jam kirim: kosong.
	exec(`UPDATE bot_settings SET value='11-12'
		WHERE key='send_hours'`)
	if notices, err = st.Notices28(ctx); err != nil || len(notices) != 0 {
		t.Fatalf("notices luar jam = %+v %v", notices, err)
	}
	exec(`UPDATE bot_settings SET value='8-20'
		WHERE key='send_hours'`)
	// Reminder: periode desc = proved (tanpa cek bukti,
	// paritas Q9), nomor bot dulu.
	reminder, err := st.Reminder28(ctx, code)
	if err != nil || reminder == nil ||
		reminder.InvoiceCode != invProved ||
		reminder.Phone != phone1 ||
		!strings.Contains(reminder.Caption, "Rp300.000") {
		t.Fatalf("reminder = %+v %v", reminder, err)
	}
	if reminder, err = st.Reminder28(ctx, codeB); err != nil || reminder != nil {
		t.Fatalf("reminder kosong = %+v %v", reminder, err)
	}
	// Image belum lunas 2 metode tinggi 1122, lunas 1120.
	pngBytes, found, err := st.InvoiceImage28(ctx, invUnpaid)
	if err != nil || !found {
		t.Fatalf("image unpaid found=%v err=%v", found, err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || cfg.Width != 900 || cfg.Height != 1122 {
		t.Fatalf("image unpaid dims = %+v %v", cfg, err)
	}
	pngBytes, found, err = st.InvoiceImage28(ctx, invPaid)
	if err != nil || !found {
		t.Fatalf("image paid found=%v err=%v", found, err)
	}
	cfg, _ = png.DecodeConfig(bytes.NewReader(pngBytes))
	if cfg.Height != 1120 {
		t.Fatalf("image paid tinggi = %d", cfg.Height)
	}
	if _, found, err = st.InvoiceImage28(ctx, "INV-TIDAKADA-"+short); err != nil || found {
		t.Fatalf("image 404 found=%v err=%v", found, err)
	}
	// Receipts urutan + verifyUrl token.
	receipts, err := st.Receipts28(ctx, 10, 0)
	if err != nil || len(receipts) != 2 ||
		receipts[0].Amount != 250000 ||
		!strings.HasPrefix(receipts[0].VerifyURL,
			"https://example.test/verifikasi/kr-") {
		t.Fatalf("receipts = %+v %v", receipts, err)
	}
	// Report day WIB + CSV escape formula.
	report, err := st.Report28(ctx, "day")
	if err != nil || report.FromDay != "2026-12-19" ||
		report.Customers.Total != 3 || report.Customers.Offline != 2 ||
		report.Alerts.Active != 1 || report.Alerts.Started != 1 ||
		report.Kasir.Count != 1 || string(report.Kasir.Total) != "200000" ||
		report.RunsnetPayments.Count != 1 ||
		string(report.RunsnetPayments.Total) != "200000" ||
		report.Unpaid.Count != 3 ||
		string(report.Unpaid.Total) != "650000" ||
		report.BotPhones != 2 {
		t.Fatalf("report = %+v %v", report, err)
	}
	fileName, csv, err := st.ReportCSV28(ctx, "week")
	if err != nil || fileName != "pembayaran-2026-12-13_2026-12-19.csv" ||
		!strings.Contains(csv, `"=Budi, Sintetis"`) ||
		!strings.HasSuffix(csv, "\n") {
		t.Fatalf("csv = %s %q %v", fileName, csv, err)
	}
	// Search nama + unpaid custId + wildcard literal.
	search, err := st.Search28(ctx, "Budi Sintetis")
	if err != nil || len(search.Customers) != 1 ||
		search.Customers[0].BotPhones != 2 ||
		search.Customers[0].Billing != "isolir" ||
		search.Customers[0].Unpaid.CustID == nil ||
		*search.Customers[0].Unpaid.CustID != code ||
		search.Customers[0].Unpaid.N != 3 ||
		len(search.Receipts) != 2 {
		t.Fatalf("search = %+v %v", search, err)
	}
	search, err = st.Search28(ctx, "%_")
	if err != nil || len(search.Customers) != 0 {
		t.Fatalf("search wildcard = %+v %v", search, err)
	}
	// Nol tulis 14 GET.
	if count(`SELECT count(*) FROM audit_log`) != auditBefore ||
		count(`SELECT count(*) FROM bot_invoice_notices`) != noticesBefore ||
		count(`SELECT count(*) FROM wa_outbox`) != outboxBefore {
		t.Fatal("14 GET tidak boleh menulis/audit")
	}
}
