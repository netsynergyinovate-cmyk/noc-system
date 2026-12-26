package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 23 PostgreSQL sungguhan: create/list/get/handle
// + audit transaksi, ticket dua permukaan (satu mesin)
// + handled saat resolved + audit, operator/router name,
// penerima/log WA pending->sent/failed, resend log gagal
// jendela 1 jam. Dilewati tanpa TEST_DATABASE_URL
// (gerbang PG efemeral nol SKIP). Nol kirim WA asli:
// hanya baris DB sintetis.

func TestBatch23AlertsPG(t *testing.T) {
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
	st := NewBatch23Store(pool)
	userID := "b23-user-" + suffix
	target := "628" + suffix[len(suffix)-9:]

	var routerID, customerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ($1,'192.0.2.23','admin-b23','enc-sintetis')
		RETURNING id::text`, "Router B23 "+suffix).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, is_online)
		VALUES ($1,$2,$3::uuid,true) RETURNING id::text`,
		"Pelanggan B23", "b23"+suffix[len(suffix)-6:]+"@runsnet.id",
		routerID).Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO "user"
		(id, name, email) VALUES ($1,'Operator B23',$2)`,
		userID, "b23-"+suffix+"@example.test"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var recipientID string
	if err := pool.QueryRow(ctx, `INSERT INTO whatsapp_recipients
		(name, target, type, is_active)
		VALUES ('Piket B23',$1,'individual',true)
		RETURNING id::text`, target).Scan(&recipientID); err != nil {
		t.Fatalf("insert recipient: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM whatsapp_logs
			WHERE recipient_target=$1`, target)
		_, _ = pool.Exec(ctx, `DELETE FROM whatsapp_recipients
			WHERE id=$1::uuid`, recipientID)
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log
			WHERE user_id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM alerts
			WHERE router_id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers
			WHERE router_id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers
			WHERE id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`, userID)
	})

	if name, err := st.OperatorName23(ctx, userID, false); err != nil ||
		name != "Operator B23" {
		t.Errorf("OperatorName23 = %q err=%v", name, err)
	}
	if name, err := st.RouterName23(ctx, routerID); err != nil ||
		name == nil || *name != "Router B23 "+suffix {
		t.Errorf("RouterName23 = %v err=%v", name, err)
	}

	lat, lng := -3.5, 102.25
	locName := "Lokasi B23"
	created, err := st.CreateAlert23(ctx, CreateAlert23{
		Type: "offline", Severity: "critical",
		Title: "Judul B23", Message: "Pesan B23",
		RouterID: &routerID, CustomerID: &customerID,
		LocationName: &locName, Latitude: &lat, Longitude: &lng,
	})
	if err != nil || created == nil || created.Status != "active" ||
		created.TicketStatus != "open" ||
		created.TicketPriority != "medium" ||
		created.TimeSource != "poll" || created.EndedAt != nil {
		t.Fatalf("CreateAlert23 = %+v err=%v", created, err)
	}
	// FK router tak-ada = error DB (handler 500 Q5).
	badRouter := "550e8400-e29b-41d4-a716-446655440999"
	if _, err := st.CreateAlert23(ctx, CreateAlert23{
		Type: "cpu", Severity: "warning", Title: "T",
		Message: "M", RouterID: &badRouter,
	}); err == nil {
		t.Errorf("FK rusak wajib error")
	}
	// List saringan + total; resolved belum ada.
	list, err := st.ListAlerts23(ctx, AlertListQuery23{
		Status: "active", Type: "offline",
		Severity: "critical", Limit: 50})
	if err != nil || list.Total < 1 {
		t.Fatalf("list active = %+v err=%v", list, err)
	}
	found := false
	for _, r := range list.Rows {
		if r.ID == created.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("alert baru tidak di list active")
	}
	if n, err := st.CountAlerts23(ctx); err != nil || n < 1 {
		t.Errorf("CountAlerts23 = %d err=%v", n, err)
	}
	got, err := st.GetAlert23(ctx, created.ID)
	if err != nil || got == nil || got.LocationName == nil ||
		*got.LocationName != locName {
		t.Fatalf("GetAlert23 = %+v err=%v", got, err)
	}
	if absent, err := st.GetAlert23(ctx,
		"550e8400-e29b-41d4-a716-446655440998"); err != nil ||
		absent != nil {
		t.Errorf("GetAlert23 absen = %+v err=%v", absent, err)
	}

	// Ticket update (permukaan mana pun, satu mesin):
	// dispatch + catatan; belum resolved = tetap active.
	tech := "Teknisi B23"
	action := "cek kabel"
	now := time.Now().UTC()
	row, ok, err := st.UpdateTicket23(ctx, created.ID,
		UpdateTicket23{Status: "in_progress", Priority: "high",
			Notes: "catatan b23", ActionTaken: &action,
			DispatchTechnician: true, TechnicianName: &tech},
		"Operator B23", userID, now)
	if err != nil || !ok || row.TicketStatus != "in_progress" ||
		row.Status != "active" || row.TechnicianName == nil {
		t.Fatalf("UpdateTicket23 = %+v ok=%v err=%v", row, ok, err)
	}
	// Resolved = handled + audit ticket_update handled true.
	row, ok, err = st.UpdateTicket23(ctx, created.ID,
		UpdateTicket23{Status: "resolved", Priority: "high",
			Notes: "selesai b23"},
		"Operator B23", userID, now.Add(time.Minute))
	if err != nil || !ok || row.Status != "handled" ||
		row.EndedAt == nil || row.HandledBy == nil ||
		*row.HandledBy != "Operator B23" ||
		row.DispatchTechnician == nil || *row.DispatchTechnician ||
		row.TechnicianName != nil {
		t.Fatalf("ticket resolved = %+v ok=%v err=%v", row, ok, err)
	}
	var auditCount int
	var handledDetail bool
	if err := pool.QueryRow(ctx, `SELECT count(*),
		bool_or((detail->>'handled')::boolean)
		FROM audit_log WHERE user_id=$1
		AND action='ticket_update' AND target=$2`,
		userID, created.ID).Scan(&auditCount, &handledDetail); err != nil ||
		auditCount != 2 || !handledDetail {
		t.Errorf("audit ticket = %d handled=%v err=%v",
			auditCount, handledDetail, err)
	}
	// Ticket absen = tidak ditemukan, nol audit baru.
	if _, ok, err := st.UpdateTicket23(ctx,
		"550e8400-e29b-41d4-a716-446655440997",
		UpdateTicket23{Status: "open", Priority: "low",
			Notes: "catatan"}, "Operator B23", userID,
		now); err != nil || ok {
		t.Errorf("ticket absen ok=%v err=%v", ok, err)
	}
	// Handle sesudah handled = not_active; alert baru
	// handle sukses + audit alert_handle; ulang not_active.
	if _, outcome, err := st.HandleAlert23(ctx, created.ID,
		"Operator B23", userID, now); err != nil ||
		outcome != HandleNotActive23 {
		t.Errorf("handle handled outcome=%v err=%v", outcome, err)
	}
	second, err := st.CreateAlert23(ctx, CreateAlert23{
		Type: "cpu", Severity: "warning", Title: "Kedua",
		Message: "Pesan kedua", RouterID: &routerID})
	if err != nil {
		t.Fatalf("create kedua: %v", err)
	}
	handledRow, outcome, err := st.HandleAlert23(ctx, second.ID,
		"Operator B23", userID, now.Add(2*time.Minute))
	if err != nil || outcome != HandleOK23 ||
		handledRow.Status != "handled" ||
		handledRow.EndTimeSource == nil ||
		*handledRow.EndTimeSource != "operator" {
		t.Fatalf("handle = %+v outcome=%v err=%v",
			handledRow, outcome, err)
	}
	if _, outcome, err := st.HandleAlert23(ctx, second.ID,
		"Operator Lain", userID, now.Add(3*time.Minute)); err != nil ||
		outcome != HandleNotActive23 {
		t.Errorf("handle ulang outcome=%v err=%v", outcome, err)
	}
	if _, outcome, err := st.HandleAlert23(ctx,
		"550e8400-e29b-41d4-a716-446655440996",
		"Operator B23", userID, now); err != nil ||
		outcome != HandleNotFound23 {
		t.Errorf("handle absen outcome=%v err=%v", outcome, err)
	}
	var handleAudit int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log
		WHERE user_id=$1 AND action='alert_handle'
		AND target=$2 AND detail->>'actor'='Operator B23'`,
		userID, second.ID).Scan(&handleAudit); err != nil ||
		handleAudit != 1 {
		t.Errorf("audit handle = %d err=%v", handleAudit, err)
	}
	// List resolved memuat keduanya (ended_at terisi).
	resolved, err := st.ListAlerts23(ctx, AlertListQuery23{
		Status: "resolved", Limit: 200})
	if err != nil {
		t.Fatalf("list resolved: %v", err)
	}
	seen := map[string]bool{}
	for _, r := range resolved.Rows {
		seen[r.ID] = true
	}
	if !seen[created.ID] || !seen[second.ID] {
		t.Errorf("resolved tidak memuat alert handled")
	}

	// WA: penerima aktif, log pending->sent, log gagal
	// untuk resend jendela 1 jam + update baris sama.
	recipients, err := st.ListActiveRecipients23(ctx)
	if err != nil {
		t.Fatalf("recipients: %v", err)
	}
	seenRecipient := false
	for _, r := range recipients {
		if r.ID == recipientID && r.Target == target {
			seenRecipient = true
		}
	}
	if !seenRecipient {
		t.Errorf("penerima aktif tidak ditemukan")
	}
	kind := "offline"
	logID, err := st.InsertWALog23(ctx, &recipientID, target,
		"Piket B23", "pesan sintetis b23", &kind)
	if err != nil || logID == "" {
		t.Fatalf("InsertWALog23 = %q err=%v", logID, err)
	}
	if err := st.UpdateWALog23(ctx, logID, true, "", now); err != nil {
		t.Fatalf("UpdateWALog23 sent: %v", err)
	}
	var status string
	var sentAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT status, sent_at
		FROM whatsapp_logs WHERE id=$1::uuid`,
		logID).Scan(&status, &sentAt); err != nil ||
		status != "sent" || sentAt == nil {
		t.Errorf("log sent = %q %v err=%v", status, sentAt, err)
	}
	failedID, err := st.InsertWALog23(ctx, &recipientID, target,
		"Piket B23", "pesan gagal b23", &kind)
	if err != nil {
		t.Fatalf("insert log gagal: %v", err)
	}
	if err := st.UpdateWALog23(ctx, failedID, false,
		"Gateway membalas HTTP 500.", now); err != nil {
		t.Fatalf("UpdateWALog23 failed: %v", err)
	}
	failed, err := st.ListFailedWALogs23(ctx,
		now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("ListFailedWALogs23: %v", err)
	}
	seenFailed := false
	for _, r := range failed {
		if r.ID == failedID && r.Target == target {
			seenFailed = true
		}
	}
	if !seenFailed {
		t.Errorf("log gagal tidak di daftar resend")
	}
	// Di luar jendela: since masa depan = tidak terambil.
	failed, err = st.ListFailedWALogs23(ctx,
		now.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("ListFailedWALogs23 jendela: %v", err)
	}
	for _, r := range failed {
		if r.ID == failedID {
			t.Errorf("log di luar jendela ikut resend")
		}
	}
	if err := st.UpdateRetryWALog23(ctx, failedID, true, "",
		now.Add(time.Minute)); err != nil {
		t.Fatalf("UpdateRetryWALog23: %v", err)
	}
	var errText *string
	if err := pool.QueryRow(ctx, `SELECT status, error, sent_at
		FROM whatsapp_logs WHERE id=$1::uuid`,
		failedID).Scan(&status, &errText, &sentAt); err != nil ||
		status != "sent" || errText != nil || sentAt == nil {
		t.Errorf("log retry sent = %q %v %v err=%v",
			status, errText, sentAt, err)
	}
}
