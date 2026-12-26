package httpapi

// Batch 37 deploy mutasi/SSH/execute/rollback 15
// endpoint-method (sisa 16->1/370). Guard 3 kelas
// persis legacy: A 11 gerbang DEPLOY_PAGE_ROLE=
// local + loopback Host SEBELUM auth lalu system:
// manage (admin/superadmin/developer; api-key
// ditolak datar 7/15, read-write lolos device-
// access/dry-run/ssh-test/write-guard-delete),
// B 2 sesi peran apa pun (backups/rollback-
// history), C 2 feature-markers monitor-token
// ATAU system:manage + asimetri error monitor
// 500 kerangka vs sesi 422 envelope. Audit nol
// 15/15. Flag 9 grup explorer urutan risiko
// menaik, execute terakhir (lihat go-proxy-core).
// 502 proxy tanpa fallback/retry; status sah Go
// diteruskan. Cap body per grup Q11; log hanya
// templat path + kelas error (body kredensial/
// perintah/stdout/token query tidak dilog).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

type Batch37Store interface {
	Env36(key string) string
	Now36() time.Time
	Target36(ctx context.Context) (*store.Target36, error)
	Detect36(t *store.Target36) *store.Obj
	Decrypted36(ctx context.Context, targetID string) (*store.Decrypted36, error)
	ActorEmail37(ctx context.Context, userID string) string
	CreateBackup37(ctx context.Context, typ any, hasType bool, label any, hasLabel bool) *store.Obj
	RecordRollback37(ctx context.Context, event *store.Obj) *store.Obj
	UpdateMarker37(ctx context.Context, id string, status, notes *string) (*store.Obj, error)
	DeleteMarker37(ctx context.Context, id string) (bool, error)
	FetchRemoteWrite37(ctx context.Context, method, rawURL, token string, body []byte) (int, []byte, string)
	SaveTarget37(ctx context.Context, in store.SaveTarget37) (*store.Target36, error)
	UpdateDeviceAccess37(ctx context.Context, targetID, level string) (*store.Obj, error)
	CancelRun37(ctx context.Context, runID string) error
	DeleteWriteGuardLogs37(ctx context.Context) error
	SaveCredential37(ctx context.Context, targetID string, in store.SaveCredential37) (*store.Obj, error)
	DeleteCredential37(ctx context.Context, targetID string) (bool, error)
	TestSSH37(ctx context.Context, t *store.Target36, c *store.Decrypted36, host string) *store.Obj
	ExecSSH37(ctx context.Context, t *store.Target36, c *store.Decrypted36, host, command string, timeout time.Duration, onOutput func(string)) (int, string, string, error)
	DryRun37(ctx context.Context, t *store.Target36, c *store.Decrypted36, host string) (*store.Obj, error)
	Rollback37(ctx context.Context, t *store.Target36, c *store.Decrypted36, targetVersion, userEmail, host string) (bool, string, error)
	Reconcile37(ctx context.Context) int
	ActiveRun37(ctx context.Context) (string, error)
	InsertRun37(ctx context.Context, targetID, versi, oleh string) (string, error)
	MarkRunFailed37(ctx context.Context, runID string)
	AppVersion37() string
	ExecuteRun37(ctx context.Context, t *store.Target36, c *store.Decrypted36, userEmail, host, existingRunID string) (bool, string, string, bool, string, error)
}

type batch37API struct {
	store  Batch37Store
	gate   *batch36API // deployGate + monitorTokenOK36 bersama
	logger *slog.Logger
}

func registerBatch37(mux *http.ServeMux, opts Options) {
	api := &batch37API{store: opts.Batch37,
		gate:   &batch36API{store: batch37GateStore{opts.Batch37}},
		logger: batch2Logger(opts)}
	manage := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermSystemManage})
	session := opts.Guard.RequireSession()
	classA := func(h http.HandlerFunc) http.Handler {
		return api.gate.deployGate(manage(h))
	}
	// Kelas B sesi peran apa pun.
	mux.Handle("POST /api/deploy/backups",
		session(http.HandlerFunc(api.backupsPost)))
	mux.Handle("POST /api/deploy/rollback-history",
		session(http.HandlerFunc(api.rollbackHistoryPost)))
	// Kelas C monitor ATAU manage.
	mux.Handle("PATCH /api/deploy/feature-markers",
		api.markersWrite(manage, http.MethodPatch))
	mux.Handle("DELETE /api/deploy/feature-markers",
		api.markersWrite(manage, http.MethodDelete))
	// Kelas A gerbang + manage.
	mux.Handle("POST /api/deploy/targets", classA(api.targetsPost))
	mux.Handle("POST /api/deploy/device-access",
		classA(api.deviceAccessPost))
	mux.Handle("POST /api/deploy/history", classA(api.historyPost))
	mux.Handle("DELETE /api/deploy/write-guard/logs",
		classA(api.writeGuardDelete))
	mux.Handle("POST /api/deploy/ssh/credentials",
		classA(api.credentialsPost))
	mux.Handle("DELETE /api/deploy/ssh/credentials",
		classA(api.credentialsDelete))
	mux.Handle("POST /api/deploy/ssh/test", classA(api.sshTestPost))
	mux.Handle("POST /api/deploy/dry-run", classA(api.dryRunPost))
	mux.Handle("POST /api/deploy/ssh/exec", classA(api.sshExecPost))
	mux.Handle("POST /api/deploy/rollback", classA(api.rollbackPost))
	mux.Handle("POST /api/deploy/execute", classA(api.executePost))
	// Stub method lain path baru Batch 37 (path
	// campuran sudah stub Batch 36 Allow memuat
	// method ini; pola method-spesifik menang).
	mux.Handle("/api/deploy/device-access", methodNotAllowed("POST"))
	mux.Handle("/api/deploy/dry-run", methodNotAllowed("POST"))
	mux.Handle("/api/deploy/execute", methodNotAllowed("POST"))
	mux.Handle("/api/deploy/rollback", methodNotAllowed("POST"))
	mux.Handle("/api/deploy/ssh/exec", methodNotAllowed("POST"))
	mux.Handle("/api/deploy/ssh/test", methodNotAllowed("POST"))
}

// batch37GateStore: deployGate/monitor hanya butuh
// Env36 dari store Batch 37 yang sama.
type batch37GateStore struct{ s Batch37Store }

