package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/botengine"
)

// Batch 31 PostgreSQL sungguhan: inbound guest menu +
// upsert sesi, customer tagihan facts, dedupe
// messageId duplikat mute + 20 konkuren tepat satu
// proses + error melepas klaim + finalisasi dedupe
// ctx-batal tetap lepas/tandai (M1/P1-5),
// add/remove/clear
// phone persis deps legacy (advisory lock, taken/
// full/primary, nol promosi), proofName settle
// verified + antre wa_outbox + klaim review 3x,
// usage arsip + live mock + liveError, audit wifi +
// task reboot + jeda. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral nol SKIP
// target). Mock/fixture sintetis saja, WA/Kasir/
// GenieACS asli nol (Kasir env kosong).

type fakeEffects31 struct {
	live    *LiveUsage31
	liveErr error
}

func (f *fakeEffects31) ChangeWifi31(context.Context,
	string, *string, string, string) (string, error) {
	return "wifi mock", nil
}
func (f *fakeEffects31) Reboot31(context.Context,
	string, string) (string, error) {
	return "reboot mock", nil
}
func (f *fakeEffects31) Ont31(context.Context, string,
	bool) (*botengine.OntInfo, string, error) {
	return nil, "ont mock", nil
}
func (f *fakeEffects31) UsageLive31(context.Context,
	*Customer31) (*LiveUsage31, error) {
	return f.live, f.liveErr
}

