package store

import (
	"context"
	"math"
	"sort"
	"time"
)

// Arsip Trafik PON rollup 1 menit (ACC pengguna 28 Des 2026).
// Live per detik tetap di memori; arsip hanya bucket 1 menit dari
// delta counter MikroTik (bukan rata-rata laju), upsert aditif:
// ±8.640 baris/hari untuk 6 PON, bukan ±259.200 baris/hari sampel
// 2 detik. Satu penulis: collector traffic-vlans Go (flag
// GO_TRAFFIC_VLANS); telemetry tidak lagi menulis sampel arsip.
// Migrasi drizzle 0063 membuat tabel yang sama; ensure di sini
// idempoten terhadap urutan deploy mana pun. Retensi rollup 90 hari;
// tabel vlan_traffic_samples lama tidak dihapus.

const vlanRollupRetention = 90 * 24 * time.Hour

var vlanRollupSchemaSQL = []string{
	`CREATE TABLE IF NOT EXISTS vlan_traffic_rollup_1m (
		bucket_start timestamp with time zone NOT NULL,
		vlan_name text NOT NULL,
		pon_index integer NOT NULL,
		dl_bytes bigint NOT NULL DEFAULT 0,
		ul_bytes bigint NOT NULL DEFAULT 0,
		dl_peak_mbps double precision NOT NULL DEFAULT 0,
		ul_peak_mbps double precision NOT NULL DEFAULT 0,
		sample_count integer NOT NULL DEFAULT 0,
		covered_seconds double precision NOT NULL DEFAULT 0,
		PRIMARY KEY (bucket_start, vlan_name)
	)`,
	`CREATE INDEX IF NOT EXISTS vlan_traffic_rollup_1m_vlan_bucket_idx
		ON vlan_traffic_rollup_1m (vlan_name, bucket_start DESC)`,
}

// vlanRollupDelta satu delta counter valid yang masuk bucket menit
// berjalan. dl = tx interface (ke pelanggan), ul = rx interface.
type vlanRollupDelta struct {
	vlan       string
	pon        int
	dlBytes    int64
	ulBytes    int64
	dlPeakMbps float64
	ulPeakMbps float64
	coveredSec float64
}

// vlanArchiveStats ringkasan arsip satu PON untuk satu rentang.
type vlanArchiveStats struct {
	coveragePct float64
	gapMinutes  float64
	volumeBytes float64
	peakDl      float64
	peakUl      float64
	avgDl       float64
	avgUl       float64
	hasData     bool
}

func vlanBucketStart(t time.Time) time.Time {
	return t.UTC().Truncate(time.Minute)
}

// counterDeltaBytes mengubah delta counter jadi byte arsip. Reset
// counter (curr < prev) atau selang tidak valid = tidak ok, delta
// dibuang jujur (celah), bukan diestimasi.
func counterDeltaBytes(prevRx, prevTx, currRx, currTx, deltaSec float64) (dlBytes, ulBytes int64, ok bool) {
	if deltaSec < 0.4 || deltaSec > 30 {
		return 0, 0, false
	}
	if currTx < prevTx || currRx < prevRx {
		return 0, 0, false
	}
	return int64(currTx - prevTx), int64(currRx - prevRx), true
}