func (g batch37GateStore) Env36(k string) string { return g.s.Env36(k) }
func (g batch37GateStore) Now36() time.Time      { return g.s.Now36() }
func (g batch37GateStore) Backups36() []*store.Obj {
	return nil
}
func (g batch37GateStore) RollbackHistory36(context.Context) []store.RollbackEvent36 {
	return nil
}
func (g batch37GateStore) ValidateEnv36() store.EnvValidation36 {
	return store.EnvValidation36{}
}
func (g batch37GateStore) Preflight36() (*store.Obj, store.EnvValidation36) {
	return nil, store.EnvValidation36{}
}
func (g batch37GateStore) HealthChecks36(context.Context) []*store.Obj {
	return nil
}
func (g batch37GateStore) Overview36(context.Context) *store.Obj { return nil }
func (g batch37GateStore) Runs36(context.Context) ([]store.Run36, error) {
	return nil, nil
}
func (g batch37GateStore) RunDetail36(context.Context, string) (*store.Obj, bool, error) {
	return nil, false, nil
}
func (g batch37GateStore) Releases36(context.Context) ([]any, error) {
	return nil, nil
}
func (g batch37GateStore) WriteGuardLogs36(context.Context) ([]any, error) {
	return nil, nil
}
func (g batch37GateStore) Target36(context.Context) (*store.Target36, error) {
	return nil, nil
}
func (g batch37GateStore) Detect36(*store.Target36) *store.Obj { return nil }
func (g batch37GateStore) CredentialMeta36(context.Context, string) (*store.Obj, error) {
	return nil, nil
}
func (g batch37GateStore) Decrypted36(context.Context, string) (*store.Decrypted36, error) {
	return nil, nil
}
func (g batch37GateStore) SSHExec36(context.Context, *store.Target36,
	*store.Decrypted36, string, string) (string, error) {
	return "", nil
}
func (g batch37GateStore) Markers36(context.Context, store.MarkerQuery36) (*store.Obj, error) {
	return nil, nil
}
func (g batch37GateStore) InstallScript36() []byte { return nil }
func (g batch37GateStore) FetchRemote36(context.Context, string, string,
	time.Duration) (int, []byte, string) {
	return 0, nil, ""
}
func (g batch37GateStore) ServerStatus36(context.Context) *store.Obj {
	return nil
}

func (api *batch37API) logErr(template string, err error) {
	api.logger.Error("batch37 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

// ctx37: batas handler longgar di bawah timeout
// proxy grup (dry-run 180, ssh-exec 150, rollback
// 240 dtk); grup cepat 25 dtk pola Batch 36.
func ctx37(r *http.Request, seconds int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(),
		time.Duration(seconds)*time.Second)
}

// body37 membaca body ber-cap; lewat cap 413 datar
// (deviasi Q11), galat baca 400 datar TANPA efek
// (P2-2 Galang: readBody35 warisan meneruskan
// galat baca sebagai body kosong sehingga ssh/test
// + backups tetap berefek). ok=false = respons
// sudah ditulis.
func body37(w http.ResponseWriter, r *http.Request, cap int) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(cap)+1))
	if err != nil {
		writeFlat35(w, http.StatusBadRequest,
			"Body permintaan tidak valid.")
		return nil, false
	}
	if len(raw) > cap {
		writeFlat35(w, http.StatusRequestEntityTooLarge,
			"Body permintaan terlalu besar.")
		return nil, false
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, true
}

// discardBody37: endpoint tanpa-body legacy
// (execute/dry-run) tetap membaca-buang ber-cap
// (P2-3 Galang) supaya cap grup berlaku juga di
// Go langsung, bukan hanya proxy. Isi diabaikan
// persis legacy; lewat cap 413, galat baca 400,
// keduanya tanpa efek.
func discardBody37(w http.ResponseWriter, r *http.Request, cap int) bool {
	_, ok := body37(w, r, cap)
	return ok
}

// jsonOrEmpty37: request.json().catch(()=>({}))
// legacy; body rusak/kosong = objek kosong.
func jsonOrEmpty37(raw []byte) any {
	val, ok := parseJSON37(raw, false)
	if !ok {
		return &jObj{vals: map[string]any{}}
	}
	return val
}

// parseJSON37 persis JSON.parse legacy untuk angka
// meluap (1e999 = Infinity, bukan body rusak) dan,
// bila preserveSurrogate, escape lone surrogate
// dipertahankan sebagai byte WTF-8 agar respons
// in-memory backups/rollback-history sama legacy
// (penulis JSON store meng-escape balik \udXXX;
// parameter DB disanitasi U+FFFD di store persis
// node-pg). Sentinel PUA ganda + hex hanya di
// antara decode dan walk nilai.
func parseJSON37(raw []byte, preserveSurrogate bool) (any, bool) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if preserveSurrogate {
		raw = markLoneSurrogate37(raw)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	val, err := decodeJSONValue37(dec)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	if preserveSurrogate {
		val = restoreSurrogate37(val)
	}
	return val, true
}

