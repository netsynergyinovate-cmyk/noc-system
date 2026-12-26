package store

// Batch 36 deploy baca + OPTIONS 18 endpoint-method
// (sisa 34->16/370): 16 GET + 2 OPTIONS. Flag Next
// 5 grup app-saja literal "1" usulan explorer
// (deviasi pola 4 grup tercatat): GO_DEPLOY_READ_
// PUBLIC (env-validation/health/install.sh tanpa
// auth) -> GO_DEPLOY_READ_SESSION (backups/
// preflight/rollback-history/status sesi apa pun)
// -> GO_DEPLOY_READ_MANAGE (history/proxy-status/
// releases/targets/write-guard-logs/ssh-credentials
// gerbang DEPLOY_PAGE_ROLE=local + loopback Host
// lalu system:manage) -> GO_DEPLOY_MONITOR
// (feature-markers + server-status GET/OPTIONS
// monitor-token/CORS) -> GO_DEPLOY_ACCESS_INFO
// terakhir (SSH exec + MONITOR_TOKEN plaintext
// persis legacy Q4). Backend tidak membaca flag;
// rute selalu terdaftar pola batch sebelumnya
// (Q12 port 8090: rute publik/monitor/access-info
// ikut terbuka di port backend, bukti port
// terbatas wajib sebelum merge/deploy/flag).
//
// Paritas legacy persis termasuk yang tidak murni
// baca: history GET menulis rekonsiliasi run basi
// >30 mnt, rollback-history GET DDL CREATE SCHEMA/
// TABLE tiap panggilan + fallback mock, backups/
// preflight/overview mock + in-memory proses,
// health/status cek dua kali, targets/access-info
// probe TCP, proxy-status/feature-remote fetch URL
// bebas pemanggil (SSRF persis legacy Q6),
// server-status exec systemctl/docker/journalctl/
// dmesg lokal, audit nol 18/18. Era flag campuran:
// tulisan POST legacy Batch 37 ke memori Next
// (backups/rollback) tidak terlihat Go dan
// sebaliknya (Q7); run aktif Next tidak dikenal
// rekonsiliasi Go. Env backend whitelist kosong
// tidak disalin: DEPLOY_PAGE_ROLE/MONITOR_TOKEN/
// SSH_KEY_SECRET + 9 kunci env-validation +
// DASHBOARD_DATA/DATA_MODE/NODE_ENV/
// DRIZZLE_MIGRATIONS_DIR nilai efektif wajib sama
// app sebelum flag (Q3/Q5/Q7/Q8), nilai secret
// tidak pernah masuk log (handler hanya templat
// path + kelas error).

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

type Batch36Store struct {
	pool *pgxpool.Pool
	env  func(string) string
	now  func() time.Time
	// Seam tes lokal saja (mock/fixture, nol host
	// asli): probe TCP, SSH exec, exec lokal
	// server-status, akar filesystem host.
	probe     func(host string, port int) bool
	sshExec   func(ctx context.Context, t Target36, c Decrypted36, host, command string) (string, error)
	execLocal func(ctx context.Context, command string, timeout time.Duration) string
	srvRoot   string // bawaan /srv/noc
	procRoot  string // bawaan /proc
	osRelease string // bawaan /etc/os-release
	// In-memory persis legacy proses Next: backups
	// mock + snapshot POST era yang sama; rollback
	// mock + event POST era yang sama.
	mu              sync.Mutex
	backupSnapshots []*Obj
	rollbackEvents  []RollbackEvent36
	// Batch 37: single-flight memori proses persis
	// legacy (boolean + active run/step; Q5 kunci
	// bersama belum ada) + seam tes lokal saja
	// (mock SSH/exec/build/upload/fetch, filesystem
	// fixture, jam tidur) nol host asli di tes.
	deployInProgress bool
	activeRunID      string
	activeStepID     string
	sshTest37        func(ctx context.Context, t Target36, c Decrypted36, host string, timeout time.Duration) *Obj
	sshRun37         func(ctx context.Context, t Target36, c Decrypted36, host, command string, stdin *string, timeout time.Duration, onOutput func(string)) (int, string, string, error)
	build37          func(ctx context.Context, version string, onLog func(string)) (string, int64, error)
	upload37         func(ctx context.Context, t Target36, c Decrypted36, tarPath, releasePath, host string, onLog func(string)) error
	fetch37          func(ctx context.Context, method, rawURL, token string, body []byte) (int, []byte, string)
	appVersion37     func() (string, string)
	cwd37            string
	tmpRoot37        string
	sleep37          func(time.Duration)
	rand37           func() string
}

func NewBatch36Store(pool *pgxpool.Pool, env func(string) string) *Batch36Store {
	if env == nil {
		env = os.Getenv
	}
	s := &Batch36Store{
		pool: pool, env: env, now: time.Now,
		srvRoot: "/srv/noc", procRoot: "/proc",
		osRelease: "/etc/os-release",
	}
	s.probe = s.probeTCP36
	s.sshExec = s.sshExecReal36
	s.execLocal = execLocal36
	s.sshTest37 = s.sshTestReal37
	s.sshRun37 = s.sshRunReal37
	s.build37 = s.buildReleaseBundle37
	s.upload37 = s.uploadAndExtract37
	s.fetch37 = s.fetchRemote37
	s.appVersion37 = s.appVersionReal37
	s.sleep37 = time.Sleep
	s.rand37 = randomHex37
	for _, m := range mockBackups36 {
		s.backupSnapshots = append(s.backupSnapshots, m.Clone())
	}
	s.rollbackEvents = append(s.rollbackEvents, mockRollback36...)
	return s
}

func (s *Batch36Store) Env36(key string) string { return s.env(key) }
func (s *Batch36Store) Now36() time.Time        { return s.now() }

