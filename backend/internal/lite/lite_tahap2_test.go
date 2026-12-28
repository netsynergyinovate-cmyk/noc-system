package lite

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func tahap2Handler(t *testing.T, customers []CustomerDetail, fetches *int) http.Handler {
	t.Helper()
	now := time.Date(2026, 12, 28, 16, 50, 0, 0, time.UTC)
	cfg := Config{Addr: DefaultAddr, APIKey: "k", DiskPath: "/", Modules: Modules("")}
	return NewHandler(Options{
		Config:  cfg,
		Querier: fakeQuerier{raw: &Raw{Customers: &Customers{Total: 73, Online: 70, Offline: 3}}, customers: customers, fetches: fetches},
		Probe: func(context.Context) ProbeResult {
			healthy := true
			return ProbeResult{Healthy: &healthy, CheckedAt: &now}
		},
		Disk: func(path string) (*Disk, error) { return &Disk{Path: path}, nil },
		Now:  func() time.Time { return now },
	})
}

func TestSummaryCacheTTLdanOperatorLabel(t *testing.T) {
	fetches := 0
	h := tahap2Handler(t, nil, &fetches)
	var first, second Summary
	for i, dst := range []*Summary{&first, &second} {
		rec := get(t, h, "/api/lite/summary", "k")
		if rec.Code != http.StatusOK {
			t.Fatalf("summary %d = %d", i, rec.Code)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	if fetches != 1 {
		t.Errorf("fetch DB = %d kali dalam TTL, mau 1 (cache)", fetches)
	}
	if first.Cached || !second.Cached {
		t.Errorf("cached pertama=%v kedua=%v, mau false/true", first.Cached, second.Cached)
	}
	if !first.GeneratedAt.Equal(second.GeneratedAt) {
		t.Error("GeneratedAt cache tidak boleh digeser pura-pura segar")
	}
	if first.Source.OperatorLabel != "🏷️ NOC — BACKUP SERVER" {
		t.Errorf("operatorLabel = %q", first.Source.OperatorLabel)
	}
	if first.Source.Label != "ORI-utama/BACKUP-standby" || first.Source.DataSource != "Postgres BACKUP (sinkron)" {
		t.Errorf("field lama harus tetap kompatibel: %+v", first.Source)
	}
}

func TestProbeLambatTidakMenahanSummary(t *testing.T) {
	now := time.Now()
	cfg := Config{Addr: DefaultAddr, APIKey: "k", DiskPath: "/", Modules: Modules("")}
	h := NewHandler(Options{
		Config:  cfg,
		Querier: fakeQuerier{raw: &Raw{}},
		Probe: func(ctx context.Context) ProbeResult {
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
			}
			healthy := true
			return ProbeResult{Healthy: &healthy, CheckedAt: &now}
		},
		Disk: func(path string) (*Disk, error) { return &Disk{Path: path}, nil },
		Now:  time.Now,
	})
	start := time.Now()
	rec := get(t, h, "/api/lite/summary", "k")
	if rec.Code != http.StatusOK {
		t.Fatalf("summary = %d", rec.Code)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("summary menunggu probe ORI: %v", elapsed)
	}
}

func contohPelanggan() []CustomerDetail {
	rx := -27.96
	pon, onu := 5, 14
	return []CustomerDetail{
		{Name: "DEWI KURNIA RAHAYU", Online: true, Status: "online", PPPoEActive: true,
			Package: "Net.SI-HOME-NETWORK-30 Mbps", Pon: &pon, Onu: &onu, RxDbm: &rx,
			BillingStatus: "lunas", Unpaid: []UnpaidInvoice{}},
		{Name: "SUJARWO", Online: true, Status: "online", BillingStatus: "lunas", Unpaid: []UnpaidInvoice{}},
		{Name: "AGUS SUSILA", Online: true, Status: "online", BillingStatus: "lunas", Unpaid: []UnpaidInvoice{}},
		{Name: "AGUS SALIM", Online: false, Status: "offline", BillingStatus: "isolir", Isolir: true,
			Unpaid: []UnpaidInvoice{{Name: "AGUS SALIM", Amount: 200000, DueDate: "2026-12-20", Status: "unpaid"}}, UnpaidTotal: 200000},
		// ATIK MARTINI / pelanggan Terminate sengaja tidak ada di daftar:
		// query PG menyaringnya, jadi lookup harus tidak ditemukan.
	}
}

func TestCustomerLookupUnikTypoAmbiguTerminate(t *testing.T) {
	h := tahap2Handler(t, contohPelanggan(), nil)
	cases := []struct {
		q         string
		found     bool
		ambiguous bool
		name      string
	}{
		{"dewi kurnia", true, false, "DEWI KURNIA RAHAYU"},
		{"DEWI KURNIA RAHAYU", true, false, "DEWI KURNIA RAHAYU"},
		{"sujarwa", true, false, "SUJARWO"},          // typo ringan 1 huruf
		{"redamann sujarwo", true, false, "SUJARWO"}, // potongan unik terpanjang
		{"agus", false, true, ""},                    // ambigu: kandidat, jangan menebak
		{"atik martini", false, false, ""},
		{"suci", false, false, ""},
		{"muhammad abdullah musni", false, false, ""},
	}
	for _, tc := range cases {
		rec := get(t, h, "/api/lite/customer?q="+strings.ReplaceAll(tc.q, " ", "%20"), "k")
		if rec.Code != http.StatusOK {
			t.Fatalf("q=%q status %d", tc.q, rec.Code)
		}
		var resp CustomerResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Found != tc.found || resp.Ambiguous != tc.ambiguous {
			t.Errorf("q=%q found=%v ambiguous=%v, mau %v/%v (kandidat %v)",
				tc.q, resp.Found, resp.Ambiguous, tc.found, tc.ambiguous, resp.Candidates)
		}
		if tc.name != "" && (resp.Customer == nil || resp.Customer.Name != tc.name) {
			t.Errorf("q=%q customer=%+v, mau %s", tc.q, resp.Customer, tc.name)
		}
		if resp.OperatorLabel != OperatorLabelBackup {
			t.Errorf("q=%q operatorLabel=%q", tc.q, resp.OperatorLabel)
		}
		if tc.ambiguous && len(resp.Candidates) != 2 {
			t.Errorf("q=%q kandidat=%v, mau 2 nama lengkap", tc.q, resp.Candidates)
		}
	}
	if rec := get(t, h, "/api/lite/customer?q=dewi", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("customer tanpa key = %d, mau 401", rec.Code)
	}
	if rec := get(t, h, "/api/lite/customer?q=ab", "k"); rec.Code != http.StatusBadRequest {
		t.Errorf("q terlalu pendek = %d, mau 400", rec.Code)
	}
}

func TestTombstoneNamaDisaringDariWeakest(t *testing.T) {
	now := time.Now()
	raw := &Raw{Weakest: []WeakONU{
		{Name: "ATIK MARTINI", RxDbm: -31, CapturedAt: now, RunsnetStatus: "Active"},
		{Name: "DEWI KURNIA RAHAYU", RxDbm: -27.96, CapturedAt: now, RunsnetStatus: "Active"},
	}}
	cfg := Config{Modules: Modules(""), TombstoneNames: []string{"ATIK MARTINI"}}
	sum := BuildSummary(raw, cfg, ProbeResult{}, nil, nil, now)
	if len(sum.Weakest) != 1 || sum.Weakest[0].Name != "DEWI KURNIA RAHAYU" {
		t.Errorf("weakest = %+v, tombstone nama harus tersaring walau RunsNet Active", sum.Weakest)
	}
}

func TestConfigTombstoneDanGenieACSMongo(t *testing.T) {
	env := map[string]string{
		"LITE_TOMBSTONE_NAMES":     "Atik Martini,  Nama Lain ",
		"LITE_GENIEACS_MONGO_ADDR": "mongo-standby:27017",
	}
	cfg, err := ConfigFromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.TombstoneNames, "|") != "ATIK MARTINI|NAMA LAIN" {
		t.Errorf("tombstone = %v", cfg.TombstoneNames)
	}
	for _, m := range cfg.Modules {
		if m.ID == "genieacs" && !m.Active {
			t.Error("genieacs harus aktif bila alamat Mongo terisi")
		}
	}
	cfg, err = ConfigFromEnv(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cfg.Modules {
		if m.ID == "genieacs" && m.Active {
			t.Error("genieacs tanpa Mongo harus active=false (belum dipasang), bukan aktif kosong")
		}
	}
}

func TestBSONRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 24, 7, 3, 8, 0, time.UTC)
	doc := bsonDoc{
		{"aggregate", "devices"},
		{"pipeline", bsonDoc{{"0", bsonDoc{{"$group", bsonDoc{
			{"_id", nil},
			{"n", bsonDoc{{"$sum", int32(1)}}},
			{"last", bsonDoc{{"$max", "$_lastInform"}}},
		}}}}}},
		{"cursor", bsonDoc{}},
		{"when", now},
		{"ok", float64(1)},
	}
	got, err := decodeBSON(encodeBSON(doc))
	if err != nil {
		t.Fatal(err)
	}
	if got["aggregate"] != "devices" || got["ok"] != float64(1) {
		t.Errorf("roundtrip = %v", got)
	}
	if when, ok := got["when"].(time.Time); !ok || !when.Equal(now) {
		t.Errorf("datetime = %v", got["when"])
	}
}

