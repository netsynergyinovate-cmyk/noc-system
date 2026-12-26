package fase1

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/archive"
)

// PGStore adalah Repository di atas pool yang sama dengan main.go. Semua
// SQL berparameter $n; tidak ada interpolasi input pengguna.
type PGStore struct {
	pool    *pgxpool.Pool
	archive *archive.PGStore
}

func NewPGStore(pool *pgxpool.Pool) *PGStore {
	s := &PGStore{pool: pool}
	if pool != nil {
		s.archive = archive.NewPGStore(pool)
	}
	return s
}

func (s *PGStore) ConnectedDevices(ctx context.Context) (int, int, error) {
	if s.pool == nil {
		return 0, 0, ErrNoDB
	}
	type result struct {
		n   int
		err error
	}
	routersCh := make(chan result, 1)
	oltsCh := make(chan result, 1)
	go func() {
		var n int
		err := s.pool.QueryRow(ctx,
			`SELECT count(*)::int FROM routers WHERE status = 'aktif' AND last_seen_at IS NOT NULL`).Scan(&n)
		routersCh <- result{n, err}
	}()
	go func() {
		var n int
		err := s.pool.QueryRow(ctx,
			`SELECT count(*)::int FROM olts WHERE status = 'aktif' AND last_seen_at IS NOT NULL`).Scan(&n)
		oltsCh <- result{n, err}
	}()
	r, o := <-routersCh, <-oltsCh
	if r.err != nil {
		return 0, 0, r.err
	}
	if o.err != nil {
		return 0, 0, o.err
	}
	return r.n, o.n, nil
}

