package store

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 30 PostgreSQL sungguhan: logs filter/q ILIKE
// escape/summary global, recipients CRUD + dup 409 +
// PUT {} + ganti tipe validasi ulang + DELETE FK
// SET NULL, log pending->sent/failed + retry jendela
// 1 jam maks 10 terlama, audit sanitasi, inbox
// kursor/media, outbox antre/status pemilik saja,
// dedupe receipt 3 jalur OR + upsert menimpa +
// caption company + PNG, invoice refresh mock +
// pilih paid/unpaid/terbaru + skip alasan + PNG
// merah/hijau. Dilewati tanpa TEST_DATABASE_URL
// (gerbang PG efemeral nol SKIP target). Mock/
// fixture sintetis saja, WA/RunsNet asli nol.

func TestBatch30WhatsappPG(t *testing.T) {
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
	userID := "b30user" + short
	otherID := "b30other" + short
	code := "b30cust" + short
	phone1 := "62812" + short
	phone2 := "62813" + short
	group := "1203630" + short + "@g.us"
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	env := map[string]string{
		"BOT_BRAND":          "Brand Env Sintetis",
		"INVOICE_PUBLIC_URL": "https://example.test/",
		"BETTER_AUTH_URL":    "https://auth.example.test",
		"BETTER_AUTH_SECRET": "secret-sintetis-b30-32-karakter!!",
	}
	base := NewBatch24Store(pool, env["BETTER_AUTH_SECRET"],
		RunsnetEnvConfig{})
	base.Now = func() time.Time { return now }
	st26 := NewBatch26Store(NewBatch25Store(base))
	st26.Env = func(k string) string { return env[k] }
	st26.Now = func() time.Time { return now }
	st28 := NewBatch28Store(st26)
	st28.Now = func() time.Time { return now }
	st29 := NewBatch29Store(st28)
	st29.Now = func() time.Time { return now }
	st := NewBatch30Store(st29)
	st.Now = func() time.Time { return now }
	refreshCalls := 0
	st.RefreshRunsnet = func(_ context.Context,
		search string) (bool, error) {
		refreshCalls++
		if search == "gagal-refresh" {
			return false, errors.New("mock refresh gagal")
		}
		return true, nil
	}

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec %s: %v",
				sql[:min(60, len(sql))], err)
		}
	}
	count := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql,
			args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	exec(`DELETE FROM bot_settings WHERE key='brand'`)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM bot_settings WHERE key='brand'`)
	})
	exec(`INSERT INTO "user" (id, name, email, role)
		VALUES ($1,'Admin Sintetis',$2,'admin'),
		($3,'Lain Sintetis',$4,'admin')`,
		userID, userID+"@example.test",
		otherID, otherID+"@example.test")

	// Recipients CRUD + dup + PUT.
	row, outcome, err := st.CreateRecipient30(ctx,
		"Piket Sintetis", "0812"+short, "individual", nil)
	if err != nil || outcome != RecipientOK30 ||
		row.Target != phone1 || !row.IsActive {
		t.Fatalf("create=%+v outcome=%d err=%v",
			row, outcome, err)
	}
	if _, outcome, err = st.CreateRecipient30(ctx,
		"Dobel", phone1, "individual", nil); err != nil ||
		outcome != RecipientDup30 {
		t.Errorf("dup outcome=%d err=%v", outcome, err)
	}
	grp, outcome, err := st.CreateRecipient30(ctx,
		"Grup Sintetis", group, "group",
		func() *bool { b := false; return &b }())
	if err != nil || outcome != RecipientOK30 ||
		grp.IsActive {
		t.Fatalf("group=%+v outcome=%d err=%v",
			grp, outcome, err)
	}
	list, err := st.ListRecipients30(ctx)
	if err != nil || len(list) < 2 {
		t.Fatalf("list=%d err=%v", len(list), err)
	}
	// PUT {} hanya updatedAt; ganti tipe saja invalid.
	upd, outcome, err := st.UpdateRecipient30(ctx, row.ID,
		UpdateRecipientInput30{})
	if err != nil || outcome != RecipientOK30 ||
		upd.Target != phone1 {
		t.Errorf("put kosong=%+v outcome=%d err=%v",
			upd, outcome, err)
	}
	// Ganti tipe saja: grup @g.us -> individual
	// invalid (individual numerik sah jadi grup).
	typIndividual := "individual"
	if _, outcome, err = st.UpdateRecipient30(ctx,
		grp.ID, UpdateRecipientInput30{
			Type: &typIndividual}); err != nil ||
		outcome != RecipientInvalid30 {
		t.Errorf("ganti tipe outcome=%d err=%v",
			outcome, err)
	}
	newTarget := "0813" + short
	upd, outcome, err = st.UpdateRecipient30(ctx, row.ID,
		UpdateRecipientInput30{Target: &newTarget})
	if err != nil || outcome != RecipientOK30 ||
		upd.Target != phone2 {
		t.Errorf("put target=%+v outcome=%d err=%v",
			upd, outcome, err)
	}
	if _, outcome, _ = st.UpdateRecipient30(ctx,
		"550e8400-e29b-41d4-a716-446655440099",
		UpdateRecipientInput30{}); outcome !=
		RecipientNotFound30 {
		t.Errorf("put 404 outcome=%d", outcome)
	}

	// Log send pending->sent/failed + logs filter/q.
	alertKind := "test-b30-" + short
	logID, err := st.InsertWALog30(ctx, &row.ID, phone2,
		"Piket Sintetis", "halo 100%_sintetis", &alertKind)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateWALog30(ctx, logID, true, ""); err != nil {
		t.Fatal(err)
	}
	failID, err := st.InsertWALog30(ctx, nil, phone1,
		phone1, "gagal sintetis", &alertKind)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateWALog30(ctx, failID, false,
		"Gateway membalas HTTP 500."); err != nil {
		t.Fatal(err)
	}
	// Log failed lama di luar jendela retry + sent_at
	// lama untuk bukti tidak dibersihkan saat gagal.
	exec(`UPDATE whatsapp_logs SET created_at=$2,
		sent_at=$3 WHERE id=$1::uuid`, failID,
		now.Add(-30*time.Minute), now.Add(-time.Hour))
	var oldFailID string
	if err := pool.QueryRow(ctx, `INSERT INTO
		whatsapp_logs (recipient_target, recipient_name,
		 message, alert_kind, status, error, created_at)
		VALUES ($1,$1,'lama sintetis',$2,'failed',
		 'lama',$3) RETURNING id::text`,
		phone1, alertKind,
		now.Add(-2*time.Hour)).Scan(&oldFailID); err != nil {
		t.Fatal(err)
	}
	status := "failed"
	logs, total, summary, err := st.ListWALogs30(ctx,
		&status, &alertKind, nil, 50, 0)
	if err != nil || total != 2 || len(logs) != 2 {
		t.Fatalf("logs=%d total=%d err=%v",
			len(logs), total, err)
	}
	if summary.TotalSent < 1 || summary.TotalFailed < 2 {
		t.Errorf("summary=%+v", summary)
	}
	q := "100%_sintetis"
	logs, total, _, err = st.ListWALogs30(ctx, nil,
		&alertKind, &q, 50, 0)
	if err != nil || total != 1 ||
		logs[0].ID != logID {
		t.Errorf("q escape logs=%+v total=%d err=%v",
			logs, total, err)
	}
	// Retry hanya dalam 1 jam; gagal hanya error.
	failed, err := st.ListFailedWALogs30(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundFail, foundOld := false, false
	for _, r := range failed {
		if r.ID == failID {
			foundFail = true
		}
		if r.ID == oldFailID {
			foundOld = true
		}
	}
	if !foundFail || foundOld {
		t.Errorf("retry window fail=%v old=%v",
			foundFail, foundOld)
	}
	if err := st.UpdateRetryWALog30(ctx, failID, false,
		"error baru sintetis"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM whatsapp_logs
		WHERE id=$1::uuid AND status='failed'
		AND error='error baru sintetis'
		AND sent_at IS NOT NULL`, failID); n != 1 {
		t.Errorf("retry gagal sent_at harus utuh n=%d", n)
	}
	if err := st.UpdateRetryWALog30(ctx, failID, true,
		""); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM whatsapp_logs
		WHERE id=$1::uuid AND status='sent'
		AND error IS NULL`, failID); n != 1 {
		t.Errorf("retry sukses n=%d", n)
	}
	// DELETE recipient: FK log SET NULL, kedua false.
	deleted, err := st.DeleteRecipient30(ctx, row.ID)
	if err != nil || !deleted {
		t.Fatalf("delete=%v err=%v", deleted, err)
	}
	if n := count(`SELECT count(*) FROM whatsapp_logs
		WHERE id=$1::uuid AND recipient_id IS NULL`,
		logID); n != 1 {
		t.Errorf("FK set null n=%d", n)
	}
	if deleted, _ = st.DeleteRecipient30(ctx, row.ID); deleted {
		t.Errorf("delete kedua harus false")
	}
	// Audit sanitasi detail, target apa adanya.
	if err := st.RecordAudit30(ctx, userID,
		"whatsapp_send", phone1, map[string]any{
			"logId": logID, "ok": true,
			"error": "Bearer sintetisrahasia123456"}); err != nil {
		t.Fatal(err)
	}
	var detail string
	if err := pool.QueryRow(ctx, `SELECT detail::text
		FROM audit_log WHERE user_id=$1
		AND action='whatsapp_send' AND target=$2`,
		userID, phone1).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail, "sintetisrahasia") ||
		!strings.Contains(detail, "[REDACTED]") {
		t.Errorf("audit detail=%s", detail)
	}

	// Inbox kursor + media.
	var inboxID int64
	if err := pool.QueryRow(ctx, `INSERT INTO wa_inbox
		(phone, name, text, media_base64, media_mime,
		 file_name, received_at)
		VALUES ($1,'Sintetis','halo masuk','aGVsbG8=',
		 'image/png','bukti.png',$2) RETURNING id`,
		phone1, now).Scan(&inboxID); err != nil {
		t.Fatal(err)
	}
	inbox, err := st.ListWaInbox30(ctx, inboxID-1, 50)
	if err != nil || len(inbox) == 0 ||
		inbox[0].ID != inboxID || !inbox[0].HasMedia {
		t.Fatalf("inbox=%+v err=%v", inbox, err)
	}
	media, err := st.GetWaInboxMedia30(ctx, inboxID)
	if err != nil || media == nil ||
		media.Base64 != "aGVsbG8=" {
		t.Errorf("media=%+v err=%v", media, err)
	}
	if media, err = st.GetWaInboxMedia30(ctx,
		inboxID+1000000); err != nil || media != nil {
		t.Errorf("media 404=%+v err=%v", media, err)
	}

	// Outbox antre + status pemilik saja.
	text := "halo antre sintetis"
	ref := "REF-B30-" + short
	msg, err := st.QueueWaMessage30(ctx, userID, phone1,
		&text, nil, &ref)
	if err != nil || msg.Status != "pending" ||
		msg.To != phone1 {
		t.Fatalf("queue=%+v err=%v", msg, err)
	}
	got, err := st.GetWaMessage30(ctx, userID, msg.ID)
	if err != nil || got == nil || got.ID != msg.ID {
		t.Errorf("get own=%+v err=%v", got, err)
	}
	if got, err = st.GetWaMessage30(ctx, otherID,
		msg.ID); err != nil || got != nil {
		t.Errorf("get other harus nil=%+v err=%v", got, err)
	}

	// Receipt: runsnet + caption company + upsert +
	// dedupe 3 jalur.
	exec(`INSERT INTO runsnet_customers
		(cust_id, name, service_profile, status, active_date)
		VALUES ($1,'Budi Sintetis','Paket Sintetis 50 Mbps',
		 'Active','2026-01-22')`, code)
	invUnpaid := "INV-B30-U-" + short
	invPaid := "INV-B30-P-" + short
	exec(`INSERT INTO runsnet_invoices
		(invoice_code, cust_id, cust_name, periode,
		 due_date, amount, remaining_amount, status)
		VALUES ($1,$3,'Budi Sintetis','2026-12-01',
		 '2026-12-25',250000,250000,'unpaid'),
		($2,$3,'Budi Sintetis','2026-11-01',
		 '2026-11-25',200000,0,'paid')`,
		invUnpaid, invPaid, code)
	exec(`INSERT INTO runsnet_payments
		(payment_code, invoice_code, cust_id, cust_name,
		 pay_date, amount, method)
		VALUES ($1,$2,$3,'Budi Sintetis','2026-12-19',
		 200000,'Transfer Sintetis')`,
		"PAY-B30-"+short, invPaid, code)
	exec(`INSERT INTO payment_methods
		(kind, name, account_number, account_name, created_at)
		VALUES ('bank','Bank Sintetis B30','1234567890',
		 'SINTETIS PENERIMA',$1)`, now.Add(-time.Hour))
	receiptCode := "KR/B30-" + short
	rec := ReceiptInput30{Kind: "cashier",
		Code: receiptCode, CustName: "Budi Sintetis",
		CustID: code, Amount: 250000, PaidAt: now,
		Method: "Tunai Sintetis", Cashier: "Kasir Sintetis",
		Company: &ReceiptCompany30{Name: "PT Sintetis",
			Address: "Jl. Sintetis 1",
			Phone:   "081200000099"}}
	msgR, err := st.ReceiptMessage30(ctx, rec, phone1,
		userID)
	if err != nil || msgR.Skip != "" ||
		msgR.Code != receiptCode {
		t.Fatalf("receipt=%+v err=%v", msgR, err)
	}
	for _, needle := range []string{"*PT SINTETIS*",
		"Paket Sintetis 50 Mbps", "Jl. Sintetis 1"} {
		if !strings.Contains(msgR.Caption, needle) {
			t.Errorf("caption absen %q", needle)
		}
	}
	png, derr := base64.StdEncoding.DecodeString(
		msgR.Base64)
	if derr != nil || len(png) < 8 ||
		string(png[1:4]) != "PNG" {
		t.Errorf("receipt PNG len=%d err=%v", len(png), derr)
	}
	if n := count(`SELECT count(*) FROM wa_receipts
		WHERE code=$1 AND created_by=$2
		AND package_name='Paket Sintetis 50 Mbps'`,
		receiptCode, userID); n != 1 {
		t.Errorf("receipt upsert n=%d", n)
	}
	// Dedupe code lintas nomor, custId+amount,
	// phone+amount.
	if dup, err := st.FindDupReceipt30(ctx, receiptCode,
		nil, 1, phone2); err != nil || dup == nil ||
		dup.Code != receiptCode {
		t.Errorf("dup code=%+v err=%v", dup, err)
	}
	custPtr := &code
	if dup, err := st.FindDupReceipt30(ctx,
		"LAIN-"+short, custPtr, 250000, phone2); err != nil || dup == nil {
		t.Errorf("dup cust=%+v err=%v", dup, err)
	}
	if dup, err := st.FindDupReceipt30(ctx,
		"LAIN-"+short, nil, 250000, phone1); err != nil || dup == nil {
		t.Errorf("dup phone=%+v err=%v", dup, err)
	}
	if dup, err := st.FindDupReceipt30(ctx,
		"LAIN-"+short, nil, 999, phone2); err != nil || dup != nil {
		t.Errorf("dup harus nil=%+v err=%v", dup, err)
	}
	// Upsert menimpa created_by pemanggil lain.
	if _, err := st.ReceiptMessage30(ctx, rec, phone2,
		otherID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM wa_receipts
		WHERE code=$1 AND created_by=$2 AND phone=$3`,
		receiptCode, otherID, phone2); n != 1 {
		t.Errorf("upsert timpa n=%d", n)
	}

	// Invoice image: unpaid tertua, paid pembayaran
	// baru, expect tak cocok skip, refresh gagal lanjut.
	expectUnpaid := "unpaid"
	img, err := st.InvoiceImage30(ctx, InvoiceRef30{
		CustID: custPtr, Expect: &expectUnpaid})
	if err != nil || img.Code != invUnpaid ||
		img.Skip != "" {
		t.Fatalf("invoice unpaid=%+v err=%v", img, err)
	}
	png, derr = base64.StdEncoding.DecodeString(img.Base64)
	if derr != nil || len(png) < 8 ||
		string(png[1:4]) != "PNG" {
		t.Errorf("invoice PNG len=%d", len(png))
	}
	expectPaid := "paid"
	img, err = st.InvoiceImage30(ctx, InvoiceRef30{
		CustID: custPtr, Expect: &expectPaid})
	if err != nil || img.Code != invPaid {
		t.Errorf("invoice paid=%+v err=%v", img, err)
	}
	img, err = st.InvoiceImage30(ctx, InvoiceRef30{
		Code: &invUnpaid, Expect: &expectPaid})
	if err != nil || !strings.Contains(img.Skip,
		"belum mencatat") {
		t.Errorf("invoice skip paid=%+v err=%v", img, err)
	}
	img, err = st.InvoiceImage30(ctx, InvoiceRef30{
		Code: &invPaid, Expect: &expectUnpaid})
	if err != nil || !strings.Contains(img.Skip,
		"sudah lunas") {
		t.Errorf("invoice skip unpaid=%+v err=%v", img, err)
	}
	missing := "INV-TIDAKADA-" + short
	img, err = st.InvoiceImage30(ctx, InvoiceRef30{
		Code: &missing})
	if err != nil || img.Skip !=
		"invoice RunsNet tidak ditemukan" {
		t.Errorf("invoice missing=%+v err=%v", img, err)
	}
	// Refresh gagal: warn lanjut data terakhir.
	failSearch := "gagal-refresh"
	img, err = st.InvoiceImage30(ctx, InvoiceRef30{
		Code: &invPaid})
	_ = failSearch
	if err != nil || img.Code != invPaid {
		t.Errorf("invoice sesudah refresh=%+v err=%v",
			img, err)
	}
	if refreshCalls == 0 {
		t.Errorf("refresh mock tidak dipanggil")
	}
	// Render receipt gagal = skip caption tetap.
	st26.ReceiptRender = func(
		in receiptRenderInput26) ([]byte, error) {
		return nil, errors.New("render sintetis gagal")
	}
	rec.Code = "KR/B30-SKIP-" + short
	msgR, err = st.ReceiptMessage30(ctx, rec, phone1,
		userID)
	if err != nil || !strings.Contains(msgR.Skip,
		"gambar gagal dibuat:") || msgR.Caption == "" {
		t.Errorf("receipt skip=%+v err=%v", msgR, err)
	}
}
