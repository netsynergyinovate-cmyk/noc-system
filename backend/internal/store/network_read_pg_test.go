package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 16 PostgreSQL sungguhan: query jaringan baca store
// (routers/olts/onus/pon/critical/stale/onu-changes/tasks/
// settings) kolom publik tanpa password_enc, audit nol.
// Dilewati tanpa TEST_DATABASE_URL (gerbang PG efemeral
// port 55452: nol SKIP target).

func b16Encrypt(t *testing.T, plain, secret string) string {
	t.Helper()
	raw := []byte(secret)
	key := raw
	if len(raw) != 32 {
		sum := sha256.Sum256(raw)
		key = sum[:]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		t.Fatal(err)
	}
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	enc, tag := sealed[:len(sealed)-gcm.Overhead()],
		sealed[len(sealed)-gcm.Overhead():]
	enc64 := base64.StdEncoding.EncodeToString
	return enc64(iv) + ":" + enc64(tag) + ":" + enc64(enc)
}

func TestBatch16NetworkReadPG(t *testing.T) {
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
	secret := "b16-secret-sintetis-32-karakter!!"
	enc := b16Encrypt(t, "canary-device-password", secret)
	nrs := NewNetworkReadStore(pool, secret)

	var routerID, oltID, customerID, onuID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status)
		VALUES ($1,$2,'admin-b16',$3,'aktif') RETURNING id::text`,
		"Router B16 "+suffix, "192.0.2.16-"+suffix, enc).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO olts
		(name, host, brand, driver, username, password_enc, status)
		VALUES ($1,$2,'HSGQ','hsgq','admin-b16',$3,'aktif')
		RETURNING id::text`,
		"OLT B16 "+suffix, "192.0.2.17-"+suffix, enc).Scan(&oltID); err != nil {
		t.Fatalf("insert olt: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, billing_status, address)
		VALUES ($1,$2,$3::uuid,'lunas','Jl. Sintetis B16')
		RETURNING id::text`,
		"Pelanggan B16 "+suffix, "b16-"+suffix, routerID).Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO olt_onus
		(olt_id, pon_index, onu_index, description, model,
		 serial_number, customer_id, rx_power, tx_power, status)
		VALUES ($1::uuid,1,2,'1101-B16','CDTC Sintetis',
		 'AA:BB:CC:DD:EE:01',$2::uuid,-28.50,2.10,'online')
		RETURNING id::text`, oltID, customerID).Scan(&onuID); err != nil {
		t.Fatalf("insert onu: %v", err)
	}
	seed := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO olt_pon_ports
			(olt_id, pon_index, rx_power, tx_power, attenuation,
			 onu_online_count)
			VALUES ($1::uuid,1,-20,3,23,1)`, []any{oltID}},
		{`INSERT INTO traffic_samples (router_id, sampled_at, rx_mbps, tx_mbps)
			VALUES ($1::uuid, now(), 12.34, 5.67)`, []any{routerID}},
		{`INSERT INTO cpe_tasks (customer_id, action, payload, status)
			VALUES ($1::uuid,'change_password',
			 '{"password":"canary-wifi-b16"}'::jsonb,'pending')`,
			[]any{customerID}},
		{`INSERT INTO runsnet_customers (cust_id, name, status)
			VALUES ($1,$2,'Active')`,
			[]any{"b16-" + suffix, "Pelanggan B16 " + suffix}},
		{`INSERT INTO audit_log (action, target, detail)
			VALUES ('onu-change-applied','/api/olts/' || $2::text,
			 jsonb_build_object('kind','pelanggan_baru','onu','1/2',
			  'oldOnu',NULL,'customerId',$1::text,'oltId',$2::text))`,
			[]any{customerID, oltID}},
	}
	for _, s := range seed {
		if _, err := pool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// Settings singleton: simpan lama, pasang sintetis, pulihkan.
	var oldSettings []byte
	_ = pool.QueryRow(ctx,
		`SELECT to_jsonb(s) FROM ont_web_settings s WHERE id='default'`,
	).Scan(&oldSettings)
	if _, err := pool.Exec(ctx, `INSERT INTO ont_web_settings
		(id, acs_url, acs_username, acs_password_enc, inform_interval,
		 web_username, web_password_enc)
		VALUES ('default','http://acs.example.test:7547','acs-b16',
		 'canary-enc-b16',300,'web-b16','')
		ON CONFLICT (id) DO UPDATE SET acs_url=EXCLUDED.acs_url,
		 acs_username=EXCLUDED.acs_username,
		 acs_password_enc=EXCLUDED.acs_password_enc,
		 inform_interval=EXCLUDED.inform_interval,
		 web_username=EXCLUDED.web_username,
		 web_password_enc=EXCLUDED.web_password_enc`); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE target='/api/olts/' || $1::text`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM runsnet_customers WHERE cust_id=$1`, "b16-"+suffix)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1::uuid`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE id=$1::uuid`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		if oldSettings == nil {
			_, _ = pool.Exec(ctx, `DELETE FROM ont_web_settings WHERE id='default'`)
		} else {
			_, _ = pool.Exec(ctx, `UPDATE ont_web_settings SET
				acs_url=x.acs_url, acs_username=x.acs_username,
				acs_password_enc=x.acs_password_enc,
				inform_interval=x.inform_interval,
				web_username=x.web_username,
				web_password_enc=x.web_password_enc,
				zimlink_username=x.zimlink_username,
				zimlink_password_enc=x.zimlink_password_enc,
				ggclink_username=x.ggclink_username,
				ggclink_password_enc=x.ggclink_password_enc,
				f609_username=x.f609_username,
				f609_password_enc=x.f609_password_enc
				FROM jsonb_populate_record(NULL::ont_web_settings, $1::jsonb) x
				WHERE ont_web_settings.id='default'`, oldSettings)
		}
	})
	var auditBefore int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditBefore)

	if r, err := nrs.RouterByID(ctx, routerID); err != nil || r == nil ||
		r.Username != "admin-b16" {
		t.Fatalf("RouterByID = %+v %v", r, err)
	}
	if o, err := nrs.OltByID(ctx, oltID); err != nil || o == nil ||
		o.Brand != "HSGQ" {
		t.Fatalf("OltByID = %+v %v", o, err)
	}
	if st, err := nrs.RouterCredsState(ctx, routerID); err != nil ||
		!st.Exists || !st.CredsOK {
		t.Fatalf("RouterCredsState = %+v %v", st, err)
	}
	if creds, err := nrs.OltCreds(ctx, oltID); err != nil || creds == nil ||
		creds.Password != "canary-device-password" {
		t.Fatalf("OltCreds dekripsi server-side gagal: %v", err)
	}
	if rx, tx, ok, err := nrs.LatestTrafficMbps(ctx, routerID); err != nil ||
		!ok || rx != 12.34 || tx != 5.67 {
		t.Fatalf("LatestTraffic = %v %v %v %v", rx, tx, ok, err)
	}
	items, total, err := nrs.ListOnus(ctx, ListOnusParams{
		OltID: oltID, Q: "b16", Limit: 50})
	if err != nil || total != 1 || len(items) != 1 ||
		items[0].ID != onuID || !items[0].IsWeak {
		t.Fatalf("ListOnus = %+v total=%d %v", items, total, err)
	}
	if crit, err := nrs.CriticalOptics(ctx, 6, false); err != nil ||
		len(crit) == 0 {
		t.Fatalf("CriticalOptics = %+v %v", crit, err)
	}
	if critNaN, err := nrs.CriticalOptics(ctx, 0, true); err != nil ||
		len(critNaN) == 0 {
		t.Fatalf("CriticalOptics NaN tanpa LIMIT = %+v %v", critNaN, err)
	}
	rows, totals, err := nrs.PonPortsDB(ctx, oltID)
	if err != nil || len(rows) != 1 || totals[1] != 1 {
		t.Fatalf("PonPortsDB = %+v %v %v", rows, totals, err)
	}
	port, onus, err := nrs.PonPortDetailDB(ctx, oltID, 1)
	if err != nil || port == nil || len(onus) != 1 {
		t.Fatalf("PonPortDetailDB = %+v %d %v", port, len(onus), err)
	}
	if stale, err := nrs.StaleOnuInputs(ctx); err != nil || len(stale) == 0 {
		t.Fatalf("StaleOnuInputs = %d %v", len(stale), err)
	}
	if unmapped, err := nrs.UnmappedOnus(ctx, oltID); err != nil ||
		len(unmapped) != 0 {
		t.Fatalf("UnmappedOnus terpetakan = %+v %v", unmapped, err)
	}
	if billing, err := nrs.BillingRows(ctx); err != nil || len(billing) == 0 {
		t.Fatalf("BillingRows = %d %v", len(billing), err)
	}
	if recent, err := nrs.RecentChangeLogs(ctx, oltID); err != nil ||
		len(recent) != 1 {
		t.Fatalf("RecentChangeLogs = %+v %v", recent, err)
	}
	tasks, taskTotal, err := nrs.ListCpeTasks(ctx,
		ListCpeTasksParams{CustomerID: customerID, Limit: 50})
	if err != nil || taskTotal != 1 || len(tasks) != 1 ||
		!strings.Contains(string(tasks[0].Payload), "canary-wifi-b16") {
		t.Fatalf("ListCpeTasks Q1 = %+v total=%d %v", tasks, taskTotal, err)
	}
	view, err := nrs.OntWebSettings(ctx)
	if err != nil || !view.Configured || !view.HasAcsPassword ||
		view.HasWebPassword {
		t.Fatalf("OntWebSettings has* = %+v %v", view, err)
	}
	var auditAfter int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditAfter)
	if auditAfter != auditBefore {
		t.Fatalf("audit baca = %d -> %d, want nol", auditBefore, auditAfter)
	}
}
