package store

import (
	"context"
	"testing"
	"time"
)

// Rollup 1 menit: bucket, delta counter/reset, celah arsip, dan
// spesifikasi rentang (12h/3d tidak jatuh ke live).
func TestVlanRollupBucketDanDelta(t *testing.T) {
	at := time.Date(2026, 12, 28, 8, 9, 43, 0, time.FixedZone("WIB", 7*3600))
	if got := vlanBucketStart(at); got.Hour() != 1 || got.Minute() != 9 || got.Second() != 0 {
		t.Fatalf("bucket = %v, mau 01.09 UTC", got)
	}
	// dl = delta tx, ul = delta rx.
	dl, ul, ok := counterDeltaBytes(1000, 5000, 3000, 15000, 2)
	if !ok || dl != 10000 || ul != 2000 {
		t.Fatalf("delta = %d/%d ok=%v", dl, ul, ok)
	}
	if _, _, ok := counterDeltaBytes(1000, 5000, 10, 20, 2); ok {
		t.Fatal("reset counter harus dibuang")
	}
	if _, _, ok := counterDeltaBytes(1000, 5000, 3000, 15000, 60); ok {
		t.Fatal("selang >30 detik harus dibuang")
	}
	if _, _, ok := counterDeltaBytes(1000, 5000, 3000, 15000, 0.1); ok {
		t.Fatal("selang <0,4 detik harus dibuang")
	}
}

func TestVlanArchiveGap(t *testing.T) {
	// Rentang 1 jam step 60: titik menit 0..9, celah, titik 30..59.
	// Celah terpanjang = menit 10..29 = 20 menit.
	var points []vlanPoint
	for m := 0; m < 10; m++ {
		points = append(points, vlanPoint{ts: float64(m * 60)})
	}
	for m := 30; m < 60; m++ {
		points = append(points, vlanPoint{ts: float64(m * 60)})
	}
	if got := archiveGapMinutes(points, 0, 3600, 60); got != 20 {
		t.Fatalf("gap = %v, mau 20", got)
	}
	if got := archiveGapMinutes(nil, 0, 3600, 60); got != 60 {
		t.Fatalf("gap kosong = %v, mau 60", got)
	}
	full := make([]vlanPoint, 60)
	for m := range full {
		full[m] = vlanPoint{ts: float64(m * 60)}
	}
	if got := archiveGapMinutes(full, 0, 3600, 60); got != 0 {
		t.Fatalf("gap penuh = %v, mau 0", got)
	}
}

func TestVlanRangeSpecsRollup(t *testing.T) {
	want := map[string][2]float64{
		"1h": {3600, 60}, "6h": {21600, 300}, "12h": {43200, 300},
		"24h": {86400, 300}, "3d": {259200, 900}, "7d": {604800, 1800},
	}
	for id, spec := range want {
		if vlanRangeSpecs[id] != spec {
			t.Fatalf("spec %s = %v, mau %v", id, vlanRangeSpecs[id], spec)
		}
	}
}

// PG sungguhan: upsert aditif satu bucket, backfill idempoten dari
// sampel lama (counter 0 telemetry dibuang), query arsip + statistik.
// Dilewati tanpa TEST_DATABASE_URL.
func TestVlanRollupPG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	s := NewPetaReadStore(pool, nil)
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	vlan := "vlan1101"
	bucket := vlanBucketStart(now)
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM vlan_traffic_rollup_1m WHERE vlan_name=$1 AND bucket_start >= $2`,
			vlan, now.Add(-2*time.Hour))
		_, _ = pool.Exec(ctx, `DELETE FROM vlan_traffic_samples WHERE vlan_name=$1 AND sampled_at >= $2`,
			vlan, now.Add(-2*time.Hour))
	}()

	// Sampel lama 30 menit lalu: dua sampel counter nyata + satu
	// sampel telemetry counter 0 yang tidak boleh masuk byte.
	base := vlanBucketStart(now.Add(-30 * time.Minute))
	for _, row := range []struct {
		at     time.Time
		dl, ul float64
		rx, tx int64
	}{
		{base, 10, 1, 1_000_000, 10_000_000},
		{base.Add(10 * time.Second), 12, 1.2, 1_100_000, 11_000_000},
		{base.Add(20 * time.Second), 12, 1.2, 0, 0},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO vlan_traffic_samples
			(vlan_name, vlan_id, pon_index, sampled_at, download_mbps, upload_mbps, rx_bytes, tx_bytes)
			VALUES ($1,1101,1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			vlan, row.at, row.dl, row.ul, row.rx, row.tx); err != nil {
			t.Fatal(err)
		}
	}
	s.ensureVlanRollup(ctx)
	var dlBytes, ulBytes int64
	var peak float64
	err := pool.QueryRow(ctx, `SELECT dl_bytes, ul_bytes, dl_peak_mbps
		FROM vlan_traffic_rollup_1m WHERE vlan_name=$1 AND bucket_start=$2`,
		vlan, base).Scan(&dlBytes, &ulBytes, &peak)
	if err != nil {
		t.Fatalf("bucket backfill: %v", err)
	}
	if dlBytes != 1_000_000 || ulBytes != 100_000 || peak != 12 {
		t.Fatalf("backfill dl=%d ul=%d peak=%v", dlBytes, ulBytes, peak)
	}
	// Idempoten: backfill ulang tidak menggandakan.
	if _, err := pool.Exec(ctx, vlanRollupBackfillSQL, bucket); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT dl_bytes FROM vlan_traffic_rollup_1m
		WHERE vlan_name=$1 AND bucket_start=$2`, vlan, base).Scan(&dlBytes); err != nil || dlBytes != 1_000_000 {
		t.Fatalf("backfill ulang dl=%d err=%v", dlBytes, err)
	}

	// Upsert aditif bucket berjalan: dua tick satu bucket.
	s.upsertVlanRollup(ctx, now, []vlanRollupDelta{
		{vlan: vlan, pon: 1, dlBytes: 600_000, ulBytes: 60_000, dlPeakMbps: 20, ulPeakMbps: 2, coveredSec: 2},
	})
	s.upsertVlanRollup(ctx, now, []vlanRollupDelta{
		{vlan: vlan, pon: 1, dlBytes: 400_000, ulBytes: 40_000, dlPeakMbps: 18, ulPeakMbps: 3, coveredSec: 2},
	})
	var samples int
	var covered float64
	if err := pool.QueryRow(ctx, `SELECT dl_bytes, sample_count, covered_seconds, dl_peak_mbps
		FROM vlan_traffic_rollup_1m WHERE vlan_name=$1 AND bucket_start=$2`,
		vlan, bucket).Scan(&dlBytes, &samples, &covered, &peak); err != nil {
		t.Fatal(err)
	}
	if dlBytes != 1_000_000 || samples != 2 || covered != 4 || peak != 20 {
		t.Fatalf("upsert dl=%d samples=%d covered=%v peak=%v", dlBytes, samples, covered, peak)
	}

	// Query arsip 1 jam: statistik ada, volume = dl+ul dua bucket.
	series, stats := s.historicalVlanArchive(ctx, "1h", now.Unix())
	st, ok := stats[vlan]
	if !ok || !st.hasData || len(series[vlan]) == 0 {
		t.Fatalf("arsip kosong: %+v", stats)
	}
	if st.volumeBytes != 2_200_000 {
		t.Fatalf("volume = %v, mau 2200000", st.volumeBytes)
	}
	if st.coveragePct <= 0 || st.coveragePct > 100 || st.gapMinutes < 0 {
		t.Fatalf("coverage/gap = %v/%v", st.coveragePct, st.gapMinutes)
	}
}
