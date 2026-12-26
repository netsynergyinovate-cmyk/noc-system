package store

// Batch 34 migrations 7 endpoint-method (sisa
// 46->39/370): list/history/status/version GET +
// run/verify/version POST. Runner DDL Drizzle paritas
// legacy schema-migration-runner.service persis:
// katalog journal+SQL, pending dari maksimum
// created_at tracker, advisory lock memblokir
// 727274001 satu koneksi, transaksi per migrasi,
// catat migration_failures, retry 3x jeda 1/2 dtk
// (run+version), verify runner dua kali tanpa retry,
// timescale ditelan jadi {enabled,reason}, GET-
// menulis ensure tabel pelacak 3/4, audit nol 7/7.
//
// Bahan migrasi: image backend tidak membawa
// drizzle/ (build context ./backend), jadi katalog
// di-embed salinan byte-identik di
// migrations_drizzle/ (60 SQL + meta/_journal.json;
// hash tracker = SHA-256 isi file, drift satu byte =
// hash mismatch). Tes embed membandingkan byte-per-
// byte terhadap drizzle/ akar repo bila pohon utuh
// ada. DRIZZLE_MIGRATIONS_DIR non-kosong menimpa
// embed dengan folder disk persis legacy (resolve
// relatif cwd); kosong = embed (legacy: <cwd>/
// drizzle di app). Kepemilikan migrasi + backup
// sebelum run pertama lewat Go = keputusan K/Q
// blocker flag RUN, bukan klaim produksi siap di
// sini. Log tidak memuat SQL/statement/secret/PII:
// handler hanya mencatat templat path + kelas error
// (legacy console.log alasan gagal = deviasi redaksi
// tercatat).

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations_drizzle/*.sql migrations_drizzle/meta/_journal.json
var migrationsEmbed34 embed.FS

const (
	AdvisoryLockKey34 = "727274001"
	TrackerTable34    = `drizzle."__drizzle_migrations"`
	statementBreak34  = "--> statement-breakpoint"
	advisoryLockNum34 = int64(727274001)
	timescaleRetain34 = 30
)

type PlanEntry34 struct {
	Idx          float64 // NaN = idx hilang (undefined JS)
	Tag          string
	TagPresent   bool    // false = tag hilang (undefined JS)
	FolderMillis float64 // NaN = when hilang
	Hash         string
	Statements   []string
}

type AppliedRow34 struct {
	ID            any // nilai node-pg apa adanya (null bila NULL)
	Hash          any
	CreatedAt     any     // bigint keluar string, NULL = nil
	CreatedMillis float64 // Number(created_at); NULL = 0
}

type HashMismatch34 struct {
	Tag      any
	Expected string
	Actual   any
}

type Status34 struct {
	TrackerExists  bool
	TotalCount     int
	AppliedCount   int
	PendingCount   int
	Pending        []any
	IsUpToDate     bool
	LastAppliedAt  *string
	HashValid      bool
	HashMismatches []HashMismatch34
}

type Failure34 struct {
	Tag             string
	Name            string
	Error           string
	FailedStatement *string
	At              string
	RemediationHint *string
}

type Item34 struct {
	Idx               any // float64; nil = idx undefined (field hilang)
	Tag               any // string; nil = tag undefined (field hilang)
	Name              string
	Description       string
	FolderMillis      any
	AppliedAt         string
	Status            string
	StatementsCount   int
	DurationMs        int64
	Hash              any
	Batch             any
	AppliedBy         string
	StatementsSummary []string
	ErrorMessage      *string
	FailedStatement   *string
	RemediationHint   *string
	RollbackExecuted  bool // hanya tampil bila true (failed)
}

type Overview34 struct {
	TotalMigrations   int
	AppliedMigrations int
	PendingMigrations int
	FailedMigrations  int
	IsUpToDate        bool
	Status            string
	LastAppliedAt     *string
	LastFailure       *Failure34
}

type RealData34 struct {
	Overview Overview34
	Items    []Item34
}

type Timescale34 struct {
	Enabled      bool
	Reason       *string
	IsHypertable bool // hanya tampil bila true
}

type RunnerResult34 struct {
	DryRun     bool
	Pending    []any
	Applied    []any
	Timescale  *Timescale34 // nil = field absen
	DurationMs int64
}

type VerifyResult34 struct {
	Idempotent     bool
	First, Second  RunnerResult34
	ReAppliedCount int
	Status         Status34
}

type VersionRow34 struct {
	ID                any
	Version           any
	MigratedAt        any // ISO string; nil = NULL
	MigrationsApplied any
	Details           json.RawMessage // nil = NULL
}

type UpgradeReport34 struct {
	PreviousVersion   *string
	CurrentVersion    string
	IsUpgrade         bool
	MigrationsApplied []any
	DurationMs        int64
}

// querier34 = pool atau satu koneksi khusus (lock/
// transaksi runner wajib satu koneksi persis legacy).
type querier34 interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type Batch34Store struct {
	pool   *pgxpool.Pool
	folder string // DRIZZLE_MIGRATIONS_DIR; kosong = embed
	// planOverride + sleep hanya untuk tes PG efemeral
	// fixture kecil (katalog produksi tidak pernah
	// dijalankan ke DB tes selain efemeral lokal).
	planOverride []PlanEntry34
	sleep        func(time.Duration)
	now          func() time.Time
}

func NewBatch34Store(pool *pgxpool.Pool, migrationsDir string) *Batch34Store {
	return &Batch34Store{pool: pool, folder: migrationsDir,
		sleep: time.Sleep, now: time.Now}
}

// --- katalog ---

type journal34 struct {
	Entries []struct {
		Idx  *float64 `json:"idx"`
		When *float64 `json:"when"`
		Tag  *string  `json:"tag"`
	} `json:"entries"`
}

// decodeUTF8Node34 meniru readFile(path,"utf8") Node
// (WHATWG UTF-8 decoder): byte rusak diganti U+FFFD
// per subpart maksimal, bukan per run invalid.
func decodeUTF8Node34(b []byte) string {
	var out []rune
	i := 0
	for i < len(b) {
		c := b[i]
		if c < 0x80 {
			out = append(out, rune(c))
			i++
			continue
		}
		var need int
		var lo, hi byte = 0x80, 0xBF
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c == 0xE0:
			need, lo = 2, 0xA0
		case c >= 0xE1 && c <= 0xEC:
			need = 2
		case c == 0xED:
			need, hi = 2, 0x9F
		case c >= 0xEE && c <= 0xEF:
			need = 2
		case c == 0xF0:
			need, lo = 3, 0x90
		case c >= 0xF1 && c <= 0xF3:
			need = 3
		case c == 0xF4:
			need, hi = 3, 0x8F
		default:
			out = append(out, '\uFFFD')
			i++
			continue
		}
		// Kumpulkan continuation valid (byte pertama
		// rentang khusus); gagal di tengah = satu
		// U+FFFD untuk subpart yang sudah valid.
		valid := 0
		for valid < need && i+1+valid < len(b) {
			cb := b[i+1+valid]
			l, h := byte(0x80), byte(0xBF)
			if valid == 0 {
				l, h = lo, hi
			}
			if cb < l || cb > h {
				break
			}
			valid++
		}
		if valid < need {
			out = append(out, '\uFFFD')
			i += 1 + valid
			continue
		}
		r, _ := utf8.DecodeRune(b[i : i+1+need])
		out = append(out, r)
		i += 1 + need
	}
	return string(out)
}

// jsTrim34 meniru String.prototype.trim JS (termasuk
// U+FEFF/BOM, yang strings.TrimSpace Go tidak buang).
func jsTrim34(s string) string {
	return strings.Trim(s, " \t\n\v\f\r\u00a0\u1680"+
		"\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a"+
		"\u2028\u2029\u202f\u205f\u3000\ufeff")
}

// jsLower34 meniru String.prototype.toLowerCase JS:
// İ -> i+U+0307, Sigma akhir kata -> ς, sisanya
// pemetaan Unicode sederhana Go.
func jsLower34(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r == '\u0130':
			b.WriteString("i\u0307")
		case r == '\u03A3':
			// Final sigma: didahului huruf cased (abaikan
			// case-ignorable) dan tidak diikuti huruf cased.
			prevCased := false
			for j := i - 1; j >= 0; j-- {
				if isCaseIgnorable34(runes[j]) {
					continue
				}
				prevCased = unicode.IsLetter(runes[j])
				break
			}
			nextCased := false
			for j := i + 1; j < len(runes); j++ {
				if isCaseIgnorable34(runes[j]) {
					continue
				}
				nextCased = unicode.IsLetter(runes[j])
				break
			}
			if prevCased && !nextCased {
				b.WriteRune('\u03C2')
			} else {
				b.WriteRune('\u03C3')
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func isCaseIgnorable34(r rune) bool {
	return r == '\'' || r == '\u2019' || r == '\u00B7' ||
		unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) ||
		unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Lm, r) ||
		unicode.Is(unicode.Sk, r)
}

// JSLower34 diekspor untuk filter handler.
func JSLower34(s string) string { return jsLower34(s) }

// jsNumberString34 meniru Number::toString JS untuk
// parameter bigint tracker (pecahan ditolak PG
// persis node-pg mengirim angka JS).
func jsNumberString34(f float64) string {
	if math.IsNaN(f) {
		return "NaN"
	}
	if math.IsInf(f, 1) {
		return "Infinity"
	}
	if math.IsInf(f, -1) {
		return "-Infinity"
	}
	return JSNumberToString(f)
}

// LoadPlan34 membaca journal + semua SQL setiap
// panggilan (tanpa cache, persis legacy): hash
// SHA-256 isi file byte-persis, pecah breakpoint,
// trim, buang kosong, urut idx.
func (s *Batch34Store) LoadPlan34() ([]PlanEntry34, error) {
	if s.planOverride != nil {
		out := make([]PlanEntry34, len(s.planOverride))
		copy(out, s.planOverride)
		for i := range out {
			if out[i].Tag != "" {
				out[i].TagPresent = true
			}
		}
		return out, nil
	}
	read := func(rel string) ([]byte, error) {
		if s.folder != "" {
			// resolve() legacy: relatif terhadap cwd.
			return os.ReadFile(filepath.Join(s.folder, rel))
		}
		return migrationsEmbed34.ReadFile("migrations_drizzle/" + rel)
	}
	raw, err := read(filepath.Join("meta", "_journal.json"))
	if err != nil {
		return nil, err
	}
	var journal journal34
	if err := json.Unmarshal(raw, &journal); err != nil {
		return nil, err
	}
	entries := journal.Entries
	// sort JS (a.idx-b.idx): NaN (idx hilang) dianggap
	// 0 oleh spesifikasi sort, urutan stabil dipertahankan.
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := math.NaN(), math.NaN()
		if entries[i].Idx != nil {
			a = *entries[i].Idx
		}
		if entries[j].Idx != nil {
			b = *entries[j].Idx
		}
		return a-b < 0
	})
	plan := make([]PlanEntry34, 0, len(entries))
	for _, e := range entries {
		tag, tagPresent := "undefined", false
		if e.Tag != nil {
			tag, tagPresent = *e.Tag, true
		}
		sqlBytes, err := read(tag + ".sql")
		if err != nil {
			return nil, err
		}
		// Legacy readFile utf8 lalu hash string hasil
		// decode (byte rusak -> U+FFFD ikut ter-hash).
		sqlText := decodeUTF8Node34(sqlBytes)
		sum := sha256.Sum256([]byte(sqlText))
		var statements []string
		for _, part := range strings.Split(sqlText, statementBreak34) {
			if trimmed := jsTrim34(part); trimmed != "" {
				statements = append(statements, trimmed)
			}
		}
		idx, when := math.NaN(), math.NaN()
		if e.Idx != nil {
			idx = *e.Idx
		}
		if e.When != nil {
			when = *e.When
		}
		plan = append(plan, PlanEntry34{
			Idx: idx, Tag: tag, TagPresent: tagPresent, FolderMillis: when,
			Hash: hex.EncodeToString(sum[:]), Statements: statements,
		})
	}
	return plan, nil
}

// pending34: folderMillis > maksimum created_at
// (gap di bawah maksimum tidak pernah diterapkan,
// persis legacy). created_at NULL = Number(null)=0.
func pending34(plan []PlanEntry34, applied []AppliedRow34) []PlanEntry34 {
	// Math.max(-Infinity, Number(created_at)...):
	// NULL = 0, NaN meracuni maksimum jadi NaN.
	last := math.Inf(-1)
	for _, row := range applied {
		last = math.Max(last, row.CreatedMillis)
	}
	var out []PlanEntry34
	for _, m := range plan {
		if m.FolderMillis > last {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Idx-out[j].Idx < 0
	})
	return out
}

func tags34(entries []PlanEntry34) []any {
	out := []any{}
	for _, e := range entries {
		if e.TagPresent {
			out = append(out, e.Tag)
		} else {
			out = append(out, nil) // undefined di array -> null JSON
		}
	}
	return out
}

// isoMillis34 meniru Date(millis).toISOString();
// di luar rentang Date JS = error (RangeError legacy
// -> 500).
func isoMillis34(millis float64) (string, error) {
	// TimeClip JS: trunc ke integer, di luar
	// +-8640000000000000 atau NaN = RangeError.
	millis = math.Trunc(millis)
	const maxJS = 8640000000000000.0
	if math.IsNaN(millis) || millis > maxJS || millis < -maxJS {
		return "", errors.New("waktu di luar rentang Date")
	}
	t := time.UnixMilli(int64(millis)).UTC()
	year := t.Year()
	yearStr := fmt.Sprintf("%04d", year)
	if year < 0 || year > 9999 {
		yearStr = fmt.Sprintf("%+07d", year)
	}
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ",
		yearStr, int(t.Month()), t.Day(), t.Hour(), t.Minute(),
		t.Second(), t.Nanosecond()/1e6), nil
}

func isoTime34(t time.Time) string {
	s, _ := isoMillis34(float64(t.UnixMilli()))
	return s
}

// --- query dasar ---

func trackerExists34(ctx context.Context, q querier34) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx,
		`SELECT to_regclass('drizzle.__drizzle_migrations') IS NOT NULL`).Scan(&exists)
	return exists, err
}

// pgValue34 meniru nilai node-pg: int8 keluar
// string, int2/int4 angka, timestamptz Date (ISO
// JSON), NULL null. Kolom NOT NULL yang di-ALTER
// jadi NULL / tipe inkompatibel tidak lagi 500
// scan (paritas legacy, Dewi m3).
func pgValue34(v any, oid uint32) any {
	switch t := v.(type) {
	case nil:
		return nil
	case int16:
		return int64(t)
	case int32:
		return int64(t)
	case int64:
		if oid == 20 { // int8
			return strconv.FormatInt(t, 10)
		}
		return t
	case float32:
		return float64(t)
	case time.Time:
		return isoTime34(t)
	case []byte:
		return string(t)
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", t[0:4], t[4:6], t[6:8], t[8:10], t[10:16])
	default:
		return v
	}
}

// queryRows34: QueryExecModeExec (unnamed) persis
// node-pg tanpa nama statement; cache statement pgx
// bisa 500 "cached plan must not change result type"
// sesudah tabel pelacak dibuat ulang tipe lain.
func queryRows34(ctx context.Context, q querier34, sql string) ([]map[string]any, []uint32, error) {
	rows, err := q.Query(ctx, sql, pgx.QueryExecModeExec) // mode arg pertama pgx
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	oids := make([]uint32, len(fields))
	names := make([]string, len(fields))
	for i, f := range fields {
		oids[i], names[i] = f.DataTypeOID, f.Name
	}
	out := []map[string]any{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, nil, err
		}
		row := make(map[string]any, len(vals))
		for i, v := range vals {
			row[names[i]] = pgValue34(v, oids[i])
		}
		out = append(out, row)
	}
	return out, oids, rows.Err()
}

func appliedRows34(ctx context.Context, q querier34, ordered bool) ([]AppliedRow34, error) {
	sql := `SELECT id, hash, created_at FROM "drizzle"."__drizzle_migrations"`
	if ordered {
		sql += ` ORDER BY created_at ASC`
	}
	raw, _, err := queryRows34(ctx, q, sql)
	if err != nil {
		return nil, err
	}
	out := make([]AppliedRow34, 0, len(raw))
	for _, r := range raw {
		out = append(out, AppliedRow34{
			ID: r["id"], Hash: r["hash"], CreatedAt: r["created_at"],
			CreatedMillis: JSNumberOf(r["created_at"]),
		})
	}
	return out, nil
}

// HistoryRaw34: tracker belum ada = [] 200 (baca
// murni, tanpa ensure).
func (s *Batch34Store) HistoryRaw34(ctx context.Context) ([]AppliedRow34, error) {
	exists, err := trackerExists34(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	if !exists {
		return []AppliedRow34{}, nil
	}
	return appliedRows34(ctx, s.pool, true)
}

func (s *Batch34Store) statusOn34(ctx context.Context, q querier34) (Status34, error) {
	plan, err := s.LoadPlan34()
	if err != nil {
		return Status34{}, err
	}
	exists, err := trackerExists34(ctx, q)
	if err != nil {
		return Status34{}, err
	}
	applied := []AppliedRow34{}
	if exists {
		if applied, err = appliedRows34(ctx, q, false); err != nil {
			return Status34{}, err
		}
	}
	pending := pending34(plan, applied)
	byMillis := map[float64]PlanEntry34{}
	for _, m := range plan {
		if !math.IsNaN(m.FolderMillis) {
			byMillis[m.FolderMillis] = m
		}
	}
	mismatches := []HashMismatch34{}
	lastMillis := math.Inf(-1)
	for _, row := range applied {
		lastMillis = math.Max(lastMillis, row.CreatedMillis)
		if local, ok := byMillis[row.CreatedMillis]; ok {
			actual, isStr := row.Hash.(string)
			if !isStr || local.Hash != actual {
				var tag any
				if local.TagPresent {
					tag = local.Tag
				}
				mismatches = append(mismatches, HashMismatch34{
					Tag: tag, Expected: local.Hash, Actual: row.Hash})
			}
		}
	}
	var lastAppliedAt *string
	if !math.IsInf(lastMillis, -1) {
		iso, err := isoMillis34(lastMillis)
		if err != nil {
			return Status34{}, err
		}
		lastAppliedAt = &iso
	}
	return Status34{
		TrackerExists:  exists,
		TotalCount:     len(plan),
		AppliedCount:   len(plan) - len(pending),
		PendingCount:   len(pending),
		Pending:        tags34(pending),
		IsUpToDate:     len(pending) == 0,
		LastAppliedAt:  lastAppliedAt,
		HashValid:      len(mismatches) == 0,
		HashMismatches: mismatches,
	}, nil
}

// Status34 baca murni (satu-satunya GET aman penuh).
func (s *Batch34Store) Status34(ctx context.Context) (Status34, error) {
	return s.statusOn34(ctx, s.pool)
}

// --- ensure + kegagalan (GET-menulis persis legacy) ---

func ensureTracker34(ctx context.Context, q querier34) error {
	if _, err := q.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS "drizzle"`); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `CREATE TABLE IF NOT EXISTS "drizzle"."__drizzle_migrations" (id SERIAL PRIMARY KEY, hash text NOT NULL, created_at bigint)`)
	return err
}

func ensureFailure34(ctx context.Context, q querier34) error {
	if _, err := q.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS "drizzle"`); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `CREATE TABLE IF NOT EXISTS "drizzle"."migration_failures" (
      id SERIAL PRIMARY KEY,
      tag text NOT NULL,
      statement_index integer,
      failed_statement text,
      error_message text NOT NULL,
      remediation_hint text,
      rollback_executed boolean DEFAULT true,
      failed_at timestamp with time zone DEFAULT now(),
      resolved boolean DEFAULT false
    )`)
	return err
}

func ensureVersion34(ctx context.Context, q querier34) error {
	if _, err := q.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS "drizzle"`); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `CREATE TABLE IF NOT EXISTS "drizzle"."app_version_history" (
      id SERIAL PRIMARY KEY,
      version text NOT NULL,
      migrated_at timestamp with time zone DEFAULT now(),
      migrations_applied integer DEFAULT 0,
      details jsonb
    )`)
	return err
}

var tagPrefix34 = regexp.MustCompile(`^\d+_`)

func (s *Batch34Store) latestFailure34(ctx context.Context, q querier34) (*Failure34, error) {
	if err := ensureFailure34(ctx, q); err != nil {
		return nil, err
	}
	raw, _, err := queryRows34(ctx, q, `SELECT tag, statement_index, failed_statement, error_message, remediation_hint, failed_at
     FROM "drizzle"."migration_failures"
     WHERE resolved = false
     ORDER BY id DESC LIMIT 1`)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	row := raw[0]
	tag, _ := row["tag"].(string)
	if tag == "" {
		// !row?.tag legacy: NULL/kosong = tidak ada
		// kegagalan, walau baris lama unresolved ada.
		return nil, nil
	}
	errMsg, _ := row["error_message"].(string)
	if errMsg == "" {
		errMsg = "Eksekusi SQL gagal dan di-rollback."
	}
	strPtr := func(v any) *string {
		if str, ok := v.(string); ok {
			return &str
		}
		return nil
	}
	at := isoTime34(s.now())
	if failedAt, ok := row["failed_at"].(string); ok && failedAt != "" {
		at = failedAt
	}
	return &Failure34{
		Tag:             tag,
		Name:            strings.ReplaceAll(tagPrefix34.ReplaceAllString(tag, ""), "_", " "),
		Error:           errMsg,
		FailedStatement: strPtr(row["failed_statement"]),
		At:              at,
		RemediationHint: strPtr(row["remediation_hint"]),
	}, nil
}

// --- data nyata list/history ---

func titleName34(tag string) string {
	name := strings.ReplaceAll(tagPrefix34.ReplaceAllString(tag, ""), "_", " ")
	// replace(/\b\w/g, upper): \w ASCII, batas kata ASCII.
	runes := []rune(name)
	isWord := func(r rune) bool {
		return r == '_' || ('0' <= r && r <= '9') ||
			('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z')
	}
	for i, r := range runes {
		if isWord(r) && (i == 0 || !isWord(runes[i-1])) &&
			'a' <= r && r <= 'z' {
			runes[i] = r - 'a' + 'A'
		}
	}
	return string(runes)
}

// sliceUTF16_34 meniru String.slice(0,n) JS.
func sliceUTF16_34(s string, n int) string {
	units := utf16.Encode([]rune(s))
	if len(units) <= n {
		return s
	}
	return string(utf16.Decode(units[:n]))
}

// RealData34 meniru getRealSchemaMigrationsData:
// plan -> status (plan dimuat ulang di dalam) ->
// history -> kegagalan terakhir (ensure = GET
// menulis). Shaping karangan diparitas (Q6).
func (s *Batch34Store) RealData34(ctx context.Context) (RealData34, error) {
	plan, err := s.LoadPlan34()
	if err != nil {
		return RealData34{}, err
	}
	status, err := s.statusOn34(ctx, s.pool)
	if err != nil {
		return RealData34{}, err
	}
	appliedRows, err := s.HistoryRaw34(ctx)
	if err != nil {
		return RealData34{}, err
	}
	appliedMap := map[float64]AppliedRow34{}
	for _, row := range appliedRows {
		// Number(null)=0: baris NULL menempati kunci 0.
		appliedMap[row.CreatedMillis] = row
	}
	failure, err := s.latestFailure34(ctx, s.pool)
	if err != nil {
		return RealData34{}, err
	}
	items := make([]Item34, 0, len(plan))
	for _, p := range plan {
		if !p.TagPresent {
			// p.tag.replace legacy melempar TypeError
			// sesudah ensure kegagalan di atas -> 500.
			return RealData34{}, errors.New("tag migrasi hilang")
		}
		applied, isApplied := appliedMap[p.FolderMillis]
		mock, hasMock := mockMetaByTag34[p.Tag]
		isFailed := failure != nil && failure.Tag == p.Tag && !isApplied
		name := titleName34(p.Tag)
		description := fmt.Sprintf("Migrasi skema generated SQL %s (%d statement)",
			p.Tag, len(p.Statements))
		duration := int64(25)
		var summary []string
		if hasMock {
			name, description, duration = mock.name, mock.description, mock.durationMs
			summary = append([]string{}, mock.summary...)
		} else {
			summary = []string{}
			for i, stmt := range p.Statements {
				if i >= 5 {
					break
				}
				firstLine := strings.Split(stmt, "\n")[0]
				summary = append(summary, sliceUTF16_34(firstLine, 80))
			}
		}
		appliedAt := ""
		if isApplied {
			iso, err := isoMillis34(applied.CreatedMillis)
			if err != nil {
				return RealData34{}, err
			}
			appliedAt = iso
		} else if isFailed {
			appliedAt = failure.At
		}
		statusStr := "pending"
		if isFailed {
			statusStr = "failed"
		} else if isApplied {
			statusStr = "applied"
		}
		var hash any = p.Hash
		appliedBy := "-"
		if isApplied {
			appliedBy = "Sistem (Auto-Migrate)"
			if applied.Hash != nil {
				hash = applied.Hash // applied?.hash ?? p.hash
			}
		}
		var idxVal, folderVal any
		if !math.IsNaN(p.Idx) {
			idxVal = p.Idx
		}
		if !math.IsNaN(p.FolderMillis) {
			folderVal = p.FolderMillis
		}
		item := Item34{
			Idx: idxVal, Tag: p.Tag, Name: name, Description: description,
			FolderMillis: folderVal, AppliedAt: appliedAt,
			Status: statusStr, StatementsCount: len(p.Statements),
			DurationMs: duration, Hash: hash,
			Batch:     math.Floor(p.Idx/3) + 1,
			AppliedBy: appliedBy, StatementsSummary: summary,
			RollbackExecuted: isFailed,
		}
		if isFailed {
			item.ErrorMessage = &failure.Error
			item.FailedStatement = failure.FailedStatement
			item.RemediationHint = failure.RemediationHint
		}
		items = append(items, item)
	}
	var appliedCount, pendingCount, failedCount int
	for _, item := range items {
		switch item.Status {
		case "applied":
			appliedCount++
		case "pending":
			pendingCount++
		case "failed":
			failedCount++
		}
	}
	overviewStatus := "pending"
	if failedCount > 0 {
		overviewStatus = "failed"
	} else if pendingCount == 0 {
		overviewStatus = "up_to_date"
	}
	return RealData34{
		Overview: Overview34{
			TotalMigrations: len(items), AppliedMigrations: appliedCount,
			PendingMigrations: pendingCount, FailedMigrations: failedCount,
			IsUpToDate: pendingCount == 0 && failedCount == 0,
			Status:     overviewStatus, LastAppliedAt: status.LastAppliedAt,
			LastFailure: failure,
		},
		Items: items,
	}, nil
}

// --- versi ---

// LatestVersion34 ensure tabel (GET-menulis).
func (s *Batch34Store) LatestVersion34(ctx context.Context) (*string, error) {
	return s.latestVersionOn34(ctx, s.pool)
}

func (s *Batch34Store) latestVersionOn34(ctx context.Context, q querier34) (*string, error) {
	if err := ensureVersion34(ctx, q); err != nil {
		return nil, err
	}
	raw, _, err := queryRows34(ctx, q,
		`SELECT version FROM "drizzle"."app_version_history" ORDER BY id DESC LIMIT 1`)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	version, ok := raw[0]["version"].(string)
	if !ok {
		return nil, nil // version NULL -> recordedVersion null
	}
	return &version, nil
}

// VersionHistory34 ensure tabel lagi (legacy dua
// kali di version GET).
func (s *Batch34Store) VersionHistory34(ctx context.Context) ([]VersionRow34, error) {
	if err := ensureVersion34(ctx, s.pool); err != nil {
		return nil, err
	}
	raw, _, err := queryRows34(ctx, s.pool,
		`SELECT id, version, migrated_at, migrations_applied, details FROM "drizzle"."app_version_history" ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	out := make([]VersionRow34, 0, len(raw))
	for _, r := range raw {
		row := VersionRow34{
			ID: r["id"], Version: r["version"],
			MigratedAt: r["migrated_at"], MigrationsApplied: r["migrations_applied"],
		}
		if r["details"] != nil {
			details, err := json.Marshal(r["details"])
			if err != nil {
				return nil, err
			}
			row.Details = json.RawMessage(details)
		}
		out = append(out, row)
	}
	return out, nil
}

// --- runner ---

type migrationError34 struct {
	tag        string
	tagPresent bool
	stmtIndex  int
	statement  string
	detail     string
	hint       string
}

func (e *migrationError34) Error() string {
	return fmt.Sprintf("migrasi %s gagal statement #%d", e.tag, e.stmtIndex+1)
}

// deriveHint34 persis deriveRemediationHint legacy
// (7 pola, urutan sama).
func deriveHint34(errorText string) string {
	lower := jsLower34(errorText)
	switch {
	case strings.Contains(lower, "unique constraint") ||
		strings.Contains(lower, "duplicate key"):
		return "Terdapat duplikasi data pada kolom constraint unik. Bersihkan atau gabungkan data duplikat sebelum menerapkan constraint."
	case strings.Contains(lower, "already exists"):
		return "Objek database sudah ada. Periksa apakah migrasi pernah dijalankan manual atau gunakan klausa IF NOT EXISTS."
	case strings.Contains(lower, "does not exist") ||
		strings.Contains(lower, "undefined table"):
		return "Tabel atau kolom acuan belum ada di database. Pastikan urutan migrasi skema sesuai dependensi relasional."
	case strings.Contains(lower, "foreign key") ||
		strings.Contains(lower, "violates foreign key constraint"):
		return "Pelanggaran relasi foreign key. Pastikan data induk (parent) sudah tersedia sebelum menghubungkan kunci asing."
	case strings.Contains(lower, "cannot drop") && strings.Contains(lower, "depend"):
		return "Objek tidak dapat dihapus karena masih digunakan objek lain. Hapus constraint atau foreign key yang bergantung lebih dulu."
	case strings.Contains(lower, "syntax error"):
		return "Terdapat kesalahan sintaks SQL pada berkas migrasi generated. Periksa tanda baca atau tipe data pada berkas .sql."
	case strings.Contains(lower, "lock timeout") ||
		strings.Contains(lower, "deadlock"):
		return "Terjadi perebutan kunci (lock contention) di PostgreSQL. Coba jalankan ulang setelah koneksi lain selesai."
	default:
		return "Periksa log PostgreSQL dan pastikan hak akses (permissions) serta integritas skema database terpenuhi."
	}
}

// pgDetail34 meniru error.message node-pg sebatas
// pesan server (tanpa SQL/secret di log; detail ini
// hanya masuk baris migration_failures + shaping
// failed persis legacy).
func pgDetail34(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Message
	}
	return err.Error()
}

func (s *Batch34Store) recordFailure34(ctx context.Context, q querier34, merr *migrationError34) error {
	if err := ensureFailure34(ctx, q); err != nil {
		return err
	}
	var tagArg any
	if merr.tagPresent {
		tagArg = merr.tag
	} // tag undefined legacy -> node-pg null -> insert gagal ditelan
	_, err := q.Exec(ctx, `INSERT INTO "drizzle"."migration_failures"
     (tag, statement_index, failed_statement, error_message, remediation_hint, rollback_executed)
     VALUES ($1, $2, $3, $4, $5, $6)`,
		pgx.QueryExecModeExec, tagArg, merr.stmtIndex, merr.statement,
		merr.detail, merr.hint, true)
	return err
}

// timescale34 meniru scripts/setup-timescale.mjs
// applyTimescaleSetup(enabled:true, retention 30)
// tanpa skrip: kegagalan ditelan {enabled:false,
// reason}, run tetap sukses.
func timescale34(ctx context.Context, q querier34) *Timescale34 {
	fail := func(reason string) *Timescale34 {
		return &Timescale34{Enabled: false, Reason: &reason}
	}
	var extExists bool
	if err := q.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb')`).Scan(&extExists); err != nil {
		return fail("Setup TimescaleDB gagal: " + pgDetail34(err))
	}
	if !extExists {
		return fail("Ekstensi timescaledb tidak tersedia di instance PostgreSQL")
	}
	var tableExists bool
	if err := q.QueryRow(ctx,
		`SELECT to_regclass('public.traffic_samples') IS NOT NULL`).Scan(&tableExists); err != nil {
		return fail("Setup TimescaleDB gagal: " + pgDetail34(err))
	}
	if !tableExists {
		return fail("Tabel traffic_samples belum ada; jalankan npm run db:migrate dulu")
	}
	steps := []string{
		`CREATE EXTENSION IF NOT EXISTS timescaledb;`,
		`SELECT create_hypertable('traffic_samples', 'sampled_at', chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE, migrate_data => TRUE);`,
		`SELECT add_retention_policy('traffic_samples', INTERVAL '` +
			strconv.Itoa(timescaleRetain34) + ` days', if_not_exists => TRUE);`,
	}
	for _, step := range steps {
		if _, err := q.Exec(ctx, step); err != nil {
			return fail("Setup TimescaleDB gagal: " + pgDetail34(err))
		}
	}
	return &Timescale34{Enabled: true, IsHypertable: true}
}

// runOn34 inti runner di atas querier yang sudah
// dipilih: dry-run nol lock/ensure/tulis; sungguhan
// advisory lock memblokir + ensure + transaksi per
// migrasi. Bila conn khusus diberikan (version
// apply), lock di koneksi itu; bila nil, acquire
// sendiri dari pool.
func (s *Batch34Store) runOn34(ctx context.Context, conn *pgxpool.Conn,
	dryRun, timescale bool) (RunnerResult34, error) {
	start := s.now()
	plan, err := s.LoadPlan34()
	if err != nil {
		return RunnerResult34{}, err
	}
	owned := false
	if conn == nil {
		c, err := s.pool.Acquire(ctx)
		if err != nil {
			return RunnerResult34{}, err
		}
		conn, owned = c, true
	}
	locked := false
	unlockFailed := false
	defer func() {
		if locked {
			if _, err := conn.Exec(context.WithoutCancel(ctx),
				`SELECT pg_advisory_unlock($1)`, advisoryLockNum34); err != nil {
				unlockFailed = true
			}
		}
		if owned {
			if unlockFailed {
				// Deviasi aman tercatat: legacy mengembalikan
				// koneksi ber-lock ke pool (run berikutnya
				// bisa menggantung); Go menghancurkan
				// koneksi itu agar lock sesi ikut lepas.
				raw := conn.Hijack()
				_ = raw.Close(ctx)
			} else {
				conn.Release()
			}
		}
	}()
	if dryRun {
		exists, err := trackerExists34(ctx, conn)
		if err != nil {
			return RunnerResult34{}, err
		}
		applied := []AppliedRow34{}
		if exists {
			if applied, err = appliedRows34(ctx, conn, false); err != nil {
				return RunnerResult34{}, err
			}
		}
		pending := pending34(plan, applied)
		return RunnerResult34{
			DryRun: true, Pending: tags34(pending), Applied: []any{},
			DurationMs: s.now().Sub(start).Milliseconds(),
		}, nil
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`,
		advisoryLockNum34); err != nil {
		return RunnerResult34{}, err
	}
	locked = true
	if err := ensureTracker34(ctx, conn); err != nil {
		return RunnerResult34{}, err
	}
	appliedRows, err := appliedRows34(ctx, conn, false)
	if err != nil {
		return RunnerResult34{}, err
	}
	pending := pending34(plan, appliedRows)
	applied := []any{}
	for _, m := range pending {
		if err := s.applyOne34(ctx, conn, m); err != nil {
			return RunnerResult34{}, err
		}
		if m.TagPresent {
			applied = append(applied, m.Tag)
		} else {
			applied = append(applied, nil)
		}
	}
	if len(applied) > 0 {
		// clearResolvedMigrationFailures ditelan legacy.
		if err := ensureFailure34(ctx, conn); err == nil {
			_, _ = conn.Exec(ctx,
				`UPDATE "drizzle"."migration_failures" SET resolved = true WHERE resolved = false`)
		}
	}
	var ts *Timescale34
	if timescale {
		ts = timescale34(ctx, conn)
	}
	return RunnerResult34{
		DryRun: false, Pending: tags34(pending), Applied: applied,
		Timescale: ts, DurationMs: s.now().Sub(start).Milliseconds(),
	}, nil
}

func (s *Batch34Store) applyOne34(ctx context.Context, conn *pgxpool.Conn, m PlanEntry34) error {
	if _, err := conn.Exec(ctx, `BEGIN`); err != nil {
		// Legacy: BEGIN gagal -> ROLLBACK dicoba, error
		// dilempar, bukan MigrationExecutionError jadi
		// tidak dicatat ke migration_failures.
		_, _ = conn.Exec(context.WithoutCancel(ctx), `ROLLBACK`)
		return err
	}
	for i, stmt := range m.Statements {
		// Simple protocol: satu chunk bisa memuat banyak
		// statement (file tanpa breakpoint) persis
		// query() node-pg legacy.
		if _, err := conn.Exec(ctx, stmt, pgx.QueryExecModeSimpleProtocol); err != nil {
			detail := pgDetail34(err)
			merr := &migrationError34{
				tag: m.Tag, tagPresent: m.TagPresent, stmtIndex: i, statement: stmt,
				detail: detail, hint: deriveHint34(detail),
			}
			_, _ = conn.Exec(context.WithoutCancel(ctx), `ROLLBACK`)
			_ = s.recordFailure34(ctx, conn, merr) // ditelan legacy
			return merr
		}
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO "drizzle"."__drizzle_migrations" ("hash", "created_at") VALUES ($1, $2)`,
		pgx.QueryExecModeExec, m.Hash, jsNumberString34(m.FolderMillis)); err != nil {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `ROLLBACK`)
		return err
	}
	if _, err := conn.Exec(ctx, `COMMIT`); err != nil {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `ROLLBACK`)
		return err
	}
	return nil
}

// RunWithRetry34 retry 3 percobaan jeda 1 lalu 2
// dtk, seluruh run diulang (run + version POST).
func (s *Batch34Store) RunWithRetry34(ctx context.Context,
	dryRun, timescale bool) (RunnerResult34, error) {
	return s.runWithRetryOn34(ctx, nil, dryRun, timescale)
}

func (s *Batch34Store) runWithRetryOn34(ctx context.Context, conn *pgxpool.Conn,
	dryRun, timescale bool) (RunnerResult34, error) {
	delay := time.Second
	for attempt := 1; ; attempt++ {
		result, err := s.runOn34(ctx, conn, dryRun, timescale)
		if err == nil {
			return result, nil
		}
		if attempt >= 3 {
			return RunnerResult34{}, err
		}
		s.sleep(delay)
		delay *= 2
	}
}

// Verify34 runner sungguhan dua kali tanpa retry +
// status; pending diterapkan run pertama persis
// legacy (namanya verifikasi, efeknya migrasi).
func (s *Batch34Store) Verify34(ctx context.Context) (VerifyResult34, error) {
	first, err := s.runOn34(ctx, nil, false, false)
	if err != nil {
		return VerifyResult34{}, err
	}
	second, err := s.runOn34(ctx, nil, false, false)
	if err != nil {
		return VerifyResult34{}, err
	}
	status, err := s.Status34(ctx)
	if err != nil {
		return VerifyResult34{}, err
	}
	return VerifyResult34{
		Idempotent:     len(second.Applied) == 0 && len(second.Pending) == 0,
		First:          first,
		Second:         second,
		ReAppliedCount: len(second.Applied),
		Status:         status,
	}, nil
}

// ApplyVersion34 satu koneksi yang sama (bukan satu
// transaksi): baca versi tercatat (ensure) ->
// runner+retry -> catat versi hanya bila belum
// tercatat/berubah (naik atau turun)/ada terapkan.
func (s *Batch34Store) ApplyVersion34(ctx context.Context, current string) (UpgradeReport34, error) {
	start := s.now()
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return UpgradeReport34{}, err
	}
	defer conn.Release()
	previous, err := s.latestVersionOn34(ctx, conn)
	if err != nil {
		return UpgradeReport34{}, err
	}
	isUpgrade := previous != nil && *previous != current
	result, err := s.runWithRetryOn34(ctx, conn, false, false)
	if err != nil {
		return UpgradeReport34{}, err
	}
	if previous == nil || isUpgrade || len(result.Applied) > 0 {
		details, err := json.Marshal(map[string]any{
			"previousVersion": previous,
			"applied":         result.Applied,
			"durationMs":      result.DurationMs,
		})
		if err != nil {
			return UpgradeReport34{}, err
		}
		if err := ensureVersion34(ctx, conn); err != nil {
			return UpgradeReport34{}, err
		}
		if _, err := conn.Exec(ctx,
			`INSERT INTO "drizzle"."app_version_history" (version, migrations_applied, details) VALUES ($1, $2, $3)`,
			current, len(result.Applied), string(details)); err != nil {
			return UpgradeReport34{}, err
		}
	}
	return UpgradeReport34{
		PreviousVersion: previous, CurrentVersion: current,
		IsUpgrade: isUpgrade, MigrationsApplied: result.Applied,
		DurationMs: s.now().Sub(start).Milliseconds(),
	}, nil
}