// archiveGapMinutes celah terpanjang (menit) di antara titik arsip
// pada resolusi step: jarak antar titik berurutan dikurangi satu
// step, plus tepi awal/akhir rentang. Titik kosong tidak disambung.
func archiveGapMinutes(points []vlanPoint, fromSec, toSec, stepSec int64) float64 {
	if stepSec <= 0 {
		return 0
	}
	if len(points) == 0 {
		return float64(toSec-fromSec) / 60
	}
	ts := make([]int64, len(points))
	for i, p := range points {
		ts[i] = int64(p.ts)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	longest := ts[0] - fromSec
	for i := 1; i < len(ts); i++ {
		if gap := ts[i] - ts[i-1] - stepSec; gap > longest {
			longest = gap
		}
	}
	if tail := toSec - ts[len(ts)-1] - stepSec; tail > longest {
		longest = tail
	}
	if longest < 0 {
		longest = 0
	}
	return round1(float64(longest) / 60)
}

// ensureVlanRollup sekali per proses: buat tabel, backfill bucket
// lama dari vlan_traffic_samples, purge rollup >90 hari. Error
// ditelan pemanggil (arsip gagal tidak boleh menjatuhkan live);
// dicoba lagi proses berikutnya.
func (s *PetaReadStore) ensureVlanRollup(ctx context.Context) {
	s.vlan.rollupOnce.Do(func() {
		for _, q := range vlanRollupSchemaSQL {
			if _, err := s.pool.Exec(ctx, q); err != nil {
				return
			}
		}
		_, _ = s.pool.Exec(ctx, vlanRollupBackfillSQL, vlanBucketStart(s.now()))
		_, _ = s.pool.Exec(ctx,
			`DELETE FROM vlan_traffic_rollup_1m WHERE bucket_start < $1`,
			s.now().Add(-vlanRollupRetention).UTC())
	})
}

// Backfill idempoten: bucket yang sudah ada di rollup tidak disentuh
// (ON CONFLICT DO NOTHING), jadi aman diulang dan tidak dobel.
// Hanya sampel dengan counter nyata (rx/tx > 0 dua sisi); sampel
// telemetry lama ber-counter 0 dibuang dari hitungan byte. Delta
// masuk bucket menit sampel sesudahnya; selang >30 detik atau reset
// counter dibuang. Bucket menit berjalan tidak di-backfill (milik
// penulis live).
const vlanRollupBackfillSQL = `
WITH ordered AS (
	SELECT vlan_name, pon_index, sampled_at, download_mbps, upload_mbps,
		rx_bytes, tx_bytes,
		lag(rx_bytes) OVER w AS prev_rx,
		lag(tx_bytes) OVER w AS prev_tx,
		lag(sampled_at) OVER w AS prev_at
	FROM vlan_traffic_samples
	WHERE rx_bytes > 0 AND tx_bytes > 0
		AND download_mbps <= 600 AND upload_mbps <= 150
	WINDOW w AS (PARTITION BY vlan_name ORDER BY sampled_at)
), deltas AS (
	SELECT vlan_name, pon_index,
		date_bin('1 minute', sampled_at, timestamptz 'epoch') AS bucket_start,
		(tx_bytes - prev_tx) AS dl_bytes,
		(rx_bytes - prev_rx) AS ul_bytes,
		download_mbps, upload_mbps,
		extract(epoch FROM sampled_at - prev_at) AS dt
	FROM ordered
	WHERE prev_at IS NOT NULL
		AND tx_bytes >= prev_tx AND rx_bytes >= prev_rx
		AND extract(epoch FROM sampled_at - prev_at) BETWEEN 0.4 AND 30
)
INSERT INTO vlan_traffic_rollup_1m
	(bucket_start, vlan_name, pon_index, dl_bytes, ul_bytes,
	 dl_peak_mbps, ul_peak_mbps, sample_count, covered_seconds)
SELECT bucket_start, vlan_name, max(pon_index),
	sum(dl_bytes), sum(ul_bytes),
	max(download_mbps), max(upload_mbps),
	count(*)::integer, sum(dt)
FROM deltas
WHERE bucket_start < $1
GROUP BY bucket_start, vlan_name
ON CONFLICT (bucket_start, vlan_name) DO NOTHING`

// upsertVlanRollup menulis delta tick ini ke bucket menit berjalan,
// aditif. Prev-cache bersama di bawah mutex yang sama membagi delta
// antar tick/GET, jadi tiap byte terhitung tepat sekali.
func (s *PetaReadStore) upsertVlanRollup(ctx context.Context, now time.Time, deltas []vlanRollupDelta) {
	if len(deltas) == 0 {
		return
	}
	s.ensureVlanRollup(ctx)
	bucket := vlanBucketStart(now)
	for _, d := range deltas {
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO vlan_traffic_rollup_1m
				(bucket_start, vlan_name, pon_index, dl_bytes, ul_bytes,
				 dl_peak_mbps, ul_peak_mbps, sample_count, covered_seconds)
			VALUES ($1,$2,$3,$4,$5,$6,$7,1,$8)
			ON CONFLICT (bucket_start, vlan_name) DO UPDATE SET
				dl_bytes = vlan_traffic_rollup_1m.dl_bytes + EXCLUDED.dl_bytes,
				ul_bytes = vlan_traffic_rollup_1m.ul_bytes + EXCLUDED.ul_bytes,
				dl_peak_mbps = GREATEST(vlan_traffic_rollup_1m.dl_peak_mbps, EXCLUDED.dl_peak_mbps),
				ul_peak_mbps = GREATEST(vlan_traffic_rollup_1m.ul_peak_mbps, EXCLUDED.ul_peak_mbps),
				sample_count = vlan_traffic_rollup_1m.sample_count + 1,
				covered_seconds = vlan_traffic_rollup_1m.covered_seconds + EXCLUDED.covered_seconds`,
			bucket, d.vlan, d.pon, d.dlBytes, d.ulBytes,
			d.dlPeakMbps, d.ulPeakMbps, d.coveredSec)
	}
}

// historicalVlanArchive membaca arsip dari rollup 1 menit, diagregasi
// ke step rentang. Laju titik = byte ÷ durasi tercakup dalam bucket
// step; puncak dari peak bucket; rata-rata rentang = total byte ÷
// total durasi tercakup; cakupan = durasi tercakup (maks 60 dtk per
// bucket menit) ÷ panjang rentang. Rollup kosong/gagal = map kosong,
// pemanggil jatuh ke query sampel lama.
func (s *PetaReadStore) historicalVlanArchive(ctx context.Context, rangeID string, nowSec int64) (map[string][]vlanPoint, map[string]vlanArchiveStats) {
	spec := vlanRangeSpecs[rangeID]
	rangeSec := int64(spec[0])
	step := int64(spec[1])
	fromSec := nowSec - rangeSec
	s.ensureVlanRollup(ctx)
	rows, err := s.pool.Query(ctx, `
		SELECT vlan_name,
			(floor(extract(epoch FROM bucket_start))::bigint / $3::bigint)
				* $3::bigint AS bucket,
			sum(dl_bytes), sum(ul_bytes),
			max(dl_peak_mbps), max(ul_peak_mbps),
			sum(least(covered_seconds, 60))
		FROM vlan_traffic_rollup_1m
		WHERE bucket_start >= $1 AND bucket_start <= $2
		GROUP BY vlan_name, bucket
		ORDER BY bucket ASC`,
		time.Unix(fromSec, 0).UTC(), time.Unix(nowSec, 0).UTC(), step)
	if err != nil {
		return map[string][]vlanPoint{}, map[string]vlanArchiveStats{}
	}
	defer rows.Close()
	series := map[string][]vlanPoint{}
	stats := map[string]vlanArchiveStats{}
	type acc struct {
		dlBytes, ulBytes int64
		covered          float64
		peakDl, peakUl   float64
	}
	accs := map[string]*acc{}
	for rows.Next() {
		var vlan string
		var bucket, dlB, ulB int64
		var peakDl, peakUl, covered float64
		if err := rows.Scan(&vlan, &bucket, &dlB, &ulB, &peakDl, &peakUl, &covered); err != nil {
			return map[string][]vlanPoint{}, map[string]vlanArchiveStats{}
		}
		if covered <= 0 {
			continue
		}
		series[vlan] = append(series[vlan], vlanPoint{
			ts: float64(bucket),
			dl: round1(float64(dlB) * 8 / (covered * 1e6)),
			ul: round1(float64(ulB) * 8 / (covered * 1e6)),
		})
		a := accs[vlan]
		if a == nil {
			a = &acc{}
			accs[vlan] = a
		}
		a.dlBytes += dlB
		a.ulBytes += ulB
		a.covered += covered
		a.peakDl = math.Max(a.peakDl, peakDl)
		a.peakUl = math.Max(a.peakUl, peakUl)
	}
	if rows.Err() != nil {
		return map[string][]vlanPoint{}, map[string]vlanArchiveStats{}
	}
	for vlan, a := range accs {
		st := vlanArchiveStats{hasData: true}
		st.volumeBytes = float64(a.dlBytes + a.ulBytes)
		st.peakDl = round1(a.peakDl)
		st.peakUl = round1(a.peakUl)
		if a.covered > 0 {
			st.avgDl = round1(float64(a.dlBytes) * 8 / (a.covered * 1e6))
			st.avgUl = round1(float64(a.ulBytes) * 8 / (a.covered * 1e6))
		}
		st.coveragePct = round1(math.Min(100, a.covered/float64(rangeSec)*100))
		st.gapMinutes = archiveGapMinutes(series[vlan], fromSec, nowSec, step)
		stats[vlan] = st
	}
	return series, stats
}