func decodeJSONValue37(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := &jObj{vals: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				val, err := decodeJSONValue37(dec)
				if err != nil {
					return nil, err
				}
				if _, ok := obj.vals[key]; !ok {
					obj.keys = append(obj.keys, key)
				}
				obj.vals[key] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := decodeJSONValue37(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("delim tak terduga")
	case json.Number:
		f, err := strconv.ParseFloat(t.String(), 64)
		if err != nil {
			// Luapan eksponen = Infinity JS; underflow = 0.
			if strings.HasPrefix(t.String(), "-") {
				return math.Inf(-1), nil
			}
			return math.Inf(1), nil
		}
		return f, nil
	default:
		return tok, nil
	}
}

const surrogateMark37 = "\ue000\ue001"

func markLoneSurrogate37(raw []byte) []byte {
	var out bytes.Buffer
	inString := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !inString {
			out.WriteByte(c)
			if c == '"' {
				inString = true
			}
			continue
		}
		if c == '"' {
			out.WriteByte(c)
			inString = false
			continue
		}
		if c == '\\' && i+5 < len(raw) && raw[i+1] == 'u' {
			hex := string(raw[i+2 : i+6])
			if code, err := strconv.ParseUint(hex, 16, 32); err == nil &&
				code >= 0xD800 && code <= 0xDFFF {
				paired := false
				if code <= 0xDBFF && i+11 < len(raw) &&
					raw[i+6] == '\\' && raw[i+7] == 'u' {
					if lo, err2 := strconv.ParseUint(
						string(raw[i+8:i+12]), 16, 32); err2 == nil &&
						lo >= 0xDC00 && lo <= 0xDFFF {
						paired = true
					}
				}
				if paired {
					out.Write(raw[i : i+12])
					i += 11
					continue
				}
				out.WriteString("\ue000\ue001")
				out.WriteString(strings.ToLower(hex))
				i += 5
				continue
			}
		}
		if c == '\\' && i+1 < len(raw) {
			// Escape lain (termasuk \) disalin utuh agar
			// urutan \u tidak terbaca escape unicode.
			out.WriteByte(c)
			out.WriteByte(raw[i+1])
			i++
			continue
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}

func restoreSurrogate37(v any) any {
	switch t := v.(type) {
	case string:
		for {
			idx := strings.Index(t, surrogateMark37)
			if idx < 0 || idx+len(surrogateMark37)+4 > len(t) {
				return t
			}
			hex := t[idx+len(surrogateMark37) : idx+len(surrogateMark37)+4]
			code, err := strconv.ParseUint(hex, 16, 32)
			if err != nil || code < 0xD800 || code > 0xDFFF {
				return t
			}
			wtf := string([]byte{0xED,
				byte(0xA0 | ((code >> 6) & 0x3F)),
				byte(0x80 | (code & 0x3F))})
			t = t[:idx] + wtf + t[idx+len(surrogateMark37)+4:]
		}
	case *jObj:
		for _, k := range t.keys {
			t.vals[k] = restoreSurrogate37(t.vals[k])
		}
		return t
	case []any:
		for i := range t {
			t[i] = restoreSurrogate37(t[i])
		}
		return t
	default:
		return v
	}
}

// convertValue37: jObj handler -> Obj store agar
// objek bersarang type/label/event tidak hilang
// saat ditulis JSON (korpus type-objek).
func convertValue37(v any) any {
	switch t := v.(type) {
	case *jObj:
		obj := store.NewObj()
		for _, k := range t.keys {
			obj.Set(k, convertValue37(t.vals[k]))
		}
		return obj
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = convertValue37(t[i])
		}
		return out
	default:
		return v
	}
}

func objField37(body any, key string) (any, bool) {
	obj, ok := body.(*jObj)
	if !ok {
		return nil, false
	}
	return obj.get(key)
}

// jsTruthy37 persis Boolean JS.
func jsTruthy37(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0 && !math.IsNaN(t)
	default:
		return true
	}
}

