package store

// Batch 35 transfer 4 endpoint-method (2 path alias
// satu handler): paritas legacy persis termasuk
// simulasi kosong — POST nyata membuka koneksi
// target + BEGIN, membaca SELECT * tiap tabel
// sumber, recordsWritten = jumlah baris TANPA
// menulis apa pun ke target (nol INSERT/UPSERT/
// DELETE), COMMIT transaksi kosong. Laporan/log
// recordsInserted adalah angka karangan legacy
// (Q1 blocker flag GO_TRANSFER_RUN: transfer
// sungguhan = fitur baru, bukan migrasi ini).
// Guard system:manage tanpa session-only di
// handler; api-key read-write owner admin bisa
// menjalankan run (Q3). Error mentah PG/koneksi
// diteruskan ke klien persis legacy (Q9), tetapi
// tidak pernah masuk log Go (redaksi: hanya kelas
// error di handler). Secret env hanya dibaca
// proses backend, nilai tidak disalin/log.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const TransferLockKey35 = 727274002

// transferRunTimeout35 = batas total satu run
// transfer, setara timeout proxy transfer-run
// 300 dtk (security A2: run menggantung tidak
// lagi memegang advisory lock + koneksi pool
// tanpa batas). TRANSFER_TIMEOUT_MS legacy
// hanya config tampilan, tidak pernah dipakai
// membatasi run, jadi tidak dipakai di sini
// agar paritas durasi run tidak menyusut.
const transferRunTimeout35 = 300 * time.Second

var TransferTables35 = []string{
	"routers", "olts", "olt_pon_ports", "customers",
	"olt_onus", "alert_thresholds", "whatsapp_recipients",
}

type Issue35 struct {
	Field   string
	Message string
}

// ConfigError35 = zod env config gagal (422).
type ConfigError35 struct{ Issues []Issue35 }

func (e *ConfigError35) Error() string { return "transfer config tidak sah" }

type TransferConfig35 struct {
	SourceURL    string
	SourceMasked string
	TargetURL    *string
	TargetMasked *string
	Configured   bool
	BatchSize    int
	Strategy     string
	DryRun       bool
	TimeoutMs    int
}

type TransferOpts35 struct {
	DryRun   *bool
	Strategy *string
	Tables   []string // nil = absen (semua 7)
	Actor    string
}

type TransferItem35 struct {
	Table          string
	RecordsRead    int
	RecordsWritten int
	Status         string
	DurationMs     int64
	Checksum       string
	Error          *string
}

type TransferReport35 struct {
	Success       bool
	DryRun        bool
	Strategy      string
	TotalTables   int
	TotalRecords  int
	DurationMs    int64
	Tables        []TransferItem35
	SourceMasked  string
	TargetMasked  string
	Actor         string
	ExecutedAt    string
	Rollback      bool
	ErrorMessage  *string
	Remediation   *string
	ErrorCategory *string
}

type Batch35Store struct {
	pool *pgxpool.Pool
	env  func(string) string
	now  func() time.Time
	// Seam tes lokal saja (mock eksternal): basis URL
	// Gemini/Google + folder dokumen + klien HTTP.
	// Produksi kosong = endpoint Google/Gemini asli +
	// docs/DOKUMENTASI-APLIKASI.md dari cwd persis
	// legacy (image backend tanpa docs = found:false,
	// Q7). Bukan parameter publik.
	GeminiBase35 string
	GoogleBase35 string
	DocDir35     string
	// sheetsTimeout35 seam tes lokal saja: nol =
	// batas produksi 120 dtk setara maxDuration
	// legacy (sheetsAgentTimeout35). Produksi tidak
	// pernah mengisinya.
	sheetsTimeout35 time.Duration
	lookup          func(string) (string, bool)
	httpDo35        func(ctx context.Context, method, url string, headers map[string]string, body []byte) (int, []byte, error)
}

func NewBatch35Store(pool *pgxpool.Pool, env func(string) string) *Batch35Store {
	st := &Batch35Store{pool: pool, env: env, now: time.Now}
	if env == nil {
		st.env = os.Getenv
		st.lookup = os.LookupEnv
	}
	return st
}

func (s *Batch35Store) checkPool35() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// ActorName35 meniru aktor legacy persis: sesi
// name || claims.sub || "User" (getSession), lalu
// route name || email || "operator"; api-key owner
// name mentah || email || "operator".
func (s *Batch35Store) ActorName35(ctx context.Context, userID, subject string, isSession bool) string {
	if s.checkPool35() != nil {
		return "operator"
	}
	var name, email *string
	if err := s.pool.QueryRow(ctx,
		`SELECT name, email FROM "user" WHERE id = $1`, userID).
		Scan(&name, &email); err != nil {
		return "operator"
	}
	if name != nil && *name != "" {
		return *name
	}
	if isSession {
		if subject != "" {
			return subject
		}
		return "User"
	}
	if email != nil && *email != "" {
		return *email
	}
	return "operator"
}

