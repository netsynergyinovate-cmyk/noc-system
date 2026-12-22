package netflow

import (
	"context"
	"log/slog"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// CustomerIndex memetakan IP sesi PPPoE ke pelanggan per router (diisi dari
// polling /ppp/active).
type CustomerIndex interface {
	Lookup(routerID string, ip netip.Addr) (customerID string, ok bool)
}

// Execer adalah bagian pgxpool.Pool yang dipakai penyimpan; di tes diganti tiruan.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const (
	// BucketSize: lebar bucket agregat; sama dengan arsip trafik pelanggan.
	BucketSize = 5 * time.Minute
	// Semua lawan per pelanggan per arah per bucket disimpan apa adanya.
	// Batas lama Top 10 + satu baris gabungan 0.0.0.0/"lainnya" membuang
	// IP/port lawan kecil, sehingga tab Situs/Aplikasi tidak pernah bisa
	// merinci "Lainnya" per domain/IP dan kategori lawan kecil hilang.
	// Baris 0.0.0.0 lama tetap terbaca sebagai sisa tak-terinci (jujur).
)

type flowKey struct {
	bucket     int64
	routerID   string
	customerID string
	direction  string
	peer       netip.Addr
	port       uint16
	proto      uint8
}

type flowAcc struct {
	customerIP     netip.Addr
	bytes, packets uint64
	flows          uint32
}

// Aggregator menjumlahkan flow per pelanggan per bucket 5 menit dan
// menyimpan bucket yang sudah lewat ke netflow_samples.
// shortcut: bucket memakai waktu terima, bukan waktu flow; router perlu
// active-flow-timeout pendek (mis. 1m) supaya flow panjang tidak menumpuk
// di satu bucket.
// dedupKey: identitas satu flow persis. MikroTik dengan traffic-flow
// interfaces=all mengekspor flow yang sama sekali per interface yang
// dilewati paket (PPPoE, VLAN PON, uplink) dengan counter dan waktu
// First/Last yang sama; tanpa dedup volume terhitung 2-3x counter
// interface. Salinan berikutnya dalam jendela singkat dibuang.
type dedupKey struct {
	routerID string
	src, dst netip.Addr
	sport    uint16
	dport    uint16
	proto    uint8
	bytes    uint64
	packets  uint64
	first    uint32
	last     uint32
}

// reverseKey memetakan flow download ingress uplink (dst = IP publik NAT
// router, dstPort = port NAT) kembali ke pelanggan dari flow upload yang
// sama: MikroTik traffic-flow hanya mengekspor paket ingress dan NAT
// masquerade menyembunyikan IP pelanggan pada arah download, jadi tanpa
// peta terbalik ini download tidak pernah terpetakan (timpang vs counter
// interface). Kunci: lawan + port lawan + protokol + port asal pelanggan
// (masquerade mempertahankan port bila bebas).
type reverseKey struct {
	routerID string
	peer     netip.Addr
	peerPort uint16
	proto    uint8
	custPort uint16
}

type reverseEntry struct {
	customerID string
	customerIP netip.Addr
	at         int64
}

type Aggregator struct {
	index     CustomerIndex
	db        Execer
	logger    *slog.Logger
	retention time.Duration
	seen      map[dedupKey]int64 // dedupKey -> unix terima pertama
	deduped   atomic.Uint64
	reverse   map[reverseKey]reverseEntry
	downMapped atomic.Uint64
	now       func() time.Time

	mu        sync.Mutex
	acc       map[flowKey]*flowAcc
	unmatched atomic.Uint64
}

func NewAggregator(index CustomerIndex, db Execer, retention time.Duration, logger *slog.Logger) *Aggregator {
	return &Aggregator{index: index, db: db, logger: logger, retention: retention, now: time.Now, acc: map[flowKey]*flowAcc{}, seen: map[dedupKey]int64{}, reverse: map[reverseKey]reverseEntry{}}
}

// Unmatched: flow yang tidak menyentuh IP pelanggan mana pun (dibuang).
func (a *Aggregator) Unmatched() uint64 { return a.unmatched.Load() }

// DownMapped: flow download yang terpetakan lewat peta terbalik NAT.
func (a *Aggregator) DownMapped() uint64 { return a.downMapped.Load() }