func jsStringH37(v any) string {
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
				parts[i] = jsStringH37(item)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

func jsLen37(s string) int { return len(utf16.Encode([]rune(s))) }

// zodFormat37: error.format() dari issue datar
// urutan skema (root _errors dulu).
func zodFormat37(issues []zodIssue33) zodFormat {
	out := zodFormat{}
	index := map[string]int{}
	for _, issue := range issues {
		if issue.Field == "" {
			out.root = append(out.root, issue.Message)
			continue
		}
		if i, ok := index[issue.Field]; ok {
			out.fields[i].errors = append(out.fields[i].errors,
				issue.Message)
		} else {
			index[issue.Field] = len(out.fields)
			out.fields = append(out.fields,
				zodFieldErrors{issue.Field, []string{issue.Message}})
		}
	}
	return out
}

func writeValidasi37(w http.ResponseWriter, issues []zodIssue33) {
	writeFlatValidation(w, "Validasi gagal", zodFormat37(issues))
}

// validator field zod non-strict bersama.
type validator37 struct {
	body   any
	obj    *jObj
	issues []zodIssue33
}

func newValidator37(body any) *validator37 {
	v := &validator37{body: body}
	if obj, ok := body.(*jObj); ok {
		v.obj = obj
	} else {
		v.issues = append(v.issues, zodIssue33{"",
			"Invalid input: expected object, received " +
				zodType33(body, true)})
	}
	return v
}

func (v *validator37) str(field string, required bool,
	minLen int, minMsg string) (*string, bool) {
	if v.obj == nil {
		return nil, false
	}
	val, present := v.obj.get(field)
	if !present {
		if required {
			v.issues = append(v.issues, zodIssue33{field,
				"Invalid input: expected string, received undefined"})
		}
		return nil, false
	}
	s, ok := val.(string)
	if !ok {
		v.issues = append(v.issues, zodIssue33{field,
			"Invalid input: expected string, received " +
				zodType33(val, true)})
		return nil, true
	}
	if minLen > 0 && jsLen37(s) < minLen {
		msg := minMsg
		if msg == "" {
			msg = fmt.Sprintf(
				"Too small: expected string to have >=%d characters",
				minLen)
		}
		v.issues = append(v.issues, zodIssue33{field, msg})
		return nil, true
	}
	return &s, true
}

func (v *validator37) strNullable(field string) (*string, bool) {
	if v.obj == nil {
		return nil, false
	}
	val, present := v.obj.get(field)
	if !present {
		return nil, false
	}
	if val == nil {
		return nil, true
	}
	s, ok := val.(string)
	if !ok {
		v.issues = append(v.issues, zodIssue33{field,
			"Invalid input: expected string, received " +
				zodType33(val, true)})
		return nil, true
	}
	return &s, true
}

func (v *validator37) enum(field string, options []string,
	required bool) (*string, bool) {
	if v.obj == nil {
		return nil, false
	}
	val, present := v.obj.get(field)
	if !present {
		if required {
			v.issues = append(v.issues, enumIssue35(field, options))
		}
		return nil, false
	}
	s, ok := val.(string)
	if ok {
		for _, o := range options {
			if s == o {
				return &s, true
			}
		}
	}
	v.issues = append(v.issues, enumIssue35(field, options))
	return nil, true
}

func (v *validator37) intNum(field string, required bool,
	min, max *float64) (*int64, bool) {
	if v.obj == nil {
		return nil, false
	}
	val, present := v.obj.get(field)
	if !present {
		if required {
			v.issues = append(v.issues, zodIssue33{field,
				"Invalid input: expected number, received undefined"})
		}
		return nil, false
	}
	n, ok := val.(float64)
	if !ok {
		v.issues = append(v.issues, zodIssue33{field,
			"Invalid input: expected number, received " +
				zodType33(val, true)})
		return nil, true
	}
	if math.IsInf(n, 0) {
		label := "Infinity"
		if math.IsInf(n, -1) {
			label = "-Infinity"
		}
		v.issues = append(v.issues, zodIssue33{field,
			"Invalid input: expected number, received " + label})
		return nil, true
	}
	if math.IsNaN(n) || n != math.Trunc(n) {
		v.issues = append(v.issues, zodIssue33{field,
			"Invalid input: expected int, received number"})
		return nil, true
	}
	if min != nil && n < *min {
		v.issues = append(v.issues, zodIssue33{field,
			"Too small: expected number to be >=" +
				strconv.FormatFloat(*min, 'f', -1, 64)})
		return nil, true
	}
	if max != nil && n > *max {
		v.issues = append(v.issues, zodIssue33{field,
			"Too big: expected number to be <=" +
				strconv.FormatFloat(*max, 'f', -1, 64)})
		return nil, true
	}
	out := int64(n)
	return &out, true
}

func f64p37(v float64) *float64 { return &v }

// apiKeyDitolak37: penolakan datar sesudah
// permission persis pesan per endpoint.
func apiKeyDitolak37(w http.ResponseWriter, r *http.Request,
	message string) bool {
	actor, ok := ActorFromContext(r.Context())
	if ok && actor.IsAPIKey() {
		flatError36(w, http.StatusForbidden, message)
		return true
	}
	return false
}

func (api *batch37API) targetAtau400(w http.ResponseWriter,
	ctx context.Context, template, message string) *store.Target36 {
	target, err := api.store.Target36(ctx)
	if err != nil {
		api.logErr(template, err)
		write500_36(w)
		return nil
	}
	if target == nil {
		flatError36(w, http.StatusBadRequest, message)
		return nil
	}
	return target
}

func (api *batch37API) credentialAtau400(w http.ResponseWriter,
	ctx context.Context, template, targetID, message string) *store.Decrypted36 {
	credential, err := api.store.Decrypted36(ctx, targetID)
	if err != nil {
		api.logErr(template, err)
		write500_36(w)
		return nil
	}
	if credential == nil {
		flatError36(w, http.StatusBadRequest, message)
		return nil
	}
	return credential
}

func resolvedHost37(detection *store.Obj, fallback string) string {
	if detection != nil {
		if v, ok := detection.Get("resolvedHost"); ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return fallback
}

// --- kelas B ---

func (api *batch37API) backupsPost(w http.ResponseWriter, r *http.Request) {
	raw, ok := body37(w, r, 64*1024)
	if !ok {
		return
	}
	body, parsed := parseJSON37(raw, true)
	if !parsed {
		body = &jObj{vals: map[string]any{}}
	}
	typ, hasType := objField37(body, "type")
	label, hasLabel := objField37(body, "label")
	typ, label = convertValue37(typ), convertValue37(label)
	// body bukan objek: body.type JS melempar untuk
	// null, undefined untuk primitif lain.
	if body == nil {
		write500_36(w)
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	snap := api.store.CreateBackup37(ctx, typ, hasType, label, hasLabel)
	labelVal, _ := snap.Get("label")
	writeFase1JSON(w, http.StatusCreated, store.NewObj().
		Set("data", snap).
		// Template JS legacy tanpa escape %q Go
		// (label lone surrogate/kutip apa adanya).
		Set("message", "Snapshot cadangan \""+
			jsStringH37(labelVal)+"\" berhasil dibuat."))
}

func (api *batch37API) rollbackHistoryPost(w http.ResponseWriter,
	r *http.Request) {
	raw, ok := body37(w, r, 64*1024)
	if !ok {
		return
	}
	body, parsed := parseJSON37(raw, true)
	if !parsed {
		flatError36(w, http.StatusBadRequest, "Payload JSON tidak valid")
		return
	}
	if body == nil {
		write500_36(w) // body.migrationFile null melempar
		return
	}
	migrationFile, _ := objField37(body, "migrationFile")
	reason, _ := objField37(body, "reason")
	if !jsTruthy37(migrationFile) || !jsTruthy37(reason) {
		flatError36(w, http.StatusUnprocessableEntity,
			"migrationFile dan reason wajib diisi")
		return
	}
	get := func(key string, def any) any {
		v, present := objField37(body, key)
		if !present || v == nil {
			return def
		}
		return convertValue37(v)
	}
	event := store.NewObj().
		Set("migrationFile", convertValue37(migrationFile)).
		Set("targetVersion", get("targetVersion", "versi_stabil_sebelumnya")).
		Set("reason", convertValue37(reason)).
		Set("remediationHint", get("remediationHint",
			"Periksa kembali berkas migrasi SQL dan integritas skema database.")).
		Set("status", get("status", "success")).
		Set("affectedTables", get("affectedTables",
			[]any{"database_schema"})).
		Set("durationMs", get("durationMs", float64(150))).
		Set("actor", get("actor", "system_safeguard")).
		Set("executedAt", fase1.FormatISOms(api.store.Now36())).
		Set("revertStatementsCount", get("revertStatementsCount", float64(1)))
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	recorded := api.store.RecordRollback37(ctx, event)
	fileVal, _ := recorded.Get("migrationFile")
	writeFase1JSON(w, http.StatusCreated, store.NewObj().
		Set("data", recorded).
		Set("message", fmt.Sprintf(
			"Kejadian rollback untuk %s berhasil dicatat.",
			jsStringH37(fileVal))))
}

// --- kelas C feature-markers write ---

func (api *batch37API) markersWrite(
	manage func(http.Handler) http.Handler, method string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api.gate.monitorTokenOK36(r) {
			api.markersWriteLocal(w, r, method, true)
			return
		}
		manage(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api.markersWriteSession(w, r, method)
		})).ServeHTTP(w, r)
	})
}

