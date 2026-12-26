package httpapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/diagnostics"
)

// Batch 15 anomalies diagnostics campuran 6 endpoint Jalur A:
// GET+POST /api/anomalies/diagnostics, GET .../{runId},
// POST .../{runId}/attach, GET+PUT .../policy. Compare tetap
// legacy Next (Batch 22), auto v1 tidak disentuh. Flag pecah 4
// literal "1" bawaan mati app-saja: GO_DIAGNOSTICS_READ (GET
// daftar/detail/policy), GO_DIAGNOSTICS_RUN (POST run),
// GO_DIAGNOSTICS_ATTACH, GO_DIAGNOSTICS_POLICY (PUT policy);
// Go tidak membaca flag. Mesin DiagnosticsService existing
// dipakai ulang; handler ini mereplikasi lapisan Next persis:
// guard sesi-saja baca+run (tanpa SessionOnly/ReadsOnly, Q1
// paritas longgar ditahan penegasan flag), PUT policy
// threshold:manage, attach alert:handle, zod strict, shapeRun,
// status reused 200/202, query firewallRules detail dari store
// Go. Audit nol persis legacy di keenamnya (Q3: antrean bilang
// policy PUT teraudit = deviasi, jangan tambah tanpa penegasan).
// Cap body 16 KiB proxy+handler (413 tercatat), proxy 12 dtk /
// ctx handler 10 dtk. Tidak ada field string bebas sehingga
// hitung code point tidak terpakai. Deviasi tercatat pola:
// daftar kosong {data:[]} (legacy bug 500, Q4) dan error mesin
// tak terduga disanitasi (legacy pesan PG mentah, Q5); pesan
// domain Indonesia mesin tetap apa adanya. triggeredBy=userId
// persis legacy (Q6), attach tak idempoten persis mesin (Q7),
// run queued yatim utang mesin (Q8).

const diagnosticsBodyCap = 16 << 10

type anomaliesDiagnosticsAPI struct {
	svc    DiagnosticsService
	logger *slog.Logger
	now    func() time.Time
}

func registerAnomaliesDiagnostics(mux *http.ServeMux, opts Options) {
	api := &anomaliesDiagnosticsAPI{
		svc: opts.Diagnostics, logger: batch2Logger(opts), now: batch2Now(opts),
	}
	guard := opts.Guard
	mux.Handle("GET /api/anomalies/diagnostics",
		guard.RequireSession()(http.HandlerFunc(api.list)))
	mux.Handle("POST /api/anomalies/diagnostics",
		guard.RequireSession()(http.HandlerFunc(api.start)))
	// Stub method eksplisit (bukan methodless): methodless
	// literal konflik GET /api/anomalies/{id} Batch 22.
	for _, method := range []string{"PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(method+" /api/anomalies/diagnostics",
			methodNotAllowed("GET, HEAD, POST"))
	}
	mux.Handle("GET /api/anomalies/diagnostics/policy",
		guard.RequireSession()(http.HandlerFunc(api.getPolicy)))
	mux.Handle("PUT /api/anomalies/diagnostics/policy",
		guard.RequirePermission([]auth.Permission{auth.PermThresholdManage})(
			http.HandlerFunc(api.putPolicy)))
	// Methodless literal policy vs GET {runId} konflik mux Go
	// (pola customers Batch 6): stub method eksplisit keduanya.
	for _, method := range []string{"POST", "PATCH", "DELETE", "OPTIONS"} {
		mux.Handle(method+" /api/anomalies/diagnostics/policy",
			methodNotAllowed("GET, HEAD, PUT"))
	}
	mux.Handle("GET /api/anomalies/diagnostics/{runId}",
		guard.RequireSession()(http.HandlerFunc(api.detail)))
	for _, method := range []string{"POST", "PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(method+" /api/anomalies/diagnostics/{runId}",
			methodNotAllowed("GET, HEAD"))
	}
	mux.Handle("POST /api/anomalies/diagnostics/{runId}/attach",
		guard.RequirePermission([]auth.Permission{auth.PermAlertHandle})(
			http.HandlerFunc(api.attach)))
	mux.Handle("/api/anomalies/diagnostics/{runId}/attach",
		methodNotAllowed("POST"))
}

// shapedRun meniru shapeRun Next: seluruh field Run utuh
// (termasuk routerId/triggeredByUserId/dedupeKey/lastMergedAt/
// priority di luar tipe TS), findings absen bila kosong,
// firewallRules selalu ada.
type shapedFinding struct {
	diagnostics.Finding
	ID string `json:"id"`
}

