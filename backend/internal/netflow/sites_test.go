package netflow

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// fakeRows: pgx.Rows tiruan untuk Sites() tanpa database.
type fakeRows struct {
	data [][]any
	i    int
}

func (f *fakeRows) Close()                                       {}
func (f *fakeRows) Err() error                                   { return nil }
func (f *fakeRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("SELECT 1") }
func (f *fakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (f *fakeRows) Conn() *pgx.Conn                              { return nil }
func (f *fakeRows) TypeMap() *pgtype.Map                         { return nil }
func (f *fakeRows) Values() ([]any, error)                       { return f.data[f.i-1], nil }
func (f *fakeRows) RawValues() [][]byte                          { return nil }
func (f *fakeRows) Next() bool {
	if f.i >= len(f.data) {
		return false
	}
	f.i++
	return true
}
func (f *fakeRows) Scan(dest ...any) error {
	row := f.data[f.i-1]
	for j, d := range dest {
		reflect.ValueOf(d).Elem().Set(reflect.ValueOf(row[j]))
	}
	return nil
}

type fakeReaderDB struct {
	rows  *fakeRows
	live  [][]any
	execs *[]string
}

var fakeExecMu sync.Mutex

func (f fakeReaderDB) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	if f.execs != nil {
		fakeExecMu.Lock()
		*f.execs = append(*f.execs, sql)
		fakeExecMu.Unlock()
	}
	return pgconn.NewCommandTag("OK"), nil
}

func (f fakeReaderDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "netflow_peer_domains") {
		return &fakeRows{}, nil
	}
	// Query live (bucket terakhir) mengembalikan baris bucket terakhir saja.
	if f.live != nil && containsLive(sql) {
		return &fakeRows{data: f.live}, nil
	}
	return &fakeRows{data: f.rows.data}, nil
}

func containsLive(sql string) bool {
	return strings.Contains(sql, "MAX(ns2.captured_at)")
}

