package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 23 alerts + tickets Jalur A: list/create/handle/
// notify/ticket dua permukaan/resend WA atas tabel alerts +
// whatsapp_recipients/whatsapp_logs existing. Nol skema
// baru. Semantik persis legacy alerts.service.ts +
// whatsapp.service.ts: audit handle/ticket di transaksi
// sama (gagal audit = rollback), create/notify/GET nol
// audit, resend audit fail-open di middleware handler.

type Batch23Store struct {
	pool *pgxpool.Pool
}

func NewBatch23Store(pool *pgxpool.Pool) *Batch23Store {
	return &Batch23Store{pool: pool}
}

func (s *Batch23Store) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// AlertRow23 satu baris alerts utuh (shaping di handler).
type AlertRow23 struct {
	ID                       string
	RouterID                 *string
	CustomerID               *string
	Type                     string
	Severity                 string
	Status                   string
	Title                    *string
	Message                  *string
	StartedAt                time.Time
	DetectedAt               time.Time
	EndedAt                  *time.Time
	TimeSource               string
	TimeUncertaintySeconds   int64
	EndTimeSource            *string
	EndTimeUncertaintySecond *int64
	HandledBy                *string
	HandledAt                *time.Time
	LocationName             *string
	LocationAddress          *string
	LocationOdp              *string
	Latitude                 *float64
	Longitude                *float64
	DetailRaw                []byte
	TicketStatus             string
	TicketPriority           string
	TicketNotes              *string
	ActionTaken              *string
	DispatchTechnician       *bool
	TechnicianName           *string
	CreatedAt                time.Time
	UpdatedAt                *time.Time
}

// DetailMap23 detail jsonb sebagai map; bukan objek = map
// kosong (legacy cast Record, akses field undefined).
func (r *AlertRow23) DetailMap23() map[string]any {
	out := map[string]any{}
	if len(r.DetailRaw) == 0 {
		return out
	}
	var m map[string]any
	if err := json.Unmarshal(r.DetailRaw, &m); err != nil || m == nil {
		return out
	}
	return m
}

const alertCols23 = `id::text, router_id::text, customer_id::text,
	type, severity, status, title, message, started_at,
	detected_at, ended_at, time_source, time_uncertainty_seconds,
	end_time_source, end_time_uncertainty_seconds, handled_by,
	handled_at, location_name, location_address, location_odp,
	latitude, longitude, detail, ticket_status, ticket_priority,
	ticket_notes, action_taken, dispatch_technician,
	technician_name, created_at, updated_at`

