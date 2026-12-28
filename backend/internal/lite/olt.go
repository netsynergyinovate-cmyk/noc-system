package lite

// Redaman real-time OLT dari Lite (tutup celah Tahap 2 #1).
//
// Jalur existing terbukti dipakai ulang persis: driver telnet HSGQ
// (internal/olt, perintah "show" saja) + kredensial dari tabel olts
// Postgres BACKUP yang dibuka DEVICE_SECRET BACKUP di memori
// (collector.DecryptCredential). Baca hanya saat diminta, cache 20
// detik, satu sesi telnet untuk semua permintaan bersamaan — bukan
// collector dobel, tidak menulis apa pun ke OLT/DB. OLT tak
// terjangkau/kredensial kosong = fallback snapshot sinkron berlabel
// jujur, bukan angka karangan.

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/olt"
)

// RedamanRow satu baris redaman (real-time atau snapshot).
type RedamanRow struct {
	Name   string   `json:"name"`
	Pon    int      `json:"pon"`
	Onu    int      `json:"onu"`
	RxDbm  *float64 `json:"rxDbm,omitempty"`
	TxDbm  *float64 `json:"txDbm,omitempty"`
	Status string   `json:"status"`
}

// RedamanResponse respons GET /api/lite/redaman[?q=nama].
type RedamanResponse struct {
	Mode          string       `json:"mode"`
	Found         bool         `json:"found"`
	Ambiguous     bool         `json:"ambiguous"`
	Candidates    []string     `json:"candidates"`
	Customer      *RedamanRow  `json:"customer,omitempty"`
	Weakest       []RedamanRow `json:"weakest"`
	Realtime      bool         `json:"realtime"`
	Source        string       `json:"source"`
	OperatorLabel string       `json:"operatorLabel"`
	CheckedAt     time.Time    `json:"checkedAt"`
	SnapshotAt    *time.Time   `json:"snapshotAt,omitempty"`
	LatencyMs     int64        `json:"latencyMs"`
	Note          string       `json:"note,omitempty"`
}

// oltSnapshot cache bacaan OLT terakhir.
type oltSnapshot struct {
	rows map[[2]int]olt.OnuStats
	at   time.Time
}

var (
	oltMu    sync.Mutex
	oltCache *oltSnapshot
)

const oltCacheTTL = 20 * time.Second

// fetchOLT membaca semua ONU dari OLT aktif pertama yang terbaca.
// Mengembalikan peta PON/ONU -> stats + jam cek. Error = fallback.
func (q *PGQuerier) fetchOLT(ctx context.Context) (map[[2]int]olt.OnuStats, time.Time, error) {
	oltMu.Lock()
	defer oltMu.Unlock()
	if oltCache != nil && time.Since(oltCache.at) < oltCacheTTL {
		return oltCache.rows, oltCache.at, nil
	}
	if strings.TrimSpace(q.DeviceSecret) == "" {
		return nil, time.Time{}, errOLTUnavailable("DEVICE_SECRET kosong di Lite")
	}
	rows, err := q.Pool.Query(ctx,
		`SELECT host, driver, username, password_enc FROM olts WHERE status = 'aktif' ORDER BY created_at`)
	if err != nil {
		return nil, time.Time{}, err
	}
	type target struct{ host, driver, user, enc string }
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.host, &t.driver, &t.user, &t.enc); err != nil {
			rows.Close()
			return nil, time.Time{}, err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, err
	}
	var lastErr error
	for _, t := range targets {
		password, err := collector.DecryptCredential(t.enc, q.DeviceSecret)
		if err != nil {
			lastErr = errOLTUnavailable("kredensial OLT tidak bisa dibuka")
			continue
		}
		drv, err := olt.Get(t.driver, olt.Config{
			Host: t.host, Username: t.user, Password: password,
			Timeout: 12 * time.Second,
		})
		if err != nil {
			lastErr = err
			continue
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		onus, err := drv.FetchOnus(fetchCtx)
		cancel()
		_ = drv.Close()
		if err != nil {
			lastErr = err
			continue
		}
		out := make(map[[2]int]olt.OnuStats, len(onus))
		for _, o := range onus {
			out[[2]int{o.PonIndex, o.OnuIndex}] = o
		}
		at := time.Now()
		oltCache = &oltSnapshot{rows: out, at: at}
		return out, at, nil
	}
	if lastErr == nil {
		lastErr = errOLTUnavailable("tidak ada OLT aktif di Postgres BACKUP")
	}
	return nil, time.Time{}, lastErr
}

