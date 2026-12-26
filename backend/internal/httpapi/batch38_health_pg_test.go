package httpapi

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 38 PG efemeral asli, bukti negatif: health
// tanpa DB, jadi fixture sesi/api-key/audit di-seed,
// hash+jumlah baris dicatat, endpoint dipanggil
// berkali-kali, lalu hash/jumlah terbukti tidak
// berubah dan audit nol baris baru. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG nol SKIP).
func TestBatch38HealthPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	dbName := "b38test_" + suffix[len(suffix)-10:]
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE "`+dbName+`" WITH (FORCE)`)
	}()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = dbName
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, stmt := range []string{
		`CREATE TABLE session (id text PRIMARY KEY, user_id text)`,
		`INSERT INTO session VALUES ('sesi-sintetis','admin-1')`,
		`CREATE TABLE api_key (id text PRIMARY KEY, owner_id text)`,
		`INSERT INTO api_key VALUES ('kunci-sintetis','admin-1')`,
		`CREATE TABLE audit_log (id bigint PRIMARY KEY, action text)`,
		`INSERT INTO audit_log VALUES (1,'fixture')`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		var s string
		err := pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM session)::text || '/' ||
			(SELECT md5(coalesce(string_agg(id||':'||user_id, ',' ORDER BY id),'')) FROM session) || '/' ||
			(SELECT count(*) FROM api_key)::text || '/' ||
			(SELECT md5(coalesce(string_agg(id||':'||owner_id, ',' ORDER BY id),'')) FROM api_key) || '/' ||
			(SELECT count(*) FROM audit_log)::text || '/' ||
			(SELECT md5(coalesce(string_agg(id::text||':'||action, ',' ORDER BY id),'')) FROM audit_log)`).Scan(&s)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()

	// Options kosong: handler tidak menerima pool sama
	// sekali, walau PG tersedia di proses tes.
	// Logger discard saja (middleware log existing);
	// store/guard/Options domain kosong total.
	h := NewHandler(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	for i := 0; i < 5; i++ {
		for _, tc := range []struct {
			method  string
			headers map[string]string
			want    int
		}{
			{http.MethodGet, nil, 200},
			{http.MethodGet, map[string]string{"Cookie": "sesi=asal"}, 200},
			{http.MethodGet, map[string]string{"Authorization": "Bearer asal"}, 200},
			{http.MethodHead, nil, 200},
			{http.MethodPost, nil, 405},
		} {
			req := httptest.NewRequest(tc.method, "/api/health?x=1", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%s iterasi %d: %d", tc.method, i, rec.Code)
			}
		}
	}
	if after := snapshot(); after != before {
		t.Fatalf("fixture berubah: sebelum %s sesudah %s", before, after)
	}
}
