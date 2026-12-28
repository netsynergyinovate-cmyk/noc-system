package lite

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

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
	// TombstoneNames ternormalisasi (lihat Config.TombstoneNames).
	TombstoneNames []string
	// GenieACSMongoAddr host:port Mongo standby; kosong = belum dipasang.
	GenieACSMongoAddr string
	// DeviceSecret membuka password_enc OLT (DEVICE_SECRET BACKUP).
	DeviceSecret string
}

// tombstoneNamesParam tidak pernah nil supaya <> ALL($1) aman.
func (q *PGQuerier) tombstoneNamesParam() []string {
	if q.TombstoneNames == nil {
		return []string{}
	}
	return q.TombstoneNames
}

// notTombstoneName menyaring nama tombstone env dari kolom nama expr.
func notTombstoneName(expr string) string {
	return `upper(btrim(regexp_replace(` + expr + `, '[^A-Za-z0-9]+', ' ', 'g'))) <> ALL($1)`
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
		WHERE `+tombstoneCustomer+`
		  AND `+notTombstoneName("c.name"), q.tombstoneNamesParam()).Scan(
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
			        AND position(upper(rc.name) IN upper(coalesce(o.description, ''))) > 0)))
		  AND (c.id IS NULL OR `+notTombstoneName("c.name")+`)
		  AND NOT EXISTS (SELECT 1 FROM unnest($1::text[]) t
			WHERE o.customer_id IS NULL
			  AND position(t IN upper(coalesce(o.description, ''))) > 0)`, q.tombstoneNamesParam()).Scan(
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
	if q.GenieACSMongoAddr != "" {
		g, err := readGenieACSMongo(ctx, q.GenieACSMongoAddr)
		if err != nil {
			raw.Notes = append(raw.Notes, "GenieACS Mongo standby tidak terbaca: "+err.Error())
			return &GenieACS{Source: "Mongo standby BACKUP (tidak terbaca)"}, nil
		}
		raw.Notes = append(raw.Notes,
			"GenieACS dibaca dari Mongo standby BACKUP; inform segar tetap masuk ORI, jam inform terakhir apa adanya")
		return g, nil
	}
	var table string
	err := q.Pool.QueryRow(ctx, `
		SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name = ANY($1)
		ORDER BY array_position($1, table_name)
		LIMIT 1`, genieACSTables).Scan(&table)
	if errors.Is(err, pgx.ErrNoRows) {
		raw.Notes = append(raw.Notes,
			"GenieACS belum dipasang di Lite (LITE_GENIEACS_MONGO_ADDR kosong): jumlah device tidak dibaca")
		return &GenieACS{Source: "belum dipasang"}, nil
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

// traffic membaca sampel terakhir tanpa memindai seluruh arsip:
// router lewat LATERAL per baris routers (indeks pkey router_id,
// sampled_at), per PON dibatasi jendela 6 jam terakhir (indeks
// sampled_at). Bentuk DISTINCT ON tanpa jendela terukur 1,3+6,0 detik
// di DB BACKUP 28 Des; bentuk ini <15 ms.
func (q *PGQuerier) traffic(ctx context.Context) (*Traffic, error) {
	t := &Traffic{PerPon: []PonTraffic{}}

	rows, err := q.Pool.Query(ctx, `
		SELECT s.rx_mbps, s.tx_mbps, s.sampled_at
		FROM routers r
		JOIN LATERAL (
			SELECT rx_mbps, tx_mbps, sampled_at
			FROM traffic_samples
			WHERE router_id = r.id
			ORDER BY sampled_at DESC
			LIMIT 1) s ON true`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rx, tx float64
		var at time.Time
		if err := rows.Scan(&rx, &tx, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if t.Router == nil {
			t.Router = &RouterTraffic{SampledAt: at}
		}
		t.Router.RxMbps += rx
		t.Router.TxMbps += tx
		if at.After(t.Router.SampledAt) {
			t.Router.SampledAt = at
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
		WHERE sampled_at > now() - interval '6 hours'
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
	unpaidWhere := `
		i.remaining_amount > 0
		AND ` + notTombstoneName("i.cust_name") + `
		AND NOT EXISTS (
			SELECT 1 FROM runsnet_customers rc
			WHERE lower(rc.status) = 'terminate' AND rc.cust_id = i.cust_id)`
	b := &Billing{Top: []UnpaidInvoice{}}
	err := q.Pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       coalesce(sum(i.remaining_amount), 0)::float8,
		       (SELECT max(synced_at) FROM runsnet_invoices)
		FROM runsnet_invoices i
		WHERE `+unpaidWhere, q.tombstoneNamesParam()).Scan(&b.UnpaidCount, &b.UnpaidTotal, &b.SyncedAt)
	if err != nil {
		return nil, err
	}
	rows, err := q.Pool.Query(ctx, `
		SELECT i.cust_name, i.remaining_amount::float8,
		       coalesce(i.due_date, ''), coalesce(i.periode, ''), i.status
		FROM runsnet_invoices i
		WHERE `+unpaidWhere+`
		ORDER BY i.remaining_amount DESC, i.cust_name ASC
		LIMIT 10`, q.tombstoneNamesParam())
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
		WHERE `+notTombstoneName("cust_name")+`
		ORDER BY paid_at DESC
		LIMIT 1`, q.tombstoneNamesParam()).Scan(&r.Name, &r.Amount, &r.PaidAt)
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

// Customers membaca semua pelanggan non-tombstone untuk lookup per nama
// (puluhan baris; pencocokan nama/typo dilakukan MatchCustomers di Go).
// Terminate RunsNet dan tombstone env tidak pernah masuk daftar, jadi
// pencarian nama mereka = tidak ditemukan.
func (q *PGQuerier) Customers(ctx context.Context) ([]CustomerDetail, error) {
	rows, err := q.Pool.Query(ctx, `
		SELECT c.name, c.is_online, c.billing_status,
		       coalesce(c.isolir_router, false),
		       coalesce(c.address, ''), coalesce(c.odp_name, ''),
		       c.last_updated_at,
		       split_part(c.pppoe_username, '@', 1), c.pppoe_username,
		       coalesce(rc.service_profile, ''), coalesce(rc.ip_address, ''),
		       coalesce(rc.phone, ''),
		       o.pon_index, o.onu_index, o.rx_power::float8, o.tx_power::float8,
		       coalesce(o.status, ''), o.captured_at,
		       (SELECT max(e.occurred_at) FROM customer_connection_events e
		        WHERE e.customer_id = c.id AND e.kind = 'up')
		FROM customers c
		LEFT JOIN runsnet_customers rc
		  ON lower(rc.cust_id) = lower(split_part(c.pppoe_username, '@', 1))
		LEFT JOIN LATERAL (
			SELECT pon_index, onu_index, rx_power, tx_power, status, captured_at
			FROM olt_onus WHERE customer_id = c.id
			ORDER BY captured_at DESC LIMIT 1) o ON true
		WHERE `+tombstoneCustomer+`
		  AND `+notTombstoneName("c.name")+`
		ORDER BY c.name ASC`, q.tombstoneNamesParam())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CustomerDetail{}
	custIDs := []string{}
	for rows.Next() {
		var d CustomerDetail
		var isolirRouter bool
		var custID, phone string
		var lastUp *time.Time
		if err := rows.Scan(&d.Name, &d.Online, &d.BillingStatus, &isolirRouter,
			&d.Address, &d.ODP, &d.UpdatedAt, &custID, &d.PPPoEUsername, &d.Package,
			&d.IPAddress, &phone, &d.Pon, &d.Onu, &d.RxDbm, &d.TxDbm,
			&d.OnuStatus, &d.OnuCapturedAt, &lastUp); err != nil {
			return nil, err
		}
		d.PPPoEActive = d.Online
		if d.Online {
			d.Status = "online"
			d.PPPoESince = lastUp
		} else {
			d.Status = "offline"
		}
		d.IsolirRouter = isolirRouter
		d.Isolir = d.BillingStatus == "isolir" || isolirRouter
		d.PhoneTail = phoneTail(phone)
		d.Unpaid = []UnpaidInvoice{}
		out = append(out, d)
		custIDs = append(custIDs, custID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byCust := map[string]int{}
	for i, id := range custIDs {
		byCust[id] = i
	}

	invRows, err := q.Pool.Query(ctx, `
		SELECT cust_id, cust_name, remaining_amount::float8,
		       coalesce(due_date, ''), coalesce(periode, ''), status
		FROM runsnet_invoices
		WHERE remaining_amount > 0
		ORDER BY remaining_amount DESC`)
	if err != nil {
		return nil, err
	}
	defer invRows.Close()
	for invRows.Next() {
		var custID string
		var inv UnpaidInvoice
		if err := invRows.Scan(&custID, &inv.Name, &inv.Amount,
			&inv.DueDate, &inv.Periode, &inv.Status); err != nil {
			return nil, err
		}
		if i, ok := byCust[custID]; ok {
			out[i].Unpaid = append(out[i].Unpaid, inv)
			out[i].UnpaidTotal += inv.Amount
		}
	}
	if err := invRows.Err(); err != nil {
		return nil, err
	}

	// Payment terakhir: bukti lunas WA per cust_id; pelanggan tanpa bukti
	// WA memakai pembayaran RunsNet terakhir bila tanggalnya terbaca.
	recRows, err := q.Pool.Query(ctx, `
		SELECT DISTINCT ON (cust_id) cust_id, cust_name, amount, paid_at
		FROM wa_receipts
		WHERE cust_id IS NOT NULL AND cust_id <> ''
		ORDER BY cust_id, paid_at DESC`)
	if err != nil {
		return nil, err
	}
	defer recRows.Close()
	for recRows.Next() {
		var custID string
		var r Receipt
		if err := recRows.Scan(&custID, &r.Name, &r.Amount, &r.PaidAt); err != nil {
			return nil, err
		}
		if i, ok := byCust[custID]; ok {
			receipt := r
			out[i].LastPayment = &receipt
		}
	}
	if err := recRows.Err(); err != nil {
		return nil, err
	}

	payRows, err := q.Pool.Query(ctx, `
		SELECT DISTINCT ON (cust_id) cust_id, cust_name,
		       amount::float8, coalesce(pay_date, '')
		FROM runsnet_payments
		ORDER BY cust_id, pay_date DESC NULLS LAST`)
	if err != nil {
		return nil, err
	}
	defer payRows.Close()
	for payRows.Next() {
		var custID, payDate string
		var r Receipt
		var amount float64
		if err := payRows.Scan(&custID, &r.Name, &amount, &payDate); err != nil {
			return nil, err
		}
		i, ok := byCust[custID]
		if !ok || out[i].LastPayment != nil {
			continue
		}
		for _, layout := range []string{"2006-01-02", time.RFC3339, "02-01-2006", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, payDate); err == nil {
				r.Amount = int64(amount)
				r.PaidAt = t
				receipt := r
				out[i].LastPayment = &receipt
				break
			}
		}
	}
	if err := payRows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// TombstoneNames mengembalikan nama Terminate RunsNet + tombstone env,
// ternormalisasi, untuk penjaga lookup nama persis.
func (q *PGQuerier) TombstoneNameList(ctx context.Context) ([]string, error) {
	rows, err := q.Pool.Query(ctx, `
		SELECT name FROM runsnet_customers WHERE lower(status) = 'terminate'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := append([]string{}, q.TombstoneNames...)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, NormalizeName(name))
	}
	return out, rows.Err()
}