// jsTrim35 = String.prototype.trim ECMAScript.
func jsTrim35(s string) string {
	return strings.Trim(s, " \t\n\v\f\r\u00a0\u1680"+
		"\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a"+
		"\u2028\u2029\u202f\u205f\u3000\ufeff")
}

// jsNumber35 meniru Number(string) JS untuk koersi
// zod: "" -> 0, "0x10" -> 16, "1e3" -> 1000,
// spasi dipangkas, sisanya NaN.
func jsNumber35(raw string) float64 {
	s := jsTrim35(raw)
	if s == "" {
		return 0
	}
	if s == "Infinity" || s == "+Infinity" {
		return math.Inf(1)
	}
	if s == "-Infinity" {
		return math.Inf(-1)
	}
	lower := strings.ToLower(s)
	for _, p := range []struct {
		prefix string
		base   int
	}{{"0x", 16}, {"0b", 2}, {"0o", 8}} {
		if strings.HasPrefix(lower, p.prefix) {
			n, err := strconv.ParseInt(s[2:], p.base, 64)
			if err != nil {
				// Nilai raksasa: parse float basis.
				f, ferr := strconv.ParseFloat(s, 64)
				if ferr != nil {
					return math.NaN()
				}
				return f
			}
			return float64(n)
		}
	}
	// Decimal JS: tolak underscore/hex sisa yang
	// ParseFloat Go terima sebagian.
	if strings.ContainsAny(s, "_xXbBoO") &&
		!strings.ContainsAny(s, "eE") {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

func maskDatabaseURL35(raw string) string {
	if jsTrim35(raw) == "" {
		return "-"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" && u.Opaque == "" {
		// new URL() JS melempar untuk tanpa skema/host
		// yang sah; Go lebih longgar, jadi syarat
		// skema+host ditegakkan di sini.
		if err != nil || u == nil || u.Scheme == "" {
			return "postgresql://***:***@masked-host/db"
		}
	}
	if u.Host == "" {
		return "postgresql://***:***@masked-host/db"
	}
	user := ""
	if u.User != nil && u.User.Username() != "" {
		// JS URL.username mempertahankan persen-encoding
		// apa adanya; Username() Go mendekode.
		rawUser := u.User.Username()
		if i := strings.Index(raw, "://"); i >= 0 {
			rest := raw[i+3:]
			if at := strings.LastIndex(rest, "@"); at >= 0 {
				// userinfo berakhir di @ terakhir sebelum host;
				// batasi ke segmen otoritas (sebelum / ? #).
				auth := rest
				if j := strings.IndexAny(auth, "/?#"); j >= 0 {
					auth = auth[:j]
				}
				if at2 := strings.LastIndex(auth, "@"); at2 >= 0 {
					ui := auth[:at2]
					if c := strings.Index(ui, ":"); c >= 0 {
						ui = ui[:c]
					}
					if ui != "" {
						rawUser = ui
					}
				}
			}
		}
		user = rawUser + ":***@"
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := ""
	if p := u.Port(); p != "" {
		port = ":" + p
	}
	// pathname JS: ter-encode; EscapedPath setara.
	return u.Scheme + "://" + user + host + port + u.EscapedPath()
}

func validatePostgresURL35(raw string) bool {
	if jsTrim35(raw) == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return false
	}
	if u.Hostname() == "" {
		return false
	}
	if len(u.EscapedPath()) <= 1 {
		return false
	}
	return true
}

// TransferConfig35 meniru getTransferConnectionConfig
// + zod env: hanya batchSize/strategy/timeout yang
// bisa gagal (422, urutan skema), dryRun hanya
// literal "true", sumber tidak divalidasi, target
// hanya protokol+hostname+nama database.
func (s *Batch35Store) TransferConfig35() (TransferConfig35, error) {
	env := s.env
	if env == nil {
		env = os.Getenv
	}
	var issues []Issue35
	batchSize := 500
	if v, present := s.envPresent35("TRANSFER_BATCH_SIZE"); present {
		n := jsNumber35(v)
		batchSize, issues = zodInt35(issues, "TRANSFER_BATCH_SIZE", n, 10, 5000)
	}
	strategy := "upsert"
	if v, present := s.envPresent35("TRANSFER_CONFLICT_STRATEGY"); present {
		if v == "upsert" || v == "skip_existing" || v == "overwrite" {
			strategy = v
		} else {
			issues = append(issues, Issue35{"TRANSFER_CONFLICT_STRATEGY",
				`Invalid option: expected one of "upsert"|"skip_existing"|"overwrite"`})
		}
	}
	timeoutMs := 30000
	if v, present := s.envPresent35("TRANSFER_TIMEOUT_MS"); present {
		n := jsNumber35(v)
		timeoutMs, issues = zodInt35(issues, "TRANSFER_TIMEOUT_MS", n, 1000, 300000)
	}
	if len(issues) > 0 {
		return TransferConfig35{}, &ConfigError35{Issues: issues}
	}
	sourceRaw := jsTrim35(env("SOURCE_DATABASE_URL"))
	if sourceRaw == "" {
		sourceRaw = jsTrim35(env("DATABASE_URL"))
	}
	targetRaw := jsTrim35(env("TARGET_DATABASE_URL"))
	targetValid := targetRaw != "" && validatePostgresURL35(targetRaw)
	cfg := TransferConfig35{
		SourceURL:    sourceRaw,
		SourceMasked: maskDatabaseURL35(sourceRaw),
		Configured:   sourceRaw != "" && targetValid,
		BatchSize:    batchSize,
		Strategy:     strategy,
		DryRun:       env("TRANSFER_DRY_RUN") == "true",
		TimeoutMs:    timeoutMs,
	}
	if targetValid {
		cfg.TargetURL = &targetRaw
		masked := maskDatabaseURL35(targetRaw)
		cfg.TargetMasked = &masked
	}
	return cfg, nil
}

// envPresent35: kosong dianggap absen (deviasi
// tercatat Q8: compose whitelist kosong memasang
// "" di backend, legacy app compose tidak menerima
// env ini sama sekali sehingga bawaan zod yang
// berlaku; kosong eksplisit di proses app legacy
// di luar compose akan 422, Go memakai bawaan).
func (s *Batch35Store) envPresent35(name string) (string, bool) {
	if s.lookup != nil {
		v, ok := s.lookup(name)
		return v, ok && v != ""
	}
	v := s.env(name)
	return v, v != ""
}

func zodInt35(issues []Issue35, field string, n float64, min, max int) (int, []Issue35) {
	if math.IsNaN(n) {
		return 0, append(issues, Issue35{field,
			"Invalid input: expected number, received NaN"})
	}
	if math.IsInf(n, 0) {
		received := "Infinity"
		if math.IsInf(n, -1) {
			received = "-Infinity"
		}
		return 0, append(issues, Issue35{field,
			"Invalid input: expected number, received " + received})
	}
	if n != math.Trunc(n) {
		return 0, append(issues, Issue35{field,
			"Invalid input: expected int, received number"})
	}
	if n < float64(min) {
		return 0, append(issues, Issue35{field,
			fmt.Sprintf("Too small: expected number to be >=%d", min)})
	}
	if n > float64(max) {
		return 0, append(issues, Issue35{field,
			fmt.Sprintf("Too big: expected number to be <=%d", max)})
	}
	return int(n), issues
}

// remediation35 persis deriveTransferRemediationHint:
// urutan lock -> koneksi -> constraint -> skema.
func remediation35(msg string) (string, string) {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "advisory lock") ||
		strings.Contains(lower, "lock timeout") ||
		strings.Contains(lower, "deadlock"):
		return "Proses transfer lain sedang berjalan atau terjadi perebutan kunci advisory lock. Tunggu beberapa detik sebelum mencoba kembali.", "lock_contention"
	case strings.Contains(lower, "econnrefused") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "timeout") ||
		strings.Contains(lower, "etimedout") ||
		strings.Contains(lower, "could not connect") ||
		strings.Contains(lower, "target_database_url belum"):
		return "Koneksi ke target database server gagal. Periksa apakah TARGET_DATABASE_URL benar, port terbuka, dan database dapat dijangkau dari host/kontainer.", "connection"
	case strings.Contains(lower, "violates foreign key") ||
		strings.Contains(lower, "unique constraint") ||
		strings.Contains(lower, "duplicate key"):
		return "Terjadi konflik constraint integritas referensial atau kunci unik pada data target. Gunakan strategi 'upsert' atau 'skip_existing' untuk melewati duplikasi.", "constraint_violation"
	case strings.Contains(lower, "does not exist") ||
		strings.Contains(lower, "undefined table") ||
		strings.Contains(lower, "column"):
		return "Skema tabel pada target server belum sinkron dengan sumber lokal. Pastikan migrasi skema (Drizzle) telah dijalankan terlebih dahulu pada target server.", "schema_mismatch"
	default:
		return "Terjadi kegagalan transfer. Periksa log PostgreSQL untuk rincian error SQL dan pastikan izin hak akses user database memadai.", "unknown"
	}
}

