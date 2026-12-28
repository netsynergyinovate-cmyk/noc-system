package lite

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGQuerier membaca summary dari Postgres BACKUP. Semua query SELECT;
// pool-nya sendiri read-only (lihat openReadOnlyPool).
//
// Skema persis dari query existing repo (bukan tebakan):
//   - customers(name, pppoe_username, billing_status, isolir_router,
//     is_online, last_updated_at)
//   - olt_onus(pon_index, onu_index, description, customer_id, rx_power,
//     status, captured_at)
//   - runsnet_customers(cust_id, name, status) — status 'Terminate'
//     adalah tombstone; cust_id = bagian PPPoE sebelum '@'
//     (pola store/customers_read.go SyncBillingNames dan
//     httpapi/network_olts_onus.go classifyOnuChange)
//   - runsnet_invoices(cust_id, cust_name, periode, due_date,
//     remaining_amount, status, synced_at)
//   - traffic_samples(router_id, sampled_at, rx_mbps, tx_mbps)
//   - vlan_traffic_samples(pon_index, sampled_at, download_mbps,
//     upload_mbps)
//   - wa_outbox(status), wa_receipts(cust_name, amount, paid_at)
//   - GenieACS tidak punya tabel Postgres (Mongo standby): dicek lewat
//     allowlist nama tabel, selain itu null + catatan.
type PGQuerier struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger
}

// tombstoneCustomer menyaring pelanggan Terminate RunsNet dari customers c.
const tombstoneCustomer = `NOT EXISTS (
	SELECT 1 FROM runsnet_customers rc
	WHERE lower(rc.status) = 'terminate'
	  AND rc.cust_id = split_part(c.pppoe_username, '@', 1))`

// Fetch membaca semua bagian; bagian yang gagal menjadi nil + catatan,
// bagian lain tetap tampil. Tidak ada angka pengganti karangan.
func (q *PGQuerier) Fetch(ctx context.Context) *Raw {
	raw := &Raw{}
	fail := func(bagian string, err error) {
		if q.Logger != nil {
			q.Logger.Warn("Lite: bagian summary tidak terbaca", "bagian", bagian, "error", err)
		}
		raw.Notes = append(raw.Notes, bagian+" tidak terbaca dari Postgres BACKUP")
	}

	var err error
	if raw.Customers, err = q.customers(ctx); err != nil {
		fail("pelanggan", err)
	}
	if raw.Weakest, err = q.weakest(ctx); err != nil {
		fail("redaman", err)
	}
	if raw.ONU, err = q.onuCounts(ctx); err != nil {
		fail("ONU", err)
	}
	if raw.GenieACS, err = q.genieACS(ctx, raw); err != nil {
		fail("GenieACS", err)
	}
	if raw.Traffic, err = q.traffic(ctx); err != nil {
		fail("trafik", err)
	}
	if raw.Billing, err = q.billing(ctx); err != nil {
		fail("tagihan", err)
	}
	raw.Payment = q.payment(ctx, fail)
	return raw
}

func (q *PGQuerier) customers(ctx context.Context) (*Customers, error) {
	var c Customers
	err := q.Pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       count(*) FILTER (WHERE c.is_online)::int,
		       count(*) FILTER (WHERE NOT c.is_online)::int,
		       count(*) FILTER (WHERE c.billing_status = 'lunas')::int,
		       count(*) FILTER (WHERE c.billing_status = 'isolir')::int,
		       count(*) FILTER (WHERE c.isolir_router)::int,
		       count(*) FILTER (WHERE c.is_online AND c.isolir_router)::int,
		       count(*) FILTER (WHERE btrim(c.pppoe_username) <> '')::int,
		       max(c.last_updated_at)
		FROM customers c
		WHERE `+tombstoneCustomer).Scan(
		&c.Total, &c.Online, &c.Offline, &c.Lunas, &c.Isolir,
		&c.IsolirRouter, &c.OnlineIsolirRouter, &c.PPPoEFilled, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// weakest mengambil 24 Rx online terlemah; saring tombstone + potong 8
// dilakukan FilterWeakest di Go supaya teruji tanpa database.
func (q *PGQuerier) weakest(ctx context.Context) ([]WeakONU, error) {
	rows, err := q.Pool.Query(ctx, `
		SELECT c.name, o.pon_index, o.onu_index, o.rx_power::float8,
		       o.status, o.captured_at, coalesce(rc.status, '')
		FROM olt_onus o
		JOIN customers c ON c.id = o.customer_id
		LEFT JOIN runsnet_customers rc
		  ON rc.cust_id = split_part(c.pppoe_username, '@', 1)
		WHERE o.status = 'online' AND o.rx_power IS NOT NULL
		ORDER BY o.rx_power ASC
		LIMIT 24`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WeakONU{}
	for rows.Next() {
		var w WeakONU
		if err := rows.Scan(&w.Name, &w.Pon, &w.Onu, &w.RxDbm,
			&w.Status, &w.CapturedAt, &w.RunsnetStatus); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// onuCounts menghitung olt_onus sesudah tombstone disaring: baris milik
// pelanggan Terminate, termasuk baris yatim (customer_id kosong) yang
// deskripsinya masih memuat nama pelanggan Terminate.
func (q *PGQuerier) onuCounts(ctx context.Context) (*ONUCounts, error) {
	var o ONUCounts
	err := q.Pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       count(*) FILTER (WHERE o.status = 'online')::int,
		       count(*) FILTER (WHERE o.status = 'offline')::int,
		       count(*) FILTER (WHERE o.status = 'los')::int,
		       max(o.captured_at)
		FROM olt_onus o
		LEFT JOIN customers c ON c.id = o.customer_id
		WHERE NOT EXISTS (
			SELECT 1 FROM runsnet_customers rc
			WHERE lower(rc.status) = 'terminate'
			  AND ((c.id IS NOT NULL
			        AND rc.cust_id = split_part(c.pppoe_username, '@', 1))
			    OR (o.customer_id IS NULL
			        AND position(upper(rc.name) IN upper(coalesce(o.description, ''))) > 0)))`).Scan(
		&o.Total, &o.Online, &o.Offline, &o.Los, &o.CapturedAt)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// genieACSTables adalah allowlist nama tabel device GenieACS yang mungkin
