package store

// Batch 37 deploy mutasi/SSH/execute/rollback 15
// endpoint-method (sisa 16->1/370). Guard 3 kelas
// persis legacy (koreksi explorer atas pola):
// kelas A 11 gerbang DEPLOY_PAGE_ROLE=local +
// loopback Host lalu system:manage (admin/
// superadmin/developer lolos; api-key ditolak
// datar 7, lolos 4), kelas B 2 sesi peran apa pun
// (backups/rollback-history POST), kelas C 2
// feature-markers monitor-token ATAU system:manage.
// Audit nol 15/15 persis legacy (Q4). Flag Next
// 9 grup explorer app-saja literal "1" (deviasi
// pola 8 grup tercatat): write-session -> markers-
// write -> config-write -> history-write -> ssh-
// credentials-write -> ssh-probe -> ssh-exec ->
// rollback -> execute terakhir paling destruktif.
// Backend tidak membaca flag; rute selalu
// terdaftar (Q3 port 8090 bukti terbatas wajib
// sebelum merge/deploy/flag). Secret backend
// whitelist kosong tidak disalin (SSH_KEY_SECRET/
// DEVICE_SECRET/BETTER_AUTH_SECRET/MONITOR_TOKEN/
// DEPLOY_PAGE_ROLE/NOC_PREBUILT_RELEASE nilai
// efektif sama app, ori beda backup); nilai
// secret/perintah/stdout tidak masuk log handler
// (hanya templat path + kelas error).
//
// Paritas termasuk yang berbahaya: single-flight
// boolean memori + cek DB tak atomik (Q5), cancel
// semu, dry-run SSH + baca DEVICE_SECRET remote,
// backups mock payload dibuang, rollback-history
// DDL + error ditelan, targets default zod
// mereset, ssh/test host bebas TOFU, ssh/exec
// perintah bebas, execute build lokal + sudoers
// NOPASSWD + migrasi + sinkron config + swap +
// restart + auto-rollback. Seam mock SSH/exec/
// build/upload/fetch/filesystem khusus tes lokal.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
)

func randomHex37() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ActorEmail37: email sesi legacy (session.user.
// email) dari tabel user; kosong = "Operator"
// ditangani pemanggil persis `|| "Operator"`.
func (s *Batch36Store) ActorEmail37(ctx context.Context, userID string) string {
	if s.pool == nil || userID == "" {
		return ""
	}
	var email *string
	err := s.pool.QueryRow(ctx,
		`SELECT email FROM "user" WHERE id = $1 LIMIT 1`,
		userID).Scan(&email)
	if err != nil || email == nil {
		return ""
	}
	return *email
}

// --- backups POST (mock/in-memory persis) ---

var backupTables37 = map[string][]string{
	"schema_only": {"schema_migrations"},
	"config_only": {"schema_migrations", "alert_thresholds",
		"routers", "olts"},
	"full": {"schema_migrations", "alert_thresholds", "routers",
		"olts", "audit_log", "customers", "device_test_results",
		"notes"},
}

// jsJSON37: JSON.stringify nilai dari PG (kunci Obj
// urutan kolom, tanpa escape HTML, angka JS).
func jsJSON37(v any) string {
	var b strings.Builder
	writeJSJSON37(&b, v)
	return b.String()
}

func writeJSJSON37(b *strings.Builder, v any) {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case *Obj:
		b.WriteByte('{')
		for i, k := range t.Keys() {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			val, _ := t.Get(k)
			writeJSJSON37(b, val)
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSJSON37(b, item)
		}
		b.WriteByte(']')
	case string:
		raw, _ := json.Marshal(t)
		// JSON.stringify tidak meng-escape <>&.
		s := string(raw)
		s = strings.ReplaceAll(s, "\\u003c", "<")
		s = strings.ReplaceAll(s, "\\u003e", ">")
		s = strings.ReplaceAll(s, "\\u0026", "&")
		b.WriteString(s)
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int64:
		b.WriteString(strconv.FormatInt(t, 10))
	case int32:
		b.WriteString(strconv.FormatInt(int64(t), 10))
	case int:
		b.WriteString(strconv.Itoa(t))
	case float64:
		b.WriteString(strconv.FormatFloat(t, 'g', -1, 64))
	case []byte:
		// jsonb pgx: JSON mentah persis objek JS.
		if json.Valid(t) {
			b.Write(t)
		} else {
			writeJSJSON37(b, string(t))
		}
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			b.WriteString("null")
		} else {
			b.Write(raw)
		}
	}
}