// markerInput37: id + zod strict update; issues
// kosong = sah. Urutan legacy: id absen 400 datar
// dulu, UUID parse, body parse.
func markerInput37(w http.ResponseWriter, r *http.Request,
	method string, monitor bool) (string, *string, *string, bool) {
	q := queryFirst36(r)
	id := q["id"]
	if id == "" {
		if monitor {
			// M1 Dewi: 400 monitor legacy tanpa CORS
			// (CORS hanya sukses).
			writeJSON36(w, http.StatusBadRequest, store.NewObj().
				Set("error", "Parameter id wajib diisi."))
		} else {
			flatError36(w, http.StatusBadRequest,
				"Parameter id wajib diisi.")
		}
		return "", nil, nil, false
	}
	var issues []zodIssue33
	if !fase1.ValidZodUUID(id) {
		issues = append(issues, zodIssue33{"",
			"ID tanda fitur tidak valid"})
	}
	var status, notes *string
	if method == http.MethodPatch {
		raw, ok := body37(w, r, 64*1024)
		if !ok {
			return "", nil, nil, false
		}
		body := jsonOrEmpty37(raw)
		v := newValidator37(body)
		status, _ = v.enum("status",
			[]string{"baru", "ditinjau", "dikerjakan", "selesai"}, false)
		if v.obj != nil {
			if val, present := v.obj.get("developerNotes"); present {
				if s, ok := val.(string); ok {
					if jsLen37(s) > 10000 {
						v.issues = append(v.issues, zodIssue33{
							"developerNotes",
							"Too big: expected string to have <=10000 characters"})
					} else {
						notes = &s
					}
				} else {
					v.issues = append(v.issues, zodIssue33{
						"developerNotes",
						"Invalid input: expected string, received " +
							zodType33(val, true)})
				}
			}
			unknown := []string{}
			for _, k := range v.obj.keys {
				if k != "status" && k != "developerNotes" {
					unknown = append(unknown, k)
				}
			}
			if len(unknown) > 0 {
				quoted := make([]string, len(unknown))
				for i, k := range unknown {
					quoted[i] = strconv.Quote(k)
				}
				label := "Unrecognized key: "
				if len(unknown) > 1 {
					label = "Unrecognized keys: "
				}
				v.issues = append(v.issues, zodIssue33{"",
					label + strings.Join(quoted, ", ")})
			}
			_, hasStatus := v.obj.get("status")
			_, hasNotes := v.obj.get("developerNotes")
			if !hasStatus && !hasNotes {
				v.issues = append(v.issues, zodIssue33{"",
					"Sertakan status atau catatan developer untuk memperbarui tanda."})
			}
		}
		issues = append(issues, v.issues...)
	}
	if len(issues) > 0 {
		if monitor {
			// ZodError tak tertangkap: 500 kerangka,
			// tanpa envelope/no-store/CORS persis.
			// 500 kerangka Next legacy: body kosong,
			// tanpa content-type (korpus monitor).
			w.Header().Del("Cache-Control")
			w.WriteHeader(http.StatusInternalServerError)
		} else {
			writeZod33(w, issues)
		}
		return "", nil, nil, false
	}
	return id, status, notes, true
}

