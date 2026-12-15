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

// Note adalah baris notes publik (tanpa user_id).
type Note struct {
	ID        string
	Title     string
	Content   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AdminNote adalah Note plus pemilik untuk daftar admin.
type AdminNote struct {
	Note
	OwnerName  *string
	OwnerEmail *string
}

// NotesStore membaca/menulis tabel notes yang sama dengan Next/Drizzle.
type NotesStore struct {
	pool *pgxpool.Pool
}

func NewNotesStore(pool *pgxpool.Pool) *NotesStore {
	return &NotesStore{pool: pool}
}

func (s *NotesStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

const noteColumns = `id::text, title, content, created_at, updated_at`

func scanNote(row pgx.Row) (*Note, error) {
	var n Note
	if err := row.Scan(&n.ID, &n.Title, &n.Content, &n.CreatedAt, &n.UpdatedAt); err != nil {
		return nil, err
	}
	return &n, nil
}

// ListNotes mengambil paling banyak limit baris milik user (pemanggil
// meminta limit+1 untuk hasMore), urutan created_at DESC, id DESC.
func (s *NotesStore) ListNotes(ctx context.Context, userID string, limit, offset int) ([]Note, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+noteColumns+` FROM notes WHERE user_id = $1
		 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`,
		userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("query notes: %w", err)
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, fmt.Errorf("scan notes: %w", err)
		}
		out = append(out, *n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query notes: %w", err)
	}
	return out, nil
}

// ListAnyNotes seperti ListNotes tanpa filter pemilik, join user.
func (s *NotesStore) ListAnyNotes(ctx context.Context, limit, offset int) ([]AdminNote, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT n.id::text, n.title, n.content, n.created_at, n.updated_at, u.name, u.email
		 FROM notes n INNER JOIN "user" u ON u.id = n.user_id
		 ORDER BY n.created_at DESC, n.id DESC LIMIT $1 OFFSET $2`,
		limit, offset)
	if err != nil {
		return nil, fmt.Errorf("query admin notes: %w", err)
	}
	defer rows.Close()
	out := []AdminNote{}
	for rows.Next() {
		var n AdminNote
		if err := rows.Scan(&n.ID, &n.Title, &n.Content, &n.CreatedAt, &n.UpdatedAt,
			&n.OwnerName, &n.OwnerEmail); err != nil {
			return nil, fmt.Errorf("scan admin notes: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query admin notes: %w", err)
	}
	return out, nil
}

// GetNote mengembalikan (nil, nil) bila tidak ada / bukan milik.
func (s *NotesStore) GetNote(ctx context.Context, userID, id string) (*Note, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	n, err := scanNote(s.pool.QueryRow(ctx,
		`SELECT `+noteColumns+` FROM notes WHERE id = $1::uuid AND user_id = $2`,
		id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query note: %w", err)
	}
	return n, nil
}

func (s *NotesStore) CreateNote(ctx context.Context, userID, title, content string) (*Note, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	n, err := scanNote(s.pool.QueryRow(ctx,
		`INSERT INTO notes (user_id, title, content) VALUES ($1, $2, $3)
		 RETURNING `+noteColumns,
		userID, title, content))
	if err != nil {
		return nil, fmt.Errorf("insert note: %w", err)
	}
	return n, nil
}

// UpdateNote mengubah hanya field yang hadir (pointer non-nil) dan
// updated_at dari jam aplikasi (meniru $onUpdate JS). (nil, nil) = 404.
func (s *NotesStore) UpdateNote(ctx context.Context, userID, id string, title, content *string, now time.Time) (*Note, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	sets := []string{}
	args := []any{id, userID}
	if title != nil {
		args = append(args, *title)
		sets = append(sets, fmt.Sprintf("title = $%d", len(args)))
	}
	if content != nil {
		args = append(args, *content)
		sets = append(sets, fmt.Sprintf("content = $%d", len(args)))
	}
	args = append(args, now)
	sets = append(sets, fmt.Sprintf("updated_at = $%d", len(args)))
	n, err := scanNote(s.pool.QueryRow(ctx,
		`UPDATE notes SET `+strings.Join(sets, ", ")+`
		 WHERE id = $1::uuid AND user_id = $2 RETURNING `+noteColumns,
		args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("update note: %w", err)
	}
	return n, nil
}

func (s *NotesStore) DeleteNote(ctx context.Context, userID, id string) (bool, error) {
	if err := s.checkPool(); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM notes WHERE id = $1::uuid AND user_id = $2`, id, userID)
	if err != nil {
		return false, fmt.Errorf("delete note: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *NotesStore) DeleteAnyNote(ctx context.Context, id string) (bool, error) {
	if err := s.checkPool(); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM notes WHERE id = $1::uuid`, id)
	if err != nil {
		return false, fmt.Errorf("delete admin note: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