// portableChecksum37: createPortableBackupPackage
// baca SELECT * LIMIT 5000 tabel whitelist hanya
// untuk checksum, payload dibuang; tabel gagal =
// [], pool gagal = payload schema_migrations []
// saja, semua ditelan persis legacy.
func (s *Batch36Store) portableChecksum37(ctx context.Context, pkgType string) (string, time.Time) {
	payload := map[string][]any{}
	tables := backupTables37[pkgType]
	failed := false
	if s.pool == nil {
		failed = true
	} else {
		for _, tbl := range tables {
			rows, err := s.pool.Query(ctx,
				`SELECT * FROM "`+tbl+`" LIMIT 5000`)
			if err != nil {
				payload[tbl] = []any{}
				continue
			}
			fields := rows.FieldDescriptions()
			out := []any{}
			for rows.Next() {
				vals, err := rows.Values()
				if err != nil {
					break
				}
				obj := NewObj()
				for i, f := range fields {
					obj.Set(f.Name, pgJSValue37(vals[i]))
				}
				out = append(out, obj)
			}
			rows.Close()
			if rows.Err() != nil {
				out = []any{}
			}
			payload[tbl] = out
		}
	}
	if failed {
		payload = map[string][]any{"schema_migrations": {}}
	}
	keys := make([]string, 0, len(payload))
	for k := range payload {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sorted := NewObj()
	for _, k := range keys {
		sorted.Set(k, payload[k])
	}
	sum := sha256.Sum256([]byte(jsJSON37(sorted)))
	return hex.EncodeToString(sum[:]), s.now()
}

func pgJSValue37(v any) any {
	switch t := v.(type) {
	case time.Time:
		return iso36(t)
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", t[0:4], t[4:6],
			t[6:8], t[8:10], t[10:16])
	default:
		return v
	}
}

// idDate37/toLocale id-ID persis Node ICU:
// tanggal "21/12/2026", waktu "01.30.00" (zona
// proses; Go memakai zona lokal proses sama).
func idDate37(t time.Time) string {
	return t.Format("02/01/2006")
}
func idTime37(t time.Time) string {
	return t.Format("15.04.05")
}
func base36_37(n int64) string {
	return strconv.FormatInt(n, 36)
}

// CreateBackup37 persis createNewBackupSnapshot:
// type bebas, label bebas, ukuran/nama karangan,
// snapshot in-memory proses yang sama dengan GET
// Batch 36 (satu store, era Go konsisten).
func (s *Batch36Store) CreateBackup37(ctx context.Context,
	typ any, hasType bool, label any, hasLabel bool) *Obj {
	// body.type ?? "full_snapshot": null/absen =
	// default; nilai lain apa adanya (string bebas
	// dari route, tipe lain diteruskan JS).
	typeVal := typ
	if !hasType || typ == nil {
		typeVal = "full_snapshot"
	}
	typeStr, _ := typeVal.(string)
	pkgType := "full"
	if typeStr == "schema_only" {
		pkgType = "schema_only"
	} else if typeStr == "data_only" {
		pkgType = "config_only"
	}
	checksum, created := s.portableChecksum37(ctx, pkgType)
	now := s.now()
	typeLabel := "Pra-Migrasi"
	switch typeStr {
	case "full_snapshot":
		typeLabel = "Snapshot Penuh"
	case "schema_only":
		typeLabel = "Skema DDL Saja"
	case "data_only":
		typeLabel = "Data Saja"
	}
	labelVal := label
	if !hasLabel || label == nil {
		labelVal = fmt.Sprintf("%s (%s)", typeLabel, idTime37(now))
	}
	var size int64 = 43200000
	if typeStr == "schema_only" {
		size = 850000
	} else if typeStr == "data_only" {
		size = 26500000
	}
	snap := NewObj().
		Set("id", "snap-"+base36_37(now.UnixMilli())).
		Set("label", labelVal).
		Set("type", typeVal).
		Set("sizeBytes", size).
		Set("status", "available").
		Set("checksum", "sha256-"+checksum[:16]).
		Set("createdAt", iso36(created)).
		Set("filename", fmt.Sprintf("noc_backup_%s_%d.sql.gz",
			jsString37(typeVal), now.UnixMilli())).
		Set("canRestore", true)
	s.mu.Lock()
	s.backupSnapshots = append([]*Obj{snap}, s.backupSnapshots...)
	s.mu.Unlock()
	return snap
}

