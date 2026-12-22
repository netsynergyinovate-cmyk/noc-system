package netflow

import (
	"context"
	"sync"
	"time"
)

// Rollup harian Situs: netflow_samples mentah retensinya 48 jam
// (NETFLOW_RETENTION_DAYS=2 di produksi, jangan diubah), tetapi
// filter Situs 7 hari harus tetap berfungsi. Menyimpan mentah 7 hari
// = ±3,4 juta baris/hari (±0,94 GB/hari heap+index, terukur backup
// 22 Des 2026: 4,85 juta baris/42,5 jam = 1.638 MB) sehingga 7 hari
// mendekati 9 GB apalagi dengan index penutup lama
// netflow_sites_cover_idx (8 kolom + INCLUDE 4 kolom).
//
// Jalan ramping: agregat per hari per pelanggan x IP lawan x port x
// protokol x arah ke netflow_site_daily (±740 ribu grup/hari
// terukur, tipe ramping inet/smallint, satu PK saja). 7 hari
// ±5,2 juta baris rollup, jauh di bawah mentah 7 hari. Query Situs
// rentang 7d/30d membaca rollup hari-hari selesai + mentah hari ini;
// rentang <=24 jam tetap mentah persis seperti sebelumnya.
//
// Refresh dikerjakan Aggregator.purge (tiap jam + saat start) SEBELUM
// penghapusan mentah, di goroutine supaya flush bucket tidak tertahan
// grouping ±48 jam. Hari yang di-refresh hanya hari selesai yang
// masih ada mentahnya; rollup disimpan 8 hari.

const siteDailyDDL = `CREATE TABLE IF NOT EXISTS netflow_site_daily (
	bucket_day date NOT NULL,
	customer_id uuid,
	router_id uuid,
	direction text NOT NULL,
	peer_ip inet NOT NULL,
	peer_port integer NOT NULL,
	protocol text NOT NULL,
	client_ip inet,
	bytes bigint NOT NULL,
	packets bigint NOT NULL,
	flows bigint NOT NULL,
	last_seen timestamptz NOT NULL,
	PRIMARY KEY (bucket_day, customer_id, router_id, direction, peer_ip, peer_port, protocol)
)`

var siteDailyMu sync.Mutex

// refreshSiteDaily mengagregat ulang hari-hari selesai yang mentahnya
// masih ada (48 jam terakhir) lalu membuang rollup lebih tua 8 hari.
// Idempoten: hari yang sama dihapus lalu diisi ulang dari mentah,
// jadi snapshot bucket berjalan tidak menggandakan angka.
func refreshSiteDaily(ctx context.Context, ex peerDomainExecer, now time.Time) error {
	if !siteDailyMu.TryLock() {
		return nil // refresh sebelumnya masih jalan
	}
	defer siteDailyMu.Unlock()
	if _, err := ex.Exec(ctx, siteDailyDDL); err != nil {
		return err
	}
	today := now.UTC().Truncate(24 * time.Hour)
	fromDay := today.Add(-24 * time.Hour) // kemarin saja: mentah 48 jam masih utuh; hari lebih lama sudah terpotong retensi, jangan ditimpa parsial
	if _, err := ex.Exec(ctx, `DELETE FROM netflow_site_daily
		WHERE bucket_day >= $1::date AND bucket_day < $2::date`, fromDay, today); err != nil {
		return err
	}
	if _, err := ex.Exec(ctx, `INSERT INTO netflow_site_daily
		(bucket_day, customer_id, router_id, direction, peer_ip, peer_port, protocol, client_ip, bytes, packets, flows, last_seen)
		SELECT (captured_at AT TIME ZONE 'UTC')::date, customer_id, router_id, direction,
			(CASE WHEN direction = 'down' THEN src_ip ELSE dst_ip END)::inet,
			CASE WHEN direction = 'down' THEN src_port ELSE dst_port END,
			protocol,
			MAX(CASE WHEN direction = 'down' THEN dst_ip ELSE src_ip END)::inet,
			SUM(bytes), SUM(packets), SUM(flows), MAX(captured_at)
		FROM netflow_samples
		WHERE captured_at >= $1 AND captured_at < $2 AND direction IN ('up', 'down')
		GROUP BY 1, 2, 3, 4, 5, 6, 7`, fromDay, today); err != nil {
		return err
	}
	_, err := ex.Exec(ctx, `DELETE FROM netflow_site_daily WHERE bucket_day < $1::date`,
		today.Add(-8*24*time.Hour))
	return err
}