// ada di Postgres. Nama di luar daftar ini tidak pernah di-query.
var genieACSTables = []string{"genieacs_devices", "cpe_devices", "acs_devices"}

func (q *PGQuerier) genieACS(ctx context.Context, raw *Raw) (*GenieACS, error) {
	var table string
	err := q.Pool.QueryRow(ctx, `
		SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name = ANY($1)
		ORDER BY array_position($1, table_name)
		LIMIT 1`, genieACSTables).Scan(&table)
	if errors.Is(err, pgx.ErrNoRows) {
		raw.Notes = append(raw.Notes,
			"GenieACS BACKUP standby di Mongo, bukan Postgres: jumlah device tidak dibaca Lite tahap 1")
		return &GenieACS{Source: "Mongo standby"}, nil
	}
	if err != nil {
		return nil, err
	}
	// table berasal dari allowlist di atas, bukan dari input pengguna.
	var n int
	if err := q.Pool.QueryRow(ctx, `SELECT count(*)::int FROM "`+table+`"`).Scan(&n); err != nil {
		return nil, err
	}
	return &GenieACS{DeviceCount: &n, Source: "Postgres BACKUP"}, nil
}

func (q *PGQuerier) traffic(ctx context.Context) (*Traffic, error) {
	t := &Traffic{PerPon: []PonTraffic{}}

	// Sampel terakhir per router, dijumlahkan (pola total arsip existing).
	rows, err := q.Pool.Query(ctx, `
		SELECT DISTINCT ON (router_id) rx_mbps, tx_mbps, sampled_at
		FROM traffic_samples
		ORDER BY router_id, sampled_at DESC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rx, tx float64
		var at RouterTraffic
		if err := rows.Scan(&rx, &tx, &at.SampledAt); err != nil {
			rows.Close()
			return nil, err
		}
		if t.Router == nil {
			t.Router = &RouterTraffic{SampledAt: at.SampledAt}
		}
		t.Router.RxMbps += rx
		t.Router.TxMbps += tx
		if at.SampledAt.After(t.Router.SampledAt) {
			t.Router.SampledAt = at.SampledAt
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ponRows, err := q.Pool.Query(ctx, `
		SELECT DISTINCT ON (pon_index) pon_index, download_mbps,
		       upload_mbps, sampled_at
		FROM vlan_traffic_samples
		ORDER BY pon_index, sampled_at DESC`)
	if err != nil {
		return nil, err
	}
	defer ponRows.Close()
	for ponRows.Next() {
		var p PonTraffic
		if err := ponRows.Scan(&p.Pon, &p.DownloadMbps, &p.UploadMbps, &p.SampledAt); err != nil {
			return nil, err
		}
		t.PerPon = append(t.PerPon, p)
	}
	return t, ponRows.Err()
}

func (q *PGQuerier) billing(ctx context.Context) (*Billing, error) {
	const unpaidWhere = `
		i.remaining_amount > 0
		AND NOT EXISTS (
			SELECT 1 FROM runsnet_customers rc
			WHERE lower(rc.status) = 'terminate' AND rc.cust_id = i.cust_id)`
	b := &Billing{Top: []UnpaidInvoice{}}
	err := q.Pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       coalesce(sum(i.remaining_amount), 0)::float8,
		       (SELECT max(synced_at) FROM runsnet_invoices)
		FROM runsnet_invoices i
		WHERE `+unpaidWhere).Scan(&b.UnpaidCount, &b.UnpaidTotal, &b.SyncedAt)
	if err != nil {
		return nil, err
	}
	rows, err := q.Pool.Query(ctx, `
		SELECT i.cust_name, i.remaining_amount::float8,
		       coalesce(i.due_date, ''), coalesce(i.periode, ''), i.status
		FROM runsnet_invoices i
		WHERE `+unpaidWhere+`
		ORDER BY i.remaining_amount DESC, i.cust_name ASC
		LIMIT 10`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var inv UnpaidInvoice
		if err := rows.Scan(&inv.Name, &inv.Amount, &inv.DueDate,
			&inv.Periode, &inv.Status); err != nil {
			return nil, err
		}
		b.Top = append(b.Top, inv)
	}
	return b, rows.Err()
}

// payment membaca antrean WA + bukti terakhir; kegagalan satu tabel hanya
// mengosongkan field itu (null), bukan seluruh bagian.
func (q *PGQuerier) payment(ctx context.Context, fail func(string, error)) *Payment {
	p := &Payment{}
	var pending, sent int
	err := q.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'pending')::int,
		       count(*) FILTER (WHERE status = 'sent')::int
		FROM wa_outbox`).Scan(&pending, &sent)
	if err != nil {
		fail("antrean WA/payment", err)
	} else {
		p.OutboxPending = &pending
		p.OutboxSent = &sent
	}

	var r Receipt
	err = q.Pool.QueryRow(ctx, `
		SELECT cust_name, amount, paid_at
		FROM wa_receipts
		ORDER BY paid_at DESC
		LIMIT 1`).Scan(&r.Name, &r.Amount, &r.PaidAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Belum ada bukti tercatat: LastReceipt tetap null, bukan error.
	case err != nil:
		fail("bukti lunas terakhir", err)
	default:
		p.LastReceipt = &r
	}
	return p
}