// stubPTR: domain deterministik tanpa DNS live.
func stubPTR(t *testing.T) {
	t.Helper()
	orig := lookupDomainFn
	lookupDomainFn = func(_ context.Context, ip string) string {
		switch ip {
		case "142.251.175.95", "142.251.175.96":
			return "rr1.googlevideo.com"
		case "57.144.9.54":
			return "mmg.whatsapp.net"
		}
		return ""
	}
	t.Cleanup(func() { lookupDomainFn = orig })
}
func (f fakeReaderDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row { return nil }

func TestSitesTotalsCustomersAndLainnyaDetail(t *testing.T) {
	stubPTR(t)
	// Baris hasil GROUP BY SQL: id, nama, pppoe, clientIP, peerIP,
	// peerPort, protokol, download, upload, flows, packets, lastSeen.
	rows := &fakeRows{data: [][]any{
		{"cust-1", "PELANGGAN SATU", "satu", "172.16.0.2", "142.251.175.95", 443, "TCP", int64(900), int64(100), int64(9), int64(90), int64(1000)},
		{"cust-1", "PELANGGAN SATU", "satu", "172.16.0.2", "203.0.113.9", 443, "TCP", int64(400), int64(50), int64(4), int64(40), int64(1001)},
		// Nama sama, id beda: pelanggan berbeda, tidak boleh tertelan.
		{"cust-2", "PELANGGAN SATU", "satu2", "172.16.0.3", "57.144.9.54", 443, "UDP", int64(300), int64(30), int64(3), int64(30), int64(1002)},
		// Sisa lama Top 10: IP tidak dirinci, jujur apa adanya.
		{"cust-2", "PELANGGAN SATU", "satu2", "172.16.0.3", "0.0.0.0", 0, "lainnya", int64(200), int64(20), int64(2), int64(20), int64(1003)},
	}}
	r := NewReader(fakeReaderDB{rows: rows})
	out, err := r.Sites(context.Background(), "24h", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Range != "24h" || out.From <= 0 || out.GeneratedAt < out.From {
		t.Errorf("range/from salah: %+v", out)
	}
	if out.TotalBytes != 2000 || out.Download != 1800 || out.Upload != 200 {
		t.Errorf("total salah: %+v", out)
	}
	var catBytes, catDown, catUp int64
	cats := map[string]SiteCategoryRecord{}
	for _, c := range out.Categories {
		catBytes += c.Bytes
		catDown += c.Download
		catUp += c.Upload
		cats[c.Category] = c
		if c.Flows != c.Sessions {
			t.Errorf("flows != sessions kategori %s", c.Category)
		}
	}
	// Total kategori wajib klop persis dengan total rentang.
	if catBytes != out.TotalBytes || catDown != out.Download || catUp != out.Upload {
		t.Errorf("total kategori %d/%d/%d != total rentang %d/%d/%d",
			catBytes, catDown, catUp, out.TotalBytes, out.Download, out.Upload)
	}
	if out.Customers != 2 {
		t.Errorf("customers=%d, mau 2 (id berbeda walau nama sama)", out.Customers)
	}
	if cats["YouTube"].Bytes != 1000 || cats["WhatsApp"].Bytes != 330 || cats["Lainnya"].Bytes != 670 {
		t.Errorf("kategori salah: %+v", cats)
	}
	if cats["Lainnya"].Customers != 2 || cats["Lainnya"].Peers != 2 {
		t.Errorf("lainnya customers/peers salah: %+v", cats["Lainnya"])
	}
	// Lainnya dirinci per pelanggan + IP lawan, bukan satu label gabungan.
	if len(out.Lainnya) != 2 || len(out.CustomerSites) != 4 || out.GroupedRows != 4 {
		t.Fatalf("lainnya=%d customerSites=%d", len(out.Lainnya), len(out.CustomerSites))
	}
	found := false
	for _, l := range out.Lainnya {
		if l.PeerIP == "203.0.113.9" && l.CustomerID == "cust-1" && l.CustomerName == "PELANGGAN SATU" {
			found = true
			if l.Domain != "" && l.Basis == "" {
				t.Errorf("domain tanpa basis: %+v", l)
			}
		}
	}
	if !found {
		t.Errorf("rincian Lainnya per IP/pelanggan tidak ada: %+v", out.Lainnya)
	}
}

func TestClassifySitePeer(t *testing.T) {
	cases := []struct {
		ip, app string
		port    int
		want    string
	}{
		{"142.251.1.1", "HTTPS", 443, "YouTube"},
		{"71.18.1.1", "QUIC", 443, "TikTok"},
		{"57.144.1.1", "QUIC", 443, "WhatsApp"},
		{"120.89.91.82", "HTTPS", 443, "Facebook"},
		{"203.29.27.108", "HTTPS", 443, "YouTube"},
		{"203.161.21.203", "HTTPS", 443, "CDN Cache"},
		{"157.240.1.1", "HTTPS", 443, "Facebook"},
		{"203.0.113.9", "HTTPS", 443, "Lainnya"},
		{"0.0.0.0", "Lainnya", 0, "Lainnya"},
		{"203.0.113.9", "Steam", 27015, "Gaming"},
		{"203.0.113.9", "WhatsApp", 5222, "WhatsApp"},
	}
	for _, c := range cases {
		if got, _ := ClassifySitePeer(c.ip, c.port, c.app); got != c.want {
			t.Errorf("ClassifySitePeer(%s,%d,%s)=%s, mau %s", c.ip, c.port, c.app, got, c.want)
		}
	}
}

func TestSitesPerCustomerFullHistoryAndLive(t *testing.T) {
	stubPTR(t)
	history := [][]any{
		{"cust-1", "PELANGGAN SATU", "satu", "172.16.0.2", "142.251.175.95", 443, "TCP", int64(900), int64(100), int64(9), int64(90), int64(2000)},
		{"cust-1", "PELANGGAN SATU", "satu", "172.16.0.2", "142.251.175.96", 443, "TCP", int64(10), int64(1), int64(1), int64(2), int64(1000)},
		{"cust-1", "PELANGGAN SATU", "satu", "172.16.0.2", "203.0.113.9", 443, "TCP", int64(400), int64(50), int64(4), int64(40), int64(2000)},
		{"cust-1", "PELANGGAN SATU", "satu", "172.16.0.2", "57.144.9.54", 443, "UDP", int64(300), int64(30), int64(3), int64(30), int64(1500)},
	}
	live := [][]any{history[0], history[2]}
	var execs []string
	r := NewReader(fakeReaderDB{rows: &fakeRows{data: history}, live: live, execs: &execs})
	out, err := r.Sites(context.Background(), "7d", "", "cust-1", "")
	if out != nil && out.Range != "7d" {
		t.Errorf("range=%s, mau 7d", out.Range)
	}
	// Domain hasil resolusi wajib tersimpan ke database (PTR kini
	// latar belakang supaya endpoint tidak memblokir; tunggu).
	savedDomain := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !savedDomain; {
		fakeExecMu.Lock()
		for _, q := range execs {
			if strings.Contains(q, "INSERT INTO netflow_peer_domains") {
				savedDomain = true
			}
		}
		fakeExecMu.Unlock()
		if !savedDomain {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !savedDomain {
		t.Errorf("domain tidak disimpan ke netflow_peer_domains: %v", execs)
	}
	if err != nil {
		t.Fatal(err)
	}
	// Riwayat lengkap: 4 baris peer, tidak diringkas per kategori
	// (dua peer YouTube tetap dua baris), total klop.
	if len(out.CustomerSites) != 4 || out.GroupedRows != 4 {
		t.Fatalf("riwayat=%d grouped=%d, mau 4/4: %+v", len(out.CustomerSites), out.GroupedRows, out.CustomerSites)
	}
	if out.TotalBytes != 1791 {
		t.Errorf("total=%d, mau 1791", out.TotalBytes)
	}
	// Live: hanya bucket terakhir (2000), 2 situs sedang dibuka.
	if len(out.LiveSites) != 2 || out.LiveBucketAt != 2000 {
		t.Fatalf("live=%d bucket=%d, mau 2/2000", len(out.LiveSites), out.LiveBucketAt)
	}
	for _, l := range out.LiveSites {
		if l.LastSeen != 2000 {
			t.Errorf("live bukan bucket terakhir: %+v", l)
		}
	}
	if len(out.Lainnya) != 1 || out.Lainnya[0].PeerIP != "203.0.113.9" {
		t.Errorf("lainnya per pelanggan salah: %+v", out.Lainnya)
	}
	if len(out.Categories) != 3 {
		t.Errorf("kategori=%d, mau 3 (YouTube/Lainnya/WhatsApp)", len(out.Categories))
	}
}

func TestClassifySiteDomain(t *testing.T) {
	cases := []struct {
		domain string
		want   string
		ok     bool
	}{
		{"rr1---sn.googlevideo.com", "YouTube", true},
		{"v16-webapp-prime.tiktokcdn.com", "TikTok", true},
		{"scontent.fbcdn.net", "Facebook", true},
		{"mmg.whatsapp.net", "WhatsApp", true},
		{"a23-1-2-3.deploy.static.akamaitechnologies.com", "", false},
		{"ec2-1-2-3-4.compute.amazonaws.com", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := ClassifySiteDomain(c.domain)
		if got != c.want || ok != c.ok {
			t.Errorf("ClassifySiteDomain(%s)=%s,%v mau %s,%v", c.domain, got, ok, c.want, c.ok)
		}
	}
}
