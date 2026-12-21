package diagnostics

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 15 PostgreSQL sungguhan: FirewallRules join+urutan Q6,
// CreateManual reuse, policy seed+PUT terbaca StartAuto/dedupe,
// attach append dobel Q7, audit nol Q3. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral port 55451: nol SKIP).
func TestBatch15DiagnosticsPG(t *testing.T) {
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
	store := NewStore(pool)
	svc := NewService(store, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	var routerID, customerID, alertID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status)
		VALUES ($1,$2,'admin-uji','canary-b15-enc','aktif')
		RETURNING id::text`,
		"Router Uji B15 "+suffix, "192.0.2.15-"+suffix).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, billing_status)
		VALUES ($1,$2,$3::uuid,'lunas') RETURNING id::text`,
		"Pelanggan Sintetis B15 "+suffix, "b15-"+suffix, routerID).Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO alerts
		(router_id, customer_id, type, severity, status, title, ticket_notes)
		VALUES ($1::uuid,$2::uuid,'offline','warning','active','Uji B15','catatan awal')
		RETURNING id::text`, routerID, customerID).Scan(&alertID); err != nil {
		t.Fatalf("insert alert: %v", err)
	}
	// Policy lama disimpan + dipulihkan; baris dihapus untuk
	// membuktikan GET Policy membuat seed bawaan.
	var oldPolicy *Policy
	if p, err := store.Policy(ctx); err == nil {
		oldPolicy = &p
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM diagnostic_runs WHERE customer_id=$1::uuid`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM alerts WHERE id=$1::uuid`, alertID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1::uuid`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		if oldPolicy != nil {
			_, _ = store.UpdatePolicy(ctx, *oldPolicy, "uji-b15-pulih")
		}
	})
	var auditBefore int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditBefore)

	if _, err := pool.Exec(ctx, `DELETE FROM diagnostic_policy WHERE id=1`); err != nil {
		t.Fatalf("hapus policy: %v", err)
	}
	p, err := svc.Policy(ctx)
	if err != nil || !p.TriggerAlert || p.DedupeMinutes != 15 ||
		p.MassThreshold != 10 || p.MassWindowMinutes != 5 || p.UpdatedBy != nil {
		t.Fatalf("policy seed = %+v, %v", p, err)
	}
	// PUT policy: trigger alert mati terbaca StartAuto (nol run),
	// lalu hidup + dedupeMinutes mengubah kunci jendela epoch.
	saved, err := svc.UpdatePolicy(ctx, Policy{
		TriggerAlert: false, TriggerTicket: true, TriggerBilling: true,
		DedupeMinutes: 30, MassThreshold: 10, MassWindowMinutes: 5,
	}, "uji-b15")
	if err != nil || saved.UpdatedBy == nil || *saved.UpdatedBy != "uji-b15" {
		t.Fatalf("policy PUT = %+v, %v", saved, err)
	}
	zero, merged, err := svc.StartAuto(ctx, customerID, routerID,
		"alert_offline", "alert:"+alertID, nil)
	if err != nil || merged || zero.ID != "" {
		t.Fatalf("StartAuto trigger mati = %+v merged=%v %v", zero, merged, err)
	}
	if _, err := svc.UpdatePolicy(ctx, Policy{
		TriggerAlert: true, TriggerTicket: true, TriggerBilling: true,
		DedupeMinutes: 30, MassThreshold: 10, MassWindowMinutes: 5,
	}, "uji-b15"); err != nil {
		t.Fatalf("policy hidup: %v", err)
	}
	auto1, merged1, err := svc.StartAuto(ctx, customerID, routerID,
		"alert_offline", "alert:"+alertID, nil)
	if err != nil || merged1 || auto1.DedupeKey == nil ||
		!strings.HasPrefix(*auto1.DedupeKey, "auto:"+customerID+":") {
		t.Fatalf("StartAuto 1 = %+v merged=%v %v", auto1, merged1, err)
	}
	auto2, merged2, err := svc.StartAuto(ctx, customerID, routerID,
		"alert_offline", "alert:"+alertID, nil)
	if err != nil || !merged2 || auto2.ID != auto1.ID || auto2.MergedCount != 1 {
		t.Fatalf("StartAuto dedupe = %+v merged=%v %v", auto2, merged2, err)
	}

	// Manual: baru lalu reused run yang sama (queued, worker
	// tidak dijalankan tes ini).
	run1, reused1, err := svc.StartManual(ctx, customerID, "uji-b15", "uji-b15", nil)
	if err != nil || reused1 || run1.Status != "queued" ||
		run1.TriggeredBy == nil || *run1.TriggeredBy != "uji-b15" {
		t.Fatalf("manual 1 = %+v reused=%v %v", run1, reused1, err)
	}
	run2, reused2, err := svc.StartManual(ctx, customerID, "uji-lain", "uji-lain", nil)
	if err != nil || !reused2 || run2.ID != run1.ID {
		t.Fatalf("manual reuse = %+v reused=%v %v", run2, reused2, err)
	}
	// Daftar filter pelanggan + limit sampah -> bawaan store.
	runs, err := svc.List(ctx, customerID, 999)
	if err != nil || len(runs) != 2 {
		t.Fatalf("list = %d run, %v", len(runs), err)
	}
	// Findings + firewall snapshot/hits urutan Q6.
	if _, err := pool.Exec(ctx, `INSERT INTO diagnostic_findings
		(run_id, layer, metric, label, value, status, detail)
		VALUES ($1::uuid,'optik','rx','Redaman','-25','warn','sintetis')`,
		run1.ID); err != nil {
		t.Fatalf("insert finding: %v", err)
	}
	gotRun, findings, err := svc.Get(ctx, run1.ID)
	if err != nil || gotRun.ID != run1.ID || len(findings) != 1 ||
		findings[0].Metric != "rx" {
		t.Fatalf("get = %+v findings=%v %v", gotRun, findings, err)
	}
	var snapshotID string
	if err := pool.QueryRow(ctx, `INSERT INTO firewall_snapshots
		(run_id, router_id, customer_id, taken_at, customer_ip,
		 fasttrack_active, conntrack_count, raw_drop_matched)
		VALUES ($1::uuid,$2::uuid,$3::uuid,now(),'192.0.2.99',false,7,false)
		RETURNING id::text`, run1.ID, routerID, customerID).Scan(&snapshotID); err != nil {
		t.Fatalf("insert snapshot: %v", err)
	}
	for _, hit := range []struct {
		index   int
		summary string
		packets int64
	}{{9, "rule-sembilan", 9}, {2, "rule-dua", 9007199254740993}} {
		if _, err := pool.Exec(ctx, `INSERT INTO firewall_rule_hits
			(snapshot_id, "table", chain, rule_index, rule_id, action,
			 scope, summary, comment, disabled, matched_packets,
			 matched_bytes, is_stale)
			VALUES ($1::uuid,'filter','forward',$2,$3,'drop','khusus',
			 $4,'',false,$5,0,false)`,
			snapshotID, hit.index, fmt.Sprint(hit.index), hit.summary,
			hit.packets); err != nil {
			t.Fatalf("insert hit %d: %v", hit.index, err)
		}
	}
	rules, err := svc.FirewallRules(ctx, run1.ID)
	if err != nil || len(rules) != 2 || rules[0].RuleIndex != 2 ||
		rules[1].RuleIndex != 9 || rules[0].MatchedPackets != 9007199254740993 ||
		rules[0].Table != "filter" || rules[0].Scope != "khusus" {
		t.Fatalf("firewallRules = %+v, %v", rules, err)
	}
	// Attach dua kali = ringkasan dobel persis mesin Q7.
	notes1, err := svc.Attach(ctx, run1.ID, alertID, "uji-b15")
	if err != nil || !strings.HasPrefix(notes1, "catatan awal\n\nDiagnosa ") {
		t.Fatalf("attach 1 = %q, %v", notes1, err)
	}
	notes2, err := svc.Attach(ctx, run1.ID, alertID, "uji-b15")
	if err != nil || strings.Count(notes2, "Diagnosa ") != 2 {
		t.Fatalf("attach 2 dobel = %q, %v", notes2, err)
	}
	// Audit nol persis legacy Q3 di seluruh jalur tes ini.
	var auditAfter int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditAfter)
	if auditAfter != auditBefore {
		t.Errorf("audit_log %d -> %d, want nol tambahan", auditBefore, auditAfter)
	}
}