// Server Mongo palsu: membalas hello + aggregate seperti mongod, untuk
// membuktikan klien OP_MSG Lite tanpa database sungguhan.
func TestReadGenieACSMongoPalsu(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	last := time.Date(2026, 12, 24, 7, 3, 8, 618_000_000, time.UTC)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		first := bsonDoc{{"_id", nil}, {"n", int32(59)}, {"last", last}}
		cursor := bsonDoc{{"firstBatch", bsonDoc{{"0", first}}}}
		replies := []bsonDoc{
			{{"ok", float64(1)}},
			{{"cursor", cursor}, {"ok", float64(1)}},
		}
		for _, reply := range replies {
			header := make([]byte, 16)
			if _, err := io.ReadFull(conn, header); err != nil {
				return
			}
			total := int(binary.LittleEndian.Uint32(header))
			if _, err := io.ReadFull(conn, make([]byte, total-16)); err != nil {
				return
			}
			body := encodeBSON(reply)
			msg := make([]byte, 16, 16+4+1+len(body))
			binary.LittleEndian.PutUint32(msg[0:], uint32(16+4+1+len(body)))
			binary.LittleEndian.PutUint32(msg[12:], 2013)
			msg = append(msg, 0, 0, 0, 0, 0)
			msg = append(msg, body...)
			if _, err := conn.Write(msg); err != nil {
				return
			}
		}
	}()
	g, err := readGenieACSMongo(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if g.DeviceCount == nil || *g.DeviceCount != 59 {
		t.Errorf("deviceCount = %v, mau 59", g.DeviceCount)
	}
	if g.LastInformAt == nil || !g.LastInformAt.Equal(last) {
		t.Errorf("lastInformAt = %v, mau %v", g.LastInformAt, last)
	}
	if g.Source != "Mongo standby BACKUP" {
		t.Errorf("source = %q", g.Source)
	}
}