func isoNow35(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// RunTransfer35 meniru runDataTransferTransactionally.
// Error non-nil = kelas 500 legacy (config bukan-zod
// tidak ada di sini; pool sumber gagal connect di
// luar try; targetPool.end gagal di finally menimpa
// sukses). ConfigError35 = 422.
func (s *Batch35Store) RunTransfer35(ctx context.Context, opts TransferOpts35) (TransferReport35, error) {
	ctx, cancel := context.WithTimeout(ctx, transferRunTimeout35)
	defer cancel()
	start := s.now()
	cfg, err := s.TransferConfig35()
	if err != nil {
		return TransferReport35{}, err
	}
	dryRun := cfg.DryRun
	if opts.DryRun != nil {
		dryRun = *opts.DryRun
	}
	strategy := cfg.Strategy
	if opts.Strategy != nil {
		strategy = *opts.Strategy
	}
	tables := opts.Tables
	if tables == nil {
		tables = append([]string{}, TransferTables35...)
	}
	actor := opts.Actor
	if actor == "" {
		actor = "system"
	}
	targetMaskedOr := func(fallback string) string {
		if cfg.TargetMasked != nil {
			return *cfg.TargetMasked
		}
		return fallback
	}
	if cfg.TargetURL == nil && !dryRun {
		msg := "TARGET_DATABASE_URL belum dikonfigurasi untuk eksekusi transfer nyata."
		hint, cat := remediation35(msg)
		return TransferReport35{
			Success: false, DryRun: dryRun, Strategy: strategy,
			TotalTables: len(tables), TotalRecords: 0,
			DurationMs:   s.now().Sub(start).Milliseconds(),
			Tables:       []TransferItem35{},
			SourceMasked: cfg.SourceMasked,
			TargetMasked: targetMaskedOr("-"),
			Actor:        actor, ExecutedAt: isoNow35(s.now()),
			Rollback: false, ErrorMessage: &msg,
			Remediation: &hint, ErrorCategory: &cat,
		}, nil
	}
	if err := s.checkPool35(); err != nil {
		return TransferReport35{}, err
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		// sourcePool.connect() di luar try legacy:
		// 500 tanpa log/audit.
		return TransferReport35{}, err
	}
	defer conn.Release()

	var targetPool *pgxpool.Pool
	var targetConn *pgxpool.Conn
	lockAcquired := false
	items := []TransferItem35{}
	totalRecords := 0

	finish := func(report TransferReport35, runErr error) (TransferReport35, error) {
		// finally legacy: unlock ditelan, release,
		// targetPool.end() gagal menimpa hasil.
		if lockAcquired {
			// Konteks lepas: unlock tetap dicoba walau
			// klien/proxy putus (legacy finally sama).
			uctx, cancel := context.WithTimeout(
				context.WithoutCancel(ctx), 10*time.Second)
			_, _ = conn.Exec(uctx,
				`SELECT pg_advisory_unlock($1)`, TransferLockKey35)
			cancel()
		}
		if targetConn != nil {
			targetConn.Release()
		}
		if targetPool != nil {
			targetPool.Close()
		}
		return report, runErr
	}

	runErr := func() error {
		var acquired bool
		if err := conn.QueryRow(ctx,
			`SELECT pg_try_advisory_lock($1)`, TransferLockKey35).
			Scan(&acquired); err != nil {
			return err
		}
		lockAcquired = acquired
		if !acquired {
			return errors.New("Advisory lock 727274002 sedang digunakan proses transfer lain. Coba sesaat lagi.")
		}
		if !dryRun && cfg.TargetURL != nil {
			if u, perr := url.Parse(*cfg.TargetURL); perr == nil &&
				strings.Contains(u.Hostname(), ":") {
				// node-pg meneruskan host IPv6 berkantong
				// ke DNS: getaddrinfo ENOTFOUND [::1].
				return fmt.Errorf("getaddrinfo ENOTFOUND [%s]", u.Hostname())
			}
			pcfg, err := pgxpool.ParseConfig(normalizeTargetURL35(*cfg.TargetURL))
			if err != nil {
				return targetConnError35(err, *cfg.TargetURL)
			}
			pcfg.MaxConns = 2
			pcfg.ConnConfig.ConnectTimeout = 10 * time.Second
			tp, err := pgxpool.NewWithConfig(ctx, pcfg)
			if err != nil {
				return targetConnError35(err, *cfg.TargetURL)
			}
			targetPool = tp
			tc, err := tp.Acquire(ctx)
			if err != nil {
				return targetConnError35(err, *cfg.TargetURL)
			}
			targetConn = tc
			if _, err := tc.Exec(ctx, "BEGIN"); err != nil {
				return err
			}
		}
		for _, table := range tables {
			tableStart := s.now()
			count, checksum, err := s.readTable35(ctx, conn, table)
			if err != nil {
				msg := pgErrorMessage35(err)
				items = append(items, TransferItem35{
					Table: table, RecordsRead: 0, RecordsWritten: 0,
					Status: "failed", DurationMs: s.now().Sub(tableStart).Milliseconds(),
					Checksum: "sha256-error", Error: &msg,
				})
				return errors.New(msg)
			}
			// Simulasi legacy: recordsWritten = baris
			// terbaca, nol tulisan ke target.
			totalRecords += count
			items = append(items, TransferItem35{
				Table: table, RecordsRead: count, RecordsWritten: count,
				Status: "completed", DurationMs: s.now().Sub(tableStart).Milliseconds(),
				Checksum: checksum,
			})
		}
		if targetConn != nil {
			if _, err := targetConn.Exec(ctx, "COMMIT"); err != nil {
				return err
			}
		}
		return nil
	}()

	if runErr == nil {
		summary := fmt.Sprintf("Transfer %d tabel selesai (%s).",
			len(items), map[bool]string{true: "Simulasi", false: "Nyata"}[dryRun])
		_, _ = conn.Exec(ctx,
			`INSERT INTO data_sync_runs (module, sync_type, direction, status, records_processed, records_inserted, duration_ms, actor, summary_message, completed_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW())`,
			"data_transfer",
			map[bool]string{true: "transfer_dry_run", false: "transfer"}[dryRun],
			"local_to_server", "completed", totalRecords, totalRecords,
			s.now().Sub(start).Milliseconds(), actor, summary)
		s.auditTransfer35(ctx, conn, map[string]any{
			"dryRun": dryRun, "tablesCount": len(items), "actor": actor,
			"source": cfg.SourceMasked, "target": strPtrOrNil35(cfg.TargetMasked),
			"summary": summary, "success": true,
			"recordsCount": totalRecords,
			"durationMs":   s.now().Sub(start).Milliseconds(),
		})
		fallback := "-"
		if dryRun {
			fallback = "Simulasi (Lokal)"
		}
		return finish(TransferReport35{
			Success: true, DryRun: dryRun, Strategy: strategy,
			TotalTables: len(items), TotalRecords: totalRecords,
			DurationMs:   s.now().Sub(start).Milliseconds(),
			Tables:       items,
			SourceMasked: cfg.SourceMasked,
			TargetMasked: targetMaskedOr(fallback),
			Actor:        actor, ExecutedAt: isoNow35(s.now()),
			Rollback: false,
		}, nil)
	}

	rollback := false
	if targetConn != nil {
		if _, err := targetConn.Exec(ctx, "ROLLBACK"); err == nil {
			rollback = true
		}
	}
	msg := runErr.Error()
	hint, cat := remediation35(msg)
	summary := "Transfer data gagal"
	if rollback {
		summary += " (transaksi target berhasil di-rollback)"
	}
	summary += "."
	_, _ = conn.Exec(ctx,
		`INSERT INTO data_sync_runs (module, sync_type, direction, status, records_processed, records_inserted, duration_ms, actor, summary_message, error_message, completed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW())`,
		"data_transfer",
		map[bool]string{true: "transfer_dry_run", false: "transfer"}[dryRun],
		"local_to_server", "failed", 0, 0,
		s.now().Sub(start).Milliseconds(), actor, summary, msg)
	s.auditTransfer35(ctx, conn, map[string]any{
		"dryRun": dryRun, "actor": actor, "rollbackExecuted": rollback,
		"category": cat, "summary": "Transfer data gagal: " + msg,
		"success": false, "recordsCount": 0,
		"durationMs": s.now().Sub(start).Milliseconds(),
	})
	return finish(TransferReport35{
		Success: false, DryRun: dryRun, Strategy: strategy,
		TotalTables: len(items), TotalRecords: 0,
		DurationMs:   s.now().Sub(start).Milliseconds(),
		Tables:       items,
		SourceMasked: cfg.SourceMasked,
		TargetMasked: targetMaskedOr("-"),
		Actor:        actor, ExecutedAt: isoNow35(s.now()),
		Rollback: rollback, ErrorMessage: &msg,
		Remediation: &hint, ErrorCategory: &cat,
	}, nil)
}

func strPtrOrNil35(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// auditTransfer35: recordAudit fail-open, userId
// null, action sync:transfer, detail tersanitasi
// (masked URL ber-username -> [REDACTED] pola
// sanitizeAuditDetail existing).
func (s *Batch35Store) auditTransfer35(ctx context.Context, conn *pgxpool.Conn, detail map[string]any) {
	raw, err := sanitizeAuditServiceDetail(detail)
	if err != nil {
		return
	}
	_, _ = conn.Exec(ctx,
		`INSERT INTO audit_log (user_id, action, target, detail)
		 VALUES (NULL, 'sync:transfer', 'local_to_server', $1::jsonb)`, raw)
}

// targetConnError35 memetakan galat koneksi target
// ke pesan mirip node-pg (host/port/user bisa
// bocor ke klien persis legacy Q9; password tidak).
// normalizeTargetURL35: skema kapital diterima JS URL
// + node-pg, pgx tidak; query asing diabaikan node-pg,
// pgx meneruskannya sebagai parameter runtime (FATAL).
func normalizeTargetURL35(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	q := u.Query()
	for k := range q {
		if k != "sslmode" && k != "application_name" &&
			k != "connect_timeout" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func targetConnError35(err error, rawURL string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// node-pg: pesan server mentah saja.
		return errors.New(pgErr.Message)
	}
	msg := err.Error()
	// pgx menyertakan host/port/user pada sebagian
	// galat; jangan pernah sertakan URL mentah.
	if strings.Contains(msg, rawURL) {
		msg = strings.ReplaceAll(msg, rawURL, maskDatabaseURL35(rawURL))
	}
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "connection refused") &&
		!strings.Contains(lower, "econnrefused") {
		// node-pg: connect ECONNREFUSED ip:port
		if u, perr := url.Parse(rawURL); perr == nil && u.Host != "" {
			return fmt.Errorf("connect ECONNREFUSED %s", u.Host)
		}
	}
	if strings.Contains(lower, "password authentication failed") {
		if u, perr := url.Parse(rawURL); perr == nil && u.User != nil {
			return fmt.Errorf("password authentication failed for user %q",
				u.User.Username())
		}
	}
	return errors.New(msg)
}

// pgErrorMessage35: pesan PG mentah node-pg =
// message server (mis. relation "x" does not exist).
func pgErrorMessage35(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Message
	}
	return err.Error()
}

// readTable35: SELECT * sumber, hitung + checksum
// serialisasi JSON node-pg. Baris tidak pernah
// keluar respons/log.
func (s *Batch35Store) readTable35(ctx context.Context, conn *pgxpool.Conn, table string) (int, string, error) {
	// table dari enum validator saja.
	// QueryExecModeExec: unnamed persis node-pg; cache
	// plan pgx gagal "cached plan must not change
	// result type" sesudah skema tabel berubah.
	rows, err := conn.Query(ctx, "SELECT * FROM "+table,
		pgx.QueryExecModeExec)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	var objs []any
	count := 0
	for rows.Next() {
		raw := rows.RawValues()
		obj := NewObj()
		for i, f := range fields {
			var v []byte
			if i < len(raw) {
				v = raw[i]
			}
			obj.Set(f.Name, nodePgValue35(f.DataTypeOID, v, f.Format))
		}
		objs = append(objs, obj)
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	if count == 0 {
		return 0, "sha256-empty", nil
	}
	rawJSON, err := json.Marshal(objs)
	if err != nil {
		return 0, "", err
	}
	sum := sha256.Sum256(rawJSON)
	return count, "sha256-" + hex.EncodeToString(sum[:])[:16], nil
}

// nodePgValue35 mengubah nilai mentah PG menjadi
// nilai JS node-pg untuk JSON.stringify checksum:
// int8/numeric string, timestamp Date ISO, bytea
// Buffer {type,data}, json/jsonb objek terparse,
// bool, angka, teks. Format biner pgx untuk tipe
// umum ditangani lewat Values bila raw biner.
func nodePgValue35(oid uint32, raw []byte, format int16) any {
	if raw == nil {
		return nil
	}
	text := string(raw)
	if format == 1 {
		// Biner: hanya tipe yang pgx kirim biner
		// secara bawaan untuk SELECT *; tangani
		// bool/int/float/bytea/uuid/timestamp.
		switch oid {
		case 16:
			return len(raw) > 0 && raw[0] != 0
		case 17:
			return bufferObj35(raw)
		case 20:
			if len(raw) == 8 {
				return strconv.FormatInt(int64(beUint35(raw)), 10)
			}
		case 21, 23, 26:
			return float64(int64(beUint35(raw)))
		case 700, 701:
			if len(raw) == 4 {
				return float64(math.Float32frombits(uint32(beUint35(raw))))
			}
			if len(raw) == 8 {
				return math.Float64frombits(beUint35(raw))
			}
		case 2950:
			if len(raw) == 16 {
				return fmt.Sprintf("%x-%x-%x-%x-%x",
					raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
			}
		case 1114, 1184:
			if len(raw) == 8 {
				us := int64(beUint35(raw))
				t := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).
					Add(time.Duration(us) * time.Microsecond)
				return isoNow35(t)
			}
		case 1082:
			if len(raw) == 4 {
				days := int32(beUint35(raw))
				t := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).
					AddDate(0, 0, int(days))
				return isoNow35(t)
			}
		}
		// Tipe biner lain (numeric/jsonb/array):
		// jatuh ke teks apa adanya (deviasi Q4
		// tercatat; korpus gerbang wajib).
		return text
	}
	switch oid {
	case 16:
		return text == "t" || text == "true" || text == "TRUE" ||
			text == "y" || text == "yes" || text == "on" || text == "1"
	case 17:
		return bufferObj35(parseBytea35(text))
	case 20, 1700:
		return text
	case 21, 23, 26, 700, 701:
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return text
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			// JSON.stringify(NaN/Infinity) = null.
			return nil
		}
		return f
	case 114, 3802:
		// Urutan kunci teks dipertahankan persis
		// JSON.parse (jsonb sudah urutan PG di teks).
		v, err := decodeOrderedJSON35(text)
		if err != nil {
			return text
		}
		return v
	case 1082, 1114, 1184:
		if text == "infinity" || text == "-infinity" {
			// postgres-date: infinity -> null.
			return nil
		}
		return pgDateISO35(text)
	case 1186:
		return parseInterval35(text)
	default:
		if elemOID, ok := arrayElemOID35[oid]; ok {
			return parsePGArray35(text, elemOID)
		}
		return text
	}
}