func iso36(t time.Time) string { return fase1.FormatISOms(t) }
func isoPtr36(t *time.Time) any {
	if t == nil {
		return nil
	}
	return iso36(*t)
}
func strPtr36(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// --- mock persis deploy-safety.ts ---

func backupObj36(id, label, typ string, size int64, checksum, created, filename string) *Obj {
	return NewObj().Set("id", id).Set("label", label).Set("type", typ).
		Set("sizeBytes", size).Set("status", "available").
		Set("checksum", checksum).Set("createdAt", created).
		Set("filename", filename).Set("canRestore", true)
}

var mockBackups36 = []*Obj{
	backupObj36("snap-pre-deploy-v1-2", "Snapshot Otomatis Pra-Migrasi v1.2",
		"pre_migration", 15420000, "sha256-a9f24e91823bc842",
		"2026-10-13T09:25:00.000Z", "noc_backup_pre_deploy_20261013_0925.sql.gz"),
	backupObj36("snap-daily-golden", "Snapshot Harian Basis Data Penuh",
		"full_snapshot", 42100000, "sha256-78bc210f94821ca3",
		"2026-10-13T00:00:00.000Z", "noc_full_backup_20261013_0000.sql.gz"),
	backupObj36("snap-schema-only", "Skema DDL Tanpa Data",
		"schema_only", 840000, "sha256-e8124a919248fca1",
		"2026-10-12T18:00:00.000Z", "noc_schema_ddl_20261012.sql"),
}

// Backups36: daftar in-memory urut createdAt desc
// (sort stabil persis JS), nol DB/filesystem.
func (s *Batch36Store) Backups36() []*Obj {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Obj, len(s.backupSnapshots))
	copy(out, s.backupSnapshots)
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := out[i].Get("createdAt")
		b, _ := out[j].Get("createdAt")
		ta, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(a))
		tb, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(b))
		return tb.Before(ta)
	})
	return out
}

type RollbackEvent36 struct {
	Obj            *Obj
	Status         string
	MigrationFile  string
	Reason         string
	AffectedTables []string
	ExecutedAt     time.Time
}

func rollbackObj36(id, file, target, reason, hint, status string,
	tables []string, duration int64, actor, executed string, revert int64) *Obj {
	anyTables := make([]any, len(tables))
	for i, t := range tables {
		anyTables[i] = t
	}
	return NewObj().Set("id", id).Set("migrationFile", file).
		Set("targetVersion", target).Set("reason", reason).
		Set("remediationHint", hint).Set("status", status).
		Set("affectedTables", anyTables).Set("durationMs", duration).
		Set("actor", actor).Set("executedAt", executed).
		Set("revertStatementsCount", revert)
}

var mockRollback36 = []RollbackEvent36{
	{Obj: rollbackObj36("rb-20261011-001", "0011_failing_column_type.sql",
		"0010_whatsapp_recipients",
		"Konflik tipe data bigint ke integer pada kolom pppoe_session_id",
		"Perbaiki definisi skema Drizzle di src/db/schema/customers.ts agar menggunakan bigint() sebelum rilis ulang.",
		"success", []string{"customers", "audit_log"}, 340,
		"system_safeguard", "2026-10-11T16:45:10.000Z", 3),
		Status: "success", MigrationFile: "0011_failing_column_type.sql",
		Reason:         "Konflik tipe data bigint ke integer pada kolom pppoe_session_id",
		AffectedTables: []string{"customers", "audit_log"}},
	{Obj: rollbackObj36("rb-20261008-002", "0007_redundant_index_drop.sql",
		"0006_billing_sync",
		"Index unik terhapus secara tidak sengaja menyebabkan performa query menurun",
		"Pertahankan index pppoe_username_idx pada tabel billing_status untuk menjaga integritas pencarian.",
		"success", []string{"billing_status"}, 180,
		"operator_admin", "2026-10-08T09:12:00.000Z", 2),
		Status: "success", MigrationFile: "0007_redundant_index_drop.sql",
		Reason:         "Index unik terhapus secara tidak sengaja menyebabkan performa query menurun",
		AffectedTables: []string{"billing_status"}},
	{Obj: rollbackObj36("rb-20261002-003", "0003_broken_foreign_key.sql",
		"0002_devices_and_credentials",
		"Foreign key router_id mereferensikan tabel yang belum terbentuk pada kontainer server",
		"Pastikan urutan dependensi tabel routers didefinisikan sebelum tabel customers.",
		"success", []string{"customers", "routers"}, 420,
		"system_safeguard", "2026-10-02T11:20:15.000Z", 4),
		Status: "success", MigrationFile: "0003_broken_foreign_key.sql",
		Reason:         "Foreign key router_id mereferensikan tabel yang belum terbentuk pada kontainer server",
		AffectedTables: []string{"customers", "routers"}},
}

// RollbackHistory36: GET-DDL persis legacy
// (CREATE SCHEMA/TABLE IF NOT EXISTS tiap
// panggilan, galat ditelan), SELECT maks 50;
// DB kosong/galat = mock + in-memory era sama.
func (s *Batch36Store) RollbackHistory36(ctx context.Context) []RollbackEvent36 {
	events, err := s.rollbackFromDB36(ctx)
	if err == nil && len(events) > 0 {
		return events
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RollbackEvent36, len(s.rollbackEvents))
	copy(out, s.rollbackEvents)
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := out[i].Obj.Get("executedAt")
		b, _ := out[j].Obj.Get("executedAt")
		ta, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(a))
		tb, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(b))
		return tb.Before(ta)
	})
	return out
}