func scanAlert23(row pgx.Row) (*AlertRow23, error) {
	var r AlertRow23
	var detail []byte
	err := row.Scan(&r.ID, &r.RouterID, &r.CustomerID, &r.Type,
		&r.Severity, &r.Status, &r.Title, &r.Message, &r.StartedAt,
		&r.DetectedAt, &r.EndedAt, &r.TimeSource,
		&r.TimeUncertaintySeconds, &r.EndTimeSource,
		&r.EndTimeUncertaintySecond, &r.HandledBy, &r.HandledAt,
		&r.LocationName, &r.LocationAddress, &r.LocationOdp,
		&r.Latitude, &r.Longitude, &detail, &r.TicketStatus,
		&r.TicketPriority, &r.TicketNotes, &r.ActionTaken,
		&r.DispatchTechnician, &r.TechnicianName, &r.CreatedAt,
		&r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	r.DetailRaw = detail
	return &r, nil
}

type AlertListQuery23 struct {
	Status   string // active|resolved|all
	Type     string // "" absen
	Exclude  string
	Severity string
	FromSec  *int64
	ToSec    *int64
	Limit    int
	Offset   int64
}

type AlertListResult23 struct {
	Rows  []AlertRow23
	Total int64
}

// ListAlerts23 getAlertsList legacy: saringan status dari
// ended_at (bukan kolom status), from/to detik epoch ke
// started_at (ended_at untuk resolved), urut desc kolom
// itu tanpa tie-breaker (Q7 paritas), total where sama.
func (s *Batch23Store) ListAlerts23(ctx context.Context,
	q AlertListQuery23) (AlertListResult23, error) {
	if err := s.checkPool(); err != nil {
		return AlertListResult23{}, err
	}
	sortCol := "started_at"
	if q.Status == "resolved" {
		sortCol = "ended_at"
	}
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds,
			fmt.Sprintf(cond, len(args)))
	}
	switch q.Status {
	case "active":
		conds = append(conds, "ended_at IS NULL")
	case "resolved":
		conds = append(conds, "ended_at IS NOT NULL")
	}
	if q.Type != "" {
		add("type = $%d", q.Type)
	}
	if q.Exclude != "" {
		add("type <> $%d", q.Exclude)
	}
	if q.Severity != "" {
		add("severity = $%d", q.Severity)
	}
	if q.FromSec != nil {
		add(sortCol+" >= $%d",
			time.Unix(*q.FromSec, 0).UTC())
	}
	if q.ToSec != nil {
		add(sortCol+" <= $%d",
			time.Unix(*q.ToSec, 0).UTC())
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM alerts`+where,
		args...).Scan(&total); err != nil {
		return AlertListResult23{}, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+alertCols23+` FROM alerts`+where+
			` ORDER BY `+sortCol+` DESC LIMIT $`+
			fmt.Sprint(len(args)+1)+` OFFSET $`+
			fmt.Sprint(len(args)+2),
		append(args, q.Limit, q.Offset)...)
	if err != nil {
		return AlertListResult23{}, err
	}
	defer rows.Close()
	out := AlertListResult23{Rows: []AlertRow23{}, Total: total}
	for rows.Next() {
		r, err := scanAlert23(rows)
		if err != nil {
			return AlertListResult23{}, err
		}
		out.Rows = append(out.Rows, *r)
	}
	return out, rows.Err()
}

// CountAlerts23 untuk cabang demo tabel kosong legacy.
func (s *Batch23Store) CountAlerts23(ctx context.Context) (int64, error) {
	if err := s.checkPool(); err != nil {
		return 0, err
	}
	var n int64
	err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM alerts`).Scan(&n)
	return n, err
}