func beUint35(b []byte) uint64 {
	var n uint64
	for _, c := range b {
		n = n<<8 | uint64(c)
	}
	// Sign-extend int2/int4 biner.
	if len(b) == 2 && b[0]&0x80 != 0 {
		return uint64(int64(int16(n)))
	}
	if len(b) == 4 && b[0]&0x80 != 0 {
		// float4 bit pattern harus utuh; pemanggil
		// int memakai int64(n) sesudah ini hanya
		// untuk oid int, float memakai uint32(n).
		return n
	}
	return n
}

func bufferObj35(b []byte) any {
	data := make([]any, len(b))
	for i, c := range b {
		data[i] = float64(c)
	}
	return NewObj().Set("type", "Buffer").Set("data", data)
}

func parseBytea35(text string) []byte {
	if strings.HasPrefix(text, `\x`) {
		b, err := hex.DecodeString(text[2:])
		if err == nil {
			return b
		}
		return []byte{}
	}
	return []byte(text)
}

func normalizeJSON35(v any) any {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return t.String()
		}
		return f
	case map[string]any:
		obj := NewObj()
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		// jsonb PG menormalisasi urutan kunci
		// (panjang lalu leksikografis); teks yang
		// diterima sudah urutan itu, tetapi map Go
		// kehilangan urutan. Urutkan kunci indeks
		// dulu lalu sisanya apa adanya tidak bisa
		// dipulihkan: pakai urutan jsonb PG.
		sortJSONBKeys35(keys)
		for _, k := range keys {
			obj.Set(k, normalizeJSON35(t[k]))
		}
		return obj
	case []any:
		for i, e := range t {
			t[i] = normalizeJSON35(e)
		}
		return t
	default:
		return v
	}
}