func (s *PGStore) AuditRows(ctx context.Context, q AuditRowsQuery) ([]AuditRow, error) {
	if s.pool == nil {
		return nil, ErrNoDB
	}
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if q.Before != nil {
		add("a.created_at < $%d", *q.Before)
	}
	if q.Action != "" {
		add("a.action = $%d", q.Action)
	}
	if q.UserID != "" {
		add("a.user_id = $%d", q.UserID)
	}
	if q.Q != "" {
		args = append(args, "%"+EscapeLike(q.Q)+"%")
		conds = append(conds, fmt.Sprintf("(a.target ILIKE $%d OR a.action ILIKE $%d)", len(args), len(args)))
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, q.Limit)
	sql := fmt.Sprintf(`
		SELECT a.id::text, a.user_id, a.action, a.target, a.detail, a.created_at, u.name, u.email
		FROM audit_log a
		LEFT JOIN "user" u ON u.id = a.user_id
		%s
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT $%d`, where, len(args))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditRow{}
	for rows.Next() {
		var r AuditRow
		if err := rows.Scan(&r.ID, &r.UserID, &r.Action, &r.Target, &r.Detail, &r.CreatedAt, &r.ActorName, &r.ActorEmail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PGStore) NetflowFlows(ctx context.Context, q NetflowFlowsQuery) ([]NetflowRow, error) {
	if s.pool == nil {
		return nil, ErrNoDB
	}
	conds := []string{"n.captured_at >= $1"}
	args := []any{q.Since}
	if q.RouterID != "" {
		args = append(args, q.RouterID)
		conds = append(conds, fmt.Sprintf("n.router_id = $%d::uuid", len(args)))
	}
	if q.Protocol != "" {
		args = append(args, q.Protocol)
		conds = append(conds, fmt.Sprintf("n.protocol = $%d", len(args)))
	}
	if q.Q != "" {
		args = append(args, "%"+EscapeLike(q.Q)+"%", q.Q)
		pattern, exact := len(args)-1, len(args)
		conds = append(conds, fmt.Sprintf(
			"(n.src_ip ILIKE $%d OR n.dst_ip ILIKE $%d OR n.src_port::text = $%d OR n.dst_port::text = $%d)",
			pattern, pattern, exact, exact))
	}
	args = append(args, q.Limit)
	sql := fmt.Sprintf(`
		SELECT n.id::text, n.router_id::text, r.name, n.src_ip, n.src_port,
		       n.dst_ip, n.dst_port, n.protocol, n.bytes, n.packets, n.captured_at
		FROM netflow_samples n
		LEFT JOIN routers r ON r.id = n.router_id
		WHERE %s
		ORDER BY n.bytes DESC, n.id ASC
		LIMIT $%d`, strings.Join(conds, " AND "), len(args))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NetflowRow{}
	for rows.Next() {
		var r NetflowRow
		if err := rows.Scan(&r.ID, &r.RouterID, &r.RouterName, &r.SrcIP, &r.SrcPort,
			&r.DstIP, &r.DstPort, &r.Protocol, &r.Bytes, &r.Packets, &r.CapturedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PGStore) NetflowHistoryRows(ctx context.Context, q NetflowHistoryQuery) ([]NetflowHistoryRow, error) {
	if s.pool == nil {
		return nil, ErrNoDB
	}
	// from/step konstanta int server, tetap diparameterkan.
	conds := []string{
		"captured_at > to_timestamp($3::float8)",
		"captured_at <= to_timestamp($4::float8)",
	}
	args := []any{q.FromSec, q.StepSec, float64(q.FromSec), float64(q.NowSec)}
	if q.RouterID != "" {
		args = append(args, q.RouterID)
		conds = append(conds, fmt.Sprintf("router_id = $%d::uuid", len(args)))
	}
	if q.Protocol != "" {
		args = append(args, q.Protocol)
		conds = append(conds, fmt.Sprintf("protocol = $%d", len(args)))
	}
	sql := fmt.Sprintf(`
		SELECT ceil((extract(epoch FROM captured_at) - $1::bigint) / $2::bigint)::int AS bucket,
		       protocol, dst_port,
		       sum(bytes)::float8, sum(packets)::float8
		FROM netflow_samples
		WHERE %s
		GROUP BY 1, 2, 3`, strings.Join(conds, " AND "))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NetflowHistoryRow{}
	for rows.Next() {
		var bucket int
		var r NetflowHistoryRow
		if err := rows.Scan(&bucket, &r.Protocol, &r.DstPort, &r.Bytes, &r.Packets); err != nil {
			return nil, err
		}
		r.Bucket = int64(bucket)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PGStore) NetflowAny(ctx context.Context) (bool, error) {
	if s.pool == nil {
		return false, ErrNoDB
	}
	var any bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM netflow_samples)`).Scan(&any)
	return any, err
}

func (s *PGStore) NetflowStatus(ctx context.Context, freshSince time.Time) (int, *time.Time, int, error) {
	if s.pool == nil {
		return 0, nil, 0, ErrNoDB
	}
	var total int
	var last *time.Time
	// count(*) tabel penuh (2,6 jt baris/48 jam) di HDD ORI >10 detik ->
	// status 500 timeout. Total cukup estimasi pg_class (akurat untuk
	// indikator demo/aktif), last dari index captured_at.
	if err := s.pool.QueryRow(ctx,
		`SELECT GREATEST(reltuples,0)::int FROM pg_class WHERE relname='netflow_samples'`).Scan(&total); err != nil {
		return 0, nil, 0, err
	}
	if err := s.pool.QueryRow(ctx,
		`SELECT captured_at FROM netflow_samples ORDER BY captured_at DESC LIMIT 1`).Scan(&last); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, 0, err
	}
	var activeRouters int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(DISTINCT router_id)::int FROM netflow_samples WHERE captured_at >= $1`,
		freshSince).Scan(&activeRouters); err != nil {
		return 0, nil, 0, err
	}
	return total, last, activeRouters, nil
}

func (s *PGStore) MetricsAggregates(ctx context.Context, now time.Time) (MetricsAggregates, error) {
	if s.pool == nil {
		return MetricsAggregates{}, ErrNoDB
	}
	var agg MetricsAggregates
	// isolir = coalesce(isolir_router, billing_status='isolir'); paid =
	// NOT isolir sehingga baris NULL tidak masuk keduanya (persis legacy).
	err := s.pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       (count(*) FILTER (WHERE is_online))::int,
		       (count(*) FILTER (WHERE is_online AND optical_power <= -26))::int,
		       (count(*) FILTER (WHERE is_online AND optical_power < -28))::int,
		       (count(*) FILTER (WHERE NOT coalesce(isolir_router, billing_status = 'isolir')))::int,
		       (count(*) FILTER (WHERE coalesce(isolir_router, billing_status = 'isolir')))::int
		FROM customers`).Scan(
		&agg.CustTotal, &agg.CustOnline, &agg.CustWeak, &agg.CustCritical,
		&agg.CustPaid, &agg.CustIsolated)
	if err != nil {
		return MetricsAggregates{}, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       (count(*) FILTER (WHERE status = 'aktif'))::int
		FROM routers`).Scan(&agg.RoutersTotal, &agg.RoutersActive)
	if err != nil {
		return MetricsAggregates{}, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       (count(*) FILTER (WHERE severity = 'critical'))::int,
		       (count(*) FILTER (WHERE severity = 'warning'))::int
		FROM alerts WHERE status = 'active'`).Scan(
		&agg.AlertsActive, &agg.AlertsCritical, &agg.AlertsWarning)
	if err != nil {
		return MetricsAggregates{}, err
	}
	// Sampel terbaru per router yang segar (<= 5 menit).
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (router_id) rx_mbps, tx_mbps
		FROM traffic_samples
		WHERE sampled_at >= $1
		ORDER BY router_id, sampled_at DESC`, now.Add(-5*time.Minute))
	if err != nil {
		return MetricsAggregates{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var t TrafficRate
		if err := rows.Scan(&t.RxMbps, &t.TxMbps); err != nil {
			return MetricsAggregates{}, err
		}
		agg.Traffic = append(agg.Traffic, t)
	}
	if err := rows.Err(); err != nil {
		return MetricsAggregates{}, err
	}
	return agg, nil
}

func (s *PGStore) RoutersForCPU(ctx context.Context) ([]RouterRef, error) {
	if s.pool == nil {
		return nil, ErrNoDB
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, name, status FROM routers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RouterRef{}
	for rows.Next() {
		var r RouterRef
		if err := rows.Scan(&r.ID, &r.Name, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PGStore) TrafficHistory(ctx context.Context, q TrafficHistoryQuery) ([]HistoryPoint, error) {
	if s.pool == nil || s.archive == nil {
		return nil, ErrNoDB
	}
	// SQL archive.PGStore.History sudah identik dengan versi Drizzle legacy.
	points, err := s.archive.History(ctx, archive.HistoryQuery{
		From:     time.Unix(q.FromSec, 0).UTC(),
		To:       time.Unix(q.ToSec, 0).UTC(),
		Step:     time.Duration(q.StepSec) * time.Second,
		RouterID: q.RouterID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]HistoryPoint, len(points))
	for i, p := range points {
		out[i] = HistoryPoint{At: p.At.Unix(), RxMbps: p.RxMbps, TxMbps: p.TxMbps}
	}
	return out, nil
}

func (s *PGStore) TrafficRouters(ctx context.Context, routerID string) ([]RouterRef, error) {
	if s.pool == nil {
		return nil, ErrNoDB
	}
	var rows interface {
		Next() bool
		Scan(...any) error
		Err() error
		Close()
	}
	var err error
	if routerID != "" {
		rows, err = s.pool.Query(ctx,
			`SELECT id::text, name, status FROM routers WHERE id = $1::uuid ORDER BY name, id`, routerID)
	} else {
		rows, err = s.pool.Query(ctx,
			`SELECT id::text, name, status FROM routers WHERE status = 'aktif' ORDER BY name, id`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RouterRef{}
	for rows.Next() {
		var r RouterRef
		if err := rows.Scan(&r.ID, &r.Name, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PersistTrafficSample menulis upsert traffic_samples pada detik terpotong
// lalu memperbarui last_seen_at waktu sampel penuh; kegagalan tulis
// melewatkan update (satu blok try legacy).
func (s *PGStore) PersistTrafficSample(ctx context.Context, routerID string, insertAt, lastSeenAt time.Time, rxMbps, txMbps float64) error {
	if s.pool == nil || s.archive == nil {
		return ErrNoDB
	}
	if _, err := s.archive.Insert(ctx, []archive.Sample{
		{RouterID: routerID, At: insertAt, RxMbps: rxMbps, TxMbps: txMbps},
	}); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE routers SET last_seen_at = $2 WHERE id = $1::uuid`, routerID, lastSeenAt)
	return err
}