// HandleFlows memenuhi FlowSink.
func (a *Aggregator) HandleFlows(_ context.Context, records []Record) error {
	bucket := a.now().UTC().Truncate(BucketSize).Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.seen) > 100_000 {
		cutoff := a.now().Unix() - 180
		for k, at := range a.seen {
			if at < cutoff {
				delete(a.seen, k)
			}
		}
	}
	for _, r := range records {
		src, okSrc := netip.AddrFromSlice(r.SrcAddr.To4())
		dst, okDst := netip.AddrFromSlice(r.DstAddr.To4())
		if !okSrc || !okDst {
			continue
		}
		dk := dedupKey{r.RouterID, src, dst, r.SrcPort, r.DstPort, r.Proto, r.Bytes, r.Pkts, r.First, r.Last}
		if at, dup := a.seen[dk]; dup && a.now().Unix()-at < 180 {
			a.deduped.Add(1)
			continue
		}
		a.seen[dk] = a.now().Unix()
		key := flowKey{bucket: bucket, routerID: r.RouterID, proto: r.Proto}
		var customerIP netip.Addr
		if id, ok := a.index.Lookup(r.RouterID, src); ok {
			key.customerID, key.direction, key.peer, key.port, customerIP = id, "up", dst, r.DstPort, src
			if len(a.reverse) > 200_000 {
				cutoff := a.now().Unix() - 600
				for k, e := range a.reverse {
					if e.at < cutoff {
						delete(a.reverse, k)
					}
				}
			}
			a.reverse[reverseKey{r.RouterID, dst, r.DstPort, r.Proto, r.SrcPort}] =
				reverseEntry{customerID: id, customerIP: src, at: a.now().Unix()}
		} else if id, ok := a.index.Lookup(r.RouterID, dst); ok {
			key.customerID, key.direction, key.peer, key.port, customerIP = id, "down", src, r.SrcPort, dst
		} else if e, ok := a.reverse[reverseKey{r.RouterID, src, r.SrcPort, r.Proto, r.DstPort}]; ok &&
			a.now().Unix()-e.at < 600 && !dst.IsPrivate() {
			// Download ingress uplink: dst IP publik NAT router.
			key.customerID, key.direction, key.peer, key.port, customerIP = e.customerID, "down", src, r.SrcPort, e.customerIP
			a.downMapped.Add(1)
		} else {
			a.unmatched.Add(1)
			continue
		}
		acc := a.acc[key]
		if acc == nil {
			acc = &flowAcc{}
			a.acc[key] = acc
		}
		acc.customerIP = customerIP
		acc.bytes += uint64(r.Bytes)
		acc.packets += uint64(r.Pkts)
		acc.flows++
	}
	return nil
}

// Row adalah satu baris netflow_samples hasil agregasi.
type Row struct {
	Bucket     time.Time
	RouterID   string
	CustomerID string
	Direction  string
	SrcIP      string
	DstIP      string
	Port       uint16
	Proto      string
	Bytes      uint64
	Packets    uint64
	Flows      uint32
}

func protoName(p uint8) string {
	switch p {
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	case 1:
		return "ICMP"
	}
	return strconv.Itoa(int(p))
}

// takeCompleted mengeluarkan bucket yang sudah selesai menjadi baris:
// semua lawan per pelanggan per arah, tanpa pemotongan Top-N.
func (a *Aggregator) takeCompleted(before int64) []Row {
	a.mu.Lock()
	type group struct {
		bucket                          int64
		routerID, customerID, direction string
	}
	type item struct {
		key flowKey
		acc *flowAcc
	}
	groups := map[group][]item{}
	for k, v := range a.acc {
		if k.bucket >= before {
			continue
		}
		g := group{k.bucket, k.routerID, k.customerID, k.direction}
		groups[g] = append(groups[g], item{k, v})
		delete(a.acc, k)
	}
	a.mu.Unlock()

	var rows []Row
	for g, items := range groups {
		sort.Slice(items, func(i, j int) bool { return items[i].acc.bytes > items[j].acc.bytes })
		for _, it := range items {
			rows = append(rows, makeRow(g.bucket, g.routerID, g.customerID, g.direction, it.key.peer.String(), it.key.port, protoName(it.key.proto), it.acc))
		}
	}
	return rows
}

func makeRow(bucket int64, routerID, customerID, dir, peer string, port uint16, proto string, acc *flowAcc) Row {
	row := Row{
		Bucket: time.Unix(bucket, 0).UTC(), RouterID: routerID, CustomerID: customerID, Direction: dir,
		Port: port, Proto: proto, Bytes: acc.bytes, Packets: acc.packets, Flows: acc.flows,
	}
	if dir == "up" {
		row.SrcIP, row.DstIP = acc.customerIP.String(), peer
	} else {
		row.SrcIP, row.DstIP = peer, acc.customerIP.String()
	}
	return row
}

// snapshotBucket: baris bucket berjalan tanpa mengosongkan akumulator,
// supaya panel rentang 1 Jam terisi sejak bucket mulai (bukan menunggu
// bucket 5 menit selesai + flush semenit) dan angka sekarang bergerak.
func (a *Aggregator) snapshotBucket(bucket int64) []Row {
	a.mu.Lock()
	type group struct{ routerID, customerID, direction string }
	type item struct {
		key flowKey
		acc flowAcc
	}
	groups := map[group][]item{}
	for k, v := range a.acc {
		if k.bucket != bucket {
			continue
		}
		g := group{k.routerID, k.customerID, k.direction}
		groups[g] = append(groups[g], item{k, *v})
	}
	a.mu.Unlock()
	var rows []Row
	for g, items := range groups {
		sort.Slice(items, func(i, j int) bool { return items[i].acc.bytes > items[j].acc.bytes })
		for _, it := range items {
			acc := it.acc
			rows = append(rows, makeRow(bucket, g.routerID, g.customerID, g.direction, it.key.peer.String(), it.key.port, protoName(it.key.proto), &acc))
		}
	}
	return rows
}