func (s *Batch36Store) rollbackFromDB36(ctx context.Context) ([]RollbackEvent36, error) {
	if s.pool == nil {
		return nil, errors.New("pool kosong")
	}
	// ensureRollbackEventsTable: galat ditelan.
	_, _ = s.pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS "drizzle"`)
	_, _ = s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS "drizzle"."migration_rollback_events" (
		id text PRIMARY KEY, migration_file text NOT NULL,
		target_version text NOT NULL, reason text NOT NULL,
		remediation_hint text, status text NOT NULL DEFAULT 'success',
		affected_tables text[] NOT NULL DEFAULT '{}',
		duration_ms integer NOT NULL DEFAULT 0,
		actor text NOT NULL DEFAULT 'system_safeguard',
		executed_at timestamp with time zone NOT NULL DEFAULT now(),
		revert_statements_count integer NOT NULL DEFAULT 0)`)
	rows, err := s.pool.Query(ctx, `SELECT id, migration_file,
		target_version, reason, remediation_hint, status,
		affected_tables, duration_ms, actor, executed_at,
		revert_statements_count
		FROM "drizzle"."migration_rollback_events"
		ORDER BY executed_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RollbackEvent36
	for rows.Next() {
		var id, file, target, reason, status, actor string
		var hint *string
		var tables []string
		var duration, revert int32
		var executed time.Time
		if err := rows.Scan(&id, &file, &target, &reason, &hint,
			&status, &tables, &duration, &actor, &executed, &revert); err != nil {
			return nil, err
		}
		if tables == nil {
			tables = []string{}
		}
		anyTables := make([]any, len(tables))
		for i, t := range tables {
			anyTables[i] = t
		}
		obj := NewObj().Set("id", id).Set("migrationFile", file).
			Set("targetVersion", target).Set("reason", reason).
			Set("remediationHint", strPtr36(hint)).Set("status", status).
			Set("affectedTables", anyTables).
			Set("durationMs", int64(duration)).Set("actor", actor).
			Set("executedAt", iso36(executed)).
			Set("revertStatementsCount", int64(revert))
		out = append(out, RollbackEvent36{Obj: obj, Status: status,
			MigrationFile: file, Reason: reason,
			AffectedTables: tables, ExecutedAt: executed})
	}
	return out, rows.Err()
}

// --- env-validation / preflight ---

type envDef36 struct {
	key, category, description string
	requiredDemo               bool
	validate                   func(string) string // "" = sah
}

var placeholder36 = regexp.MustCompile(`(?i)<[^<>]+>|CHANGEME|TODO|your[_-]secret|your[_-]password`)

func jsLen36(s string) int { return len(utf16.Encode([]rune(s))) }

func validURL36(val string, protocols ...string) bool {
	u, err := url.Parse(val)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" ||
		u.Fragment != "" || strings.Contains(val, " ") {
		return false
	}
	for _, p := range protocols {
		if strings.EqualFold(u.Scheme+":", p) {
			return true
		}
	}
	return false
}

var envDefs36 = []envDef36{
	{"DATABASE_URL", "database",
		"Koneksi basis data PostgreSQL untuk penyimpanan utama aplikasi", true,
		func(v string) string {
			u, err := url.Parse(v)
			if err != nil || u.Hostname() == "" ||
				len(u.Path) <= 1 || u.Fragment != "" ||
				!(strings.EqualFold(u.Scheme, "postgres") ||
					strings.EqualFold(u.Scheme, "postgresql")) {
				return "Format DATABASE_URL harus URL PostgreSQL yang valid."
			}
			return ""
		}},
	{"BETTER_AUTH_SECRET", "auth",
		"Kunci enkripsi token sesi autentikasi pengguna (minimal 32 karakter)", true,
		func(v string) string {
			if jsLen36(v) < 32 {
				return "BETTER_AUTH_SECRET wajib minimal 32 karakter acak."
			}
			if placeholder36.MatchString(v) {
				return "BETTER_AUTH_SECRET masih berisi nilai placeholder template."
			}
			return ""
		}},
	{"BETTER_AUTH_URL", "auth",
		"Origin URL web aplikasi untuk validasi domain sesi (mis. http://localhost:3000)", true,
		func(v string) string {
			if !validURL36(v, "http:", "https:") {
				return "BETTER_AUTH_URL harus berupa URL origin HTTP/HTTPS valid."
			}
			return ""
		}},
	{"DEVICE_SECRET", "security",
		"Kunci AES-256 persis 32 karakter untuk enkripsi kredensial perangkat router/OLT", false,
		func(v string) string {
			if jsLen36(v) != 32 {
				return "DEVICE_SECRET harus persis 32 karakter."
			}
			if placeholder36.MatchString(v) {
				return "DEVICE_SECRET masih berupa placeholder template."
			}
			return ""
		}},
	{"REALTIME_TOKEN_SECRET", "security",
		"Kunci bersama backend Go untuk otentikasi tiket streaming WebSocket", false,
		func(v string) string {
			if jsLen36(v) < 32 {
				return "REALTIME_TOKEN_SECRET wajib minimal 32 karakter acak."
			}
			if placeholder36.MatchString(v) {
				return "REALTIME_TOKEN_SECRET masih berupa placeholder template."
			}
			return ""
		}},
	{"BACKEND_URL", "network",
		"Origin backend Go daemon untuk kolektor NetFlow, traffic history, dan WS hub", false,
		func(v string) string {
			if !validURL36(v, "http:", "https:") {
				return "BACKEND_URL harus berupa URL origin HTTP/HTTPS valid."
			}
			return ""
		}},
	{"MIKROTIK_REST_HOST", "device",
		"Alamat IP host router MikroTik RouterOS v7", false,
		func(v string) string {
			if fase1.JSTrim(v) == "" {
				return "MIKROTIK_REST_HOST tidak boleh kosong di mode live."
			}
			return ""
		}},
	{"MIKROTIK_REST_USER", "device",
		"Username pengguna REST API router MikroTik", false,
		func(v string) string {
			if fase1.JSTrim(v) == "" {
				return "MIKROTIK_REST_USER tidak boleh kosong di mode live."
			}
			return ""
		}},
	{"MIKROTIK_REST_PASSWORD", "device",
		"Kata sandi pengguna REST API router MikroTik", false,
		func(v string) string {
			if fase1.JSTrim(v) == "" {
				return "MIKROTIK_REST_PASSWORD tidak boleh kosong di mode live."
			}
			if placeholder36.MatchString(v) {
				return "MIKROTIK_REST_PASSWORD masih berupa placeholder."
			}
			return ""
		}},
}

type EnvValidation36 struct {
	Obj                *Obj
	Valid              bool
	Mode               string
	ConfiguredRequired int
	TotalRequired      int
	MissingRequired    []string
	InvalidRequired    []string
}

// ValidateEnv36 persis required-env-validator.ts:
// trim semua nilai, live bila DASHBOARD_DATA/
// DATA_MODE live|nyata atau NODE_ENV production,
// demo wajib 3, live 9. Nilai tidak pernah keluar.
func (s *Batch36Store) ValidateEnv36() EnvValidation36 {
	lower := func(k string) string {
		return strings.ToLower(fase1.JSTrim(s.env(k)))
	}
	live := lower("DASHBOARD_DATA") == "live" ||
		lower("DASHBOARD_DATA") == "nyata" ||
		lower("DATA_MODE") == "live" || lower("DATA_MODE") == "nyata" ||
		lower("NODE_ENV") == "production"
	mode := "demo"
	if live {
		mode = "live"
	}
	keys := NewObj()
	missing := []string{}
	invalid := []string{}
	errs := []any{}
	warnings := []any{}
	total, configured := 0, 0
	for _, def := range envDefs36 {
		required := live || def.requiredDemo
		if required {
			total++
		}
		raw := fase1.JSTrim(s.env(def.key))
		present := raw != ""
		valid := true
		var errText, warnText string
		hasErr, hasWarn := false, false
		if !present {
			if required {
				valid = false
				errText = def.key + " belum terisi pada variabel lingkungan."
				hasErr = true
				missing = append(missing, def.key)
				errs = append(errs, errText)
			} else {
				warnText = def.key + " belum diisi (opsional pada mode demo)."
				hasWarn = true
				warnings = append(warnings, warnText)
			}
		} else if msg := def.validate(raw); msg != "" {
			valid = false
			errText, hasErr = msg, true
			if required {
				invalid = append(invalid, def.key)
				errs = append(errs, def.key+": "+msg)
			} else {
				warnings = append(warnings, def.key+": "+msg)
			}
		}
		if present && required && valid {
			configured++
		}
		ko := NewObj().Set("key", def.key).Set("category", def.category).
			Set("required", required).Set("present", present).
			Set("valid", valid)
		if hasErr {
			ko.Set("error", errText)
		}
		if hasWarn {
			ko.Set("warning", warnText)
		}
		ko.Set("description", def.description)
		keys.Set(def.key, ko)
	}
	toAny := func(in []string) []any {
		out := make([]any, len(in))
		for i, v := range in {
			out[i] = v
		}
		return out
	}
	obj := NewObj().Set("valid", len(errs) == 0).Set("mode", mode).
		Set("totalRequired", total).Set("configuredRequired", configured).
		Set("missingRequired", toAny(missing)).
		Set("invalidRequired", toAny(invalid)).
		Set("errors", errs).Set("warnings", warnings).
		Set("keys", keys).Set("evaluatedAt", iso36(s.now()))
	return EnvValidation36{Obj: obj, Valid: len(errs) == 0, Mode: mode,
		ConfiguredRequired: configured, TotalRequired: total,
		MissingRequired: missing, InvalidRequired: invalid}
}

// Preflight36: hanya pf-env-vars nyata, 4 cek mock
// selalu lulus persis legacy.
func (s *Batch36Store) Preflight36() (*Obj, EnvValidation36) {
	ev := s.ValidateEnv36()
	type pf struct{ id, label, desc, severity, detail string }
	mocks := []pf{
		{"pf-env-vars", "Variabel Lingkungan Wajib",
			"Memastikan DATABASE_URL, BETTER_AUTH_SECRET, dan kredensial perangkat terisi",
			"critical", ""},
		{"pf-no-secret-leaks", "Pencegahan Kebocoran Kredensial",
			"Memastikan kata sandi & token terenkripsi AES-256-GCM dan tidak bocor ke log",
			"critical", "Kredensial router & OLT tersimpan dalam bentuk terenkripsi."},
		{"pf-schema-applied", "Status Migrasi Drizzle Terkini",
			"Memastikan target database memiliki tabel skema terbaru sebelum lalu lintas masuk",
			"critical", "Tabel aplikasi telah terinisialisasi dan konsisten."},
		{"pf-backup-ready", "Snapshot Pemulihan Tersedia",
			"Memastikan titik pemulihan instan tersedia sebelum perintah rilis dijalankan",
			"warning", "Snapshot terbaru dibuat 10 menit yang lalu."},
		{"pf-disk-space", "Batas Minimum Ruang Penyimpanan",
			"Memeriksa sisa kapasitas hard drive kontainer / server VPS",
			"warning", "Ruang kosong di atas 10 GB (48.2 GB tersedia)."},
	}
	checks := make([]any, 0, len(mocks))
	allPassed := true
	for _, m := range mocks {
		passed, detail := true, m.detail
		if m.id == "pf-env-vars" {
			passed = ev.Valid
			if passed {
				detail = fmt.Sprintf("Semua %d/%d variabel lingkungan wajib terverifikasi (%s).",
					ev.ConfiguredRequired, ev.TotalRequired, ev.Mode)
			} else {
				detail = "Variabel lingkungan wajib belum lengkap: " +
					strings.Join(append(append([]string{},
						ev.MissingRequired...), ev.InvalidRequired...), ", ") + "."
			}
		}
		if !passed && m.severity == "critical" {
			allPassed = false
		}
		checks = append(checks, NewObj().Set("id", m.id).
			Set("label", m.label).Set("description", m.desc).
			Set("passed", passed).Set("severity", m.severity).
			Set("detail", detail))
	}
	return NewObj().Set("checks", checks).
		Set("envValidation", ev.Obj).
		Set("allCriticalPassed", allPassed).
		Set("evaluatedAt", iso36(s.now())), ev
}

// --- health / status (cek dua kali persis) ---

func (s *Batch36Store) HealthChecks36(ctx context.Context) []*Obj {
	checks := []*Obj{}
	push := func(id, name, category, status string, latency int64,
		message string, required bool) {
		checks = append(checks, NewObj().Set("id", id).Set("name", name).
			Set("category", category).Set("status", status).
			Set("latencyMs", latency).Set("message", message).
			Set("checkedAt", iso36(s.now())).
			Set("requiredForDeploy", required))
	}
	// 1. PostgreSQL SELECT 1.
	start := s.now()
	dbHealthy, dbLatency := false, int64(0)
	dbMessage := "PostgreSQL terhubung dan siap memproses transaksi."
	var ping int
	if err := s.pool.QueryRow(ctx, "SELECT 1 AS ping").Scan(&ping); err != nil {
		dbLatency = s.now().Sub(start).Milliseconds()
		dbMessage = "Koneksi basis data gagal: " + err.Error()
	} else {
		dbHealthy = true
		dbLatency = max64_36(1, s.now().Sub(start).Milliseconds())
	}
	status := "failing"
	if dbHealthy {
		status = "healthy"
	}
	push("check-postgresql", "Koneksi Basis Data PostgreSQL", "database",
		status, dbLatency, dbMessage, true)
	// 2. Migrasi (katalog embed Batch34 / folder env).
	start = s.now()
	migHealthy := false
	migMessage := "Semua migrasi skema Drizzle telah diaplikasikan."
	migStore := NewBatch34Store(s.pool, s.env("DRIZZLE_MIGRATIONS_DIR"))
	if st, err := migStore.Status34(ctx); err != nil {
		migMessage = "Pemeriksaan status migrasi skema gagal."
	} else {
		migHealthy = st.PendingCount == 0 && st.IsUpToDate
		if migHealthy {
			migMessage = fmt.Sprintf(
				"Skema tersinkronisasi: %d migrasi diaplikasikan (0 pending).",
				st.AppliedCount)
		} else {
			migMessage = fmt.Sprintf(
				"Terdapat %d migrasi tertunda yang belum diterapkan.",
				st.PendingCount)
		}
	}
	status = "degraded"
	if migHealthy {
		status = "healthy"
	}
	push("check-migrations", "Integritas Skema & Migrasi Drizzle",
		"database", status, max64_36(1, s.now().Sub(start).Milliseconds()),
		migMessage, true)
	// 3. Seed (tidak pernah melempar persis legacy).
	start = s.now()
	seedStatus, seeded, totalCat := s.seedStatus36(ctx)
	seedHealthy := seedStatus == "ready" || seeded > 0
	status = "degraded"
	if seedHealthy {
		status = "healthy"
	}
	push("check-seed-data", "Ketersediaan Data Awal (Seed)", "service",
		status, max64_36(1, s.now().Sub(start).Milliseconds()),
		fmt.Sprintf("Status seed: %s (%d/%d kategori terpasang).",
			seedStatus, seeded, totalCat), true)
	// 4. Router aktif.
	start = s.now()
	var routerCount int64
	netLatency := int64(0)
	if err := s.pool.QueryRow(ctx,
		"SELECT COUNT(*) AS count FROM routers WHERE status = 'aktif'").
		Scan(&routerCount); err == nil {
		netLatency = max64_36(1, s.now().Sub(start).Milliseconds())
	} else {
		routerCount = 0
	}
	status, netMessage := "degraded",
		"Belum ada router aktif yang terdaftar (mode simulator/uji)."
	if routerCount > 0 {
		status = "healthy"
		netMessage = fmt.Sprintf(
			"%d router aktif terdaftar dalam konfigurasi sistem.", routerCount)
	}
	if netLatency == 0 {
		netLatency = 15
	}
	push("check-mikrotik-api", "Konektivitas Router MikroTik", "network",
		status, netLatency, netMessage, false)
	// 5. Heap (teks Node.js dipertahankan persis
	// legacy Q8; angka heap Go).
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	heapUsed := int64((mem.HeapAlloc + 512*1024) / 1024 / 1024)
	heapTotal := int64((mem.HeapSys + 512*1024) / 1024 / 1024)
	status = "healthy"
	if heapUsed >= 512 {
		status = "degraded"
	}
	push("check-disk-volume", "Alokasi Memori Heap Node.js", "storage",
		status, 1, fmt.Sprintf(
			"Penggunaan memori heap: %d MB dari %d MB dialokasikan.",
			heapUsed, heapTotal), true)
	return checks
}

func max64_36(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (s *Batch36Store) seedStatus36(ctx context.Context) (string, int, int) {
	rows, err := s.pool.Query(ctx,
		"SELECT status FROM seed_tracking")
	if err != nil {
		return "needs_seed", 0, 0
	}
	defer rows.Close()
	total, seeded := 0, 0
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			return "needs_seed", 0, 0
		}
		total++
		if st == "seeded" {
			seeded++
		}
	}
	if rows.Err() != nil {
		return "needs_seed", 0, 0
	}
	if total == 0 {
		return "needs_seed", 0, 3
	}
	if seeded == total {
		return "ready", seeded, total
	}
	return "needs_seed", seeded, total
}

// Overview36 menjalankan ulang cek persis legacy.
func (s *Batch36Store) Overview36(ctx context.Context) *Obj {
	checks := s.HealthChecks36(ctx)
	passed, failing := 0, 0
	for _, c := range checks {
		st, _ := c.Get("status")
		if st == "healthy" {
			passed++
		}
		if st == "failing" {
			failing++
		}
	}
	total := len(checks)
	score := 100
	if total > 0 {
		score = int(float64(passed)/float64(total)*100 + 0.5)
	}
	overall := "ready_to_deploy"
	if failing > 0 {
		overall = "blocked"
	} else if passed < total {
		overall = "action_required"
	}
	targetEnv := "local_test"
	if s.env("NODE_ENV") == "production" {
		targetEnv = "production"
	}
	latest, _ := mockBackups36[0].Get("createdAt")
	return NewObj().Set("overallStatus", overall).
		Set("healthScorePercent", score).Set("totalChecks", total).
		Set("passedChecks", passed).Set("failingChecks", failing).
		Set("activeSnapshotsCount", len(mockBackups36)).
		Set("latestSnapshotAt", latest).Set("rollbackReady", true).
		Set("lastDeploymentAt", iso36(s.now())).
		Set("targetEnvironment", targetEnv)
}

// --- deploy_runs / steps / releases / write-guard ---

type Run36 struct {
	Obj           *Obj
	Status, Jenis string
}

func scanRun36(scan func(...any) error) (Run36, error) {
	var id, versi, jenis, status, oleh string
	var targetID, titik *string
	var otomatis bool
	var mulai time.Time
	var selesai *time.Time
	err := scan(&id, &targetID, &versi, &jenis, &status, &titik,
		&otomatis, &oleh, &mulai, &selesai)
	if err != nil {
		return Run36{}, err
	}
	obj := NewObj().Set("id", id).Set("targetId", strPtr36(targetID)).
		Set("versi", versi).Set("jenis", jenis).Set("status", status).
		Set("titikBalikVersi", strPtr36(titik)).
		Set("otomatis", otomatis).Set("dijalankanOleh", oleh).
		Set("mulai", iso36(mulai)).Set("selesai", isoPtr36(selesai))
	return Run36{Obj: obj, Status: status, Jenis: jenis}, nil
}

const runCols36 = `id::text, target_id::text, versi, jenis, status,
	titik_balik_versi, otomatis, dijalankan_oleh, mulai, selesai`

// Reconcile36: GET-menulis persis legacy; galat
// ditelan. Run aktif memori Next tidak dikenal Go
// (Q7) — tidak ada pengecualian activeDeployRunId.
func (s *Batch36Store) Reconcile36(ctx context.Context) {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, mulai FROM deploy_runs WHERE status = 'berjalan'`)
	if err != nil {
		return
	}
	type stale struct {
		id    string
		mulai time.Time
	}
	var running []stale
	for rows.Next() {
		var r stale
		if err := rows.Scan(&r.id, &r.mulai); err == nil {
			running = append(running, r)
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return
	}
	now := s.now()
	for _, r := range running {
		if now.Sub(r.mulai) <= 30*time.Minute {
			continue
		}
		if _, err := s.pool.Exec(ctx,
			`UPDATE deploy_runs SET status = 'gagal', selesai = $2
			 WHERE id = $1`, r.id, now); err != nil {
			return
		}
		if _, err := s.pool.Exec(ctx,
			`UPDATE deploy_steps SET status = 'gagal',
			 keluaran = 'Proses deploy terhenti / koneksi terputus (melebihi batas waktu 30 menit).',
			 selesai = $2
			 WHERE run_id = $1 AND status = 'berjalan'`,
			r.id, now); err != nil {
			return
		}
	}
}