type oltUnavailable string

func (e oltUnavailable) Error() string { return string(e) }
func errOLTUnavailable(s string) error { return oltUnavailable(s) }

// redaman: tanpa q = 8 terlemah; dengan q = pelanggan itu (nama/typo,
// ambigu = kandidat). Real-time bila OLT terbaca, selain itu snapshot.
func (h *handler) redaman(w http.ResponseWriter, r *http.Request) {
	start := h.opts.Now()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	cq, ok := h.opts.Querier.(CustomerQuerier)
	pg, isPG := h.opts.Querier.(*PGQuerier)
	if !ok || !isPG {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	all, err := cq.Customers(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	resp := RedamanResponse{
		Mode: "lite", Candidates: []string{}, Weakest: []RedamanRow{},
		OperatorLabel: OperatorLabelBackup,
	}
	var match *CustomerDetail
	if q != "" {
		if len([]rune(NormalizeName(q))) < 3 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q_min_3_huruf"})
			return
		}
		var cand []string
		match, cand = MatchCustomers(all, q)
		resp.Ambiguous = len(cand) > 1
		if cand != nil {
			resp.Candidates = cand
		}
		resp.Found = match != nil
	} else {
		resp.Found = true
	}

	onus, checkedAt, oltErr := pg.fetchOLT(ctx)
	rowOf := func(c CustomerDetail) (RedamanRow, bool) {
		if c.Pon == nil || c.Onu == nil {
			return RedamanRow{Name: c.Name, Status: c.OnuStatus}, false
		}
		row := RedamanRow{Name: c.Name, Pon: *c.Pon, Onu: *c.Onu, Status: c.OnuStatus}
		if oltErr == nil {
			if o, ok := onus[[2]int{*c.Pon, *c.Onu}]; ok {
				row.RxDbm, row.TxDbm = o.RxPowerDbm, o.TxPowerDbm
				row.Status = o.State
				if row.Status == "" {
					if o.IsOnline {
						row.Status = "online"
					} else {
						row.Status = "offline"
					}
				}
				return row, true
			}
			return row, false
		}
		row.RxDbm, row.TxDbm = c.RxDbm, c.TxDbm
		return row, c.RxDbm != nil
	}

	if oltErr == nil {
		resp.Realtime = true
		resp.Source = "OLT real-time via WireGuard (telnet show, read-only)"
		resp.CheckedAt = checkedAt
	} else {
		resp.Realtime = false
		resp.Source = "Snapshot Postgres BACKUP sinkron (OLT tidak terbaca)"
		resp.CheckedAt = h.opts.Now()
		resp.Note = "OLT real-time tidak terbaca: " + oltErr.Error() +
			" — nilai di bawah snapshot sinkron, jamnya di snapshotAt"
		if h.opts.Logger != nil {
			h.opts.Logger.Warn("Lite: redaman OLT real-time gagal, fallback snapshot", "error", oltErr)
		}
	}
	var snapshotAt *time.Time
	weak := []RedamanRow{}
	for _, c := range all {
		if c.OnuCapturedAt != nil && (snapshotAt == nil || c.OnuCapturedAt.After(*snapshotAt)) {
			snapshotAt = c.OnuCapturedAt
		}
		row, has := rowOf(c)
		if has && row.RxDbm != nil && row.Status == "online" {
			weak = append(weak, row)
		}
	}
	sort.Slice(weak, func(i, j int) bool { return *weak[i].RxDbm < *weak[j].RxDbm })
	if len(weak) > 8 {
		weak = weak[:8]
	}
	resp.Weakest = weak
	resp.SnapshotAt = snapshotAt
	if match != nil {
		row, _ := rowOf(*match)
		resp.Customer = &row
	}
	resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
	writeJSON(w, http.StatusOK, resp)
}