// Port lawan disimpan di kolom sesuai arah: down = src_port (lawan di
// asal), up = dst_port (lawan di tujuan). Sebelumnya selalu dst_port dan
// src_port 0, sehingga port lawan arah download terbaca 0 di frontend.
const netflowInsertSQL = `INSERT INTO netflow_samples
  (router_id, customer_id, direction, src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, flows, captured_at)
SELECT r::uuid, c::uuid, d, s, t, sp, dp, pr, b, LEAST(k, 2147483647)::int, f, at
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::int[], $7::int[], $8::text[], $9::bigint[], $10::bigint[], $11::int[], $12::timestamptz[])
  AS u(r, c, d, s, t, sp, dp, pr, b, k, f, at)`

// Run menyimpan bucket yang sudah selesai tiap menit dan menghapus baris lama
// tiap jam, sampai ctx selesai. Bucket berjalan disimpan saat berhenti.
func (a *Aggregator) Run(ctx context.Context) {
	flush := time.NewTicker(time.Minute)
	defer flush.Stop()
	partial := time.NewTicker(15 * time.Second)
	defer partial.Stop()
	purge := time.NewTicker(time.Hour)
	defer purge.Stop()
	a.purge(ctx)
	for {
		select {
		case <-ctx.Done():
			// Simpan sisa dengan konteks baru: ctx sudah dibatalkan.
			// 20 detik: pool bisa antre di belakang query histori panjang;
			// main menunggu Run selesai dan compose memberi stop grace 30s.
			done, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			a.store(done, a.takeCompleted(1<<62))
			cancel()
			return
		case <-partial.C:
			a.store(ctx, a.snapshotBucket(a.now().UTC().Truncate(BucketSize).Unix()))
		case <-flush.C:
			a.store(ctx, a.takeCompleted(a.now().UTC().Truncate(BucketSize).Unix()))
		case <-purge.C:
			a.purge(ctx)
		}
	}
}

// store mengganti baris bucket yang sama (snapshot bucket berjalan yang
// disimpan berkala tidak menggandakan baris saat bucket selesai).
func (a *Aggregator) store(ctx context.Context, rows []Row) {
	if len(rows) == 0 {
		return
	}
	bucketSet := map[time.Time]struct{}{}
	for _, r := range rows {
		bucketSet[r.Bucket] = struct{}{}
	}
	buckets := make([]time.Time, 0, len(bucketSet))
	for b := range bucketSet {
		buckets = append(buckets, b)
	}
	if _, err := a.db.Exec(ctx, `DELETE FROM netflow_samples WHERE captured_at = ANY($1)`, buckets); err != nil {
		a.logger.Warn("ganti bucket NetFlow gagal", "error", err)
		return
	}
	n := len(rows)
	routers, customers, dirs, srcs, dsts, protos := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	srcPorts, dstPorts, flows := make([]int32, n), make([]int32, n), make([]int32, n)
	bytes, packets := make([]int64, n), make([]int64, n)
	at := make([]time.Time, n)
	for i, r := range rows {
		routers[i], customers[i], dirs[i], srcs[i], dsts[i], protos[i] = r.RouterID, r.CustomerID, r.Direction, r.SrcIP, r.DstIP, r.Proto
		if r.Direction == "down" {
			srcPorts[i] = int32(r.Port)
		} else {
			dstPorts[i] = int32(r.Port)
		}
		flows[i] = int32(min(r.Flows, 1<<31-1))
		bytes[i], packets[i] = int64(r.Bytes), int64(r.Packets)
		at[i] = r.Bucket
	}
	if _, err := a.db.Exec(ctx, netflowInsertSQL, routers, customers, dirs, srcs, dsts, srcPorts, dstPorts, protos, bytes, packets, flows, at); err != nil {
		a.logger.Warn("agregat NetFlow gagal disimpan", "baris", n, "error", err)
	}
}

func (a *Aggregator) purge(ctx context.Context) {
	// Rollup harian Situs dulu (goroutine, grouping 48 jam tidak
	// menahan flush), baru mentah dibuang sesuai retensi 48 jam.
	if ex, ok := a.db.(peerDomainExecer); ok {
		// Hapus mentah sesudah rollup selesai di goroutine yang sama:
		// purge tidak menahan flush, mentah kemarin tidak terpotong
		// di tengah grouping.
		go func() {
			rctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			if err := refreshSiteDaily(rctx, ex, a.now()); err != nil {
				a.logger.Warn("rollup harian Situs gagal", "error", err)
			}
			a.deleteOld(rctx)
		}()
		return
	}
	a.deleteOld(ctx)
}

func (a *Aggregator) deleteOld(ctx context.Context) {
	tag, err := a.db.Exec(ctx, `DELETE FROM netflow_samples WHERE captured_at < $1`, a.now().Add(-a.retention))
	if err != nil {
		if ctx.Err() == nil {
			a.logger.Warn("hapus NetFlow lama gagal", "error", err)
		}
		return
	}
	if tag.RowsAffected() > 0 {
		a.logger.Info("NetFlow lama dihapus", "baris", tag.RowsAffected())
	}
}
