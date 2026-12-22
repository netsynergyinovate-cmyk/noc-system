package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 17 aksi OLT/ONU/ONT 11 endpoint Jalur A (1 GET +
// 10 POST). Flag pecah 8 literal "1" bawaan mati app-saja,
// urutan nyala pola (sisa 183->172): GO_OLT_SYNC_NAMES_READ
// (GET sync-names, ->182), GO_OLT_PROBE (ping+{id}/test,
// ->180), GO_OLT_PROBE_ADHOC (discover-port+/olts/test,
// ->178), GO_ONU_DESCRIPTION (->177), GO_TR069_PROVISION
// (tr069-bind+ont-web/tr069, ->175), GO_OLT_SYNC_NAMES_WRITE
// (POST sync-names, ->174), GO_ONU_REBOOT (->173),
// GO_ONU_UNBIND (->172 terakhir). Go tidak membaca flag.
// Guard persis legacy: cpe:manage 7, router:manage 4,
// permission sebelum validasi; api-key read tertolak
// non-aman, read-write pemilik berpermission lolos (Q3).
// Mesin Go existing dipakai ulang in-process (OltBindAPI/
// OntWebAPI handler v1 yang sama, cooldown reboot sama);
// tiket realtime tidak dipakai jalur flag, tetap hidup
// v1/auto-sync. Audit persis legacy: cpe-changed 2xx saja
// (description/reboot/bind/ont-web), onu-name-synced dalam
// transaksi, cpe-changed unbind berhasil+gagal,
// olt-connection-tested {id}/test; nol audit sync GET/ping/
// discover/olts-test (Q4). Cap body 16 KiB (sync-write
// 64 KiB) 413 tercatat Q8; proxy timeout per grup pola,
// ctx handler proxy-5dtk (sync-write 175dtk vs formula
// legacy tanpa batas Q2). Log hanya kelas error + templat
// teredaksi, tanpa host/username/sandi/serial/MAC/PPPoE/
// nama/description. SSRF probe: discover-port guard persis
// legacy (resolve sekali, IP hasil dipindai, loopback/
// link-local/multicast ditolak, privat boleh, rate-limit
// 5/60dtk per user memori proses Q6); olts/test sanitizeHost
// + telnet host parse persis legacy, tanpa dilonggarkan
// (Q1). Timeout aksi = hasil tak diketahui: tidak ada
// retry otomatis di sini/proxy (Q5).

const (
	oltActionBodyCap     = 16 << 10
	oltSyncWriteBodyCap  = 64 << 10
	hsgqTelnetDriverName = "hsgq-telnet"
)

type OltActionsStore interface {
	OltExists(ctx context.Context, id string) (bool, error)
	NamePlanData(ctx context.Context, oltID string) ([]store.NamePlanRow, []store.BillingInfoRow, error)
	SyncDescriptionDB(ctx context.Context, oltID string, pon, onu int, description string) error
	ApplyNameSync(ctx context.Context, userID, oltID string, saved bool, items []store.NameSyncItem) error
	StaleInputs(ctx context.Context) ([]store.StaleOnuInput, error)
	DeleteOnu(ctx context.Context, id string) error
	RecordAuditService(ctx context.Context, userID, action, target string, detail any) error
	OltProbeByID(ctx context.Context, id string, withCreds bool) (*store.OltProbeRow, error)
	ActorLabel(ctx context.Context, userID string) (string, error)
	SaveDeviceTest(ctx context.Context, r store.DeviceTestRecord) error
	TouchOltLastSeen(ctx context.Context, id string, now time.Time) error
}

// oltMachineResult = jawaban mesin v1 (status + body JSON
// terparse; body nil bila bukan JSON/objek).
type oltMachineResult struct {
	Status int
	Body   map[string]any
}

func (r oltMachineResult) message() (string, bool) {
	if r.Body == nil {
		return "", false
	}
	m, ok := r.Body["message"].(string)
	return m, ok
}
func (r oltMachineResult) errCode() (string, bool) {
	if r.Body == nil {
		return "", false
	}
	e, ok := r.Body["error"].(string)
	return e, ok
}

// OltActionMachine memisahkan mesin perangkat agar tes
// memakai fake (nol perangkat asli).
type OltActionMachine interface {
	Bind(ctx context.Context, userID, oltID string, pon, onu int) oltMachineResult
	Reboot(ctx context.Context, userID, oltID string, pon, onu int) oltMachineResult
	Description(ctx context.Context, userID, oltID string, pon, onu int, description string) oltMachineResult
	Names(ctx context.Context, userID, oltID string, items []oltNameItemIn) oltMachineResult
	Unbind(ctx context.Context, userID, oltID string, pon, onu int, mac string) oltMachineResult
	OntWebTr069(ctx context.Context, userID string, input map[string]any) oltMachineResult
}

type oltNameItemIn struct {
	Pon  int    `json:"pon"`
	Onu  int    `json:"onu"`
	Name string `json:"name"`
}

// realOltMachine memanggil handler v1 existing in-process
// dengan identitas cpe:manage (guard Jalur A sudah lolos);
// sesi telnet/cooldown/ontweb sama persis jalur tiket.
type realOltMachine struct {
	olt    *OltBindAPI
	ontWeb *OntWebAPI
}

func callMachine(ctx context.Context, userID string, body any,
	pathValues map[string]string, h http.HandlerFunc) oltMachineResult {
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(http.MethodPost, "/", reader)
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	req = req.WithContext(withIdentity(ctx, auth.Identity{
		UserID: userID, Perms: []string{cpeManagePerm}}))
	rec := httptest.NewRecorder()
	h(rec, req)
	out := oltMachineResult{Status: rec.Code}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err == nil {
		out.Body = parsed
	}
	return out
}

func (m *realOltMachine) Bind(ctx context.Context, userID, oltID string, pon, onu int) oltMachineResult {
	if m.olt == nil {
		return oltMachineResult{Status: 0}
	}
	return callMachine(ctx, userID, nil, map[string]string{
		"oltId": oltID, "pon": strconv.Itoa(pon), "onu": strconv.Itoa(onu)}, m.olt.bind)
}
func (m *realOltMachine) Reboot(ctx context.Context, userID, oltID string, pon, onu int) oltMachineResult {
	if m.olt == nil {
		return oltMachineResult{Status: 0}
	}
	return callMachine(ctx, userID, nil, map[string]string{
		"oltId": oltID, "pon": strconv.Itoa(pon), "onu": strconv.Itoa(onu)}, m.olt.reboot)
}
func (m *realOltMachine) Description(ctx context.Context, userID, oltID string, pon, onu int, description string) oltMachineResult {
	if m.olt == nil {
		return oltMachineResult{Status: 0}
	}
	return callMachine(ctx, userID, map[string]any{"description": description},
		map[string]string{"oltId": oltID, "pon": strconv.Itoa(pon),
			"onu": strconv.Itoa(onu)}, m.olt.description)
}
func (m *realOltMachine) Names(ctx context.Context, userID, oltID string, items []oltNameItemIn) oltMachineResult {
	if m.olt == nil {
		return oltMachineResult{Status: 0}
	}
	return callMachine(ctx, userID, map[string]any{"items": items},
		map[string]string{"oltId": oltID}, m.olt.names)
}
func (m *realOltMachine) Unbind(ctx context.Context, userID, oltID string, pon, onu int, mac string) oltMachineResult {
	if m.olt == nil {
		return oltMachineResult{Status: 0}
	}
	return callMachine(ctx, userID, map[string]any{"mac": mac},
		map[string]string{"oltId": oltID, "pon": strconv.Itoa(pon),
			"onu": strconv.Itoa(onu)}, m.olt.unbind)
}
func (m *realOltMachine) OntWebTr069(ctx context.Context, userID string, input map[string]any) oltMachineResult {
	if m.ontWeb == nil {
		return oltMachineResult{Status: 0}
	}
	return callMachine(ctx, userID, input, nil, m.ontWeb.install)
}

type oltActionsAPI struct {
	store   OltActionsStore
	machine OltActionMachine
	probe   *oltProber
	logger  *slog.Logger
	now     func() time.Time

	scanMu   sync.Mutex
	scanHits map[string][]time.Time
}

func registerOltActions(mux *http.ServeMux, opts Options) {
	machine := opts.OltActionMachine
	if machine == nil {
		machine = &realOltMachine{olt: opts.OltBind, ontWeb: opts.OntWeb}
	}
	probe := opts.OltProber
	if probe == nil {
		probe = newOltProber()
	}
	api := &oltActionsAPI{
		store: opts.OltActions, machine: machine, probe: probe,
		logger: batch2Logger(opts), now: batch2Now(opts),
		scanHits: map[string][]time.Time{},
	}
	guard := opts.Guard
	cpe := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(h)
	}
	cpeAudit := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(
			guard.WithAudit(AuditOptions{Action: "cpe-changed"})(h))
	}
	router := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermRouterManage})(h)
	}
	// Aksi ONU 3 (cpe:manage + audit cpe-changed 2xx).
	mux.Handle("POST /api/olts/{id}/onus/{pon}/{onu}/description",
		cpeAudit(api.description))
	mux.Handle("/api/olts/{id}/onus/{pon}/{onu}/description",
		methodNotAllowed("POST"))
	mux.Handle("POST /api/olts/{id}/onus/{pon}/{onu}/reboot",
		cpeAudit(api.reboot))
	mux.Handle("/api/olts/{id}/onus/{pon}/{onu}/reboot",
		methodNotAllowed("POST"))
	mux.Handle("POST /api/olts/{id}/onus/{pon}/{onu}/tr069-bind",
		cpeAudit(api.tr069Bind))
	mux.Handle("/api/olts/{id}/onus/{pon}/{onu}/tr069-bind",
		methodNotAllowed("POST"))
	// Sync-names GET+POST satu path, flag grup masing-masing.
	mux.Handle("GET /api/olts/{id}/sync-names", cpe(api.syncNamesGet))
	mux.Handle("POST /api/olts/{id}/sync-names", cpe(api.syncNamesPost))
	mux.Handle("/api/olts/{id}/sync-names",
		methodNotAllowed("GET, HEAD, POST"))
	// Probe host tersimpan 2 (router:manage).
	mux.Handle("POST /api/olts/{id}/ping", router(api.ping))
	mux.Handle("/api/olts/{id}/ping", methodNotAllowed("POST"))
	mux.Handle("POST /api/olts/{id}/test", router(api.oltTestByID))
	mux.Handle("/api/olts/{id}/test", methodNotAllowed("POST"))
	// Probe host pemanggil 2: literal menang wildcard {id}.
	mux.Handle("POST /api/olts/discover-port", router(api.discoverPort))
	stubLiteralPost(mux, "/api/olts/discover-port", "POST")
	mux.Handle("POST /api/olts/test", router(api.oltTestAdhoc))
	stubLiteralPost(mux, "/api/olts/test", "POST")
	// Unbind + ont-web.
	mux.Handle("POST /api/onus/{id}/unbind", cpe(api.unbind))
	mux.Handle("/api/onus/{id}/unbind", methodNotAllowed("POST"))
	mux.Handle("POST /api/ont-web/tr069", cpeAudit(api.ontWebTr069))
	mux.Handle("/api/ont-web/tr069", methodNotAllowed("POST"))
}