func (s *Batch36Store) Runs36(ctx context.Context) ([]Run36, error) {
	s.Reconcile36(ctx)
	rows, err := s.pool.Query(ctx, `SELECT `+runCols36+`
		FROM deploy_runs ORDER BY mulai DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run36{}
	for rows.Next() {
		run, err := scanRun36(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func (s *Batch36Store) RunDetail36(ctx context.Context, runID string) (*Obj, bool, error) {
	s.Reconcile36(ctx)
	run, err := scanRun36(s.pool.QueryRow(ctx,
		`SELECT `+runCols36+` FROM deploy_runs WHERE id = $1 LIMIT 1`,
		runID).Scan)
	if err != nil {
		if errors.Is(err, errNoRows36) {
			return nil, false, nil
		}
		// pgx.ErrNoRows dikenali lewat pesan agar
		// tidak mengimpor pgx di sini berulang.
		if err.Error() == "no rows in result set" {
			return nil, false, nil
		}
		return nil, false, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, run_id::text,
		urutan, nama, status, keluaran, mulai, selesai
		FROM deploy_steps WHERE run_id = $1 ORDER BY urutan`, runID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	steps := []any{}
	for rows.Next() {
		var id, rid, nama, status string
		var urutan int32
		var keluaran *string
		var mulai, selesai *time.Time
		if err := rows.Scan(&id, &rid, &urutan, &nama, &status,
			&keluaran, &mulai, &selesai); err != nil {
			return nil, false, err
		}
		steps = append(steps, NewObj().Set("id", id).Set("runId", rid).
			Set("urutan", int64(urutan)).Set("nama", nama).
			Set("status", status).Set("keluaran", strPtr36(keluaran)).
			Set("mulai", isoPtr36(mulai)).Set("selesai", isoPtr36(selesai)))
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return NewObj().Set("run", run.Obj).Set("steps", steps), true, nil
}

var errNoRows36 = errors.New("no rows in result set")

func (s *Batch36Store) Releases36(ctx context.Context) ([]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text, target_id::text,
		versi, path, dipasang_pada, aktif FROM deploy_releases
		ORDER BY dipasang_pada DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var id, targetID, versi, path string
		var dipasang time.Time
		var aktif bool
		if err := rows.Scan(&id, &targetID, &versi, &path,
			&dipasang, &aktif); err != nil {
			return nil, err
		}
		out = append(out, NewObj().Set("id", id).
			Set("targetId", targetID).Set("versi", versi).
			Set("path", path).Set("dipasangPada", iso36(dipasang)).
			Set("aktif", aktif))
	}
	return out, rows.Err()
}

func (s *Batch36Store) WriteGuardLogs36(ctx context.Context) ([]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text, endpoint, method,
		reason, payload_preview, blocked_at
		FROM deploy_write_guard_logs
		ORDER BY blocked_at DESC LIMIT 100`)
	if err != nil {
		// Pesan drizzle legacy persis (err.message
		// Failed query, tanpa sebab PG mentah).
		return nil, errors.New("Failed query: select \"id\", \"endpoint\", \"method\", \"reason\", \"payload_preview\", \"blocked_at\" from \"deploy_write_guard_logs\" order by \"deploy_write_guard_logs\".\"blocked_at\" desc limit $1\nparams: 100")
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var id, endpoint, method, reason string
		var preview *string
		var blocked time.Time
		if err := rows.Scan(&id, &endpoint, &method, &reason,
			&preview, &blocked); err != nil {
			return nil, err
		}
		out = append(out, NewObj().Set("id", id).
			Set("endpoint", endpoint).Set("method", method).
			Set("reason", reason).
			Set("payloadPreview", strPtr36(preview)).
			Set("blockedAt", iso36(blocked)))
	}
	return out, rows.Err()
}

// RecentRuns36 server-status: galat ditelan [].
func (s *Batch36Store) RecentRuns36(ctx context.Context) []any {
	if s.pool == nil {
		return []any{}
	}
	rows, err := s.pool.Query(ctx, `SELECT `+runCols36+`
		FROM deploy_runs ORDER BY mulai DESC LIMIT 10`)
	if err != nil {
		return []any{}
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		run, err := scanRun36(rows.Scan)
		if err != nil {
			return []any{}
		}
		out = append(out, run.Obj)
	}
	if rows.Err() != nil {
		return []any{}
	}
	return out
}

// --- target / deteksi / kredensial SSH ---

type Target36 struct {
	Obj                *Obj
	ID, Host, SSHUser  string
	Port               int
	Mode               string
	TailscaleHost      *string
	HostKeyFingerprint *string
}

func (s *Batch36Store) Target36(ctx context.Context) (*Target36, error) {
	var t Target36
	var nama, mode, level string
	var tailscale, reason, fingerprint *string
	var port int32
	var created, updated time.Time
	err := s.pool.QueryRow(ctx, `SELECT id::text, nama, host, port,
		ssh_user, mode, tailscale_host, connection_reason,
		host_key_fingerprint, device_access_level, created_at, updated_at
		FROM deploy_targets LIMIT 1`).Scan(&t.ID, &nama, &t.Host, &port,
		&t.SSHUser, &mode, &tailscale, &reason, &fingerprint, &level,
		&created, &updated)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	t.Port, t.Mode = int(port), mode
	t.TailscaleHost, t.HostKeyFingerprint = tailscale, fingerprint
	t.Obj = NewObj().Set("id", t.ID).Set("nama", nama).
		Set("host", t.Host).Set("port", int64(port)).
		Set("sshUser", t.SSHUser).Set("mode", mode).
		Set("tailscaleHost", strPtr36(tailscale)).
		Set("connectionReason", strPtr36(reason)).
		Set("hostKeyFingerprint", strPtr36(fingerprint)).
		Set("deviceAccessLevel", level).
		Set("createdAt", iso36(created)).Set("updatedAt", iso36(updated))
	return &t, nil
}

func (s *Batch36Store) probeTCP36(host string, port int) bool {
	if host == "" || port == 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp",
		net.JoinHostPort(host, strconv.Itoa(port)), 2500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Detect36 persis detectConnectionPath: probe host
// lalu tailscaleHost berurutan.
func (s *Batch36Store) Detect36(t *Target36) *Obj {
	lan := s.probe(t.Host, t.Port)
	ts := false
	if t.TailscaleHost != nil && *t.TailscaleHost != "" {
		ts = s.probe(*t.TailscaleHost, t.Port)
	}
	resolvedMode, resolvedHost, reason := t.Mode, t.Host, ""
	manual := false
	switch {
	case t.Mode == "tunnel":
		resolvedMode, resolvedHost = "tunnel", t.Host
		reason = "Tunnel / Port Kustom — koneksi melalui jalur tunnel khusus."
	case t.Mode == "tailscale" && lan:
		resolvedMode = "tailscale"
		resolvedHost = t.Host
		if t.TailscaleHost != nil && *t.TailscaleHost != "" {
			resolvedHost = *t.TailscaleHost
		}
		reason = "Tailscale (Paksaan Manual) — server terjangkau di jaringan lokal, tetapi Tailscale dipaksa aktif oleh operator."
		manual = true
	case lan:
		resolvedMode, resolvedHost = "lan", t.Host
		reason = "LAN — server terjangkau langsung di jaringan lokal (Tailscale tidak diaktifkan)."
	case t.TailscaleHost != nil && *t.TailscaleHost != "" && ts:
		resolvedMode, resolvedHost = "tailscale", *t.TailscaleHost
		reason = "Tailscale — di luar jaringan lokal, terhubung aman via tailnet."
	default:
		if t.Mode == "tailscale" && t.TailscaleHost != nil &&
			*t.TailscaleHost != "" {
			resolvedHost = *t.TailscaleHost
		}
		if t.TailscaleHost != nil && *t.TailscaleHost != "" {
			reason = "Tidak terjangkau — host LAN maupun Tailscale tidak merespons pada port SSH."
		} else {
			reason = "Tidak terjangkau — host LAN tidak merespons pada port SSH."
		}
	}
	return NewObj().Set("lanReachable", lan).
		Set("tailscaleReachable", ts).
		Set("resolvedMode", resolvedMode).
		Set("resolvedHost", resolvedHost).Set("reason", reason).
		Set("isManualOverride", manual)
}

func (s *Batch36Store) CredentialMeta36(ctx context.Context, targetID string) (*Obj, error) {
	var id, tid, fingerprint string
	var passphraseEnc, passwordEnc *string
	var created time.Time
	var rotated *time.Time
	err := s.pool.QueryRow(ctx, `SELECT id::text, target_id::text,
		fingerprint, passphrase_enc, password_enc, created_at, rotated_at
		FROM ssh_credentials WHERE target_id = $1 LIMIT 1`,
		targetID).Scan(&id, &tid, &fingerprint, &passphraseEnc,
		&passwordEnc, &created, &rotated)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	authType := "key"
	if passwordEnc != nil && *passwordEnc != "" {
		authType = "password"
	}
	return NewObj().Set("id", id).Set("targetId", tid).
		Set("fingerprint", fingerprint).
		Set("hasPassphrase", passphraseEnc != nil && *passphraseEnc != "").
		Set("authType", authType).Set("createdAt", iso36(created)).
		Set("rotatedAt", isoPtr36(rotated)), nil
}

type Decrypted36 struct {
	PrivateKey, Passphrase, Password, Fingerprint string
}

func (s *Batch36Store) masterSecret36() (string, error) {
	for _, key := range []string{"SSH_KEY_SECRET", "DEVICE_SECRET",
		"BETTER_AUTH_SECRET"} {
		if v := s.env(key); v != "" {
			return v, nil
		}
	}
	return "", errors.New(
		"Kunci enkripsi master belum disetel (DEVICE_SECRET atau SSH_KEY_SECRET wajib ada di .env.local).")
}

// decrypt36 persis encryption-core: AES-256-GCM
// base64 "iv:tag:ciphertext", kunci 32 byte apa
// adanya, panjang lain SHA-256.
func decrypt36(data, secret string) (string, error) {
	parts := strings.Split(data, ":")
	if len(parts) != 3 {
		return "", errors.New("Invalid encrypted format")
	}
	raw := make([][]byte, 3)
	for i, p := range parts {
		b, err := base64.StdEncoding.DecodeString(p)
		if err != nil {
			// Buffer.from base64 Node longgar; coba
			// varian tanpa padding.
			b, err = base64.RawStdEncoding.DecodeString(
				strings.TrimRight(p, "="))
			if err != nil {
				return "", errors.New("Invalid encrypted format")
			}
		}
		raw[i] = b
	}
	if len(raw[0]) != 12 || len(raw[1]) != 16 {
		return "", errors.New("Invalid encrypted format")
	}
	key := []byte(secret)
	if len(key) == 0 {
		return "", errors.New("Encryption key is empty")
	}
	if len(key) != 32 {
		sum := sha256.Sum256(key)
		key = sum[:]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, raw[0],
		append(append([]byte{}, raw[2]...), raw[1]...), nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func encrypt36(text, secret string, iv []byte) string {
	key := []byte(secret)
	if len(key) != 32 {
		sum := sha256.Sum256(key)
		key = sum[:]
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	sealed := gcm.Seal(nil, iv, []byte(text), nil)
	ct, tag := sealed[:len(sealed)-16], sealed[len(sealed)-16:]
	return base64.StdEncoding.EncodeToString(iv) + ":" +
		base64.StdEncoding.EncodeToString(tag) + ":" +
		base64.StdEncoding.EncodeToString(ct)
}

func (s *Batch36Store) Decrypted36(ctx context.Context, targetID string) (*Decrypted36, error) {
	var keyEnc, passEnc, passwordEnc *string
	var fingerprint string
	err := s.pool.QueryRow(ctx, `SELECT private_key_enc,
		passphrase_enc, password_enc, fingerprint
		FROM ssh_credentials WHERE target_id = $1 LIMIT 1`,
		targetID).Scan(&keyEnc, &passEnc, &passwordEnc, &fingerprint)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	secret, err := s.masterSecret36()
	if err != nil {
		return nil, err
	}
	out := &Decrypted36{Fingerprint: fingerprint}
	for _, f := range []struct {
		enc *string
		dst *string
	}{{keyEnc, &out.PrivateKey}, {passEnc, &out.Passphrase},
		{passwordEnc, &out.Password}} {
		if f.enc != nil && *f.enc != "" {
			plain, err := decrypt36(*f.enc, secret)
			if err != nil {
				return nil, err
			}
			*f.dst = plain
		}
	}
	return out, nil
}

// SSHExec36 menjalankan perintah tetap access-info
// lewat seam (nyata: sshExecReal36).
func (s *Batch36Store) SSHExec36(ctx context.Context, t *Target36,
	c *Decrypted36, host, command string) (string, error) {
	return s.sshExec(ctx, *t, *c, host, command)
}

// --- feature-markers lokal ---

type MarkerQuery36 struct {
	PagePath, Category, UserRole, Status, Search string
	HasPagePath, HasCategory, HasUserRole        bool
	HasStatus, HasSearch                         bool
	Limit, Offset                                int64
}

func (s *Batch36Store) Markers36(ctx context.Context, q MarkerQuery36) (*Obj, error) {
	where := []string{}
	args := []any{}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if q.HasPagePath && q.PagePath != "" {
		add("page_path = $%d", q.PagePath)
	}
	if q.HasCategory && q.Category != "" {
		add("category = $%d", q.Category)
	}
	if q.HasUserRole && q.UserRole != "" {
		add("user_role = $%d", q.UserRole)
	}
	if q.HasStatus && q.Status != "" {
		add("status = $%d", q.Status)
	}
	if q.HasSearch && q.Search != "" {
		// Wildcard %/_ pemanggil tidak di-escape
		// persis legacy.
		pattern := "%" + q.Search + "%"
		args = append(args, pattern)
		n := len(args)
		where = append(where, fmt.Sprintf(
			"(feature_name ILIKE $%d OR notes ILIKE $%d OR element_text ILIKE $%d OR user_email ILIKE $%d)",
			n, n, n, n))
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	args = append(args, q.Limit+1, q.Offset)
	rows, err := s.pool.Query(ctx, `SELECT id::text, user_id,
		user_email, user_role, page_path, page_title,
		element_selector, element_text, feature_name, category,
		frequency, notes, status, developer_notes, created_at,
		updated_at FROM feature_markers`+whereSQL+
		fmt.Sprintf(" ORDER BY created_at DESC LIMIT $%d OFFSET $%d",
			len(args)-1, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := []any{}
	for rows.Next() {
		var id, userID, email, role, pagePath, pageTitle string
		var selector, elementText, featureName, category string
		var frequency, notes, status, devNotes string
		var created, updated time.Time
		if err := rows.Scan(&id, &userID, &email, &role, &pagePath,
			&pageTitle, &selector, &elementText, &featureName,
			&category, &frequency, &notes, &status, &devNotes,
			&created, &updated); err != nil {
			return nil, err
		}
		data = append(data, NewObj().Set("id", id).
			Set("userId", userID).Set("userEmail", email).
			Set("userRole", role).Set("pagePath", pagePath).
			Set("pageTitle", pageTitle).
			Set("elementSelector", selector).
			Set("elementText", elementText).
			Set("featureName", featureName).
			Set("category", category).Set("frequency", frequency).
			Set("notes", notes).Set("status", status).
			Set("developerNotes", devNotes).
			Set("createdAt", iso36(created)).
			Set("updatedAt", iso36(updated)))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	hasMore := int64(len(data)) > q.Limit
	if hasMore {
		data = data[:q.Limit]
	}
	var total, freq, rarely, bug, improve, unreviewed int64
	err = s.pool.QueryRow(ctx, `SELECT COUNT(*),
		COUNT(CASE WHEN category = 'used_frequently' THEN 1 END),
		COUNT(CASE WHEN category = 'rarely_used' THEN 1 END),
		COUNT(CASE WHEN category = 'bug_issue' THEN 1 END),
		COUNT(CASE WHEN category = 'improvement' THEN 1 END),
		COUNT(CASE WHEN status = 'baru' THEN 1 END)
		FROM feature_markers`).Scan(&total, &freq, &rarely, &bug,
		&improve, &unreviewed)
	if err != nil {
		return nil, err
	}
	return NewObj().Set("data", data).
		Set("meta", NewObj().Set("limit", q.Limit).
			Set("offset", q.Offset).Set("hasMore", hasMore)).
		Set("stats", NewObj().Set("total", total).
			Set("frequentlyUsed", freq).Set("rarelyUsed", rarely).
			Set("bugIssues", bug).Set("improvements", improve).
			Set("unreviewed", unreviewed)), nil
}