func sortJSONBKeys35(keys []string) {
	// Urutan kunci jsonb: panjang byte naik, lalu
	// bytewise. JSON (114) mempertahankan teks,
	// deviasi kecil tercatat Q4.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0; j-- {
			a, b := keys[j-1], keys[j]
			if len(a) < len(b) || (len(a) == len(b) && a <= b) {
				break
			}
			keys[j-1], keys[j] = b, a
		}
	}
}

// pgDateISO35 meniru postgres-date + Date.toJSON:
// tanggal saja tengah malam UTC, timestamp tanpa
// zona dianggap UTC (kontainer TZ UTC; deviasi Q4
// bila app TZ lain), timestamptz dikonversi UTC.
func pgDateISO35(text string) string {
	s := strings.TrimSpace(text)
	if s == "infinity" || s == "-infinity" {
		return s
	}
	layouts := []string{
		"2006-01-02 15:04:05.999999-07",
		"2006-01-02 15:04:05.999999-07:00",
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return isoNow35(t)
		}
	}
	return s
}

// decodeOrderedJSON35: JSON.parse node-pg, urutan
// kunci teks dipertahankan, angka float64 JS.
func decodeOrderedJSON35(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var parse func() (any, error)
	parse = func() (any, error) {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				obj := NewObj()
				for dec.More() {
					kt, err := dec.Token()
					if err != nil {
						return nil, err
					}
					v, err := parse()
					if err != nil {
						return nil, err
					}
					obj.Set(kt.(string), v)
				}
				if _, err := dec.Token(); err != nil {
					return nil, err
				}
				return obj, nil
			case '[':
				arr := []any{}
				for dec.More() {
					v, err := parse()
					if err != nil {
						return nil, err
					}
					arr = append(arr, v)
				}
				if _, err := dec.Token(); err != nil {
					return nil, err
				}
				return arr, nil
			}
			return nil, fmt.Errorf("delim tidak dikenal")
		case json.Number:
			f, err := t.Float64()
			if err != nil {
				return t.String(), nil
			}
			return f, nil
		default:
			return tok, nil
		}
	}
	return parse()
}