// GetAlert23 satu baris; absen = (nil, nil).
func (s *Batch23Store) GetAlert23(ctx context.Context,
	id string) (*AlertRow23, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	r, err := scanAlert23(s.pool.QueryRow(ctx,
		`SELECT `+alertCols23+` FROM alerts WHERE id = $1::uuid`,
		id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

type CreateAlert23 struct {
	Type            string
	Severity        string
	Title           string
	Message         string
	RouterID        *string
	CustomerID      *string
	LocationName    *string
	LocationAddress *string
	LocationOdp     *string
	Latitude        *float64
	Longitude       *float64
}

// CreateAlert23 INSERT createAlert legacy (default kolom
// DB: status active, started/detected now, poll, detail
// {}, tiket open/medium). FK tak-ada = error DB (500
// generik handler, Q5 paritas). Nol audit.
func (s *Batch23Store) CreateAlert23(ctx context.Context,
	in CreateAlert23) (*AlertRow23, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	return scanAlert23(s.pool.QueryRow(ctx,
		`INSERT INTO alerts (type, severity, title, message,
			router_id, customer_id, location_name,
			location_address, location_odp, latitude, longitude)
		VALUES ($1,$2,$3,$4,$5::uuid,$6::uuid,$7,$8,$9,$10,$11)
		RETURNING `+alertCols23,
		in.Type, in.Severity, in.Title, in.Message, in.RouterID,
		in.CustomerID, in.LocationName, in.LocationAddress,
		in.LocationOdp, in.Latitude, in.Longitude))
}

// HandleOutcome23 hasil markAlertHandled legacy.
type HandleOutcome23 int

const (
	HandleOK23 HandleOutcome23 = iota
	HandleNotFound23
	HandleNotActive23
)

// HandleAlert23 satu UPDATE bersyarat status=active DAN
// ended_at IS NULL + audit alert_handle transaksi sama
// (gagal audit = rollback, bukan fail-open).
func (s *Batch23Store) HandleAlert23(ctx context.Context,
	id, operator, userID string, now time.Time,
) (*AlertRow23, HandleOutcome23, error) {
	if err := s.checkPool(); err != nil {
		return nil, HandleNotFound23, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, HandleNotFound23, err
	}
	defer tx.Rollback(ctx)
	row, err := scanAlert23(tx.QueryRow(ctx,
		`UPDATE alerts SET status='handled', ended_at=$2,
			end_time_source='operator',
			end_time_uncertainty_seconds=0, handled_by=$3,
			handled_at=$2, updated_at=$2
		WHERE id=$1::uuid AND ended_at IS NULL
			AND status='active'
		RETURNING `+alertCols23, id, now, operator))
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM alerts
				WHERE id=$1::uuid)`, id).Scan(&exists); err != nil {
			return nil, HandleNotFound23, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, HandleNotFound23, err
		}
		if exists {
			return nil, HandleNotActive23, nil
		}
		return nil, HandleNotFound23, nil
	}
	if err != nil {
		return nil, HandleNotFound23, err
	}
	detail, err := sanitizeAuditServiceDetail(
		map[string]any{"actor": operator})
	if err != nil {
		return nil, HandleNotFound23, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1,'alert_handle',$2,$3::jsonb)`,
		userID, id, detail); err != nil {
		return nil, HandleNotFound23, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, HandleNotFound23, err
	}
	return row, HandleOK23, nil
}

type UpdateTicket23 struct {
	Status             string
	Priority           string
	Notes              string
	ActionTaken        *string
	DispatchTechnician bool
	TechnicianName     *string
}

// UpdateTicket23 updateAlertTicket legacy: UPDATE kolom
// tiket tanpa syarat status; status resolved + baris
// pra-update active/ended null = UPDATE handled kedua
// bersyarat; audit ticket_update transaksi sama (gagal =
// rollback). Absen = (nil, false, nil) tanpa audit.
func (s *Batch23Store) UpdateTicket23(ctx context.Context,
	id string, up UpdateTicket23, operator, userID string,
	now time.Time) (*AlertRow23, bool, error) {
	if err := s.checkPool(); err != nil {
		return nil, false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	row, err := scanAlert23(tx.QueryRow(ctx,
		`UPDATE alerts SET ticket_status=$2,
			ticket_priority=$3, ticket_notes=$4,
			action_taken=$5, dispatch_technician=$6,
			technician_name=$7, updated_at=$8
		WHERE id=$1::uuid
		RETURNING `+alertCols23,
		id, up.Status, up.Priority, up.Notes, up.ActionTaken,
		up.DispatchTechnician, up.TechnicianName, now))
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return nil, false, err
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	handled := false
	if up.Status == "resolved" && row.EndedAt == nil &&
		row.Status == "active" {
		h, err := scanAlert23(tx.QueryRow(ctx,
			`UPDATE alerts SET status='handled', ended_at=$2,
				end_time_source='operator',
				end_time_uncertainty_seconds=0,
				handled_by=$3, handled_at=$2, updated_at=$2
			WHERE id=$1::uuid AND ended_at IS NULL
				AND status='active'
			RETURNING `+alertCols23, id, now, operator))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, false, err
		}
		if err == nil {
			row = h
			handled = true
		}
	}
	detail, err := sanitizeAuditServiceDetail(map[string]any{
		"actor": operator, "status": up.Status,
		"priority":           up.Priority,
		"dispatchTechnician": up.DispatchTechnician,
		"handled":            handled,
	})
	if err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1,'ticket_update',$2,$3::jsonb)`,
		userID, id, detail); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return row, true, nil
}

// OperatorName23 nama operator legacy per jalur auth
// (pola OperatorName22, korpus gerbang Batch 23): sesi
// cookie/JWT session.user.name = user.name || claims.sub
// (id user), email tidak pernah dipakai; api-key
// owner.name || owner.email. User absen = "" (handler
// tetap jalan, audit user_id FK yang memutuskan).
func (s *Batch23Store) OperatorName23(ctx context.Context,
	userID string, viaAPIKey bool) (string, error) {
	if err := s.checkPool(); err != nil {
		return "", err
	}
	var name, email *string
	err := s.pool.QueryRow(ctx,
		`SELECT name, email FROM "user" WHERE id=$1`,
		userID).Scan(&name, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if name != nil && *name != "" {
		return *name, nil
	}
	if viaAPIKey {
		if email != nil {
			return *email, nil
		}
		return "", nil
	}
	return userID, nil
}

// RouterName23 nama router untuk templat WA; absen/nama
// kosong = nil (handler memakai "-").
func (s *Batch23Store) RouterName23(ctx context.Context,
	routerID string) (*string, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var name *string
	err := s.pool.QueryRow(ctx,
		`SELECT name FROM routers WHERE id=$1::uuid`,
		routerID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return name, err
}

// --- WhatsApp (broadcast/send/retry legacy) ---

type WARecipient23 struct {
	ID     string
	Name   string
	Target string
}

// ListActiveRecipients23 semua penerima is_active tanpa
// urutan eksplisit (paritas broadcastWhatsappMessage).
func (s *Batch23Store) ListActiveRecipients23(
	ctx context.Context) ([]WARecipient23, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, name, target
		FROM whatsapp_recipients WHERE is_active = true`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WARecipient23{}
	for rows.Next() {
		var r WARecipient23
		if err := rows.Scan(&r.ID, &r.Name, &r.Target); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertWALog23 log pending dulu (sendWhatsappMessage).
func (s *Batch23Store) InsertWALog23(ctx context.Context,
	recipientID *string, target, name, message string,
	alertKind *string) (string, error) {
	if err := s.checkPool(); err != nil {
		return "", err
	}
	var id string
	err := s.pool.QueryRow(ctx,
		`INSERT INTO whatsapp_logs (recipient_id,
			recipient_target, recipient_name, message,
			alert_kind, status)
		VALUES ($1::uuid,$2,$3,$4,$5,'pending')
		RETURNING id::text`,
		recipientID, target, name, message, alertKind).Scan(&id)
	return id, err
}

// UpdateWALog23 hasil kirim: sent+sentAt+error null atau
// failed+error (sent_at tak disentuh jalur gagal).
func (s *Batch23Store) UpdateWALog23(ctx context.Context,
	id string, ok bool, errMsg string, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	if ok {
		_, err := s.pool.Exec(ctx,
			`UPDATE whatsapp_logs SET status='sent',
				sent_at=$2, error=NULL WHERE id=$1::uuid`,
			id, now)
		return err
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE whatsapp_logs SET status='failed', error=$2
		WHERE id=$1::uuid`, id, errMsg)
	return err
}

type WAFailedLog23 struct {
	ID     string
	Target string
	Msg    string
}

// ListFailedWALogs23 retryFailedWhatsappLogs: maks limit
// baris failed created_at >= since, tertua dulu. Tanpa
// claim/lock (dobel kirim serentak Q3 paritas).
func (s *Batch23Store) ListFailedWALogs23(ctx context.Context,
	since time.Time, limit int) ([]WAFailedLog23, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, recipient_target, message
		FROM whatsapp_logs
		WHERE status='failed' AND created_at >= $1
		ORDER BY created_at ASC LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WAFailedLog23{}
	for rows.Next() {
		var r WAFailedLog23
		if err := rows.Scan(&r.ID, &r.Target, &r.Msg); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateRetryWALog23 baris sama diperbarui: sukses sent+
// sentAt+error null; gagal hanya error (status tetap
// failed, sent_at tak disentuh) persis retry save legacy.
func (s *Batch23Store) UpdateRetryWALog23(ctx context.Context,
	id string, ok bool, errMsg string, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	if ok {
		_, err := s.pool.Exec(ctx,
			`UPDATE whatsapp_logs SET status='sent',
				sent_at=$2, error=NULL WHERE id=$1::uuid`,
			id, now)
		return err
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE whatsapp_logs SET error=$2 WHERE id=$1::uuid`,
		id, errMsg)
	return err
}