func jsString37(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return "null"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if math.IsNaN(t) {
			return "NaN"
		}
		if math.IsInf(t, 1) {
			return "Infinity"
		}
		if math.IsInf(t, -1) {
			return "-Infinity"
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			if item != nil {
				parts[i] = jsString37(item)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// --- rollback-history POST (DDL + in-memory) ---

// RecordRollback37 persis recordMigrationRollback-
// Event: in-memory dulu, DDL+INSERT gagal ditelan,
// event tetap kembali. Field bebas tipe dari route
// diteruskan; INSERT yang gagal tipe ikut ditelan.
func (s *Batch36Store) RecordRollback37(ctx context.Context,
	event *Obj) *Obj {
	now := s.now()
	id := fmt.Sprintf("rb-%d-%s", now.UnixMilli(),
		s.rand37()[:6])
	full := NewObj().Set("id", id)
	for _, k := range event.Keys() {
		v, _ := event.Get(k)
		full.Set(k, v)
	}
	// In-memory untuk GET era Go yang sama.
	getS := func(k string) string {
		v, _ := full.Get(k)
		sv, _ := v.(string)
		return sv
	}
	tables := []string{}
	if v, _ := full.Get("affectedTables"); v != nil {
		if arr, ok := v.([]any); ok {
			for _, item := range arr {
				if sv, ok := item.(string); ok {
					tables = append(tables, sv)
				}
			}
		}
	}
	s.mu.Lock()
	s.rollbackEvents = append([]RollbackEvent36{{
		Obj: full, Status: getS("status"),
		MigrationFile: getS("migrationFile"),
		Reason:        getS("reason"), AffectedTables: tables,
	}}, s.rollbackEvents...)
	s.mu.Unlock()
	if s.pool != nil {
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
		get := func(k string) any { v, _ := full.Get(k); return v }
		// durationMs/revert pecahan: pg driver legacy
		// mengirim apa adanya, PG menolak = ditelan.
		_, _ = s.pool.Exec(ctx, `INSERT INTO "drizzle"."migration_rollback_events"
			(id, migration_file, target_version, reason, remediation_hint, status, affected_tables, duration_ms, actor, executed_at, revert_statements_count)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, pgText37(get("migrationFile")), pgText37(get("targetVersion")),
			pgText37(get("reason")), pgText37(get("remediationHint")),
			pgText37(get("status")),
			pgTextArray37(get("affectedTables")),
			pgInt37(get("durationMs")), pgText37(get("actor")),
			get("executedAt"), pgInt37(get("revertStatementsCount")))
	}
	return full
}

// pgText37 meniru koersi node-pg ke kolom text:
// angka/bool menjadi teks JS, lone surrogate
// (WTF-8 internal) menjadi U+FFFD persis encoding
// UTF-8 driver legacy. Objek/array diteruskan apa
// adanya agar PG menolak dan galat ditelan route.
func pgText37(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return sanitizeWTF8_37(t)
	case float64, bool:
		return jsString37(t)
	default:
		return v
	}
}

func sanitizeWTF8_37(s string) string {
	if !strings.Contains(s, "\xed") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if i+2 < len(s) && s[i] == 0xED &&
			s[i+1] >= 0xA0 && s[i+1] <= 0xBF &&
			s[i+2] >= 0x80 && s[i+2] <= 0xBF {
			b.WriteRune('\uFFFD')
			i += 3
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func pgTextArray37(v any) any {
	arr, ok := v.([]any)
	if !ok {
		return v // tipe salah: PG menolak, ditelan
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		switch item.(type) {
		case string, float64, bool:
			out = append(out, pgText37(item).(string))
		default:
			return v
		}
	}
	return out
}

func pgInt37(v any) any {
	if f, ok := v.(float64); ok {
		if f == float64(int64(f)) {
			return int64(f)
		}
		// Pecahan: node-pg mengirim "1.5", PG menolak
		// kolom integer dan route menelan galatnya.
		// pgx float64 akan memotong diam-diam, jadi
		// kirim teks yang sama agar ditolak PG.
		return jsString37(f)
	}
	return v
}

// --- feature-markers PATCH/DELETE lokal ---

const markerCols37 = `id::text, user_id, user_email, user_role,
	page_path, page_title, element_selector, element_text,
	feature_name, category, frequency, notes, status,
	developer_notes, created_at, updated_at`

func scanMarker37(scan func(...any) error) (*Obj, error) {
	var id, userID, email, role, pagePath, pageTitle string
	var selector, elementText, featureName, category string
	var frequency, notes, status, devNotes string
	var created, updated time.Time
	err := scan(&id, &userID, &email, &role, &pagePath, &pageTitle,
		&selector, &elementText, &featureName, &category,
		&frequency, &notes, &status, &devNotes, &created, &updated)
	if err != nil {
		return nil, err
	}
	return NewObj().Set("id", id).Set("userId", userID).
		Set("userEmail", email).Set("userRole", role).
		Set("pagePath", pagePath).Set("pageTitle", pageTitle).
		Set("elementSelector", selector).
		Set("elementText", elementText).
		Set("featureName", featureName).Set("category", category).
		Set("frequency", frequency).Set("notes", notes).
		Set("status", status).Set("developerNotes", devNotes).
		Set("createdAt", iso36(created)).
		Set("updatedAt", iso36(updated)), nil
}

func (s *Batch36Store) UpdateMarker37(ctx context.Context, id string,
	status *string, notes *string) (*Obj, error) {
	sets := []string{"updated_at = $2"}
	args := []any{id, s.now()}
	if status != nil {
		args = append(args, *status)
		sets = append(sets, fmt.Sprintf("status = $%d", len(args)))
	}
	if notes != nil {
		args = append(args, *notes)
		sets = append(sets,
			fmt.Sprintf("developer_notes = $%d", len(args)))
	}
	obj, err := scanMarker37(s.pool.QueryRow(ctx,
		`UPDATE feature_markers SET `+strings.Join(sets, ", ")+
			` WHERE id = $1 RETURNING `+markerCols37, args...).Scan)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return obj, nil
}

func (s *Batch36Store) DeleteMarker37(ctx context.Context, id string) (bool, error) {
	var deletedID string
	err := s.pool.QueryRow(ctx,
		`DELETE FROM feature_markers WHERE id = $1 RETURNING id::text`,
		id).Scan(&deletedID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// FetchRemoteWrite37: PATCH/DELETE remote feature-
// markers persis legacy tanpa timeout khusus
// (proxy memaksakan batas grup = deviasi Q10);
// implementasi di file host.

// --- targets POST / device-access ---

type SaveTarget37 struct {
	Nama              *string
	Host              string
	Port              int64
	SSHUser           string
	Mode              string
	TailscaleHost     *string
	HasTailscale      bool
	ConnectionReason  *string
	HasReason         bool
	DeviceAccessLevel string
}

func scanTarget37(scan func(...any) error) (*Target36, error) {
	var t Target36
	var nama, mode, level string
	var tailscale, reason, fingerprint *string
	var port int32
	var created, updated time.Time
	err := scan(&t.ID, &nama, &t.Host, &port, &t.SSHUser, &mode,
		&tailscale, &reason, &fingerprint, &level, &created, &updated)
	if err != nil {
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

const targetCols37 = `id::text, nama, host, port, ssh_user, mode,
	tailscale_host, connection_reason, host_key_fingerprint,
	device_access_level, created_at, updated_at`

// SaveTarget37 persis saveDeployTarget + jebakan
// default zod route (port/mode/level yang hilang
// sudah direset validator handler sebelum sini).
func (s *Batch36Store) SaveTarget37(ctx context.Context,
	in SaveTarget37) (*Target36, error) {
	existing, err := s.Target36(ctx)
	if err != nil {
		return nil, err
	}
	trim := fase1.JSTrim
	if existing != nil {
		nama, _ := existing.Obj.Get("nama")
		namaStr, _ := nama.(string)
		if in.Nama != nil && trim(*in.Nama) != "" {
			namaStr = trim(*in.Nama)
		}
		var tailscale, reason any
		if in.HasTailscale {
			if in.TailscaleHost != nil && trim(*in.TailscaleHost) != "" {
				tailscale = trim(*in.TailscaleHost)
			}
		} else {
			tailscale = strPtr36(existing.TailscaleHost)
		}
		if in.HasReason {
			if in.ConnectionReason != nil {
				reason = *in.ConnectionReason
			}
		} else {
			reason, _ = existing.Obj.Get("connectionReason")
		}
		return scanTarget37(s.pool.QueryRow(ctx,
			`UPDATE deploy_targets SET nama=$2, host=$3, port=$4,
			 ssh_user=$5, mode=$6, tailscale_host=$7,
			 connection_reason=$8, device_access_level=$9,
			 updated_at=$10 WHERE id=$1 RETURNING `+targetCols37,
			existing.ID, namaStr, trim(in.Host), in.Port,
			trim(in.SSHUser), in.Mode, tailscale, reason,
			in.DeviceAccessLevel, s.now()).Scan)
	}
	nama := "SERVER NATIVE"
	if in.Nama != nil && trim(*in.Nama) != "" {
		nama = trim(*in.Nama)
	}
	var tailscale, reason any
	if in.TailscaleHost != nil && trim(*in.TailscaleHost) != "" {
		tailscale = trim(*in.TailscaleHost)
	}
	if in.ConnectionReason != nil && *in.ConnectionReason != "" {
		reason = *in.ConnectionReason
	}
	return scanTarget37(s.pool.QueryRow(ctx,
		`INSERT INTO deploy_targets (nama, host, port, ssh_user, mode,
		 tailscale_host, connection_reason, device_access_level)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+targetCols37,
		nama, trim(in.Host), in.Port, trim(in.SSHUser), in.Mode,
		tailscale, reason, in.DeviceAccessLevel).Scan)
}

func (s *Batch36Store) UpdateDeviceAccess37(ctx context.Context,
	targetID, level string) (*Obj, error) {
	t, err := scanTarget37(s.pool.QueryRow(ctx,
		`UPDATE deploy_targets SET device_access_level=$2,
		 updated_at=$3 WHERE id=$1 RETURNING `+targetCols37,
		targetID, level, s.now()).Scan)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return t.Obj, nil
}

// --- history POST cancel / write-guard DELETE ---

// CancelRun37 persis cancelDeployRun: hanya status
// berjalan, hasil tidak diperiksa route, proses
// background tidak dihentikan, activeRunID memori
// dikosongkan bila cocok.
func (s *Batch36Store) CancelRun37(ctx context.Context, runID string) error {
	now := s.now()
	if _, err := s.pool.Exec(ctx,
		`UPDATE deploy_runs SET status='gagal', selesai=$2
		 WHERE id=$1 AND status='berjalan'`, runID, now); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE deploy_steps SET status='gagal',
		 keluaran='Dibatalkan secara manual oleh operator.',
		 selesai=$2 WHERE run_id=$1 AND status='berjalan'`,
		runID, now); err != nil {
		return err
	}
	s.mu.Lock()
	if s.activeRunID == runID {
		s.activeRunID = ""
	}
	s.mu.Unlock()
	return nil
}

// DeleteWriteGuardLogs37: DELETE semua baris tanpa
// where; galat = pesan drizzle legacy persis
// (pola Batch 36 GET, err.message Failed query).
func (s *Batch36Store) DeleteWriteGuardLogs37(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM deploy_write_guard_logs`); err != nil {
		return errors.New("Failed query: delete from \"deploy_write_guard_logs\"\nparams: ")
	}
	return nil
}

// --- ssh credentials POST/DELETE ---

type SaveCredential37 struct {
	AuthType   string
	PrivateKey *string
	Passphrase *string
	Password   *string
}

// SaveCredential37 persis saveSshCredential:
// password menang atas key, fingerprint PASSWORD /
// SHA256 public SSH, AES-256-GCM format legacy,
// upsert per targetId, galat service/DB mentah
// diteruskan route sebagai 422 datar.
func (s *Batch36Store) SaveCredential37(ctx context.Context,
	targetID string, in SaveCredential37) (*Obj, error) {
	secret, err := s.masterSecret36()
	if err != nil {
		return nil, err
	}
	var keyEnc, passEnc, passwordEnc *string
	fingerprint := "PASSWORD"
	password := ""
	if in.Password != nil {
		password = *in.Password
	}
	if in.AuthType == "password" || password != "" {
		clean := fase1.JSTrim(password)
		if clean == "" {
			return nil, errors.New("Password SSH tidak boleh kosong.")
		}
		enc := encrypt36(clean, secret, randomIV37())
		passwordEnc = &enc
	} else {
		cleanKey := ""
		if in.PrivateKey != nil {
			cleanKey = fase1.JSTrim(*in.PrivateKey)
		}
		if !strings.Contains(cleanKey, "PRIVATE KEY") {
			return nil, errors.New(
				"Format kunci privat tidak valid (wajib format OpenSSH atau PEM/RSA).")
		}
		passphrase := ""
		if in.Passphrase != nil {
			passphrase = *in.Passphrase
		}
		fp, err := computeFingerprint37(cleanKey, passphrase)
		if err != nil {
			return nil, err
		}
		fingerprint = fp
		enc := encrypt36(cleanKey, secret, randomIV37())
		keyEnc = &enc
		if fase1.JSTrim(passphrase) != "" {
			penc := encrypt36(fase1.JSTrim(passphrase), secret,
				randomIV37())
			passEnc = &penc
		}
	}
	var existingID string
	err = s.pool.QueryRow(ctx,
		`SELECT id::text FROM ssh_credentials WHERE target_id=$1 LIMIT 1`,
		targetID).Scan(&existingID)
	if err != nil && err.Error() != "no rows in result set" {
		// Pesan drizzle legacy persis untuk semua
		// galat select existing (korpus targetId
		// bukan UUID + tabel hilang, 422 datar).
		return nil, fmt.Errorf("Failed query: select \"id\", \"target_id\", \"private_key_enc\", \"passphrase_enc\", \"password_enc\", \"fingerprint\", \"created_at\", \"rotated_at\" from \"ssh_credentials\" where \"ssh_credentials\".\"target_id\" = $1 limit $2\nparams: %s,1", targetID)
	}
	var id, tid, fp string
	var passphraseEnc, pwEnc *string
	var created time.Time
	var rotated *time.Time
	scan := func(scanFn func(...any) error) error {
		return scanFn(&id, &tid, &fp, &passphraseEnc, &pwEnc,
			&created, &rotated)
	}
	const credCols = `id::text, target_id::text, fingerprint,
		passphrase_enc, password_enc, created_at, rotated_at`
	if existingID != "" {
		err = scan(s.pool.QueryRow(ctx,
			`UPDATE ssh_credentials SET private_key_enc=$2,
			 passphrase_enc=$3, password_enc=$4, fingerprint=$5,
			 rotated_at=$6 WHERE id=$1 RETURNING `+credCols,
			existingID, keyEnc, passEnc, passwordEnc, fingerprint,
			s.now()).Scan)
	} else {
		err = scan(s.pool.QueryRow(ctx,
			`INSERT INTO ssh_credentials (target_id, private_key_enc,
			 passphrase_enc, password_enc, fingerprint)
			 VALUES ($1,$2,$3,$4,$5) RETURNING `+credCols,
			targetID, keyEnc, passEnc, passwordEnc, fingerprint).Scan)
	}
	if err != nil {
		return nil, err
	}
	authType := "key"
	if pwEnc != nil && *pwEnc != "" {
		authType = "password"
	}
	return NewObj().Set("id", id).Set("targetId", tid).
		Set("fingerprint", fp).
		Set("hasPassphrase", passphraseEnc != nil && *passphraseEnc != "").
		Set("authType", authType).Set("createdAt", iso36(created)).
		Set("rotatedAt", isoPtr36(rotated)), nil
}

func randomIV37() []byte {
	iv := make([]byte, 12)
	_, _ = rand.Read(iv)
	return iv
}

func (s *Batch36Store) DeleteCredential37(ctx context.Context,
	targetID string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM ssh_credentials WHERE target_id=$1`, targetID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// --- execute route: reconcile + cek aktif + insert ---

// Reconcile37 persis reconcileStaleDeployRuns:
// run berjalan >30 mnt bukan aktif memori ditandai
// gagal + steps; galat ditelan return 0.
func (s *Batch36Store) Reconcile37(ctx context.Context) int {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, mulai FROM deploy_runs WHERE status='berjalan'`)
	if err != nil {
		return 0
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
		return 0
	}
	s.mu.Lock()
	active := s.activeRunID
	s.mu.Unlock()
	now := s.now()
	count := 0
	for _, r := range running {
		if active == r.id || now.Sub(r.mulai) <= 30*time.Minute {
			continue
		}
		if _, err := s.pool.Exec(ctx,
			`UPDATE deploy_runs SET status='gagal', selesai=$2 WHERE id=$1`,
			r.id, now); err != nil {
			return 0
		}
		if _, err := s.pool.Exec(ctx,
			`UPDATE deploy_steps SET status='gagal',
			 keluaran='Proses deploy terhenti / koneksi terputus (melebihi batas waktu 30 menit).',
			 selesai=$2 WHERE run_id=$1 AND status='berjalan'`,
			r.id, now); err != nil {
			return 0
		}
		count++
	}
	return count
}

// ActiveRun37: cek DB status berjalan limit 1
// (check-then-insert tidak atomik persis legacy Q5).
func (s *Batch36Store) ActiveRun37(ctx context.Context) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx,
		`SELECT id::text FROM deploy_runs WHERE status='berjalan' LIMIT 1`).
		Scan(&id)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return "", nil
		}
		return "", err
	}
	return id, nil
}

func (s *Batch36Store) InsertRun37(ctx context.Context, targetID,
	versi, oleh string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx,
		`INSERT INTO deploy_runs (target_id, versi, jenis, status,
		 dijalankan_oleh) VALUES ($1,$2,'deploy','berjalan',$3)
		 RETURNING id::text`, targetID, versi, oleh).Scan(&id)
	return id, err
}

// MarkRunFailed37: catch route background.
func (s *Batch36Store) MarkRunFailed37(ctx context.Context, runID string) {
	_, _ = s.pool.Exec(ctx,
		`UPDATE deploy_runs SET status='gagal', selesai=$2 WHERE id=$1`,
		runID, s.now())
}