func TestBatch31BotInboundPG(t *testing.T) {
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
	userID := "b31user" + short
	codeA := "b31a" + short
	codeB := "b31b" + short
	phone1 := "62812" + short
	phoneGuest := "62813" + short
	phoneProof := "62814" + short
	phoneErr := "62815" + short
	phoneConc := "62816" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	// Nama unik huruf per run: kata digit dibuang
	// customersByName legacy, nama sama antar-run
	// membuat hasil kembar.
	nameSuffix := ""
	for _, d := range short {
		nameSuffix += string(rune('A' + d - '0'))
	}

	env := map[string]string{
		"BOT_BRAND":          "Brand Sintetis B31",
		"BOT_PACKAGE_INFO":   "Paket sintetis B31",
		"INVOICE_PUBLIC_URL": "https://example.test/",
		"BETTER_AUTH_URL":    "https://auth.example.test",
		"BETTER_AUTH_SECRET": "secret-sintetis-b31-32-karakter!!",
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
	st30 := NewBatch30Store(st29)
	st30.Now = func() time.Time { return now }
	st := NewBatch31Store(st30)
	st.Now = func() time.Time { return now }
	effects := &fakeEffects31{}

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
		VALUES ($1,'Admin Sintetis',$2,'admin')`,
		userID, userID+"@example.test")
	var routerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ('Router Sintetis B31',$1,'sintetis','sintetis')
		RETURNING id::text`,
		"b31-"+short+".example.test").Scan(&routerID); err != nil {
		t.Fatalf("router: %v", err)
	}
	mkCustomer := func(name, code string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO customers
			(name, pppoe_username, router_id, odp_name,
			 billing_status, is_online)
			VALUES ($1,$2,$3,'ODP-B31','lunas',true)
			RETURNING id::text`,
			name, code+"@domain", routerID).Scan(&id); err != nil {
			t.Fatalf("customer %s: %v", name, err)
		}
		return id
	}
	custA := mkCustomer("Budi Sintetis "+nameSuffix, codeA)
	custB := mkCustomer("Sari Sintetis "+nameSuffix, codeB)
	exec(`INSERT INTO bot_phones (phone, customer_id, role)
		VALUES ($1,$2,'primary')`, phone1, custA)
	exec(`INSERT INTO payment_methods
		(kind, name, account_number, account_name, created_at)
		VALUES ('bank','Bank Sintetis B31','1234567890',
			'SINTETIS PENERIMA',$1)`, now.Add(-time.Hour))
	exec(`INSERT INTO runsnet_invoices
		(invoice_code, cust_id, cust_name, periode, due_date,
		 amount, remaining_amount, status)
		VALUES ($1,$2,'Budi Sintetis '||$5,'2026-12-01',
			'2026-12-25',250000,250000,'unpaid'),
			($3,$4,'Sari Sintetis '||$5,'2026-12-01',
			'2026-12-25',250000,250000,'unpaid')`,
		"INV-B31A-"+short, codeA, "INV-B31B-"+short, codeB, nameSuffix)

	// Guest MENU: reply + sesi ter-upsert + riwayat.
	res, err := st.HandleInbound31(ctx, InboundInput31{
		Phone: phoneGuest, Text: "MENU"}, userID, effects)
	if err != nil || res.Action != "reply" ||
		res.Text == nil ||
		!strings.Contains(*res.Text, "Brand Sintetis B31") {
		t.Fatalf("guest menu = %+v err=%v", res, err)
	}
	if n := count(`SELECT count(*) FROM bot_sessions
		WHERE phone=$1 AND jsonb_array_length(history)>=1`,
		phoneGuest); n != 1 {
		t.Errorf("sesi guest = %d, want 1", n)
	}
	// Customer tagihan: facts unpaid tampil.
	res, err = st.HandleInbound31(ctx, InboundInput31{
		Phone: phone1, Text: "cek tagihan"}, userID, effects)
	if err != nil || res.Action != "reply" ||
		res.Text == nil ||
		!strings.Contains(*res.Text, "Rp250.000") {
		t.Errorf("tagihan = %+v err=%v", res, err)
	}
	// fromOwner mute + dedupe duplikat mute, sesi
	// hanya satu proses (riwayat 1 turn petugas).
	msgID := "msg-b31-" + short
	res, err = st.HandleInbound31(ctx, InboundInput31{
		Phone: phoneConc, Text: "halo petugas",
		FromOwner: true, MessageID: &msgID},
		userID, effects)
	if err != nil || res.Action != "mute" {
		t.Fatalf("fromOwner = %+v err=%v", res, err)
	}
	res, err = st.HandleInbound31(ctx, InboundInput31{
		Phone: phoneConc, Text: "halo petugas",
		FromOwner: true, MessageID: &msgID},
		userID, effects)
	if err != nil || res.Action != "mute" {
		t.Fatalf("duplikat = %+v err=%v", res, err)
	}
	if n := count(`SELECT jsonb_array_length(history)
		FROM bot_sessions WHERE phone=$1`, phoneConc); n != 1 {
		t.Errorf("riwayat dedupe = %d, want 1", n)
	}
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe
		WHERE dedupe_hash=$1 AND status='done'
		AND action='mute'`,
		DedupeHash27(phoneConc, msgID)); n != 1 {
		t.Errorf("klaim done = %d, want 1", n)
	}
	// 20 konkuren messageId sama nomor lain: tepat
	// satu proses (riwayat 1), semua mute.
	phoneConc2 := "62817" + short
	msgConc := "msg-conc-" + short
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = st.HandleInbound31(ctx,
				InboundInput31{Phone: phoneConc2,
					Text: "halo petugas", FromOwner: true,
					MessageID: &msgConc}, userID, effects)
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Errorf("konkuren %d err=%v", i, e)
		}
	}
	if n := count(`SELECT jsonb_array_length(history)
		FROM bot_sessions WHERE phone=$1`, phoneConc2); n != 1 {
		t.Errorf("riwayat konkuren = %d, want 1", n)
	}
	// Error sesudah klaim melepas klaim: sesi
	// proof_name claimId rusak -> error, klaim hilang,
	// retry tidak dijawab mute dedupe.
	exec(`INSERT INTO bot_sessions
		(phone, state, data, updated_at)
		VALUES ($1,'proof_name',
			'{"claimId":"rusak","tries":"0"}'::jsonb,$2)`,
		phoneErr, now)
	msgErr := "msg-err-" + short
	if _, err := st.HandleInbound31(ctx, InboundInput31{
		Phone: phoneErr, Text: "Sari Sintetis " + nameSuffix,
		MessageID: &msgErr}, userID, effects); err == nil {
		t.Fatalf("proof rusak harus error")
	}
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe
		WHERE dedupe_hash=$1`,
		DedupeHash27(phoneErr, msgErr)); n != 0 {
		t.Errorf("klaim error tidak dilepas: %d", n)
	}
	// M1/P1-5 ctx-batal: finalisasi dedupe tidak
	// memakai ctx handler apa adanya. Klaim asli
	// diklaim ctx hidup, lalu ctx dibatalkan
	// sebelum lepas/tandai (persis timeout 175 dtk/
	// koneksi putus di akhir proses): lepas harus
	// tetap menghapus klaim dan tandai harus tetap
	// done, bukan tertinggal processing 15 menit.
	shadow31 := NewBatch27ShadowStore(st26)
	phoneCtx := "62822" + short
	msgCtx := "msg-ctx-" + short
	hashCtx := DedupeHash27(phoneCtx, msgCtx)
	tokenCtx, claimedCtx, err := shadow31.ClaimDedupe27(
		ctx, hashCtx, now)
	if err != nil || !claimedCtx {
		t.Fatalf("klaim ctx-batal lepas = %v %v",
			claimedCtx, err)
	}
	canceledCtx, cancelCtx := context.WithCancel(ctx)
	cancelCtx()
	st.releaseDedupe31(canceledCtx, shadow31,
		hashCtx, tokenCtx)
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe
		WHERE dedupe_hash=$1`, hashCtx); n != 0 {
		t.Errorf("klaim ctx-batal tidak dilepas: %d", n)
	}
	tokenCtx, claimedCtx, err = shadow31.ClaimDedupe27(
		ctx, hashCtx, now)
	if err != nil || !claimedCtx {
		t.Fatalf("klaim ctx-batal tandai = %v %v",
			claimedCtx, err)
	}
	st.completeDedupe31(canceledCtx, shadow31,
		hashCtx, tokenCtx, "reply")
	if n := count(`SELECT count(*) FROM bot_inbound_dedupe
		WHERE dedupe_hash=$1 AND status='done'
		AND action='reply'`, hashCtx); n != 1 {
		t.Errorf("klaim ctx-batal tidak ditandai done: %d", n)
	}

	// Deps phone langsung: add taken/full/primary,
	// remove primary/member/notfound, clearRequest.
	deps := &inboundDeps31{s: st, ctx: ctx,
		shadow: NewBatch27ShadowStore(st26),
		userID: userID, effects: effects, now: now}
	phoneMember := "62818" + short
	change, err := deps.AddPhone(custA, phoneMember)
	if err != nil || !change.OK || change.Role != "member" ||
		change.PrimaryPhone == nil ||
		*change.PrimaryPhone != phone1 {
		t.Errorf("add member = %+v err=%v", change, err)
	}
	if change, err = deps.AddPhone(custB,
		phoneMember); err != nil ||
		change.Reason != "taken" {
		t.Errorf("add taken = %+v err=%v", change, err)
	}
	if _, err = deps.AddPhone(custA,
		"62819"+short); err != nil {
		t.Fatalf("add ketiga: %v", err)
	}
	if change, err = deps.AddPhone(custA,
		"62820"+short); err != nil ||
		change.Reason != "full" {
		t.Errorf("add full = %+v err=%v", change, err)
	}
	if got, err := deps.RemovePhone(custA,
		phone1); err != nil || got != "primary" {
		t.Errorf("remove primary = %q %v", got, err)
	}
	if got, err := deps.RemovePhone(custA,
		phoneMember); err != nil || got != "ok" {
		t.Errorf("remove member = %q %v", got, err)
	}
	if got, err := deps.RemovePhone(custA,
		phoneMember); err != nil || got != "notfound" {
		t.Errorf("remove ulang = %q %v", got, err)
	}
	// Nol promosi: primary tetap phone1.
	if n := count(`SELECT count(*) FROM bot_phones
		WHERE customer_id=$1::uuid AND role='primary'
		AND phone=$2`, custA, phone1); n != 1 {
		t.Errorf("primary berubah: %d", n)
	}
	exec(`INSERT INTO bot_sessions (phone, state, data,
		updated_at) VALUES ($1,'bind_wait',$2::jsonb,$3)
		ON CONFLICT (phone) DO UPDATE SET
		state='bind_wait', data=$2::jsonb`,
		phoneGuest, fmt.Sprintf(`{"customerId":%q}`, custA),
		now)
	if err := deps.ClearRequest(phoneGuest); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if n := count(`SELECT count(*) FROM bot_sessions
		WHERE phone=$1 AND state='idle'`, phoneGuest); n != 1 {
		t.Errorf("clearRequest sesi = %d", n)
	}

	// proofName settle verified + antre struk.
	var claimID string
	readJSON := fmt.Sprintf(`{"success":true,"amount":250000,`+
		`"recipientName":"SINTETIS PENERIMA",`+
		`"recipientAccount":"1234567890",`+
		`"senderName":"Sari Sintetis %s",`+
		`"bank":"Bank Sintetis B31","reference":"REFB31%s",`+
		`"paidAt":"%s"}`, nameSuffix, short,
		time.Now().AddDate(0, 0, -1).Format("2006-01-02"))
	if err := pool.QueryRow(ctx, `INSERT INTO
		bot_payment_claims (phone, status, amount,
		 image_hash, read)
		VALUES ($1,'waiting_name',250000,$2,$3::jsonb)
		RETURNING id::text`, phoneProof,
		strings.Repeat("b", 56)+short,
		readJSON).Scan(&claimID); err != nil {
		t.Fatalf("klaim proof: %v", err)
	}
	exec(`INSERT INTO bot_sessions (phone, state, data,
		updated_at) VALUES ($1,'proof_name',$2::jsonb,$3)`,
		phoneProof,
		fmt.Sprintf(`{"claimId":%q,"tries":"0"}`, claimID),
		now)
	res, err = st.HandleInbound31(ctx, InboundInput31{
		Phone: phoneProof, Text: "Sari Sintetis " + nameSuffix},
		userID, effects)
	if err != nil || res.Action != "reply" ||
		res.Text == nil ||
		!strings.Contains(*res.Text, "cocok") ||
		res.AdminNotice == nil ||
		!strings.Contains(*res.AdminNotice,
			"belum terdaftar") {
		t.Fatalf("proof settle = %+v err=%v", res, err)
	}
	if n := count(`SELECT count(*) FROM bot_payment_claims
		WHERE id=$1::uuid AND status='verified'
		AND customer_id=$2::uuid`, claimID, custB); n != 1 {
		t.Errorf("klaim verified = %d", n)
	}
	if n := count(`SELECT count(*) FROM wa_outbox
		WHERE ref=$1 AND phone=$2`,
		"proof:"+claimID, phoneProof); n != 1 {
		t.Errorf("antre struk = %d, want 1", n)
	}
	// proofName 3x gagal: review + adminNotice.
	phoneProof2 := "62821" + short
	var claim2 string
	if err := pool.QueryRow(ctx, `INSERT INTO
		bot_payment_claims (phone, status, amount,
		 image_hash, read)
		VALUES ($1,'waiting_name',100000,$2,$3::jsonb)
		RETURNING id::text`, phoneProof2,
		strings.Repeat("c", 56)+short,
		readJSON).Scan(&claim2); err != nil {
		t.Fatalf("klaim2: %v", err)
	}
	exec(`INSERT INTO bot_sessions (phone, state, data,
		updated_at) VALUES ($1,'proof_name',$2::jsonb,$3)`,
		phoneProof2,
		fmt.Sprintf(`{"claimId":%q,"tries":"2"}`, claim2),
		now)
	res, err = st.HandleInbound31(ctx, InboundInput31{
		Phone: phoneProof2, Text: "Nama Asing Sintetis"},
		userID, effects)
	if err != nil || res.AdminNotice == nil ||
		!strings.Contains(*res.AdminNotice,
			"tidak ditemukan") {
		t.Errorf("proof review = %+v err=%v", res, err)
	}
	if n := count(`SELECT count(*) FROM bot_payment_claims
		WHERE id=$1::uuid AND status='review'`, claim2); n != 1 {
		t.Errorf("klaim review = %d", n)
	}

	// Usage arsip + live mock + liveError ditelan.
	exec(`INSERT INTO customer_traffic_samples
		(customer_id, bucket_start, samples,
		 download_mbps_avg, upload_mbps_avg,
		 download_mbps_max, upload_mbps_max,
		 download_bytes, upload_bytes)
		VALUES ($1, now(), 1, 10, 2, 20, 4,
			1073741824, 268435456)`, custA)
	usage, err := deps.Usage(custA, false)
	if err != nil || usage.Today.Download != 1073741824 ||
		usage.Live != nil || usage.Since == nil {
		t.Errorf("usage arsip = %+v err=%v", usage, err)
	}
	effects.live = &LiveUsage31{DownloadBps: 20e6,
		UploadBps: 1e6, MaxDownloadBps: 50e6,
		MaxUploadBps: 5e6}
	usage, err = deps.Usage(custA, true)
	if err != nil || usage.Live == nil ||
		usage.Live.DownloadBps != 20e6 || usage.LiveError {
		t.Errorf("usage live = %+v err=%v", usage, err)
	}
	effects.liveErr = errors.New("router mock gagal")
	usage, err = deps.Usage(custA, true)
	if err != nil || !usage.LiveError || usage.Live != nil {
		t.Errorf("usage liveError = %+v err=%v", usage, err)
	}

	// Audit wifi + task reboot + jeda persis.
	if err := st.AuditWifi31(ctx, userID, custA, true,
		"applied"); err != nil {
		t.Fatalf("audit wifi: %v", err)
	}
	if n := count(`SELECT count(*) FROM audit_log
		WHERE user_id=$1 AND action='bot_wifi_changed'
		AND target=$2
		AND detail->'fields'='["ssid","sandi"]'::jsonb
		AND detail->>'status'='applied'`,
		userID, custA); n != 1 {
		t.Errorf("audit wifi row = %d", n)
	}
	customer, err := st.Customer31ByID(ctx, custA)
	if err != nil || customer == nil {
		t.Fatalf("customer31 = %+v %v", customer, err)
	}
	task, err := st.CreateRebootTask31(ctx, userID, customer)
	if err != nil {
		t.Fatalf("task reboot: %v", err)
	}
	if n := count(`SELECT count(*) FROM audit_log
		WHERE user_id=$1
		AND action='cpe_diagnostic_reboot_device'
		AND target=$2 AND detail->>'taskId'=$3`,
		userID, custA, task.ID); n != 1 {
		t.Errorf("audit reboot row = %d", n)
	}
	if recent, err := st.RebootRecent31(ctx, custA,
		time.Now()); err != nil || !recent {
		t.Errorf("reboot recent = %v %v", recent, err)
	}
	if err := st.FinishRebootTask31(ctx, task.ID,
		"success", task.Payload, now); err != nil {
		t.Fatalf("finish reboot: %v", err)
	}
	if n := count(`SELECT count(*) FROM cpe_tasks
		WHERE id=$1::uuid AND status='success'`,
		task.ID); n != 1 {
		t.Errorf("task success = %d", n)
	}
}
