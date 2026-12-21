package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 13 export/reports/v1-export + v1/data (store).
// Query dataset persis export.service.ts generateRealExportData
// + billing.service.ts getBillingOverview: urutan, limit,
// kolom, dan koersi legacy dipertahankan, termasuk billing
// overview longgar (status/matchKind asing tidak error;
// beda billing.Reader yang ketat + urutan locale — export
// legacy urut SQL). Error query diteruskan ke handler yang
// menelannya menjadi mock kosong persis legacy (Q tercatat:
// DB mati = 200 kosong, bukan 502).

type ExportReportsStore struct {
	pool *pgxpool.Pool
}

func NewExportReportsStore(pool *pgxpool.Pool) *ExportReportsStore {
	return &ExportReportsStore{pool: pool}
}

func (s *ExportReportsStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

func exportStrOrNil(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func exportStrOrDash(v *string) any {
	if v == nil {
		return "-"
	}
	return *v
}

// epochSec = Math.floor(date.getTime()/1000).
func exportEpochSec(t time.Time) int64 {
	ms := t.UnixMilli()
	q := ms / 1000
	if ms%1000 != 0 && ms < 0 {
		q--
	}
	return q
}

// ExportAlerts: alerts created_at >= since, desc, limit 2000.
func (s *ExportReportsStore) ExportAlerts(
	ctx context.Context, since time.Time,
) ([]*Obj, [][]any, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, type, severity, router_id::text,
		       customer_id::text, started_at, ended_at,
		       end_time_source, handled_by, location_name,
		       location_odp
		FROM alerts
		WHERE created_at >= $1
		ORDER BY created_at DESC
		LIMIT 2000`, since)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	objs := []*Obj{}
	csv := [][]any{}
	for rows.Next() {
		var id, kind, severity string
		var routerID, customerID, endSrc, handledBy, loc, odp *string
		var startedAt time.Time
		var endedAt *time.Time
		if err := rows.Scan(&id, &kind, &severity, &routerID,
			&customerID, &startedAt, &endedAt, &endSrc,
			&handledBy, &loc, &odp); err != nil {
			return nil, nil, err
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("kind", kind)
		o.Set("severity", severity)
		o.Set("routerId", exportStrOrNil(routerID))
		o.Set("customerId", exportStrOrNil(customerID))
		o.Set("startedAt", fase1.FormatISOms(startedAt))
		if endedAt != nil {
			o.Set("endedAt", fase1.FormatISOms(*endedAt))
		} else {
			o.Set("endedAt", nil)
		}
		o.Set("endTimeSource", exportStrOrNil(endSrc))
		o.Set("handledBy", exportStrOrNil(handledBy))
		o.Set("locationName", exportStrOrNil(loc))
		o.Set("locationOdp", exportStrOrNil(odp))
		objs = append(objs, o)

		who := "-"
		if customerID != nil {
			who = *customerID
		} else if routerID != nil {
			who = *routerID
		}
		var endEpoch, endISO any = "-", "-"
		if endedAt != nil {
			endEpoch = exportEpochSec(*endedAt)
			endISO = fase1.FormatISOms(*endedAt)
		}
		csv = append(csv, []any{
			id, kind, severity, who,
			exportEpochSec(startedAt), fase1.FormatISOms(startedAt),
			endEpoch, endISO,
			exportStrOrDash(endSrc), exportStrOrDash(handledBy),
			exportStrOrDash(loc), exportStrOrDash(odp),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return objs, csv, nil
}

// ExportAnomalies: network_logs started_at >= since, desc,
// limit 2000, semua kolom skema.
func (s *ExportReportsStore) ExportAnomalies(
	ctx context.Context, since time.Time,
) ([]*Obj, [][]any, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, router_id::text, customer_id::text,
		       type, severity, started_at, ended_at, detail
		FROM network_logs
		WHERE started_at >= $1
		ORDER BY started_at DESC
		LIMIT 2000`, since)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	objs := []*Obj{}
	csv := [][]any{}
	for rows.Next() {
		var id, routerID, typ, severity string
		var customerID *string
		var startedAt time.Time
		var endedAt *time.Time
		var detailRaw []byte
		if err := rows.Scan(&id, &routerID, &customerID, &typ,
			&severity, &startedAt, &endedAt, &detailRaw); err != nil {
			return nil, nil, err
		}
		var detail any
		if detailRaw != nil {
			parsed, err := ParseJSJSON(detailRaw)
			if err != nil {
				return nil, nil, err
			}
			detail = parsed
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("routerId", routerID)
		o.Set("customerId", exportStrOrNil(customerID))
		o.Set("type", typ)
		o.Set("severity", severity)
		o.Set("startedAt", fase1.FormatISOms(startedAt))
		if endedAt != nil {
			o.Set("endedAt", fase1.FormatISOms(*endedAt))
		} else {
			o.Set("endedAt", nil)
		}
		o.Set("detail", detail)
		objs = append(objs, o)
		// CSV nyata: JSON.stringify(detail || {}).
		csvDetail := detail
		if !JSTruthy(csvDetail) {
			csvDetail = NewObj()
		}
		csv = append(csv, []any{
			id, typ, severity, exportEpochSec(startedAt),
			fase1.FormatISOms(startedAt), csvDetail,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return objs, csv, nil
}

// ExportCustomers: semua pelanggan urut nama, range diabaikan,
// billingStatus efektif isolir router/billing.
func (s *ExportReportsStore) ExportCustomers(
	ctx context.Context,
) ([]*Obj, [][]any, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username,
		       c.router_id::text, r.name, c.odp_name, c.address,
		       c.latitude::text, c.longitude::text,
		       c.optical_power::text,
		       case when coalesce(c.isolir_router,
		             c.billing_status = 'isolir')
		            then 'isolir' else 'lunas' end
		FROM customers c
		LEFT JOIN routers r ON r.id = c.router_id
		ORDER BY c.name`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	objs := []*Obj{}
	csv := [][]any{}
	num := func(v *string) any {
		if v == nil {
			return nil
		}
		return fase1.JSNumberString(*v)
	}
	numOrDash := func(v *string) any {
		if v == nil {
			return "-"
		}
		return fase1.JSNumberString(*v)
	}
	for rows.Next() {
		var id, name, pppoe, routerID, billingStatus string
		var routerName, odp, address, lat, lng, optical *string
		if err := rows.Scan(&id, &name, &pppoe, &routerID,
			&routerName, &odp, &address, &lat, &lng, &optical,
			&billingStatus); err != nil {
			return nil, nil, err
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("pppoeUsername", pppoe)
		o.Set("routerId", routerID)
		o.Set("routerName", exportStrOrNil(routerName))
		o.Set("odpName", exportStrOrNil(odp))
		o.Set("address", exportStrOrNil(address))
		o.Set("latitude", num(lat))
		o.Set("longitude", num(lng))
		o.Set("opticalPower", num(optical))
		o.Set("billingStatus", billingStatus)
		objs = append(objs, o)

		routerCell := routerID
		if routerName != nil {
			routerCell = *routerName
		}
		csv = append(csv, []any{
			id, name, pppoe, routerCell,
			exportStrOrDash(odp), exportStrOrDash(address),
			numOrDash(lat), numOrDash(lng),
			numOrDash(optical), billingStatus,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return objs, csv, nil
}

// ExportBillingOverview meniru getBillingOverview(nowSec)
// persis: sync (running tanpa order, 24 selesai desc,
// nextRunAt jam berikut +300), rows urut SQL
// name/pppoe/id, unmatched run sukses terbaru urut id.
// Mengembalikan overview Obj, sel CSV rows, rowCount.
func (s *ExportReportsStore) ExportBillingOverview(
	ctx context.Context, nowSec float64,
) (*Obj, [][]any, int, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, 0, err
	}
	// getBillingSyncState dulu persis legacy.
	var running any
	var runningStarted time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT started_at FROM billing_sync_runs
		WHERE status = 'running' LIMIT 1`).Scan(&runningStarted)
	if err == nil {
		ro := NewObj()
		ro.Set("startedAt", exportEpochSec(runningStarted))
		running = ro
	} else if !isNoRows(err) {
		return nil, nil, 0, err
	}
	finished, err := s.pool.Query(ctx, `
		SELECT id::text, started_at, finished_at, status,
		       error_message, invoices_total, matched_exact,
		       matched_normalized, unmatched_unknown,
		       unmatched_duplicate, unmatched_ambiguous,
		       customers_without_invoice
		FROM billing_sync_runs
		WHERE finished_at IS NOT NULL
		ORDER BY finished_at DESC, id DESC
		LIMIT 24`)
	if err != nil {
		return nil, nil, 0, err
	}
	runs := []any{}
	for finished.Next() {
		var id, status string
		var startedAt time.Time
		var finishedAt *time.Time
		var errMsg *string
		var invoices, exact, normalized, unknown, duplicate,
			ambiguous, without *int64
		if err := finished.Scan(&id, &startedAt, &finishedAt,
			&status, &errMsg, &invoices, &exact, &normalized,
			&unknown, &duplicate, &ambiguous, &without); err != nil {
			finished.Close()
			return nil, nil, 0, err
		}
		started := exportEpochSec(startedAt)
		fin := started
		if finishedAt != nil {
			fin = exportEpochSec(*finishedAt)
		}
		orZero := func(v *int64) int64 {
			if v == nil {
				return 0
			}
			return *v
		}
		run := NewObj()
		run.Set("id", id)
		run.Set("startedAt", started)
		run.Set("finishedAt", fin)
		run.Set("status", status)
		if status == "success" {
			res := NewObj()
			res.Set("invoices", orZero(invoices))
			res.Set("matched", orZero(exact)+orZero(normalized))
			res.Set("unmatched", orZero(unknown)+
				orZero(duplicate)+orZero(ambiguous))
			res.Set("withoutInvoice", orZero(without))
			run.Set("result", res)
		} else {
			run.Set("result", nil)
		}
		if status == "failed" {
			run.Set("error", exportStrOrNil(errMsg))
		} else {
			run.Set("error", nil)
		}
		runs = append(runs, run)
	}
	finished.Close()
	if err := finished.Err(); err != nil {
		return nil, nil, 0, err
	}
	nextRunAt := (math.Floor(nowSec/3600)+1)*3600 + 300
	sync := NewObj()
	sync.Set("intervalSeconds", int64(3600))
	sync.Set("running", running)
	sync.Set("nextRunAt", nextRunAt)
	sync.Set("runs", runs)

	rowRows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username,
		       c.router_id::text,
		       coalesce(r.name, 'Router tidak dikenal'),
		       c.billing_status, bs.status, bs.match_kind,
		       bs.invoice_ref, bs.billing_name
		FROM customers c
		LEFT JOIN billing_status bs ON bs.customer_id = c.id
		LEFT JOIN routers r ON r.id = c.router_id
		ORDER BY c.name, c.pppoe_username, c.id`)
	if err != nil {
		return nil, nil, 0, err
	}
	billingRows := []any{}
	csv := [][]any{}
	for rowRows.Next() {
		var customerID, name, pppoe, routerID, routerName string
		var custStatus *string
		var bsStatus, matchKind, invoiceRef, billingName *string
		if err := rowRows.Scan(&customerID, &name, &pppoe,
			&routerID, &routerName, &custStatus, &bsStatus,
			&matchKind, &invoiceRef, &billingName); err != nil {
			rowRows.Close()
			return nil, nil, 0, err
		}
		matched := matchKind != nil &&
			(*matchKind == "exact" || *matchKind == "normalized")
		match := "none"
		if matched {
			match = *matchKind
		}
		status := "lunas"
		if custStatus != nil {
			status = *custStatus
		}
		if bsStatus != nil {
			status = *bsStatus
		}
		row := NewObj()
		row.Set("customerId", customerID)
		row.Set("name", name)
		row.Set("pppoeUsername", pppoe)
		row.Set("routerId", routerID)
		row.Set("routerName", routerName)
		row.Set("status", status)
		row.Set("match", match)
		if matched {
			row.Set("invoiceRef", exportStrOrNil(invoiceRef))
			row.Set("billingName", exportStrOrNil(billingName))
		} else {
			row.Set("invoiceRef", nil)
			row.Set("billingName", nil)
		}
		billingRows = append(billingRows, row)
		var invoiceCell any = "-"
		if matched && invoiceRef != nil {
			invoiceCell = *invoiceRef
		}
		csv = append(csv, []any{
			customerID, name, pppoe, routerName, status, match,
			invoiceCell,
		})
	}
	rowRows.Close()
	if err := rowRows.Err(); err != nil {
		return nil, nil, 0, err
	}

	unmatched := []any{}
	var latestID string
	err = s.pool.QueryRow(ctx, `
		SELECT id::text FROM billing_sync_runs
		WHERE status = 'success'
		ORDER BY finished_at DESC, id DESC
		LIMIT 1`).Scan(&latestID)
	if err == nil {
		mRows, err := s.pool.Query(ctx, `
			SELECT invoice_ref, invoice_name, invoice_status,
			       reason
			FROM billing_mismatches
			WHERE run_id = $1::uuid
			ORDER BY id`, latestID)
		if err != nil {
			return nil, nil, 0, err
		}
		for mRows.Next() {
			var invoiceRef *string
			var invoiceName, invoiceStatus, reason string
			if err := mRows.Scan(&invoiceRef, &invoiceName,
				&invoiceStatus, &reason); err != nil {
				mRows.Close()
				return nil, nil, 0, err
			}
			ref := ""
			if invoiceRef != nil {
				ref = *invoiceRef
			}
			m := NewObj()
			m.Set("invoiceRef", ref)
			m.Set("pppoeUsername", invoiceName)
			m.Set("status", invoiceStatus)
			m.Set("reason", reason)
			unmatched = append(unmatched, m)
		}
		mRows.Close()
		if err := mRows.Err(); err != nil {
			return nil, nil, 0, err
		}
	} else if !isNoRows(err) {
		return nil, nil, 0, err
	}

	overview := NewObj()
	overview.Set("sync", sync)
	overview.Set("rows", billingRows)
	overview.Set("unmatched", unmatched)
	return overview, csv, len(billingRows), nil
}
