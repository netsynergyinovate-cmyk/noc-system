package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 3 feature-markers: tabel/service Next yang sama (deploy
// kembar tetap memakainya). List ORDER BY created_at DESC, id DESC
// (tiebreak disetujui; legacy tanpa tiebreak).

// FeatureMarker urut field persis markerFields service Next.
type FeatureMarker struct {
	ID              string
	UserID          string
	UserEmail       string
	UserRole        string
	PagePath        string
	PageTitle       string
	ElementSelector string
	ElementText     string
	FeatureName     string
	Category        string
	Frequency       string
	Notes           string
	Status          string
	DeveloperNotes  string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type CreateFeatureMarkerInput struct {
	PagePath        string
	PageTitle       string
	ElementSelector string
	ElementText     string
	FeatureName     string
	Category        string
	Frequency       string
	Notes           string
}

// FeatureMarkerFilter: string kosong = filter dilewati (handler sudah
// trim pagePath/userRole/search; category/status enum tervalidasi).
type FeatureMarkerFilter struct {
	PagePath string
	Category string
	UserRole string
	Status   string
	Search   string
}

type FeatureMarkerStats struct {
	Total          int64
	FrequentlyUsed int64
	RarelyUsed     int64
	BugIssues      int64
	Improvements   int64
	Unreviewed     int64
}

type FeatureMarkersStore struct {
	pool *pgxpool.Pool
}

func NewFeatureMarkersStore(pool *pgxpool.Pool) *FeatureMarkersStore {
	return &FeatureMarkersStore{pool: pool}
}

func (s *FeatureMarkersStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

const featureMarkerColumns = `id::text, user_id, user_email, user_role, page_path, page_title,
	element_selector, element_text, feature_name, category, frequency, notes,
	status, developer_notes, created_at, updated_at`

func scanFeatureMarker(row pgx.Row) (*FeatureMarker, error) {
	var m FeatureMarker
	if err := row.Scan(&m.ID, &m.UserID, &m.UserEmail, &m.UserRole, &m.PagePath,
		&m.PageTitle, &m.ElementSelector, &m.ElementText, &m.FeatureName,
		&m.Category, &m.Frequency, &m.Notes, &m.Status, &m.DeveloperNotes,
		&m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	return &m, nil
}

// ListFeatureMarkers mengambil paling banyak limit baris (pemanggil
// meminta limit+1). Wildcard search tidak di-escape (paritas ILIKE).
func (s *FeatureMarkersStore) ListFeatureMarkers(ctx context.Context, filter FeatureMarkerFilter, limit, offset int) ([]FeatureMarker, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var conds []string
	var args []any
	add := func(cond string, value any) {
		args = append(args, value)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if filter.PagePath != "" {
		add("page_path = $%d", filter.PagePath)
	}
	if filter.Category != "" {
		add("category = $%d", filter.Category)
	}
	if filter.UserRole != "" {
		add("user_role = $%d", filter.UserRole)
	}
	if filter.Status != "" {
		add("status = $%d", filter.Status)
	}
	if filter.Search != "" {
		pattern := "%" + filter.Search + "%"
		args = append(args, pattern)
		n := len(args)
		conds = append(conds, fmt.Sprintf(
			"(feature_name ILIKE $%d OR notes ILIKE $%d OR element_text ILIKE $%d OR user_email ILIKE $%d)",
			n, n, n, n))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx,
		`SELECT `+featureMarkerColumns+` FROM feature_markers`+where+
			fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`,
				len(args)-1, len(args)),
		args...)
	if err != nil {
		return nil, fmt.Errorf("query feature_markers: %w", err)
	}
	defer rows.Close()
	out := []FeatureMarker{}
	for rows.Next() {
		m, err := scanFeatureMarker(rows)
		if err != nil {
			return nil, fmt.Errorf("scan feature_markers: %w", err)
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query feature_markers: %w", err)
	}
	return out, nil
}

// FeatureMarkerStats global tanpa filter, query terpisah (paritas).
func (s *FeatureMarkersStore) FeatureMarkerStats(ctx context.Context) (FeatureMarkerStats, error) {
	if err := s.checkPool(); err != nil {
		return FeatureMarkerStats{}, err
	}
	var st FeatureMarkerStats
	err := s.pool.QueryRow(ctx,
		`SELECT count(*),
		   count(*) FILTER (WHERE category = 'used_frequently'),
		   count(*) FILTER (WHERE category = 'rarely_used'),
		   count(*) FILTER (WHERE category = 'bug_issue'),
		   count(*) FILTER (WHERE category = 'improvement'),
		   count(*) FILTER (WHERE status = 'baru')
		 FROM feature_markers`).Scan(&st.Total, &st.FrequentlyUsed,
		&st.RarelyUsed, &st.BugIssues, &st.Improvements, &st.Unreviewed)
	if err != nil {
		return FeatureMarkerStats{}, fmt.Errorf("stats feature_markers: %w", err)
	}
	return st, nil
}

// CreateFeatureMarker: snapshot userEmail dari baris user aktor saat
// insert (Actor Go tanpa email), userRole snapshot pemanggil.
// User hilang di tengah = 0 baris = error (500, setara FK legacy).
func (s *FeatureMarkersStore) CreateFeatureMarker(ctx context.Context, actorID, roleSnapshot string, in CreateFeatureMarkerInput) (*FeatureMarker, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	m, err := scanFeatureMarker(s.pool.QueryRow(ctx,
		`INSERT INTO feature_markers
		   (user_id, user_email, user_role, page_path, page_title,
		    element_selector, element_text, feature_name, category,
		    frequency, notes, status, developer_notes)
		 SELECT $1, u.email, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'baru', ''
		 FROM "user" u WHERE u.id = $1
		 RETURNING `+featureMarkerColumns,
		actorID, roleSnapshot, in.PagePath, in.PageTitle, in.ElementSelector,
		in.ElementText, in.FeatureName, in.Category, in.Frequency, in.Notes))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errors.New("user aktor tidak ditemukan")
	}
	if err != nil {
		return nil, fmt.Errorf("insert feature_markers: %w", err)
	}
	return m, nil
}

func (s *FeatureMarkersStore) GetFeatureMarker(ctx context.Context, id string) (*FeatureMarker, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	m, err := scanFeatureMarker(s.pool.QueryRow(ctx,
		`SELECT `+featureMarkerColumns+` FROM feature_markers WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query feature_marker: %w", err)
	}
	return m, nil
}

// UpdateFeatureMarker parsial sejati; updated_at jam aplikasi
// (meniru $onUpdate JS). (nil, nil) = 404.
func (s *FeatureMarkersStore) UpdateFeatureMarker(ctx context.Context, id string, status, developerNotes *string, now time.Time) (*FeatureMarker, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	sets := []string{}
	args := []any{id}
	if status != nil {
		args = append(args, *status)
		sets = append(sets, fmt.Sprintf("status = $%d", len(args)))
	}
	if developerNotes != nil {
		args = append(args, *developerNotes)
		sets = append(sets, fmt.Sprintf("developer_notes = $%d", len(args)))
	}
	args = append(args, now)
	sets = append(sets, fmt.Sprintf("updated_at = $%d", len(args)))
	m, err := scanFeatureMarker(s.pool.QueryRow(ctx,
		`UPDATE feature_markers SET `+strings.Join(sets, ", ")+
			` WHERE id = $1::uuid RETURNING `+featureMarkerColumns,
		args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("update feature_marker: %w", err)
	}
	return m, nil
}

func (s *FeatureMarkersStore) DeleteFeatureMarker(ctx context.Context, id string) (bool, error) {
	if err := s.checkPool(); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM feature_markers WHERE id = $1::uuid`, id)
	if err != nil {
		return false, fmt.Errorf("delete feature_marker: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
