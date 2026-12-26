package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Tip adalah satu konten tutorial per halaman. Metrics/Troubleshooting
// diteruskan apa adanya sebagai JSON mentah (jsonb menormalisasi).
type Tip struct {
	PagePath        string          `json:"pagePath"`
	PageTitle       string          `json:"pageTitle"`
	Summary         string          `json:"summary"`
	Metrics         json.RawMessage `json:"metrics"`
	Troubleshooting json.RawMessage `json:"troubleshooting"`
}

// TutorialStore membaca/menulis tutorial_content (tabel runtime, bukan
// migrasi Drizzle). Ensure-table + seed sekali per proses; gagal dicoba
// lagi pada request berikutnya. Error dikembalikan ke pemanggil yang
// menelannya persis legacy.
type TutorialStore struct {
	pool *pgxpool.Pool
	seed []Tip

	mu      sync.Mutex
	ensured bool
}

func NewTutorialStore(pool *pgxpool.Pool, seed []Tip) *TutorialStore {
	return &TutorialStore{pool: pool, seed: seed}
}

func (s *TutorialStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

func (s *TutorialStore) ensure(ctx context.Context) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ensured {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tutorial ensure: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS "tutorial_content" (
			id text PRIMARY KEY,
			page_title text NOT NULL,
			summary text NOT NULL,
			metrics jsonb NOT NULL DEFAULT '[]',
			troubleshooting jsonb NOT NULL DEFAULT '[]',
			created_at timestamp with time zone DEFAULT now() NOT NULL,
			updated_at timestamp with time zone DEFAULT now() NOT NULL
		)`); err != nil {
		return fmt.Errorf("create tutorial_content: %w", err)
	}
	var count int64
	if err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM "tutorial_content"`).Scan(&count); err != nil {
		return fmt.Errorf("count tutorial_content: %w", err)
	}
	if count == 0 {
		for _, tip := range s.seed {
			if _, err := tx.Exec(ctx,
				`INSERT INTO "tutorial_content" (id, page_title, summary, metrics, troubleshooting)
				 VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id) DO NOTHING`,
				tip.PagePath, tip.PageTitle, tip.Summary,
				rawOrEmptyArray(tip.Metrics), rawOrEmptyArray(tip.Troubleshooting)); err != nil {
				return fmt.Errorf("seed tutorial_content: %w", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tutorial ensure: %w", err)
	}
	s.ensured = true
	return nil
}

func rawOrEmptyArray(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "[]"
	}
	return string(raw)
}

func scanTip(row pgx.Row) (*Tip, error) {
	var tip Tip
	var metrics, troubleshooting []byte
	if err := row.Scan(&tip.PagePath, &tip.PageTitle, &tip.Summary,
		&metrics, &troubleshooting); err != nil {
		return nil, err
	}
	tip.Metrics = normalizeTipJSON(metrics)
	tip.Troubleshooting = normalizeTipJSON(troubleshooting)
	return &tip, nil
}

// GetTip mengembalikan (nil, nil) bila baris tidak ada.
func (s *TutorialStore) GetTip(ctx context.Context, pagePath string) (*Tip, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	tip, err := scanTip(s.pool.QueryRow(ctx,
		`SELECT id, page_title, summary, metrics, troubleshooting
		 FROM tutorial_content WHERE id = $1`, pagePath))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query tutorial_content: %w", err)
	}
	return tip, nil
}

// ListTips mengembalikan semua baris urut id (deterministik).
func (s *TutorialStore) ListTips(ctx context.Context) ([]Tip, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id, page_title, summary, metrics, troubleshooting
		 FROM tutorial_content ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query tutorial_content: %w", err)
	}
	defer rows.Close()
	out := []Tip{}
	for rows.Next() {
		tip, err := scanTip(rows)
		if err != nil {
			return nil, fmt.Errorf("scan tutorial_content: %w", err)
		}
		out = append(out, *tip)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query tutorial_content: %w", err)
	}
	return out, nil
}

// SaveTip upsert; created_at tidak berubah pada timpa.
func (s *TutorialStore) SaveTip(ctx context.Context, tip Tip) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO tutorial_content
			(id, page_title, summary, metrics, troubleshooting, updated_at)
		 VALUES ($1, $2, $3, $4, $5, NOW())
		 ON CONFLICT (id) DO UPDATE SET page_title = EXCLUDED.page_title,
			summary = EXCLUDED.summary, metrics = EXCLUDED.metrics,
			troubleshooting = EXCLUDED.troubleshooting, updated_at = NOW()`,
		tip.PagePath, tip.PageTitle, tip.Summary,
		rawOrEmptyArray(tip.Metrics), rawOrEmptyArray(tip.Troubleshooting)); err != nil {
		return fmt.Errorf("upsert tutorial_content: %w", err)
	}
	return nil
}

// normalizeTipJSON meniru driver pg legacy: jsonb
// diparse jadi nilai JS lalu JSON.stringify, jadi angka
// ternormalisasi float64 (1.50 -> 1.5, di luar float64
// -> null) bukan teks jsonb mentah, urutan kunci jsonb
// dipertahankan (korpus gerbang Batch 32).
func normalizeTipJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(raw)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var buf bytes.Buffer
	if err := writeTipJSONValue(dec, &buf); err != nil {
		return json.RawMessage(raw)
	}
	return json.RawMessage(buf.Bytes())
}

func writeTipJSONValue(dec *json.Decoder, buf *bytes.Buffer) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			buf.WriteByte('{')
			first := true
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				if !first {
					buf.WriteByte(',')
				}
				first = false
				key, _ := keyTok.(string)
				writeTipJSONString(buf, key)
				buf.WriteByte(':')
				if err := writeTipJSONValue(dec, buf); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return err
			}
			buf.WriteByte('}')
		case '[':
			buf.WriteByte('[')
			first := true
			for dec.More() {
				if !first {
					buf.WriteByte(',')
				}
				first = false
				if err := writeTipJSONValue(dec, buf); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return err
			}
			buf.WriteByte(']')
		default:
			return fmt.Errorf("delim jsonb tak terduga %q", t)
		}
	case json.Number:
		f, ferr := t.Float64()
		if ferr != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			buf.WriteString("null")
		} else {
			buf.WriteString(JSNumberToString(f))
		}
	case string:
		writeTipJSONString(buf, t)
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("token jsonb tak terduga %T", tok)
	}
	return nil
}

func writeTipJSONString(buf *bytes.Buffer, s string) {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	buf.Truncate(buf.Len() - 1)
}
