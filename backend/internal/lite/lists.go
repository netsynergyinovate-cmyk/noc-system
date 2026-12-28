package lite

// Daftar penuh Lite (tutup celah Tahap 2 #4): isolir penuh, unpaid
// penuh, trafik per-PON penuh (PON1–6 selalu tampil, sampel kosong
// dilabeli null bukan 0 karangan). Nama bukan ID, tombstone disaring.

import (
	"net/http"
	"time"
)

// IsolirRow satu pelanggan isolir (billing dan/atau router).
type IsolirRow struct {
	Name          string   `json:"name"`
	Online        bool     `json:"online"`
	BillingStatus string   `json:"billingStatus"`
	IsolirRouter  bool     `json:"isolirRouter"`
	UnpaidTotal   float64  `json:"unpaidTotal"`
	Pon           *int     `json:"pon,omitempty"`
	Onu           *int     `json:"onu,omitempty"`
	RxDbm         *float64 `json:"rxDbm,omitempty"`
}

// PonFull satu PON; SampledAt null = belum ada sampel terbaca.
type PonFull struct {
	Pon          int        `json:"pon"`
	DownloadMbps *float64   `json:"downloadMbps"`
	UploadMbps   *float64   `json:"uploadMbps"`
	SampledAt    *time.Time `json:"sampledAt"`
}

// ListsResponse respons GET /api/lite/lists.
type ListsResponse struct {
	Mode          string          `json:"mode"`
	Isolir        []IsolirRow     `json:"isolir"`
	IsolirCount   int             `json:"isolirCount"`
	Unpaid        []UnpaidInvoice `json:"unpaid"`
	UnpaidCount   int             `json:"unpaidCount"`
	UnpaidTotal   float64         `json:"unpaidTotal"`
	PerPon        []PonFull       `json:"perPon"`
	Source        string          `json:"source"`
	OperatorLabel string          `json:"operatorLabel"`
	GeneratedAt   time.Time       `json:"generatedAt"`
	LatencyMs     int64           `json:"latencyMs"`
	Notes         []string        `json:"notes"`
}

func (h *handler) lists(w http.ResponseWriter, r *http.Request) {
	start := h.opts.Now()
	pg, ok := h.pg()
	cq, cok := h.opts.Querier.(CustomerQuerier)
	if !ok || !cok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	resp := ListsResponse{
		Mode: "lite", Isolir: []IsolirRow{}, Unpaid: []UnpaidInvoice{},
		PerPon: []PonFull{}, Source: "Postgres BACKUP (sinkron)",
		OperatorLabel: OperatorLabelBackup, GeneratedAt: h.opts.Now(), Notes: []string{},
	}
	all, err := cq.Customers(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	for _, c := range all {
		if c.Isolir {
			resp.Isolir = append(resp.Isolir, IsolirRow{
				Name: c.Name, Online: c.Online, BillingStatus: c.BillingStatus,
				IsolirRouter: c.IsolirRouter,
				UnpaidTotal:  c.UnpaidTotal, Pon: c.Pon, Onu: c.Onu, RxDbm: c.RxDbm,
			})
		}
	}
	resp.IsolirCount = len(resp.Isolir)

	rows, err := pg.Pool.Query(ctx, `
		SELECT i.cust_name, i.remaining_amount::float8,
		       coalesce(i.due_date, ''), coalesce(i.periode, ''), i.status
		FROM runsnet_invoices i
		WHERE i.remaining_amount > 0
		  AND `+notTombstoneName("i.cust_name")+`
		  AND NOT EXISTS (
			SELECT 1 FROM runsnet_customers rc
			WHERE lower(rc.status) = 'terminate' AND rc.cust_id = i.cust_id)
		ORDER BY i.remaining_amount DESC, i.cust_name ASC`, pg.tombstoneNamesParam())
	if err != nil {
		resp.Notes = append(resp.Notes, "daftar unpaid penuh tidak terbaca")
	} else {
		defer rows.Close()
		for rows.Next() {
			var inv UnpaidInvoice
			if err := rows.Scan(&inv.Name, &inv.Amount, &inv.DueDate, &inv.Periode, &inv.Status); err != nil {
				resp.Notes = append(resp.Notes, "daftar unpaid penuh tidak terbaca")
				break
			}
			resp.Unpaid = append(resp.Unpaid, inv)
			resp.UnpaidTotal += inv.Amount
		}
		resp.UnpaidCount = len(resp.Unpaid)
	}

	byPon := map[int]PonFull{}
	ponRows, err := pg.Pool.Query(ctx, `
		SELECT DISTINCT ON (pon_index) pon_index, download_mbps,
		       upload_mbps, sampled_at
		FROM vlan_traffic_samples
		WHERE sampled_at > now() - interval '6 hours'
		ORDER BY pon_index, sampled_at DESC`)
	if err != nil {
		resp.Notes = append(resp.Notes, "trafik per-PON tidak terbaca")
	} else {
		defer ponRows.Close()
		for ponRows.Next() {
			var p PonFull
			var down, up float64
			var at time.Time
			if err := ponRows.Scan(&p.Pon, &down, &up, &at); err != nil {
				break
			}
			p.DownloadMbps, p.UploadMbps, p.SampledAt = &down, &up, &at
			byPon[p.Pon] = p
		}
	}
	for pon := 1; pon <= 6; pon++ {
		if p, ok := byPon[pon]; ok {
			resp.PerPon = append(resp.PerPon, p)
		} else {
			resp.PerPon = append(resp.PerPon, PonFull{Pon: pon})
		}
	}
	resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
	writeJSON(w, http.StatusOK, resp)
}