func (api *batch37API) markersWriteLocal(w http.ResponseWriter,
	r *http.Request, method string, monitor bool) {
	id, status, notes, ok := markerInput37(w, r, method, monitor)
	if !ok {
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	fail := func(err error) {
		api.logErr("/api/deploy/feature-markers", err)
		if monitor {
			// 500 kerangka Next legacy: body kosong,
			// tanpa content-type (korpus monitor).
			w.Header().Del("Cache-Control")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		write500_36(w)
	}
	notFound := func() {
		if monitor {
			// M1 Dewi: 404 monitor legacy tanpa CORS.
			writeJSON36(w, http.StatusNotFound, store.NewObj().
				Set("error", "Tanda fitur tidak ditemukan."))
			return
		}
		flatError36(w, http.StatusNotFound,
			"Tanda fitur tidak ditemukan.")
	}
	if method == http.MethodPatch {
		updated, err := api.store.UpdateMarker37(ctx, id, status, notes)
		if err != nil {
			fail(err)
			return
		}
		if updated == nil {
			notFound()
			return
		}
		if monitor {
			writeCORS36(w, "GET, PATCH, DELETE, OPTIONS")
			writeJSON36(w, http.StatusOK,
				store.NewObj().Set("data", updated))
			return
		}
		data36(w, http.StatusOK, updated)
		return
	}
	deleted, err := api.store.DeleteMarker37(ctx, id)
	if err != nil {
		fail(err)
		return
	}
	if !deleted {
		notFound()
		return
	}
	if monitor {
		writeCORS36(w, "GET, PATCH, DELETE, OPTIONS")
		writeJSON36(w, http.StatusOK,
			store.NewObj().Set("success", true))
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("success", true).
		Set("message", "Tanda fitur berhasil dihapus."))
}

func (api *batch37API) markersWriteSession(w http.ResponseWriter,
	r *http.Request, method string) {
	q := queryFirst36(r)
	targetURL := q["url"]
	if targetURL == "" {
		api.markersWriteLocal(w, r, method, false)
		return
	}
	// Remote jalur sesi: validasi id/UUID/body dulu
	// persis legacy, baru fetch tanpa timeout khusus.
	id, status, notes, ok := markerInput37(w, r, method, false)
	if !ok {
		return
	}
	cleanURL := strings.TrimRight(targetURL, "/") +
		"/api/deploy/feature-markers?id=" + url.QueryEscape(id)
	var body []byte
	if method == http.MethodPatch {
		input := store.NewObj()
		if status != nil {
			input.Set("status", *status)
		}
		if notes != nil {
			input.Set("developerNotes", *notes)
		}
		body, _ = json.Marshal(input)
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	statusCode, raw, jsErr := api.store.FetchRemoteWrite37(ctx, method,
		cleanURL, q["token"], body)
	if jsErr != "" {
		// fetch melempar: 500 envelope wrapper.
		api.logErr("/api/deploy/feature-markers",
			fmt.Errorf("fetch remote gagal"))
		write500_36(w)
		return
	}
	if statusCode < 200 || statusCode >= 300 {
		msg, found := remoteError36(raw)
		if !found {
			msg = fmt.Sprintf("Proxy gagal: HTTP %d", statusCode)
		}
		writeFase1JSON(w, statusCode,
			store.NewObj().Set("error", msg))
		return
	}
	if method == http.MethodDelete {
		writeFase1JSON(w, http.StatusOK,
			store.NewObj().Set("success", true))
		return
	}
	var parsed any
	if json.Unmarshal(raw, &parsed) != nil {
		write500_36(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// --- kelas A konfigurasi ---

func (api *batch37API) targetsPost(w http.ResponseWriter, r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk mengubah target deploy.") {
		return
	}
	raw, ok := body37(w, r, 64*1024)
	if !ok {
		return
	}
	v := newValidator37(jsonOrEmpty37(raw))
	nama, _ := v.str("nama", false, 0, "")
	host, _ := v.str("host", true, 1, "Host wajib diisi")
	port, hasPort := v.intNum("port", false, f64p37(1), f64p37(65535))
	sshUser, _ := v.str("sshUser", true, 1, "User SSH wajib diisi")
	mode, hasMode := v.enum("mode",
		[]string{"lan", "tailscale", "tunnel"}, false)
	tailscale, hasTailscale := v.strNullable("tailscaleHost")
	reason, hasReason := v.strNullable("connectionReason")
	level, hasLevel := v.enum("deviceAccessLevel",
		[]string{"simulator", "baca-saja", "penuh"}, false)
	if len(v.issues) > 0 {
		writeValidasi37(w, v.issues)
		return
	}
	// Default zod mereset nilai tersimpan (jebakan).
	in := store.SaveTarget37{
		Nama: nama, Host: *host, Port: 22, SSHUser: *sshUser,
		Mode: "lan", TailscaleHost: tailscale,
		HasTailscale: hasTailscale, ConnectionReason: reason,
		HasReason: hasReason, DeviceAccessLevel: "simulator",
	}
	if hasPort && port != nil {
		in.Port = *port
	}
	if hasMode && mode != nil {
		in.Mode = *mode
	}
	if hasLevel && level != nil {
		in.DeviceAccessLevel = *level
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	saved, err := api.store.SaveTarget37(ctx, in)
	if err != nil {
		api.logErr("/api/deploy/targets", err)
		write500_36(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", true).
		Set("data", store.NewObj().
			Set("target", saved.Obj).
			Set("detection", api.store.Detect36(saved))))
}

func (api *batch37API) deviceAccessPost(w http.ResponseWriter,
	r *http.Request) {
	raw, ok := body37(w, r, 64*1024)
	if !ok {
		return
	}
	v := newValidator37(jsonOrEmpty37(raw))
	level, _ := v.enum("level",
		[]string{"simulator", "baca-saja", "penuh"}, true)
	if len(v.issues) > 0 {
		flatError36(w, http.StatusBadRequest,
			"Tingkat akses tidak valid (pilih simulator, baca-saja, atau penuh).")
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	target := api.targetAtau400(w, ctx, "/api/deploy/device-access",
		"Target SERVER NATIVE belum dikonfigurasi.")
	if target == nil {
		return
	}
	updated, err := api.store.UpdateDeviceAccess37(ctx, target.ID, *level)
	if err != nil {
		api.logErr("/api/deploy/device-access", err)
		write500_36(w)
		return
	}
	var data any
	if updated != nil {
		data = updated
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", true).Set("data", data).
		Set("message", "Tingkat akses perangkat berhasil diubah ke: "+*level))
}

func (api *batch37API) historyPost(w http.ResponseWriter, r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk operasi deploy.") {
		return
	}
	raw, ok := body37(w, r, 64*1024)
	if !ok {
		return
	}
	body := jsonOrEmpty37(raw)
	runIDVal, _ := objField37(body, "runId")
	runID, isStr := runIDVal.(string)
	if body == nil {
		write500_36(w)
		return
	}
	if !isStr || runID == "" {
		flatError36(w, http.StatusBadRequest, "runId wajib diisi")
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	if err := api.store.CancelRun37(ctx, runID); err != nil {
		api.logErr("/api/deploy/history", err)
		write500_36(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", true).
		Set("message", "Deploy run berhasil ditandai gagal / dihentikan."))
}

func (api *batch37API) writeGuardDelete(w http.ResponseWriter,
	r *http.Request) {
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	if err := api.store.DeleteWriteGuardLogs37(ctx); err != nil {
		writeFase1JSON(w, http.StatusInternalServerError, store.NewObj().
			Set("success", false).Set("error", err.Error()))
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("success", true).
		Set("message", "Log berhasil dibersihkan"))
}

// --- kelas A kredensial ---

func (api *batch37API) credentialsPost(w http.ResponseWriter,
	r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk menyimpan kunci SSH.") {
		return
	}
	raw, ok := body37(w, r, 256*1024)
	if !ok {
		return
	}
	body := jsonOrEmpty37(raw)
	v := newValidator37(body)
	targetID, _ := v.str("targetId", false, 0, "")
	authType, _ := v.enum("authType", []string{"key", "password"}, false)
	privateKey, _ := v.str("privateKey", false, 0, "")
	passphrase, _ := v.strNullable("passphrase")
	password, _ := v.str("password", false, 0, "")
	// refine sesudah field persis zod.
	if v.obj != nil {
		authVal, _ := v.obj.get("authType")
		pwVal, _ := v.obj.get("password")
		keyVal, _ := v.obj.get("privateKey")
		pwStr, _ := pwVal.(string)
		keyStr, _ := keyVal.(string)
		var valid bool
		if authVal == "password" || (jsTruthy37(pwVal) && !jsTruthy37(keyVal)) {
			valid = fase1.JSTrim(pwStr) != ""
		} else {
			valid = jsLen37(fase1.JSTrim(keyStr)) >= 20
		}
		if !valid {
			v.issues = append(v.issues, zodIssue33{"",
				"Wajib mengisi Password SSH atau Kunci Privat SSH (minimal 20 karakter)."})
		}
	}
	if len(v.issues) > 0 {
		writeValidasi37(w, v.issues)
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	resolvedTarget := ""
	if targetID != nil {
		resolvedTarget = *targetID
	}
	if resolvedTarget == "" {
		target := api.targetAtau400(w, ctx,
			"/api/deploy/ssh/credentials",
			"Target SERVER NATIVE belum dikonfigurasi. Simpan target terlebih dahulu.")
		if target == nil {
			return
		}
		resolvedTarget = target.ID
	}
	resolvedAuth := "key"
	if authType != nil {
		resolvedAuth = *authType
	} else if password != nil && *password != "" {
		resolvedAuth = "password"
	}
	meta, err := api.store.SaveCredential37(ctx, resolvedTarget,
		store.SaveCredential37{AuthType: resolvedAuth,
			PrivateKey: privateKey, Passphrase: passphrase,
			Password: password})
	if err != nil {
		flatError36(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", true).Set("data", meta).
		Set("message",
			"Kunci privat SSH berhasil disimpan dalam bentuk terenkripsi AES-256-GCM."))
}

func (api *batch37API) credentialsDelete(w http.ResponseWriter,
	r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk menghapus kunci SSH.") {
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	target, err := api.store.Target36(ctx)
	if err != nil {
		api.logErr("/api/deploy/ssh/credentials", err)
		write500_36(w)
		return
	}
	if target == nil {
		flatError36(w, http.StatusNotFound, "Target tidak ditemukan")
		return
	}
	deleted, err := api.store.DeleteCredential37(ctx, target.ID)
	if err != nil {
		api.logErr("/api/deploy/ssh/credentials", err)
		write500_36(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", true).Set("deleted", deleted))
}

// --- kelas A SSH keluar ---

func (api *batch37API) sshTestPost(w http.ResponseWriter, r *http.Request) {
	raw, ok := body37(w, r, 256*1024)
	if !ok {
		return
	}
	body := jsonOrEmpty37(raw)
	v := newValidator37(body)
	hostIn, _ := v.str("host", false, 0, "")
	portIn, _ := v.intNum("port", false, nil, nil)
	userIn, _ := v.str("sshUser", false, 0, "")
	modeIn, _ := v.enum("mode",
		[]string{"lan", "tailscale", "tunnel"}, false)
	tailscaleIn, hasTailscale := v.strNullable("tailscaleHost")
	keyIn, _ := v.str("privateKey", false, 0, "")
	passphraseIn, _ := v.str("passphrase", false, 0, "")
	passwordIn, _ := v.str("password", false, 0, "")
	parsedOK := len(v.issues) == 0
	if !parsedOK {
		// Hasil parse gagal diabaikan persis legacy.
		hostIn, portIn, userIn, modeIn = nil, nil, nil, nil
		tailscaleIn, hasTailscale = nil, false
		keyIn, passphraseIn, passwordIn = nil, nil, nil
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	saved, err := api.store.Target36(ctx)
	if err != nil {
		api.logErr("/api/deploy/ssh/test", err)
		write500_36(w)
		return
	}
	host, sshUser, mode := "", "", "lan"
	port := int64(22)
	var tailscale *string
	if saved != nil {
		host, sshUser, mode = saved.Host, saved.SSHUser, saved.Mode
		port = int64(saved.Port)
		tailscale = saved.TailscaleHost
	}
	if hostIn != nil && *hostIn != "" {
		host = *hostIn
	}
	if portIn != nil && *portIn != 0 {
		port = *portIn
	}
	if userIn != nil && *userIn != "" {
		sshUser = *userIn
	}
	if modeIn != nil && *modeIn != "" {
		mode = *modeIn
	}
	if hasTailscale {
		tailscale = tailscaleIn
	}
	if host == "" || sshUser == "" {
		flatError36(w, http.StatusBadRequest,
			"Host dan user SSH belum dikonfigurasi.")
		return
	}
	credential := &store.Decrypted36{}
	if keyIn != nil {
		credential.PrivateKey = *keyIn
	}
	if passphraseIn != nil {
		credential.Passphrase = *passphraseIn
	}
	if passwordIn != nil {
		credential.Password = *passwordIn
	}
	if credential.PrivateKey == "" && credential.Password == "" &&
		saved != nil {
		savedCred, err := api.store.Decrypted36(ctx, saved.ID)
		if err != nil {
			api.logErr("/api/deploy/ssh/test", err)
			write500_36(w)
			return
		}
		if savedCred != nil {
			credential.PrivateKey = savedCred.PrivateKey
			if credential.Passphrase == "" {
				credential.Passphrase = savedCred.Passphrase
			}
			credential.Password = savedCred.Password
		}
	}
	if credential.PrivateKey == "" && credential.Password == "" {
		flatError36(w, http.StatusBadRequest,
			"Kredensial SSH (Password atau Kunci Privat) belum disimpan atau dimasukkan.")
		return
	}
	// Target rakitan tanpa hostKeyFingerprint (TOFU).
	targetObj := &store.Target36{Host: host, Port: int(port),
		SSHUser: sshUser, Mode: mode, TailscaleHost: tailscale}
	detection := api.store.Detect36(targetObj)
	resolved := resolvedHost37(detection, host)
	testResult := api.store.TestSSH37(ctx, targetObj, credential, resolved)
	success, _ := testResult.Get("success")
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", success == true).
		Set("data", store.NewObj().
			Set("testResult", testResult).
			Set("detection", detection)))
}

func (api *batch37API) dryRunPost(w http.ResponseWriter, r *http.Request) {
	// Body diabaikan legacy, dibaca-buang ber-cap
	// grup probe 256 KiB (P2-3 Galang).
	if !discardBody37(w, r, 256*1024) {
		return
	}
	ctx, cancel := ctx37(r, 170)
	defer cancel()
	target := api.targetAtau400(w, ctx, "/api/deploy/dry-run",
		"Target SERVER NATIVE belum dikonfigurasi.")
	if target == nil {
		return
	}
	credential := api.credentialAtau400(w, ctx, "/api/deploy/dry-run",
		target.ID, "Kunci privat SSH belum dikonfigurasi untuk target ini.")
	if credential == nil {
		return
	}
	detection := api.store.Detect36(target)
	result, err := api.store.DryRun37(ctx, target, credential,
		resolvedHost37(detection, target.Host))
	if err != nil {
		api.logErr("/api/deploy/dry-run", err)
		write500_36(w)
		return
	}
	result.Set("detection", detection)
	data36(w, http.StatusOK, result)
}

func (api *batch37API) sshExecPost(w http.ResponseWriter, r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk eksekusi perintah SSH.") {
		return
	}
	raw, ok := body37(w, r, 64*1024)
	if !ok {
		return
	}
	v := newValidator37(jsonOrEmpty37(raw))
	command, _ := v.str("command", true, 1, "Perintah tidak boleh kosong")
	timeoutMs, hasTimeout := v.intNum("timeoutMs", false,
		f64p37(1000), f64p37(120000))
	if len(v.issues) > 0 {
		writeValidasi37(w, v.issues)
		return
	}
	timeout := int64(30000)
	if hasTimeout && timeoutMs != nil {
		timeout = *timeoutMs
	}
	ctx, cancel := ctx37(r, 140)
	defer cancel()
	target := api.targetAtau400(w, ctx, "/api/deploy/ssh/exec",
		"Target SERVER NATIVE belum dikonfigurasi. Simpan target terlebih dahulu.")
	if target == nil {
		return
	}
	credential := api.credentialAtau400(w, ctx, "/api/deploy/ssh/exec",
		target.ID, "Kredensial SSH belum disimpan untuk target ini.")
	if credential == nil {
		return
	}
	detection := api.store.Detect36(target)
	host := resolvedHost37(detection, target.Host)
	code, stdout, stderr, err := api.store.ExecSSH37(ctx, target,
		credential, host, *command,
		time.Duration(timeout)*time.Millisecond, nil)
	if err != nil {
		writeFase1JSON(w, http.StatusInternalServerError, store.NewObj().
			Set("ok", false).
			Set("error", "Gagal mengeksekusi perintah di server: "+err.Error()))
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", code == 0).
		Set("data", store.NewObj().
			Set("code", int64(code)).Set("stdout", stdout).
			Set("stderr", stderr).Set("host", host).
			Set("user", target.SSHUser)))
}

// --- kelas A destruktif ---

func (api *batch37API) actorEmail37(ctx context.Context,
	r *http.Request) string {
	actor, ok := ActorFromContext(r.Context())
	if !ok {
		return "Operator"
	}
	if email := api.store.ActorEmail37(ctx, actor.UserID); email != "" {
		return email
	}
	return "Operator"
}

func (api *batch37API) rollbackPost(w http.ResponseWriter, r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk operasi rollback.") {
		return
	}
	raw, ok := body37(w, r, 16*1024)
	if !ok {
		return
	}
	body := jsonOrEmpty37(raw)
	v := newValidator37(body)
	targetVersion, _ := v.str("targetVersion", true, 1,
		"Versi target rollback wajib diisi")
	// confirm literal true.
	confirmOK := false
	if v.obj != nil {
		if val, present := v.obj.get("confirm"); present && val == true {
			confirmOK = true
		}
	}
	if !confirmOK && v.obj != nil {
		v.issues = append(v.issues, zodIssue33{"confirm",
			"Konfirmasi eksplisit wajib disetujui (confirm: true)."})
	}
	if len(v.issues) > 0 {
		writeFlatValidation(w,
			"Permintaan rollback tidak valid atau belum dikonfirmasi.",
			zodFormat37(v.issues))
		return
	}
	ctx, cancel := ctx37(r, 230)
	defer cancel()
	target := api.targetAtau400(w, ctx, "/api/deploy/rollback",
		"Target SERVER NATIVE belum dikonfigurasi.")
	if target == nil {
		return
	}
	credential := api.credentialAtau400(w, ctx, "/api/deploy/rollback",
		target.ID, "Kunci privat SSH belum dikonfigurasi untuk target ini.")
	if credential == nil {
		return
	}
	detection := api.store.Detect36(target)
	success, message, err := api.store.Rollback37(ctx, target, credential,
		*targetVersion, api.actorEmail37(ctx, r),
		resolvedHost37(detection, target.Host))
	if err != nil {
		api.logErr("/api/deploy/rollback", err)
		write500_36(w)
		return
	}
	status := http.StatusOK
	if !success {
		status = http.StatusInternalServerError
	}
	writeFase1JSON(w, status, store.NewObj().
		Set("ok", success).Set("message", message))
}

func (api *batch37API) executePost(w http.ResponseWriter, r *http.Request) {
	if apiKeyDitolak37(w, r,
		"API Key tidak diizinkan untuk operasi deploy.") {
		return
	}
	// Body diabaikan legacy, dibaca-buang ber-cap
	// grup execute 16 KiB (P2-3 Galang).
	if !discardBody37(w, r, 16*1024) {
		return
	}
	ctx, cancel := ctx37(r, 25)
	defer cancel()
	target := api.targetAtau400(w, ctx, "/api/deploy/execute",
		"Target SERVER NATIVE belum dikonfigurasi.")
	if target == nil {
		return
	}
	credential := api.credentialAtau400(w, ctx, "/api/deploy/execute",
		target.ID, "Kunci privat SSH belum dikonfigurasi untuk target ini.")
	if credential == nil {
		return
	}
	api.store.Reconcile37(ctx)
	activeID, err := api.store.ActiveRun37(ctx)
	if err != nil {
		api.logErr("/api/deploy/execute", err)
		write500_36(w)
		return
	}
	if activeID != "" {
		writeFase1JSON(w, http.StatusConflict, store.NewObj().
			Set("error",
				"Ada proses deploy lain yang sedang berjalan. Tunggu hingga selesai.").
			Set("runId", activeID))
		return
	}
	detection := api.store.Detect36(target)
	host := resolvedHost37(detection, target.Host)
	version := api.store.AppVersion37()
	email := api.actorEmail37(ctx, r)
	runID, err := api.store.InsertRun37(ctx, target.ID, version, email)
	if err != nil {
		api.logErr("/api/deploy/execute", err)
		write500_36(w)
		return
	}
	// Background tanpa memblokir 202; konteks
	// terpisah agar proxy timeout/putus tidak
	// membatalkan di tengah langkah (Q10).
	go func() {
		// B1 Galang: background ber-deadline eksplisit
		// (runner 30 mnt di store, jendela handler
		// 35 mnt) supaya build menggantung tidak
		// memegang single-flight selamanya.
		bgCtx, bgCancel := context.WithTimeout(
			context.Background(), 35*time.Minute)
		defer bgCancel()
		_, _, _, _, _, err := api.store.ExecuteRun37(bgCtx, target,
			credential, email, host, runID)
		if err != nil {
			api.logErr("/api/deploy/execute", err)
			markCtx, markCancel := context.WithTimeout(
				context.Background(), 30*time.Second)
			api.store.MarkRunFailed37(markCtx, runID)
			markCancel()
		}
	}()
	writeFase1JSON(w, http.StatusAccepted, store.NewObj().
		Set("ok", true).
		Set("data", store.NewObj().
			Set("runId", runID).Set("version", version).
			Set("message",
				"Proses deploy dimulai. Progres tiap langkah dapat dipantau langsung.")))
}