// stubLiteralPost: stub method eksplisit untuk literal POST
// vs wildcard (methodless literal konflik mux Go).
func stubLiteralPost(mux *http.ServeMux, path, allow string) {
	for _, m := range []string{"GET", "PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" "+path, methodNotAllowed(allow))
	}
}

func (api *oltActionsAPI) logErr(template string, err error) {
	api.logger.Error("olt-actions handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *oltActionsAPI) internal500(w http.ResponseWriter, template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// readBodyCap: cap per grup, 413 bersarang pola baku.
func (api *oltActionsAPI) readBodyCap(w http.ResponseWriter, r *http.Request, capBytes int64, template string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	body, tooLarge, err := readCappedBody(r, capBytes)
	if err != nil {
		api.internal500(w, template, err)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	return body, true
}

func ctxTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

func isZodUUID(s string) bool { return zodUUIDRe.MatchString(s) }

// parseOnuParams meniru oltIdSchema+ponIndexSchema .parse
// urutan id->pon->onu: gagal = 422 VALIDATION_ERROR details
// (field kosong untuk param akar zod legacy).
func parseOnuParams(w http.ResponseWriter, r *http.Request) (string, int, int, bool) {
	id := r.PathValue("id")
	if !isZodUUID(id) {
		writeUUID422(w)
		return "", 0, 0, false
	}
	pon, ok := parsePonIndex(w, r.PathValue("pon"))
	if !ok {
		return "", 0, 0, false
	}
	onu, ok := parsePonIndex(w, r.PathValue("onu"))
	if !ok {
		return "", 0, 0, false
	}
	return id, pon, onu, true
}

func parsePonIndex(w http.ResponseWriter, s string) (int, bool) {
	if !ponIndexRe.MatchString(s) {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", `Invalid string: must match pattern /^\d{1,6}$/`}})
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", "Invalid input"}})
		return 0, false
	}
	return n, true
}

func actorID(r *http.Request) string {
	actor, _ := ActorFromContext(r.Context())
	return actor.UserID
}

// --- description / reboot / tr069-bind ---

func (api *oltActionsAPI) description(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/onus/{pon}/{onu}/description"
	oltID, pon, onu, ok := parseOnuParams(w, r)
	if !ok {
		return
	}
	AnnotateAudit(r.Context(),
		fmt.Sprintf("olt/%s/onu/%d/%d", oltID, pon, onu), nil)
	body, ok := api.readBodyCap(w, r, oltActionBodyCap, template)
	if !ok {
		return
	}
	// request.json() tanpa cek content-type; rusak = 400 khas.
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		writeFase1Error(w, http.StatusBadRequest, "BAD_REQUEST",
			"Body JSON tidak sah.")
		return
	}
	obj, _ := raw.(map[string]any)
	descRaw, present := obj["description"]
	descStr, isStr := descRaw.(string)
	description := fase1.JSTrim(descStr)
	if !present || !isStr || fase1.JSStringLength(description) < 1 ||
		fase1.JSStringLength(description) > 32 {
		writeFase1Error(w, http.StatusBadRequest, "BAD_REQUEST",
			"Deskripsi harus 1-32 karakter.")
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	res := api.machine.Description(ctx, actorID(r), oltID, pon, onu, description)
	switch res.Status {
	case 200:
		finalDesc := description
		if d, ok := res.Body["description"].(string); ok {
			finalDesc = d
		}
		if err := api.store.SyncDescriptionDB(ctx, oltID, pon, onu, finalDesc); err != nil {
			api.logErr(template, err) // gagal DB ditelan persis legacy
		}
		msg, has := res.message()
		if !has {
			msg = fmt.Sprintf("Nama ONU %d/%d berhasil disetel menjadi %q.",
				pon, onu, finalDesc)
		}
		out := store.NewObj()
		out.Set("ok", true).Set("message", msg).Set("description", finalDesc)
		writeFase1JSON(w, http.StatusOK, out)
	case 404:
		writeFase1Error(w, 404, "OLT_NOT_FOUND",
			"OLT tidak ditemukan atau nonaktif.")
	case 400:
		msg, has := res.message()
		if !has {
			msg = "Permintaan tidak sah."
		}
		writeFase1Error(w, 400, "BAD_REQUEST", msg)
	case 0:
		writeFase1Error(w, 502, "BACKEND_UNREACHABLE",
			"Backend Go tidak dapat dihubungi.")
	default:
		msg, has := res.message()
		if !has {
			msg = "OLT menolak atau gagal mengubah deskripsi ONU ini."
		}
		writeFase1Error(w, 502, "DESCRIPTION_FAILED", msg)
	}
}

func (api *oltActionsAPI) reboot(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/onus/{pon}/{onu}/reboot"
	oltID, pon, onu, ok := parseOnuParams(w, r)
	if !ok {
		return
	}
	AnnotateAudit(r.Context(),
		fmt.Sprintf("olt/%s/onu/%d/%d", oltID, pon, onu), nil)
	if _, ok := api.readBodyCap(w, r, oltActionBodyCap, template); !ok {
		return // body legacy diabaikan; cap deviasi Q8
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	res := api.machine.Reboot(ctx, actorID(r), oltID, pon, onu)
	switch res.Status {
	case 200:
		msg, has := res.message()
		if !has {
			msg = "Perintah reboot diterima OLT."
		}
		out := store.NewObj()
		out.Set("ok", true).Set("message", msg)
		writeFase1JSON(w, http.StatusOK, out)
	case 404:
		writeFase1Error(w, 404, "OLT_NOT_FOUND",
			"OLT tidak ditemukan atau nonaktif.")
	case 429:
		msg, has := res.message()
		if !has {
			msg = "ONU ini baru saja di-reboot; tunggu sekitar 1 menit."
		}
		writeFase1Error(w, 429, "REBOOT_COOLDOWN", msg)
	case 400:
		msg, has := res.message()
		if !has {
			msg = "Permintaan tidak sah."
		}
		writeFase1Error(w, 400, "BAD_REQUEST", msg)
	case 0:
		writeFase1Error(w, 502, "BACKEND_UNREACHABLE",
			"Backend tidak dapat dihubungi.")
	default:
		writeFase1Error(w, 502, "REBOOT_FAILED",
			"OLT menolak atau gagal me-reboot ONU ini.")
	}
}

func (api *oltActionsAPI) tr069Bind(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/onus/{pon}/{onu}/tr069-bind"
	oltID, pon, onu, ok := parseOnuParams(w, r)
	if !ok {
		return
	}
	AnnotateAudit(r.Context(),
		fmt.Sprintf("olt/%s/onu/%d/%d", oltID, pon, onu), nil)
	if _, ok := api.readBodyCap(w, r, oltActionBodyCap, template); !ok {
		return
	}
	ctx, cancel := ctxTimeout(r, 55*time.Second)
	defer cancel()
	res := api.machine.Bind(ctx, actorID(r), oltID, pon, onu)
	switch res.Status {
	case 200:
		msg, has := res.message()
		if !has {
			msg = "ONU diikat ke profil TR-069."
		}
		out := store.NewObj()
		out.Set("ok", true).Set("message", msg)
		writeFase1JSON(w, http.StatusOK, out)
	case 404:
		writeFase1Error(w, 404, "OLT_NOT_FOUND",
			"OLT tidak ditemukan atau nonaktif.")
	case 409:
		writeFase1Error(w, 409, "PROFILE_MISSING",
			"Profil TR-069 belum dibuat di OLT. Buat dulu lewat CLI OLT.")
	case 400:
		msg, has := res.message()
		if !has {
			msg = "Permintaan tidak sah."
		}
		writeFase1Error(w, 400, "BAD_REQUEST", msg)
	case 0:
		writeFase1Error(w, 502, "BACKEND_UNREACHABLE",
			"Backend tidak dapat dihubungi.")
	default:
		writeFase1Error(w, 502, "BIND_FAILED",
			"OLT menolak atau gagal mengikat ONU ini.")
	}
}

// --- sync-names plan (port onu-name-sync + onu-matcher) ---

type namePlanItem struct {
	row     store.NamePlanRow
	target  *string
	basis   string
	state   string
	reason  *string
	billing *store.BillingInfoRow
}

var (
	nameCodePrefix  = regexp.MustCompile(`^\d{3,6}\s*-\s*`)
	digitsOnlyRe    = regexp.MustCompile(`^\d+$`)
	digits8PlusRe   = regexp.MustCompile(`^\d{8,}$`)
	sanitizeNameRe  = regexp.MustCompile(`[^a-zA-Z0-9_\-. ]`)
	whitespaceRunRe = regexp.MustCompile(`\s+`)
	letterRe        = regexp.MustCompile(`(?i)[a-z]`)
)

func pppoeLocal(u string) string {
	return strings.Split(strings.ToLower(fase1.JSTrim(u)), "@")[0]
}

func sanitizeOnuName(raw string) string {
	s := sanitizeNameRe.ReplaceAllString(fase1.JSTrim(raw), "")
	parts := []string{}
	for _, p := range whitespaceRunRe.Split(s, -1) {
		if p != "" {
			parts = append(parts, p)
		}
	}
	s = strings.Join(parts, " ")
	if len([]rune(s)) > 32 {
		s = string([]rune(s)[:32])
	}
	return fase1.JSTrim(s)
}

func targetOnuName(customerName, pppoe string) *string {
	name := fase1.JSTrim(customerName)
	local := pppoeLocal(pppoe)
	lower := strings.ToLower(name)
	if name == "" || lower == strings.ToLower(fase1.JSTrim(pppoe)) ||
		lower == local {
		return nil
	}
	code := ""
	if digits8PlusRe.MatchString(local) {
		code = local[len(local)-4:]
	}
	raw := name
	if code != "" {
		raw = code + "-" + name
	}
	clean := sanitizeOnuName(raw)
	rest := clean
	if code != "" && len(clean) > len(code)+1 {
		rest = clean[len(code)+1:]
	} else if code != "" {
		rest = ""
	}
	if !letterRe.MatchString(rest) {
		return nil
	}
	return &clean
}

// matchBasis: matchOnuToCustomer satu pelanggan terpetakan
// (tanpa serial pelanggan: exact_sn tak pernah dari jalur ini).
func matchBasis(row store.NamePlanRow) string {
	desc := ""
	if row.CurrentName != nil {
		desc = strings.ToLower(fase1.JSTrim(*row.CurrentName))
	}
	if desc != "" && strings.ToLower(fase1.JSTrim(row.PppoeUsername)) == desc {
		return "exact_pppoe"
	}
	if desc != "" {
		nameLower := strings.ToLower(fase1.JSTrim(row.CustomerName))
		if nameLower == desc {
			return "exact_name"
		}
		if nameLower == nameCodePrefix.ReplaceAllString(desc, "") &&
			!codeContradicts(row.CurrentName, row.PppoeUsername) {
			return "exact_name"
		}
	}
	id := pppoeLocal(row.PppoeUsername)
	if digitsOnlyRe.MatchString(id) && len(id) >= 8 &&
		strings.Contains(desc, id) {
		return "name_pppoe"
	}
	if code := onuNameCode(row.CurrentName); code != "" &&
		digitsOnlyRe.MatchString(id) && len(id) >= 8 &&
		strings.HasSuffix(id, code) {
		return "code_suffix"
	}
	return "stored"
}

func billingForCode(code string, hasCode bool, list []store.BillingInfoRow) *store.BillingInfoRow {
	if !hasCode {
		return nil
	}
	var hit *store.BillingInfoRow
	count := 0
	for i := range list {
		if digits8PlusRe.MatchString(list[i].CustID) &&
			strings.HasSuffix(list[i].CustID, code) {
			hit = &list[i]
			count++
		}
	}
	if count == 1 {
		return hit
	}
	return nil
}

func buildNamePlan(rows []store.NamePlanRow, billing []store.BillingInfoRow) []namePlanItem {
	// loadBilling: byId kunci custId trim+lower, nilai
	// terakhir menang; list = values urutan sisip pertama.
	byID := map[string]*store.BillingInfoRow{}
	order := []string{}
	for i := range billing {
		key := strings.ToLower(fase1.JSTrim(billing[i].CustID))
		if _, seen := byID[key]; !seen {
			order = append(order, key)
		}
		b := billing[i]
		byID[key] = &b
	}
	list := make([]store.BillingInfoRow, 0, len(order))
	for _, k := range order {
		list = append(list, *byID[k])
	}
	out := make([]namePlanItem, 0, len(rows))
	for _, row := range rows {
		code := onuNameCode(row.CurrentName)
		hasCode := code != ""
		var labelStatus *string
		if b := billingForCode(code, hasCode, list); b != nil {
			labelStatus = &b.Status
		}
		item := namePlanItem{row: row, basis: matchBasis(row),
			target: targetOnuName(row.CustomerName, row.PppoeUsername)}
		item.billing = byID[pppoeLocal(row.PppoeUsername)]
		switch {
		case item.target == nil:
			item.state = "lewati"
			reason := "Nama pelanggan belum diisi (masih username PPPoE)."
			item.reason = &reason
		case strVal(row.CurrentName) == *item.target:
			item.state = "sesuai"
		case codeContradicts(row.CurrentName, row.PppoeUsername) &&
			(labelStatus == nil ||
				strings.ToLower(fase1.JSTrim(*labelStatus)) != "terminate"):
			item.state = "lewati"
			reason := fmt.Sprintf(
				"Kode %s di nama OLT bukan ekor nomor PPPoE pelanggan; periksa pemetaan dulu.",
				code)
			item.reason = &reason
		default:
			item.state = "beda"
		}
		out = append(out, item)
	}
	return out
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
func strPtrOrNil(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func (api *oltActionsAPI) requireOlt(w http.ResponseWriter, r *http.Request, template string) (string, bool) {
	id := r.PathValue("id")
	if !isZodUUID(id) {
		writeUUID422(w)
		return "", false
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	exists, err := api.store.OltExists(ctx, id)
	if err != nil {
		api.internal500(w, template, err)
		return "", false
	}
	if !exists {
		writeFase1Error(w, 404, "NOT_FOUND", "OLT tidak ditemukan.")
		return "", false
	}
	return id, true
}

func (api *oltActionsAPI) namePlan(ctx context.Context, oltID string) ([]namePlanItem, error) {
	rows, billing, err := api.store.NamePlanData(ctx, oltID)
	if err != nil {
		return nil, err
	}
	return buildNamePlan(rows, billing), nil
}

func (api *oltActionsAPI) syncNamesGet(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/sync-names"
	if _, ok := api.readBodyCap(w, r, oltActionBodyCap, template); !ok {
		return
	}
	oltID, ok := api.requireOlt(w, r, template)
	if !ok {
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	plan, err := api.namePlan(ctx, oltID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	data := []any{}
	for _, p := range plan {
		o := store.NewObj()
		o.Set("onuId", p.row.OnuID).Set("pon", p.row.Pon).Set("onu", p.row.Onu).
			Set("currentName", strPtrOrNil(p.row.CurrentName)).
			Set("serialNumber", strPtrOrNil(p.row.SerialNumber)).
			Set("status", p.row.Status).
			Set("customerId", p.row.CustomerID).
			Set("customerName", p.row.CustomerName).
			Set("pppoeUsername", p.row.PppoeUsername).
			Set("target", strPtrOrNil(p.target)).
			Set("basis", p.basis).Set("state", p.state).
			Set("reason", strPtrOrNil(p.reason))
		if p.billing == nil {
			o.Set("billing", nil)
		} else {
			b := store.NewObj()
			b.Set("custId", p.billing.CustID).Set("name", p.billing.Name).
				Set("status", p.billing.Status).
				Set("connectivity", strPtrOrNil(p.billing.Connectivity))
			o.Set("billing", b)
		}
		data = append(data, o)
	}
	out := store.NewObj()
	out.Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

// readJsonLegacy: 415/400 persis readJson legacy.
func (api *oltActionsAPI) readJsonLegacy(w http.ResponseWriter, r *http.Request, capBytes int64, template string) (any, bool) {
	ct := r.Header.Get("Content-Type")
	media := strings.ToLower(fase1.JSTrim(strings.Split(ct, ";")[0]))
	if media != "application/json" {
		writeFase1Error(w, 415, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, false
	}
	body, ok := api.readBodyCap(w, r, capBytes, template)
	if !ok {
		return nil, false
	}
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		writeFase1Error(w, 400, "INVALID_JSON", "Send valid JSON.")
		return nil, false
	}
	return raw, true
}

// jsTypeName: nama tipe zod v4 untuk pesan details persis legacy.
func jsTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case []any:
		return "array"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	default:
		return "object"
	}
}

func expectedObjectDetail(raw any) validationDetail {
	return validationDetail{"",
		"Invalid input: expected object, received " + jsTypeName(raw)}
}

func unrecognizedKeyDetails(obj map[string]any, allowed map[string]bool) []validationDetail {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		if !allowed[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []validationDetail
	for _, k := range keys {
		out = append(out, validationDetail{"",
			"Unrecognized key: \"" + k + "\""})
	}
	return out
}

func (api *oltActionsAPI) syncNamesPost(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/sync-names"
	oltID, ok := api.requireOlt(w, r, template)
	if !ok {
		return
	}
	raw, ok := api.readJsonLegacy(w, r, oltSyncWriteBodyCap, template)
	if !ok {
		return
	}
	// onuNameSyncSchema strict.
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	var wanted map[string]bool
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
	} else {
		details = append(details, unrecognizedKeyDetails(obj,
			map[string]bool{"onuIds": true})...)
		if v, present := obj["onuIds"]; present {
			arr, isArr := v.([]any)
			if !isArr {
				details = append(details, validationDetail{"onuIds",
					"Invalid input: expected array, received " + jsTypeName(v)})
			} else {
				if len(arr) < 1 {
					details = append(details, validationDetail{"onuIds",
						"Too small: expected array to have >=1 items"})
				}
				if len(arr) > 512 {
					details = append(details, validationDetail{"onuIds",
						"Too big: expected array to have <=512 items"})
				}
				wanted = map[string]bool{}
				for i, e := range arr {
					s, isStr := e.(string)
					field := "onuIds." + strconv.Itoa(i)
					if !isStr {
						details = append(details, validationDetail{field,
							"Invalid input: expected string, received " + jsTypeName(e)})
					} else if !isZodUUID(s) {
						details = append(details,
							validationDetail{field, "Invalid UUID"})
					} else {
						wanted[s] = true
					}
				}
			}
		}
	}
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := ctxTimeout(r, 175*time.Second)
	defer cancel()
	plan, err := api.namePlan(ctx, oltID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	mismatched, skipped := 0, 0
	todo := []namePlanItem{}
	for _, p := range plan {
		if p.state == "beda" {
			mismatched++
			if wanted == nil || wanted[p.row.OnuID] {
				todo = append(todo, p)
			}
		}
		if p.state == "lewati" {
			skipped++
		}
	}
	summary := func(updated, failed int, saved bool) *store.Obj {
		s := store.NewObj()
		s.Set("total", len(plan)).Set("mismatched", mismatched).
			Set("attempted", len(todo)).Set("updated", updated).
			Set("failed", failed).Set("skipped", skipped).Set("saved", saved)
		out := store.NewObj()
		out.Set("data", s)
		return out
	}
	if len(todo) == 0 {
		writeFase1JSON(w, http.StatusOK, summary(0, 0, false))
		return
	}
	items := make([]oltNameItemIn, len(todo))
	for i, p := range todo {
		items[i] = oltNameItemIn{Pon: p.row.Pon, Onu: p.row.Onu, Name: *p.target}
	}
	res := api.machine.Names(ctx, actorID(r), oltID, items)
	if res.Status == 0 {
		writeFase1Error(w, 502, "BACKEND_DOWN",
			"Backend Go tidak dapat dihubungi.")
		return
	}
	resultsRaw, hasResults := res.Body["results"].([]any)
	if res.Status < 200 || res.Status >= 300 || !hasResults {
		msg, has := res.message()
		if !has {
			msg = fmt.Sprintf("Backend Go menjawab HTTP %d.", res.Status)
		}
		writeFase1Error(w, 502, "OLT_NAME_FAILED", msg)
		return
	}
	saved, _ := res.Body["saved"].(bool)
	byRef := map[string]map[string]any{}
	for _, e := range resultsRaw {
		if m, ok := e.(map[string]any); ok {
			byRef[fmt.Sprintf("%v/%v", m["pon"], m["onu"])] = m
		}
	}
	syncItems := make([]store.NameSyncItem, len(todo))
	updated := 0
	for i, p := range todo {
		r := byRef[fmt.Sprintf("%d/%d", p.row.Pon, p.row.Onu)]
		it := store.NameSyncItem{OnuID: p.row.OnuID, Pon: p.row.Pon,
			Onu: p.row.Onu, From: p.row.CurrentName, To: *p.target}
		if r != nil {
			if name, ok := r["name"].(string); ok {
				it.To = name
			}
			it.OK, _ = r["ok"].(bool)
			if !it.OK {
				if e, ok := r["error"].(string); ok && e != "" {
					it.Error = e
				} else {
					it.Error = "no_result"
				}
			}
		} else {
			it.Error = "no_result"
		}
		if it.OK {
			updated++
		}
		syncItems[i] = it
	}
	if err := api.store.ApplyNameSync(ctx, actorID(r), oltID, saved, syncItems); err != nil {
		api.internal500(w, template, err)
		return
	}
	writeFase1JSON(w, http.StatusOK,
		summary(updated, len(todo)-updated, saved))
}

// --- unbind ---

type staleCandidate struct {
	id, oltID     string
	pon, onu      int
	mac           string
	description   *string
	customerPppoe *string
	reasonKinds   []string
}

// findStaleOnus port persis lib/dashboard/onu-stale.
func findStaleOnus(inputs []store.StaleOnuInput, now time.Time, offlineDays int) []staleCandidate {
	online := []store.StaleOnuInput{}
	for _, o := range inputs {
		if o.Status == "online" {
			online = append(online, o)
		}
	}
	pppoeEnds := func(pppoe *string, code string) bool {
		if pppoe == nil {
			return false
		}
		local := strings.Split(*pppoe, "@")[0]
		return digitsOnlyRe.MatchString(local) && strings.HasSuffix(local, code)
	}
	out := []staleCandidate{}
	for _, o := range inputs {
		if o.Status == "online" || o.SerialNumber == nil || *o.SerialNumber == "" {
			continue
		}
		kinds := []string{}
		if code := onuNameCode(o.Description); code != "" {
			twins := []store.StaleOnuInput{}
			for _, y := range online {
				if y.OltID == o.OltID {
					if c := onuNameCode(y.Description); c != "" && c == code {
						twins = append(twins, y)
					}
				}
			}
			sort.SliceStable(twins, func(i, j int) bool {
				return pppoeEnds(twins[i].CustomerPppoe, code) &&
					!pppoeEnds(twins[j].CustomerPppoe, code)
			})
			if len(twins) > 0 {
				kinds = append(kinds, "replaced")
			}
		}
		if o.OfflineSince != nil {
			days := int(math.Floor(float64(now.Sub(*o.OfflineSince)) /
				float64(24*time.Hour)))
			if days >= offlineDays {
				kinds = append(kinds, "inactive")
			}
		}
		if len(kinds) == 0 {
			continue
		}
		out = append(out, staleCandidate{
			id: o.ID, oltID: o.OltID, pon: o.PonIndex, onu: o.OnuIndex,
			mac: *o.SerialNumber, description: o.Description,
			customerPppoe: o.CustomerPppoe, reasonKinds: kinds})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].pon != out[j].pon {
			return out[i].pon < out[j].pon
		}
		return out[i].onu < out[j].onu
	})
	return out
}

// coerceOfflineDays: z.coerce.number().int().min(1).max(365)
// .default(30); "30" sah, true->1, null->0 gagal.
func coerceOfflineDays(raw any, present bool) (int, bool) {
	if !present {
		return 30, true
	}
	var n float64
	switch v := raw.(type) {
	case float64:
		n = v
	case string:
		n = fase1.JSNumberString(v)
	case bool:
		if v {
			n = 1
		}
	case nil:
		n = 0
	default:
		return 0, false
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) ||
		n < 1 || n > 365 {
		return 0, false
	}
	return int(n), true
}

// offlineDaysZodMessage: pesan zod v4 persis untuk coerce gagal.
func offlineDaysZodMessage(raw any) string {
	var n float64
	switch v := raw.(type) {
	case float64:
		n = v
	case string:
		n = fase1.JSNumberString(v)
	case bool:
		if v {
			n = 1
		}
	case nil:
		n = 0
	default:
		return "Invalid input: expected number, received " + jsTypeName(raw)
	}
	switch {
	case math.IsNaN(n):
		return "Invalid input: expected number, received NaN"
	case math.IsInf(n, 0):
		return "Invalid input: expected number, received Infinity"
	case n != math.Trunc(n):
		return "Invalid input: expected int, received number"
	case n < 1:
		return "Too small: expected number to be >=1"
	default:
		return "Too big: expected number to be <=365"
	}
}

func (api *oltActionsAPI) unbind(w http.ResponseWriter, r *http.Request) {
	const template = "/api/onus/{id}/unbind"
	id := r.PathValue("id")
	if !isZodUUID(id) {
		writeUUID422(w)
		return
	}
	raw, ok := api.readJsonLegacy(w, r, oltActionBodyCap, template)
	if !ok {
		return
	}
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	offlineDays := 30
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
	} else {
		details = append(details, unrecognizedKeyDetails(obj,
			map[string]bool{"offlineDays": true})...)
		v, present := obj["offlineDays"]
		if d, valid := coerceOfflineDays(v, present); valid {
			offlineDays = d
		} else {
			details = append(details, validationDetail{"offlineDays",
				offlineDaysZodMessage(v)})
		}
	}
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	inputs, err := api.store.StaleInputs(ctx)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	var target *staleCandidate
	for _, c := range findStaleOnus(inputs, api.now(), offlineDays) {
		if c.id == id {
			cc := c
			target = &cc
			break
		}
	}
	if target == nil {
		writeFase1Error(w, 409, "NOT_STALE",
			"ONU ini bukan kandidat basi lagi (mungkin sudah online). Muat ulang daftar.")
		return
	}
	res := api.machine.Unbind(ctx, actorID(r), target.oltID,
		target.pon, target.onu, target.mac)
	status := res.Status
	errCode, hasErr := res.errCode()
	msg, hasMsg := res.message()
	if status == 0 {
		status = 502
		errCode, hasErr = "unreachable", true
		msg, hasMsg = "Backend tidak dapat dihubungi.", true
	}
	gone := status == 200 || errCode == "not_bound" || errCode == "not_saved"
	if gone {
		if err := api.store.DeleteOnu(ctx, target.id); err != nil {
			api.internal500(w, template, err)
			return
		}
	}
	outcome := "removed"
	if !gone {
		if hasErr {
			outcome = errCode
		} else {
			outcome = fmt.Sprintf("http_%d", status)
		}
	}
	detail := store.NewObj()
	detail.Set("mac", target.mac).
		Set("description", strPtrOrNil(target.description)).
		Set("customerPppoe", strPtrOrNil(target.customerPppoe)).
		Set("reasons", target.reasonKinds).
		Set("offlineDays", offlineDays).Set("outcome", outcome)
	if err := api.store.RecordAuditService(ctx, actorID(r), "cpe-changed",
		fmt.Sprintf("olt/%s/onu/%d/%d/unbind", target.oltID, target.pon, target.onu),
		detail); err != nil {
		api.logErr(template, err) // fail-open persis legacy
	}
	if gone && errCode != "not_saved" {
		m := fmt.Sprintf("Slot %d/%d sudah kosong di OLT; data aplikasi dibersihkan.",
			target.pon, target.onu)
		if status == 200 {
			m = fmt.Sprintf("Binding ONU %d/%d dihapus dan disimpan di OLT.",
				target.pon, target.onu)
		}
		out := store.NewObj()
		out.Set("ok", true).Set("message", m)
		writeFase1JSON(w, http.StatusOK, out)
		return
	}
	outStatus := 502
	if status == 409 || status == 404 || status == 400 {
		outStatus = status
	}
	code := "UNBIND_FAILED"
	if hasErr {
		code = strings.ToUpper(errCode)
	}
	if !hasMsg {
		msg = "OLT menolak atau gagal menghapus binding ONU ini."
	}
	writeFase1Error(w, outStatus, code, msg)
}

// --- ont-web tr069 ---

var ontWebHostRe = regexp.MustCompile(`^(?:\d{1,3}\.){3}\d{1,3}$`)

func (api *oltActionsAPI) ontWebTr069(w http.ResponseWriter, r *http.Request) {
	const template = "/api/ont-web/tr069"
	body, ok := api.readBodyCap(w, r, oltActionBodyCap, template)
	if !ok {
		return
	}
	// request.json().catch(()=>null) tanpa cek content-type.
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		raw = nil
	}
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	input := map[string]any{}
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
	} else {
		allowed := map[string]bool{"onuId": true, "host": true,
			"username": true, "password": true, "ensureWan": true}
		details = append(details, unrecognizedKeyDetails(obj, allowed)...)
		if v, present := obj["onuId"]; present {
			if s, isStr := v.(string); isStr && isZodUUID(s) {
				input["onuId"] = s
			} else {
				details = append(details, validationDetail{"onuId", "Invalid UUID"})
			}
		}
		if v, present := obj["host"]; present {
			if s, isStr := v.(string); isStr &&
				ontWebHostRe.MatchString(fase1.JSTrim(s)) {
				input["host"] = fase1.JSTrim(s)
			} else {
				details = append(details, validationDetail{"host",
					"Isi alamat IPv4 modem, mis. 172.16.15.248"})
			}
		}
		if v, present := obj["username"]; present {
			if s, isStr := v.(string); isStr &&
				fase1.JSStringLength(fase1.JSTrim(s)) <= 100 {
				input["username"] = fase1.JSTrim(s)
			} else if _, isStr := v.(string); isStr {
				details = append(details, validationDetail{"username",
					"Too big: expected string to have <=100 characters"})
			} else {
				details = append(details, validationDetail{"username",
					"Invalid input: expected string, received " + jsTypeName(v)})
			}
		}
		if v, present := obj["password"]; present {
			if s, isStr := v.(string); isStr &&
				fase1.JSStringLength(s) <= 100 {
				input["password"] = s
			} else if _, isStr := v.(string); isStr {
				details = append(details, validationDetail{"password",
					"Too big: expected string to have <=100 characters"})
			} else {
				details = append(details, validationDetail{"password",
					"Invalid input: expected string, received " + jsTypeName(v)})
			}
		}
		if v, present := obj["ensureWan"]; present {
			if b, isBool := v.(bool); isBool {
				input["ensureWan"] = b
			} else {
				details = append(details, validationDetail{"ensureWan",
					"Invalid input: expected boolean, received " + jsTypeName(v)})
			}
		}
		if _, hasOnu := obj["onuId"]; !hasOnu {
			if _, hasHost := obj["host"]; !hasHost {
				details = append(details,
					validationDetail{"", "Isi onuId atau host"})
			}
		}
	}
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	target := ""
	if h, ok := input["host"].(string); ok {
		target = "ont-web:" + h
	} else if id, ok := input["onuId"].(string); ok {
		target = "ont-web:" + id
	}
	AnnotateAudit(r.Context(), target, nil)
	ctx, cancel := ctxTimeout(r, 55*time.Second)
	defer cancel()
	res := api.machine.OntWebTr069(ctx, actorID(r), input)
	if res.Status == 200 {
		if okVal, _ := res.Body["ok"].(bool); okVal {
			out := store.NewObj()
			changed, _ := res.Body["changed"].(bool)
			informing, _ := res.Body["informing"].(bool)
			wanChanged, _ := res.Body["wanChanged"].(bool)
			var host any
			if h, ok := res.Body["host"].(string); ok {
				host = h
			}
			wanNote, _ := res.Body["wanNote"].(string)
			msg, has := res.message()
			if !has {
				msg = "TR-069 dipasang di modem."
			}
			out.Set("ok", true).Set("changed", changed).
				Set("informing", informing).Set("host", host).
				Set("wanChanged", wanChanged).Set("wanNote", wanNote).
				Set("message", msg)
			writeFase1JSON(w, http.StatusOK, out)
			return
		}
	}
	if res.Status == 0 {
		writeFase1Error(w, 502, "BACKEND_UNREACHABLE",
			"Backend tidak dapat dihubungi.")
		return
	}
	passThrough := map[int]bool{400: true, 409: true, 422: true,
		423: true, 502: true, 503: true, 504: true}
	msg := "Gagal memasang TR-069 di modem."
	if passThrough[res.Status] {
		if m, has := res.message(); has && m != "" {
			msg = m
		}
	}
	code, has := res.errCode()
	if !has {
		code = "ONT_WEB_FAILED"
	}
	status := 502
	if passThrough[res.Status] {
		status = res.Status
	}
	writeFase1Error(w, status, code, msg)
}