// parseInterval35 meniru postgres-interval node-pg:
// hanya komponen bukan-nol, urutan years..milliseconds.
func parseInterval35(text string) any {
	obj := NewObj()
	rest := strings.TrimSpace(text)
	units := []struct{ suffix, field string }{
		{"years", "years"}, {"year", "years"},
		{"mons", "months"}, {"mon", "months"},
		{"days", "days"}, {"day", "days"},
	}
	for _, u := range units {
		fields := strings.Fields(rest)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i+1] == u.suffix {
				if n, err := strconv.Atoi(fields[i]); err == nil && n != 0 {
					obj.Set(u.field, n)
				}
				rest = strings.Replace(rest,
					fields[i]+" "+fields[i+1], "", 1)
				break
			}
		}
	}
	// Sisa waktu HH:MM:SS[.fff] boleh bertanda minus.
	for _, f := range strings.Fields(rest) {
		if !strings.Contains(f, ":") {
			continue
		}
		sign := 1
		t := f
		if strings.HasPrefix(t, "-") {
			sign = -1
			t = t[1:]
		}
		parts := strings.Split(t, ":")
		if len(parts) != 3 {
			continue
		}
		h, _ := strconv.Atoi(parts[0])
		m, _ := strconv.Atoi(parts[1])
		secParts := strings.SplitN(parts[2], ".", 2)
		sec, _ := strconv.Atoi(secParts[0])
		ms := 0
		if len(secParts) == 2 {
			frac := (secParts[1] + "000")[:3]
			ms, _ = strconv.Atoi(frac)
		}
		if h != 0 {
			obj.Set("hours", sign*h)
		}
		if m != 0 {
			obj.Set("minutes", sign*m)
		}
		if sec != 0 {
			obj.Set("seconds", sign*sec)
		}
		if ms != 0 {
			obj.Set("milliseconds", sign*ms)
		}
	}
	return obj
}