type shapedRun struct {
	diagnostics.Run
	Findings      []shapedFinding            `json:"findings,omitempty"`
	FirewallRules []diagnostics.FirewallRule `json:"firewallRules"`
}

func shapeDiagnosticRun(run diagnostics.Run, findings []diagnostics.Finding,
	rules []diagnostics.FirewallRule) shapedRun {
	out := shapedRun{Run: run, FirewallRules: rules}
	if out.FirewallRules == nil {
		out.FirewallRules = []diagnostics.FirewallRule{}
	}
	if len(findings) > 0 {
		out.Findings = make([]shapedFinding, 0, len(findings))
		for i, f := range findings {
			out.Findings = append(out.Findings, shapedFinding{
				Finding: f,
				ID:      fmt.Sprintf("%s:%s:%s:%d", run.ID, f.Layer, f.Metric, i),
			})
		}
	}
	return out
}

func (api *anomaliesDiagnosticsAPI) logErr(path string, err error) {
	// Hanya kelas error + templat path: tanpa runId/PII/pesan mentah.
	api.logger.Error("diagnostics handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
}

// sanitized500: Q5 deviasi pola — legacy meneruskan kode datar
// diagnostic_failed + pesan PG mentah; Jalur A generik.
func (api *anomaliesDiagnosticsAPI) sanitized500(w http.ResponseWriter, path string, err error) {
	api.logErr(path, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func (api *anomaliesDiagnosticsAPI) list(w http.ResponseWriter, r *http.Request) {
	// Tanpa zod persis legacy: hanya customerId+limit truthy
	// kemunculan pertama diteruskan, query lain dibuang. Limit
	// Atoi gagal -> 0, store menormalkan <=0/>100 -> 20.
	q := r.URL.Query()
	customerID := q.Get("customerId")
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		limit, _ = strconv.Atoi(raw)
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	runs, err := api.svc.List(ctx, customerID, limit)
	if err != nil {
		api.sanitized500(w, "/api/anomalies/diagnostics", err)
		return
	}
	// Q4 deviasi pola: daftar kosong [] (legacy data:null -> 500).
	data := make([]shapedRun, 0, len(runs))
	for _, run := range runs {
		data = append(data, shapeDiagnosticRun(run, nil, nil))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []shapedRun `json:"data"`
	}{data})
}

var diagnosticsDatetimeRe = regexp.MustCompile(
	`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)

// uuidFieldDetail validasi z.string().uuid() satu field.
func uuidFieldDetail(field string, values map[string]json.RawMessage) (string, []validationDetail) {
	raw, present := values[field]
	if !present {
		return "", []validationDetail{{field,
			"Invalid input: expected string, received undefined"}}
	}
	if jsonKind(raw) != "string" {
		return "", []validationDetail{{field,
			"Invalid input: expected string, received " + jsonKind(raw)}}
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	if !zodUUIDRe.MatchString(s) {
		return "", []validationDetail{{field, "Invalid UUID"}}
	}
	return s, nil
}

func (api *anomaliesDiagnosticsAPI) start(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, order, isObject, bodyKind, ok := api.readBody(w, r,
		"/api/anomalies/diagnostics")
	if !ok {
		return
	}
	customerID, complaintAt, details := api.validateStart(values, order, isObject, bodyKind)
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	// triggeredBy = userId persis legacy (tiket hanya membawa
	// userId); nama asli = deviasi Q6, jangan diam-diam.
	run, reused, err := api.svc.StartManual(ctx, customerID,
		actor.UserID, actor.UserID, complaintAt)
	if err != nil {
		// Status+code legacy (400 diagnostic_failed), pesan
		// disanitasi Q5 (legacy err PG mentah, mis. FK/balapan).
		api.logErr("/api/anomalies/diagnostics", err)
		writeFase1Error(w, http.StatusBadRequest, "diagnostic_failed",
			"Something went wrong. Try again.")
		return
	}
	status := http.StatusAccepted
	if reused {
		status = http.StatusOK
	}
	writeFase1JSON(w, status, struct {
		Data   shapedRun `json:"data"`
		Reused bool      `json:"reused"`
	}{shapeDiagnosticRun(run, nil, nil), reused})
}

// validateStart meniru startDiagnosticSchema strict: customerId
// uuid wajib, complaintAt opsional datetime offset + refine
// -7 hari..+5 menit dari jam handler.
func (api *anomaliesDiagnosticsAPI) validateStart(
	values map[string]json.RawMessage, order []string,
	isObject bool, bodyKind string,
) (string, *time.Time, []validationDetail) {
	if !isObject {
		return "", nil, []validationDetail{{"",
			"Invalid input: expected object, received " + bodyKind}}
	}
	customerID, details := uuidFieldDetail("customerId", values)
	var complaintAt *time.Time
	if raw, present := values["complaintAt"]; present {
		if jsonKind(raw) != "string" {
			details = append(details, validationDetail{"complaintAt",
				"Invalid input: expected string, received " + jsonKind(raw)})
		} else {
			var s string
			_ = json.Unmarshal(raw, &s)
			t, err := time.Parse(time.RFC3339Nano, s)
			// Legacy zod transform new Date(v): presisi
			// milidetik, fraksi mikro terpotong sebelum refine.
			t = t.Truncate(time.Millisecond)
			if !diagnosticsDatetimeRe.MatchString(s) || err != nil {
				details = append(details, validationDetail{
					"complaintAt", "Invalid ISO datetime"})
			} else {
				now := api.now()
				if t.After(now.Add(5*time.Minute)) ||
					t.Before(now.Add(-7*24*time.Hour)) {
					details = append(details, validationDetail{
						"complaintAt",
						"Waktu keluhan harus dalam 7 hari terakhir dan tidak di masa depan."})
				} else {
					complaintAt = &t
				}
			}
		}
	}
	if d, ok := unrecognizedKeysDetail("", order,
		map[string]bool{"customerId": true, "complaintAt": true}); ok {
		details = append(details, d)
	}
	return customerID, complaintAt, details
}

func (api *anomaliesDiagnosticsAPI) detail(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("runId")
	if !zodUUIDRe.MatchString(runID) {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", "Invalid UUID"}})
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	run, findings, err := api.svc.Get(ctx, runID)
	if err != nil {
		// Pemetaan ulang satu-satunya persis legacy: error Get
		// apa pun -> 404 NOT_FOUND Indonesia.
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Diagnosa tidak ditemukan.")
		return
	}
	rules, err := api.svc.FirewallRules(ctx, runID)
	if err != nil {
		// Legacy: error query firewall Next -> 500 generik.
		api.sanitized500(w, "/api/anomalies/diagnostics/{runId}", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data shapedRun `json:"data"`
	}{shapeDiagnosticRun(*run, findings, rules)})
}

func (api *anomaliesDiagnosticsAPI) attach(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	// Urutan legacy: permission (guard) -> runId uuid -> body.
	runID := r.PathValue("runId")
	if !zodUUIDRe.MatchString(runID) {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", "Invalid UUID"}})
		return
	}
	values, order, isObject, bodyKind, ok := api.readBody(w, r,
		"/api/anomalies/diagnostics/{runId}/attach")
	if !ok {
		return
	}
	if !isObject {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"",
				"Invalid input: expected object, received " + bodyKind}})
		return
	}
	alertID, details := uuidFieldDetail("alertId", values)
	if d, ok := unrecognizedKeysDetail("", order,
		map[string]bool{"alertId": true}); ok {
		details = append(details, d)
	}
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	notes, err := api.svc.Attach(ctx, runID, alertID, actor.UserID)
	if err != nil {
		// Pesan domain Indonesia mesin apa adanya; error lain
		// (mis. no rows run) disanitasi Q5, code/status legacy.
		msg := err.Error()
		switch msg {
		case "run tidak memiliki pelanggan", "alert tidak ditemukan",
			"alert bukan milik pelanggan run ini":
		default:
			api.logErr("/api/anomalies/diagnostics/{runId}/attach", err)
			msg = "Something went wrong. Try again."
		}
		writeFase1Error(w, http.StatusBadRequest, "attach_failed", msg)
		return
	}
	// Duplikasi ticketNotes saudara persis legacy.
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			TicketNotes string `json:"ticketNotes"`
		} `json:"data"`
		TicketNotes string `json:"ticketNotes"`
	}{Data: struct {
		TicketNotes string `json:"ticketNotes"`
	}{notes}, TicketNotes: notes})
}

func (api *anomaliesDiagnosticsAPI) getPolicy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	p, err := api.svc.Policy(ctx)
	if err != nil {
		api.sanitized500(w, "/api/anomalies/diagnostics/policy", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data diagnostics.Policy `json:"data"`
	}{p})
}

func (api *anomaliesDiagnosticsAPI) putPolicy(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, order, isObject, bodyKind, ok := api.readBody(w, r,
		"/api/anomalies/diagnostics/policy")
	if !ok {
		return
	}
	policy, details := validatePolicyBody(values, order, isObject, bodyKind)
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	// Audit nol persis legacy (Q3 blocker flag policy).
	saved, err := api.svc.UpdatePolicy(ctx, policy, actor.UserID)
	if err != nil {
		msg := err.Error()
		switch msg {
		case "dedupeMinutes harus 1–1440", "massThreshold harus 2–1000",
			"massWindowMinutes harus 1–60":
		default:
			api.logErr("/api/anomalies/diagnostics/policy", err)
			msg = "Something went wrong. Try again."
		}
		writeFase1Error(w, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data diagnostics.Policy `json:"data"`
	}{saved})
}

// validatePolicyBody meniru diagnosticPolicySchema strict:
// keenam field wajib, 3 boolean, int range persis.
func validatePolicyBody(values map[string]json.RawMessage, order []string,
	isObject bool, bodyKind string) (diagnostics.Policy, []validationDetail) {
	var p diagnostics.Policy
	if !isObject {
		return p, []validationDetail{{"",
			"Invalid input: expected object, received " + bodyKind}}
	}
	var details []validationDetail
	bools := []struct {
		field string
		dst   *bool
	}{
		{"triggerAlert", &p.TriggerAlert},
		{"triggerTicket", &p.TriggerTicket},
		{"triggerBilling", &p.TriggerBilling},
	}
	for _, b := range bools {
		raw, present := values[b.field]
		if !present {
			details = append(details, validationDetail{b.field,
				"Invalid input: expected boolean, received undefined"})
			continue
		}
		if jsonKind(raw) != "boolean" {
			details = append(details, validationDetail{b.field,
				"Invalid input: expected boolean, received " + jsonKind(raw)})
			continue
		}
		_ = json.Unmarshal(raw, b.dst)
	}
	ints := []struct {
		field    string
		min, max float64
		dst      *int
	}{
		{"dedupeMinutes", 1, 1440, &p.DedupeMinutes},
		{"massThreshold", 2, 1000, &p.MassThreshold},
		{"massWindowMinutes", 1, 60, &p.MassWindowMinutes},
	}
	for _, spec := range ints {
		raw, present := values[spec.field]
		if !present {
			details = append(details, validationDetail{spec.field,
				"Invalid input: expected number, received undefined"})
			continue
		}
		v, isNum := jsonNumber(raw)
		if !isNum || math.IsInf(v, 0) || math.IsNaN(v) {
			details = append(details, expectedNumberDetail(spec.field, raw))
			continue
		}
		if v != math.Trunc(v) {
			details = append(details, validationDetail{spec.field,
				"Invalid input: expected int, received number"})
			continue
		}
		if v > 9007199254740991 {
			details = append(details, validationDetail{spec.field,
				"Too big: expected int to be <=9007199254740991"})
		}
		if v < -9007199254740991 {
			details = append(details, validationDetail{spec.field,
				"Too small: expected int to be >=-9007199254740991"})
		}
		if v < spec.min {
			details = append(details, validationDetail{spec.field,
				"Too small: expected number to be >=" +
					strconv.FormatFloat(spec.min, 'f', -1, 64)})
		}
		if v > spec.max {
			details = append(details, validationDetail{spec.field,
				"Too big: expected number to be <=" +
					strconv.FormatFloat(spec.max, 'f', -1, 64)})
		}
		*spec.dst = int(v)
	}
	known := map[string]bool{}
	for _, b := range bools {
		known[b.field] = true
	}
	for _, spec := range ints {
		known[spec.field] = true
	}
	if d, ok := unrecognizedKeysDetail("", order, known); ok {
		details = append(details, d)
	}
	return p, details
}

// readBody urutan readJson legacy: Content-Type 415 -> cap 413
// (tercatat) -> JSON 400. Log templat path saja (runId redaksi).
func (api *anomaliesDiagnosticsAPI) readBody(w http.ResponseWriter,
	r *http.Request, template string,
) (map[string]json.RawMessage, []string, bool, string, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType,
			"UNSUPPORTED_MEDIA_TYPE", "Send an application/json body.")
		return nil, nil, false, "", false
	}
	body, tooLarge, err := readCappedBody(r, diagnosticsBodyCap)
	if err != nil {
		api.logErr(template, err)
		writeFase1Error(w, http.StatusInternalServerError,
			"INTERNAL_ERROR", "Something went wrong. Try again.")
		return nil, nil, false, "", false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, nil, false, "", false
	}
	values, order, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		writeFase1Error(w, http.StatusBadRequest, "INVALID_JSON",
			"Send valid JSON.")
		return nil, nil, false, "", false
	}
	kind := "object"
	if !isObject {
		kind = jsonKind(body)
	}
	return values, order, isObject, kind, true
}
