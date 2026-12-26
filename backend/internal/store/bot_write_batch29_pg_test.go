package store

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 29 PostgreSQL sungguhan: 11 mutasi atas
// fixture sintetis (audit mentah, history TTL/slice/
// updated_at konflik, inbox media, notices konflik
// ok:false + riwayat, outbox sent/failed attempts/
// media dibuang final/404, retry 7 hari + audit,
// phones primary/member/taken/full/404 + DELETE
// promosi + audit, receipts upsert + antre PNG +
// replay WA dobel + skip render, sessions pause/
// resume bind_wait hancur + audit, settings brand
// kosong/send_hours + audit + baca ulang), audit
// timpang 5 ada 6 nol, tulisan Go dibaca Batch 28.
// Dilewati tanpa TEST_DATABASE_URL (gerbang PG
// efemeral nol SKIP target). Mock/fixture saja.

func TestBatch29BotWritePG(t *testing.T) {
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
	userID := "b29user" + short
	code := "b29cust" + short
	phone1 := "62812" + short
	phone2 := "62813" + short
	phone3 := "62814" + short
	phone4 := "62815" + short
	phoneNew := "62816" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	env := map[string]string{
		"BOT_BRAND":          "Brand Env Sintetis",
		"INVOICE_PUBLIC_URL": "https://example.test/",
		"BETTER_AUTH_URL":    "https://auth.example.test",
		"BETTER_AUTH_SECRET": "secret-sintetis-b29-32-karakter!!",
	}
	base := NewBatch24Store(pool, env["BETTER_AUTH_SECRET"],
		RunsnetEnvConfig{})
	base.Now = func() time.Time { return now }
	st26 := NewBatch26Store(NewBatch25Store(base))
	st26.Env = func(k string) string { return env[k] }
	st26.Now = func() time.Time { return now }
	st28 := NewBatch28Store(st26)
	st28.Now = func() time.Time { return now }
	st := NewBatch29Store(st28)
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
	auditCount := func(action string) int64 {
		return count(`SELECT count(*) FROM audit_log
			WHERE user_id=$1 AND action=$2`, userID, action)
	}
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
		VALUES ('Router Sintetis B29',$1,'sintetis','sintetis')
		RETURNING id::text`,
		"b29-"+short+".example.test").Scan(&routerID); err != nil {
		t.Fatalf("router: %v", err)
	}
	var custID string
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, odp_name,
		 billing_status, is_online)
		VALUES ('Budi Sintetis',$1,$2,'ODP-B29','lunas',true)
		RETURNING id::text`,
		code+"@domain", routerID).Scan(&custID); err != nil {
		t.Fatalf("customer: %v", err)
	}

	// #1 audit mentah + replay menggandakan.
	detail := NewObj()
	detail.Set("catatan", "sintetis")
	detail.Set("n", float64(1))
	for i := 0; i < 2; i++ {
		if err := st.BotAudit29(ctx, userID, "tg_restart",
			"target-sintetis", detail, false); err != nil {
			t.Fatalf("audit: %v", err)
		}
	}
	if n := auditCount("tg_restart"); n != 2 {
		t.Errorf("audit count=%d want 2", n)
	}

	// #2 history: sesi baru, konflik updated_at tetap,
	// TTL, whitespace, slice 500. Audit nol.
	if err := st.AppendHistory29(ctx, phone1,
		"halo sintetis", false); err != nil {
		t.Fatalf("history: %v", err)
	}
	var histLen int
	var updatedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT
		jsonb_array_length(history), updated_at
		FROM bot_sessions WHERE phone=$1`, phone1).
		Scan(&histLen, &updatedAt); err != nil {
		t.Fatal(err)
	}
	if histLen != 1 || !updatedAt.Equal(now) {
		t.Errorf("history awal len=%d updated=%v", histLen, updatedAt)
	}
	exec(`UPDATE bot_sessions SET updated_at=$2 WHERE phone=$1`,
		phone1, now.Add(-time.Hour))
	if err := st.AppendHistory29(ctx, phone1,
		strings.Repeat("a", 600), false); err != nil {
		t.Fatal(err)
	}
	var turnLen int
	if err := pool.QueryRow(ctx, `SELECT
		jsonb_array_length(history),
		length(history->1->>'t'), updated_at
		FROM bot_sessions WHERE phone=$1`, phone1).
		Scan(&histLen, &turnLen, &updatedAt); err != nil {
		t.Fatal(err)
	}
	if histLen != 2 || turnLen != 500 ||
		!updatedAt.Equal(now.Add(-time.Hour)) {
		t.Errorf("history konflik len=%d turn=%d updated=%v",
			histLen, turnLen, updatedAt)
	}
	if err := st.AppendHistory29(ctx, phone1, "   ", false); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT jsonb_array_length(history)
		FROM bot_sessions WHERE phone=$1`, phone1); n != 2 {
		t.Errorf("whitespace len=%d want 2", n)
	}

	// #3 inbox media + replay dobel. Audit nol.
	media := base64.StdEncoding.EncodeToString(
		[]byte("media sintetis"))
	mime, fname, name := "image/png", "sintetis.png",
		"Budi Sintetis"
	id1, err := st.SaveInbox29(ctx, InboxInput29{
		Phone: phone1, Name: &name, Text: "teks sintetis",
		MediaBase64: &media, MediaMime: &mime,
		FileName: &fname})
	if err != nil || id1 <= 0 {
		t.Fatalf("inbox id=%d err=%v", id1, err)
	}
	id2, err := st.SaveInbox29(ctx, InboxInput29{
		Phone: phone1, Text: ""})
	if err != nil || id2 == id1 {
		t.Fatalf("inbox replay id=%d err=%v", id2, err)
	}

	// #4 notices: pertama true + riwayat, replay false.
	inv := "INV-B29-" + short
	ok, err := st.MarkNotice29(ctx, inv, "reminder",
		phone2, "caption notice sintetis", false)
	if err != nil || !ok {
		t.Fatalf("notices ok=%v err=%v", ok, err)
	}
	ok, err = st.MarkNotice29(ctx, inv, "reminder",
		phone2, "caption lain", false)
	if err != nil || ok {
		t.Errorf("notices replay ok=%v err=%v", ok, err)
	}
	if n := count(`SELECT jsonb_array_length(history)
		FROM bot_sessions WHERE phone=$1`, phone2); n != 1 {
		t.Errorf("notices history len=%d want 1", n)
	}

	// #5 outbox: sent, gagal attempts, final failed
	// media dibuang, 404 nil.
	mkOutbox := func(status string, attempts int,
		created time.Time) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO wa_outbox
			(phone, text, media_base64, status, attempts,
			 created_by, created_at)
			VALUES ($1,'pesan sintetis','bWVkaWE=',$2,$3,$4,$5)
			RETURNING id::text`,
			phone1, status, attempts, userID, created).
			Scan(&id); err != nil {
			t.Fatalf("outbox fixture: %v", err)
		}
		return id
	}
	outSent := mkOutbox("pending", 0, now)
	status, err := st.MarkOutbox29(ctx, outSent, true, nil)
	if err != nil || status == nil || *status != "sent" {
		t.Fatalf("outbox sent=%v err=%v", status, err)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE id=$1 AND status='sent' AND sent_at=$2
		AND media_base64 IS NULL AND error IS NULL`,
		outSent, now); n != 1 {
		t.Errorf("outbox sent baris=%d", n)
	}
	// Replay sent = nil (404).
	if status, err = st.MarkOutbox29(ctx, outSent, true,
		nil); err != nil || status != nil {
		t.Errorf("outbox replay status=%v err=%v", status, err)
	}
	outFail := mkOutbox("pending", 2, now)
	empty := ""
	status, err = st.MarkOutbox29(ctx, outFail, false, &empty)
	if err != nil || status == nil || *status != "failed" {
		t.Fatalf("outbox failed=%v err=%v", status, err)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE id=$1 AND attempts=3 AND error=''
		AND media_base64 IS NULL`, outFail); n != 1 {
		t.Errorf("outbox failed baris=%d", n)
	}
	outRetry := mkOutbox("pending", 0, now)
	status, err = st.MarkOutbox29(ctx, outRetry, false, nil)
	if err != nil || status == nil || *status != "pending" {
		t.Fatalf("outbox pending=%v err=%v", status, err)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE id=$1 AND attempts=1 AND error='gagal kirim'
		AND media_base64 IS NOT NULL`, outRetry); n != 1 {
		t.Errorf("outbox pending baris=%d", n)
	}

	// #6 retry: failed 7 hari saja + audit count.
	oldFailed := mkOutbox("failed", 3, now.Add(-8*24*time.Hour))
	recentFailed := mkOutbox("failed", 3, now.Add(-time.Hour))
	nRetry, err := st.RetryOutbox29(ctx, userID)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	// outFail + recentFailed milik user ini; baris
	// failed lain fixture lama mungkin ikut — cek
	// baris kita + audit count cocok nRetry.
	if nRetry < 2 {
		t.Errorf("retry count=%d want >=2", nRetry)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE id IN ($1,$2) AND status='pending'
		AND attempts=0 AND error IS NULL`,
		outFail, recentFailed); n != 2 {
		t.Errorf("retry baris pending=%d", n)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE id=$1 AND status='failed'`, oldFailed); n != 1 {
		t.Errorf("retry lama harus tetap failed")
	}
	var auditRetryCount int64
	if err := pool.QueryRow(ctx, `SELECT
		(detail->>'count')::bigint FROM audit_log
		WHERE user_id=$1 AND action='wa_outbox_retry'
		ORDER BY created_at DESC LIMIT 1`, userID).
		Scan(&auditRetryCount); err != nil ||
		auditRetryCount != int64(nRetry) {
		t.Errorf("audit retry count=%d n=%d err=%v",
			auditRetryCount, nRetry, err)
	}

	// #7 phones: primary, member, taken, full, 404.
	res, err := st.AddPhone29(ctx, " "+strings.ToUpper(code)+" ",
		phone1)
	if err != nil || !res.Found || !res.OK ||
		res.Role != "primary" || res.Name != "Budi Sintetis" {
		t.Fatalf("phones primary=%+v err=%v", res, err)
	}
	res, err = st.AddPhone29(ctx, code, phone2)
	if err != nil || !res.OK || res.Role != "member" {
		t.Fatalf("phones member=%+v err=%v", res, err)
	}
	res, err = st.AddPhone29(ctx, code, phone1)
	if err != nil || res.OK || res.Reason != "taken" {
		t.Errorf("phones taken=%+v err=%v", res, err)
	}
	if _, err = st.AddPhone29(ctx, code, phone3); err != nil {
		t.Fatal(err)
	}
	res, err = st.AddPhone29(ctx, code, phone4)
	if err != nil || res.OK || res.Reason != "full" {
		t.Errorf("phones full=%+v err=%v", res, err)
	}
	res, err = st.AddPhone29(ctx, "tidakada"+short, phoneNew)
	if err != nil || res.Found {
		t.Errorf("phones 404=%+v err=%v", res, err)
	}
	res, err = st.AddPhone29(ctx, code+"@domain", phoneNew)
	if err != nil || res.Found {
		t.Errorf("phones code@=%+v err=%v", res, err)
	}
	// Baca ulang Batch 28.
	phones, err := st28.Phones28(ctx, code)
	if err != nil || phones == nil || len(phones.Phones) != 3 {
		t.Errorf("phones28=%+v err=%v", phones, err)
	}

	// #8 DELETE primary: promosi tertua + audit; replay
	// false. Sesi phone1 tetap ada (yatim persis).
	removed, err := st.RemovePhone29(ctx, phone1, userID)
	if err != nil || !removed {
		t.Fatalf("delete removed=%v err=%v", removed, err)
	}
	var primary string
	if err := pool.QueryRow(ctx, `SELECT phone
		FROM bot_phones WHERE customer_id=$1
		AND role='primary'`, custID).Scan(&primary); err != nil ||
		primary != phone2 {
		t.Errorf("promosi primary=%s err=%v", primary, err)
	}
	if n := auditCount("bot_phone_removed"); n != 1 {
		t.Errorf("audit phone_removed=%d", n)
	}
	if removed, err = st.RemovePhone29(ctx, phone1,
		userID); err != nil || removed {
		t.Errorf("delete replay=%v err=%v", removed, err)
	}
	if n := count(`SELECT count(*) FROM bot_sessions
		WHERE phone=$1`, phone1); n != 1 {
		t.Errorf("sesi yatim harus tetap")
	}

	// #9 receipts: fixture struk cashier + runsnet,
	// resend antre PNG, replay antre kedua, 404 nil,
	// skip render.
	exec(`INSERT INTO runsnet_customers
		(cust_id, name, service_profile, status, active_date)
		VALUES ($1,'Budi Sintetis','Paket Sintetis 50 Mbps',
		'Active','2026-01-22')`, code)
	exec(`INSERT INTO runsnet_invoices
		(invoice_code, cust_id, cust_name, periode,
		 due_date, amount, remaining_amount, status)
		VALUES ($1,$2,'Budi Sintetis','2026-12-01',
		'2026-12-25',250000,0,'paid')`,
		"INV-RN-B29-"+short, code)
	receiptCode := "KR/B29-" + short
	exec(`INSERT INTO wa_receipts
		(code, kind, phone, cust_id, cust_name, amount,
		 paid_at, method, cashier, created_by)
		VALUES ($1,'cashier',$2,$3,'Budi Sintetis',250000,
		$4,'Tunai Sintetis','Kasir Sintetis',$5)`,
		receiptCode, phoneNew, code, now.Add(-time.Hour),
		userID)
	before := count(`SELECT count(*) FROM wa_outbox
		WHERE ref=$1`, receiptCode)
	data, err := st.ResendReceipt29(ctx, receiptCode, userID)
	if err != nil || data == nil || data.Status != "pending" ||
		data.To != phoneNew || data.Image != nil {
		t.Fatalf("receipts=%+v err=%v", data, err)
	}
	var outText, outMedia, outFile string
	if err := pool.QueryRow(ctx, `SELECT text,
		media_base64, file_name FROM wa_outbox WHERE id=$1`,
		data.ID).Scan(&outText, &outMedia, &outFile); err != nil {
		t.Fatal(err)
	}
	png, derr := base64.StdEncoding.DecodeString(outMedia)
	if derr != nil || len(png) < 8 ||
		string(png[1:4]) != "PNG" {
		t.Errorf("receipts media bukan PNG len=%d", len(png))
	}
	if !strings.Contains(outText, "BUKTI PEMBAYARAN RESMI") ||
		!strings.Contains(outText, "Paket Sintetis 50 Mbps") ||
		outFile != "invoice-KR-B29-"+short+".png" {
		t.Errorf("receipts caption/file: %q %q", outText, outFile)
	}
	// Upsert: package_name dari RunsNet, created_by user.
	if n := count(`SELECT count(*) FROM wa_receipts
		WHERE code=$1 AND package_name='Paket Sintetis 50 Mbps'
		AND created_by=$2 AND periode IS NOT NULL`,
		receiptCode, userID); n != 1 {
		t.Errorf("receipts upsert baris=%d", n)
	}
	if _, err := st.ResendReceipt29(ctx, receiptCode,
		userID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE ref=$1`, receiptCode); n != before+2 {
		t.Errorf("receipts replay antre=%d want %d",
			n, before+2)
	}
	if data, err := st.ResendReceipt29(ctx,
		"TIDAKADA-"+short, userID); err != nil || data != nil {
		t.Errorf("receipts 404=%+v err=%v", data, err)
	}
	// Render gagal = skip, teks tetap antre.
	st26.ReceiptRender = func(in receiptRenderInput26) ([]byte, error) {
		return nil, fmt.Errorf("render sintetis gagal")
	}
	data, err = st.ResendReceipt29(ctx, receiptCode, userID)
	st26.ReceiptRender = nil
	if err != nil || data == nil || data.Image == nil ||
		!strings.Contains(*data.Image,
			"gambar gagal dibuat: render sintetis gagal") {
		t.Errorf("receipts skip=%+v err=%v", data, err)
	}

	// #10 sessions pause hancurkan bind_wait + audit,
	// resume null.
	exec(`INSERT INTO bot_sessions (phone, state, data)
		VALUES ($1,'bind_wait','{"x":"y"}'::jsonb)
		ON CONFLICT (phone) DO UPDATE
		SET state='bind_wait', data='{"x":"y"}'::jsonb`,
		phoneNew)
	sess, err := st.SetSessionPause29(ctx, phoneNew,
		"pause", userID)
	if err != nil || sess.PausedUntil == nil ||
		*sess.PausedUntil != "2026-12-20T04:00:00.000Z" {
		t.Fatalf("sessions pause=%+v err=%v", sess, err)
	}
	if n := count(`SELECT count(*) FROM bot_sessions
		WHERE phone=$1 AND state='idle' AND data='{}'::jsonb`,
		phoneNew); n != 1 {
		t.Errorf("bind_wait harus hancur")
	}
	sess, err = st.SetSessionPause29(ctx, phoneNew,
		"resume", userID)
	if err != nil || sess.PausedUntil != nil {
		t.Errorf("sessions resume=%+v err=%v", sess, err)
	}
	if auditCount("bot_session_pause") != 1 ||
		auditCount("bot_session_resume") != 1 {
		t.Errorf("audit sessions timpang")
	}

	// #11 settings brand kosong menang env + send_hours
	// + audit + baca ulang Batch 28.
	settings, err := st.SetBotSetting29(ctx, "brand", "",
		userID, false)
	if err != nil || settings.Brand != "" {
		t.Fatalf("settings brand kosong=%+v err=%v",
			settings, err)
	}
	settings, err = st.SetBotSetting29(ctx, "send_hours",
		"08-20", userID, false)
	if err != nil || settings.SendHours[0] == nil ||
		*settings.SendHours[0] != 8 ||
		*settings.SendHours[1] != 20 {
		t.Fatalf("settings jam=%+v err=%v", settings, err)
	}
	if n := auditCount("bot_setting_changed"); n != 2 {
		t.Errorf("audit settings=%d", n)
	}
	read28, err := st28.BotSettings28(ctx)
	if err != nil || read28.Brand != "" {
		t.Errorf("settings28=%+v err=%v", read28, err)
	}

	// Audit timpang: 6 endpoint nol audit khas.
	for _, action := range []string{
		"bot_history", "wa_inbox", "bot_invoice_notice",
		"wa_outbox_mark", "bot_phone_added",
		"wa_receipt_resend",
	} {
		if n := auditCount(action); n != 0 {
			t.Errorf("audit %s=%d want 0", action, n)
		}
	}
}