var arrayElemOID35 = map[uint32]uint32{
	1000: 16, 1001: 17, 1005: 21, 1007: 23, 1016: 20,
	1009: 25, 1015: 1043, 1014: 1042, 1021: 700,
	1022: 701, 1231: 1700, 1115: 1114, 1185: 1184,
	1182: 1082, 2951: 2950, 199: 114, 3807: 3802,
	1187: 1186, 1013: 26, 1028: 26,
}

// parsePGArray35 meniru pg-array node-pg: literal
// {a,"b,c",NULL} rekursif, elemen dikonversi per OID.
func parsePGArray35(text string, elemOID uint32) any {
	pos := 0
	var parse func() any
	parse = func() any {
		if pos >= len(text) || text[pos] != '{' {
			return text
		}
		pos++
		arr := []any{}
		if pos < len(text) && text[pos] == '}' {
			pos++
			return arr
		}
		for pos < len(text) {
			if text[pos] == '{' {
				arr = append(arr, parse())
			} else if text[pos] == '"' {
				pos++
				var sb strings.Builder
				for pos < len(text) && text[pos] != '"' {
					if text[pos] == '\\' && pos+1 < len(text) {
						pos++
					}
					sb.WriteByte(text[pos])
					pos++
				}
				pos++
				arr = append(arr, nodePgValue35(elemOID,
					[]byte(sb.String()), 0))
			} else {
				start := pos
				for pos < len(text) && text[pos] != ',' &&
					text[pos] != '}' {
					pos++
				}
				raw := text[start:pos]
				if raw == "NULL" {
					arr = append(arr, nil)
				} else {
					arr = append(arr, nodePgValue35(elemOID,
						[]byte(raw), 0))
				}
			}
			if pos < len(text) && text[pos] == ',' {
				pos++
				continue
			}
			if pos < len(text) && text[pos] == '}' {
				pos++
			}
			break
		}
		return arr
	}
	return parse()
}
