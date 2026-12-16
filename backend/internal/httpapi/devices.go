package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 4 devices 8 endpoint Jalur A. Permission apa adanya (Q2):
// semua sesi boleh kecuali POST test = router:manage. Audit baru
// tepat 1 relations/test (Q3). Error relations/tree datar, sisanya
// bersarang, persis legacy.

const devicesBodyCap = 256 << 10

type DevicesStore interface {
	ListDevices(ctx context.Context) ([]store.RouterDevice, []store.OltDevice, error)
	DevicesStatus(ctx context.Context, now time.Time) (*store.DevicesStatus, error)
	ListRelations(ctx context.Context, filter store.RelationFilter) ([]store.DeviceRelationDetail, error)
	CreateRelation(ctx context.Context, in store.CreateRelationInput) (*store.RelationResult, error)
	UpdateRelation(ctx context.Context, id string, in store.UpdateRelationInput) (*store.RelationResult, error)
	DeleteRelation(ctx context.Context, id string) (*store.RelationResult, error)
	HierarchyTree(ctx context.Context, rootID string) ([]*store.HierarchyNode, error)
	SaveTestResult(ctx context.Context, row store.TestResultRow) error
}

// DeviceProber memisahkan mesin probe agar tes handler bisa
// menghitung dial (nol dial sebelum permission/validasi lolos).
type DeviceProber interface {
	Probe(ctx context.Context, req deviceprobe.Request) deviceprobe.Result
}

type devicesAPI struct {
	store  DevicesStore
	prober DeviceProber
	logger *slog.Logger
	now    func() time.Time
}

func registerDevices(mux *http.ServeMux, opts Options) {
	prober := opts.DeviceProber
	if prober == nil {
		prober = deviceprobe.New()
	}
	api := &devicesAPI{store: opts.Devices, prober: prober,
		logger: batch2Logger(opts), now: batch2Now(opts)}
	guard := opts.Guard
	mux.Handle("GET /api/devices", guard.RequireSession()(http.HandlerFunc(api.list)))
	mux.Handle("GET /api/devices/status", guard.RequireSession()(http.HandlerFunc(api.status)))
	mux.Handle("GET /api/devices/hierarchy/tree", guard.RequireSession()(http.HandlerFunc(api.tree)))
	mux.Handle("GET /api/devices/relations", guard.RequireSession()(http.HandlerFunc(api.listRelations)))
	mux.Handle("POST /api/devices/relations", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "devices.relations.create"})(
			http.HandlerFunc(api.createRelation))))
	mux.Handle("PATCH /api/devices/relations/{id}", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "devices.relations.update"})(
			http.HandlerFunc(api.updateRelation))))
	mux.Handle("DELETE /api/devices/relations/{id}", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "devices.relations.delete"})(
			http.HandlerFunc(api.deleteRelation))))
	mux.Handle("POST /api/devices/test",
		guard.RequirePermission([]auth.Permission{auth.PermRouterManage})(
			guard.WithAudit(AuditOptions{Action: "devices.test"})(
				http.HandlerFunc(api.test))))
	mux.Handle("/api/devices", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/devices/status", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/devices/hierarchy/tree", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/devices/relations", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/devices/relations/{id}", methodNotAllowed("PATCH, DELETE"))
	mux.Handle("/api/devices/test", methodNotAllowed("POST"))
}

func (api *devicesAPI) internalError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("devices handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// Error datar relations/tree memakai writeFlatError tutorial.
func writeFlat500(w http.ResponseWriter, message string, err error) {
	detail := "Internal Server Error"
	if err != nil {
		detail = err.Error()
	}
	writeFase1JSON(w, http.StatusInternalServerError, struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}{message, detail})
}

// writeFlat500Raw sama, tetapi message sudah literal string JSON
// (pesan V8 bisa memuat lone surrogate yang tak terwakili string Go).
func writeFlat500Raw(w http.ResponseWriter, message string, detail json.RawMessage) {
	writeFase1JSON(w, http.StatusInternalServerError, struct {
		Error   string          `json:"error"`
		Message json.RawMessage `json:"message"`
	}{message, detail})
}

// zodFormat meniru error.format(): _errors dulu, field urutan skema.
type zodFieldErrors struct {
	field  string
	errors []string
}
type zodFormat struct {
	root   []string
	fields []zodFieldErrors
}

func (z zodFormat) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(`{"_errors":`)
	root := z.root
	if root == nil {
		root = []string{}
	}
	b, _ := json.Marshal(root)
	buf.Write(b)
	for _, f := range z.fields {
		if len(f.errors) == 0 {
			continue
		}
		buf.WriteByte(',')
		k, _ := json.Marshal(f.field)
		buf.Write(k)
		buf.WriteString(`:{"_errors":`)
		b, _ := json.Marshal(f.errors)
		buf.Write(b)
		buf.WriteByte('}')
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func (z zodFormat) hasErrors() bool {
	if len(z.root) > 0 {
		return true
	}
	for _, f := range z.fields {
		if len(f.errors) > 0 {
			return true
		}
	}
	return false
}

func writeFlatValidation(w http.ResponseWriter, message string, details zodFormat) {
	writeFase1JSON(w, http.StatusBadRequest, struct {
		Error   string    `json:"error"`
		Details zodFormat `json:"details"`
	}{message, details})
}

func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := fase1.FormatISOms(*t)
	return &s
}

// --- GET /api/devices ---

type routerDeviceJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Host       string  `json:"host"`
	Username   string  `json:"username"`
	Status     string  `json:"status"`
	LastSeenAt *string `json:"lastSeenAt"`
	CreatedAt  string  `json:"createdAt"`
}
type oltDeviceJSON struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Host         string  `json:"host"`
	Brand        string  `json:"brand"`
	Driver       string  `json:"driver"`
	Username     string  `json:"username"`
	Status       string  `json:"status"`
	LastSeenAt   *string `json:"lastSeenAt"`
	CreatedAt    string  `json:"createdAt"`
	PonPortCount int64   `json:"ponPortCount"`
	OnuTotal     int64   `json:"onuTotal"`
	OnuOnline    int64   `json:"onuOnline"`
}

func (api *devicesAPI) list(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	routers, olts, err := api.store.ListDevices(ctx)
	if err != nil {
		api.internalError(w, "/api/devices", err)
		return
	}
	routerJSON := make([]routerDeviceJSON, 0, len(routers))
	for _, d := range routers {
		routerJSON = append(routerJSON, routerDeviceJSON{
			d.ID, d.Name, d.Host, d.Username, d.Status,
			isoPtr(d.LastSeenAt), fase1.FormatISOms(d.CreatedAt)})
	}
	oltJSON := make([]oltDeviceJSON, 0, len(olts))
	for _, d := range olts {
		oltJSON = append(oltJSON, oltDeviceJSON{
			d.ID, d.Name, d.Host, d.Brand, d.Driver, d.Username, d.Status,
			isoPtr(d.LastSeenAt), fase1.FormatISOms(d.CreatedAt),
			d.PonPortCount, d.OnuTotal, d.OnuOnline})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Routers []routerDeviceJSON `json:"routers"`
			Olts    []oltDeviceJSON    `json:"olts"`
			Total   int                `json:"total"`
		} `json:"data"`
	}{Data: struct {
		Routers []routerDeviceJSON `json:"routers"`
		Olts    []oltDeviceJSON    `json:"olts"`
		Total   int                `json:"total"`
	}{routerJSON, oltJSON, len(routerJSON) + len(oltJSON)}})
}

// --- GET /api/devices/status ---

type deviceStatusJSON struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Host           string  `json:"host"`
	Status         string  `json:"status"`
	LastSeenAt     *string `json:"lastSeenAt"`
	LastCheckedAt  *string `json:"lastCheckedAt"`
	LastTestStatus *string `json:"lastTestStatus"`
	Reachability   string  `json:"reachability"`
	LatencyMs      *int    `json:"latencyMs"`
}

func (api *devicesAPI) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.DevicesStatus(ctx, api.now())
	if err != nil {
		api.internalError(w, "/api/devices/status", err)
		return
	}
	convert := func(items []store.DeviceStatusItem) []deviceStatusJSON {
		out := make([]deviceStatusJSON, 0, len(items))
		for _, i := range items {
			out = append(out, deviceStatusJSON{
				i.ID, i.Name, i.Host, i.Status, isoPtr(i.LastSeenAt),
				isoPtr(i.LastCheckedAt), i.LastTestStatus, i.Reachability,
				i.LatencyMs})
		}
		return out
	}
	s := result.Summary
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Routers []deviceStatusJSON `json:"routers"`
			Olts    []deviceStatusJSON `json:"olts"`
			Summary struct {
				TotalRouters   int    `json:"totalRouters"`
				OnlineRouters  int    `json:"onlineRouters"`
				OfflineRouters int    `json:"offlineRouters"`
				TotalOlts      int    `json:"totalOlts"`
				OnlineOlts     int    `json:"onlineOlts"`
				OfflineOlts    int    `json:"offlineOlts"`
				TotalDevices   int    `json:"totalDevices"`
				TotalReachable int    `json:"totalReachable"`
				CheckedAt      string `json:"checkedAt"`
			} `json:"summary"`
		} `json:"data"`
	}{Data: struct {
		Routers []deviceStatusJSON `json:"routers"`
		Olts    []deviceStatusJSON `json:"olts"`
		Summary struct {
			TotalRouters   int    `json:"totalRouters"`
			OnlineRouters  int    `json:"onlineRouters"`
			OfflineRouters int    `json:"offlineRouters"`
			TotalOlts      int    `json:"totalOlts"`
			OnlineOlts     int    `json:"onlineOlts"`
			OfflineOlts    int    `json:"offlineOlts"`
			TotalDevices   int    `json:"totalDevices"`
			TotalReachable int    `json:"totalReachable"`
			CheckedAt      string `json:"checkedAt"`
		} `json:"summary"`
	}{
		Routers: convert(result.Routers),
		Olts:    convert(result.Olts),
		Summary: struct {
			TotalRouters   int    `json:"totalRouters"`
			OnlineRouters  int    `json:"onlineRouters"`
			OfflineRouters int    `json:"offlineRouters"`
			TotalOlts      int    `json:"totalOlts"`
			OnlineOlts     int    `json:"onlineOlts"`
			OfflineOlts    int    `json:"offlineOlts"`
			TotalDevices   int    `json:"totalDevices"`
			TotalReachable int    `json:"totalReachable"`
			CheckedAt      string `json:"checkedAt"`
		}{s.TotalRouters, s.OnlineRouters, s.OfflineRouters, s.TotalOlts,
			s.OnlineOlts, s.OfflineOlts, s.TotalDevices, s.TotalReachable,
			fase1.FormatISOms(s.CheckedAt)},
	}})
}

// --- relations ---

var (
	relationTypes  = []string{"hierarchy", "feeder", "backup", "distribution"}
	relationStatus = []string{"active", "standby", "maintenance"}
)

type relationJSON struct {
	ID           string          `json:"id"`
	ParentID     string          `json:"parentId"`
	ChildID      string          `json:"childId"`
	RelationType string          `json:"relationType"`
	ParentPort   *string         `json:"parentPort"`
	ChildPort    *string         `json:"childPort"`
	Status       string          `json:"status"`
	Details      json.RawMessage `json:"details"`
	CreatedAt    string          `json:"createdAt"`
	UpdatedAt    string          `json:"updatedAt"`
}

func toRelationJSON(r store.DeviceRelation) relationJSON {
	details := r.Details
	if details == nil {
		details = json.RawMessage("null")
	}
	return relationJSON{r.ID, r.ParentID, r.ChildID, r.RelationType,
		r.ParentPort, r.ChildPort, r.Status, details,
		fase1.FormatISOms(r.CreatedAt), fase1.FormatISOms(r.UpdatedAt)}
}

type relationDetailJSON struct {
	ID           string          `json:"id"`
	ParentID     string          `json:"parentId"`
	ParentName   string          `json:"parentName"`
	ParentType   string          `json:"parentType"`
	ChildID      string          `json:"childId"`
	ChildName    string          `json:"childName"`
	ChildType    string          `json:"childType"`
	RelationType string          `json:"relationType"`
	ParentPort   *string         `json:"parentPort"`
	ChildPort    *string         `json:"childPort"`
	Status       string          `json:"status"`
	Details      json.RawMessage `json:"details"`
	CreatedAt    string          `json:"createdAt"`
	UpdatedAt    string          `json:"updatedAt"`
}

// firstQueryValue meniru searchParams.get: nilai pertama menang.
func firstQueryValue(raw, key string) (string, bool) {
	for _, p := range parseRawQuery(raw) {
		if p.key == key {
			return p.value, true
		}
	}
	return "", false
}

func (api *devicesAPI) listRelations(w http.ResponseWriter, r *http.Request) {
	var filter store.RelationFilter
	var format zodFormat
	// Urutan field skema: deviceId,parentId,childId,relationType,status.
	for _, field := range []string{"deviceId", "parentId", "childId", "relationType", "status"} {
		value, present := firstQueryValue(r.URL.RawQuery, field)
		if !present || value == "" {
			continue // route: "" -> undefined
		}
		switch field {
		case "deviceId":
			filter.DeviceID = fase1.JSTrim(value)
		case "parentId":
			filter.ParentID = fase1.JSTrim(value)
		case "childId":
			filter.ChildID = fase1.JSTrim(value)
		case "relationType":
			if inEnum(value, relationTypes) {
				filter.RelationType = value
			} else {
				format.fields = append(format.fields, zodFieldErrors{field,
					[]string{enumDetail(field, relationTypes).Message}})
			}
		case "status":
			if inEnum(value, relationStatus) {
				filter.Status = value
			} else {
				format.fields = append(format.fields, zodFieldErrors{field,
					[]string{enumDetail(field, relationStatus).Message}})
			}
		}
	}
	if format.hasErrors() {
		writeFlatValidation(w, "Parameter filter relasi tidak valid.", format)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	relations, err := api.store.ListRelations(ctx, filter)
	if err != nil {
		api.logger.Error("devices handler gagal", "path", "/api/devices/relations",
			"errorClass", fmt.Sprintf("%T", err))
		writeFlat500(w, "Gagal memuat daftar relasi perangkat.", err)
		return
	}
	data := make([]relationDetailJSON, 0, len(relations))
	for _, rel := range relations {
		base := toRelationJSON(rel.DeviceRelation)
		data = append(data, relationDetailJSON{
			base.ID, base.ParentID, rel.ParentName, rel.ParentType,
			base.ChildID, rel.ChildName, rel.ChildType, base.RelationType,
			base.ParentPort, base.ChildPort, base.Status, base.Details,
			base.CreatedAt, base.UpdatedAt})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data  []relationDetailJSON `json:"data"`
		Total int                  `json:"total"`
	}{data, len(data)})
}

// readRelationsBody: Content-Type diabaikan, cap 413 bersarang,
// JSON rusak = 500 datar pesan SyntaxError ala V8.
func (api *devicesAPI) readRelationsBody(w http.ResponseWriter, r *http.Request, flatMessage string) (map[string]json.RawMessage, bool, string, bool) {
	body, tooLarge, err := readCappedBody(r, devicesBodyCap)
	if err != nil {
		writeFlat500(w, flatMessage, err)
		return nil, false, "", false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
			"Body permintaan terlalu besar.")
		return nil, false, "", false
	}
	rawBody := body          // asli untuk pesan V8: decode menelan 1 BOM saja
	body = trimUTF8BOM(body) // request.json legacy menelan BOM awal
	values, _, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		writeFlat500Raw(w, flatMessage, jsJSONErrorMessage(rawBody))
		return nil, false, "", false
	}
	kind := "object"
	if !isObject {
		kind = jsonKind(body)
	}
	return values, isObject, kind, true
}

func annotateRelationAudit(r *http.Request, rel *store.DeviceRelation) {
	if rel == nil {
		return
	}
	AnnotateAudit(r.Context(), rel.ID, map[string]any{
		"parentId": rel.ParentID, "childId": rel.ChildID,
		"relationType": rel.RelationType, "status": rel.Status,
	})
}

func (api *devicesAPI) createRelation(w http.ResponseWriter, r *http.Request) {
	values, isObject, kind, ok := api.readRelationsBody(w, r,
		"Gagal menyimpan relasi perangkat.")
	if !ok {
		return
	}
	input, format := validateCreateRelation(values, isObject, kind)
	if format.hasErrors() {
		writeFlatValidation(w, "Data relasi perangkat tidak valid.", format)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.CreateRelation(ctx, input)
	if err != nil {
		api.logger.Error("devices handler gagal", "path", "/api/devices/relations",
			"errorClass", fmt.Sprintf("%T", err))
		writeFlat500(w, "Gagal menyimpan relasi perangkat.", err)
		return
	}
	if result.Rejected {
		writeFlatError(w, http.StatusUnprocessableEntity, result.Message)
		return
	}
	annotateRelationAudit(r, result.Relation)
	writeFase1JSON(w, http.StatusCreated, struct {
		Success bool         `json:"success"`
		Message string       `json:"message"`
		Data    relationJSON `json:"data"`
	}{true, result.Message, toRelationJSON(*result.Relation)})
}

func validateCreateRelation(values map[string]json.RawMessage, isObject bool, kind string) (store.CreateRelationInput, zodFormat) {
	var input store.CreateRelationInput
	input.RelationType = "hierarchy"
	input.Status = "active"
	if !isObject {
		return input, zodFormat{root: []string{
			"Invalid input: expected object, received " + kind}}
	}
	var format zodFormat
	add := func(field string, errs []string) {
		if len(errs) > 0 {
			format.fields = append(format.fields, zodFieldErrors{field, errs})
		}
	}
	parentIsString, childIsString := false, false
	otherErrors := false
	// parentId
	if raw, present := values["parentId"]; !present {
		add("parentId", []string{"ID perangkat induk (parent) wajib diisi."})
	} else if s, isString := jsonString(raw); !isString {
		add("parentId", []string{"ID perangkat induk (parent) wajib diisi."})
	} else {
		parentIsString = true
		input.ParentID = fase1.JSTrim(s)
		if fase1.JSStringLength(input.ParentID) < 1 {
			add("parentId", []string{"ID perangkat induk tidak boleh kosong."})
		}
	}
	if raw, present := values["childId"]; !present {
		add("childId", []string{"ID perangkat anak (child) wajib diisi."})
	} else if s, isString := jsonString(raw); !isString {
		add("childId", []string{"ID perangkat anak (child) wajib diisi."})
	} else {
		childIsString = true
		input.ChildID = fase1.JSTrim(s)
		if fase1.JSStringLength(input.ChildID) < 1 {
			add("childId", []string{"ID perangkat anak tidak boleh kosong."})
		}
	}
	if raw, present := values["relationType"]; present {
		if s, isString := jsonString(raw); isString && inEnum(s, relationTypes) {
			input.RelationType = s
		} else {
			otherErrors = true
			add("relationType", []string{
				"Tipe relasi harus salah satu dari: hierarchy, feeder, backup, distribution."})
		}
	}
	for _, field := range []string{"parentPort", "childPort"} {
		raw, present := values[field]
		if !present {
			continue
		}
		s, isString := jsonString(raw)
		if !isString {
			otherErrors = true
			add(field, []string{"Invalid input: expected string, received " + jsonKind(raw)})
			continue
		}
		trimmed := fase1.JSTrim(s)
		if fase1.JSStringLength(trimmed) > 100 {
			otherErrors = true
			add(field, []string{"Too big: expected string to have <=100 characters"})
			continue
		}
		if field == "parentPort" {
			input.ParentPort = &trimmed
		} else {
			input.ChildPort = &trimmed
		}
	}
	if raw, present := values["status"]; present {
		if s, isString := jsonString(raw); isString && inEnum(s, relationStatus) {
			input.Status = s
		} else {
			otherErrors = true
			add("status", []string{
				"Status relasi harus salah satu dari: active, standby, maintenance."})
		}
	}
	if raw, present := values["details"]; present {
		if jsonKind(raw) != "object" {
			otherErrors = true
			add("details", []string{
				"Invalid input: expected record, received " + jsonKind(raw)})
		} else {
			input.Details = raw
		}
	}
	// Refine self-reference: jalan bila kedua id string dan field
	// lain bersih (snapshot zod); menempel di childId sesudah min.
	if parentIsString && childIsString && !otherErrors &&
		input.ParentID == input.ChildID {
		found := false
		for i := range format.fields {
			if format.fields[i].field == "childId" {
				format.fields[i].errors = append(format.fields[i].errors,
					"Perangkat tidak boleh menjadi induk dari dirinya sendiri (self-reference dilarang).")
				found = true
			}
		}
		if !found {
			// Sisipkan sesudah parentId agar urutan skema terjaga.
			idx := 0
			for idx < len(format.fields) && format.fields[idx].field == "parentId" {
				idx++
			}
			entry := zodFieldErrors{"childId", []string{
				"Perangkat tidak boleh menjadi induk dari dirinya sendiri (self-reference dilarang)."}}
			format.fields = append(format.fields, zodFieldErrors{})
			copy(format.fields[idx+1:], format.fields[idx:])
			format.fields[idx] = entry
		}
	}
	return input, format
}

func (api *devicesAPI) updateRelation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeFlatError(w, http.StatusBadRequest, "ID relasi wajib disertakan.")
		return
	}
	values, isObject, kind, ok := api.readRelationsBody(w, r,
		"Gagal memperbarui relasi perangkat.")
	if !ok {
		return
	}
	input, format := validateUpdateRelation(values, isObject, kind)
	if format.hasErrors() {
		writeFlatValidation(w, "Data pembaruan relasi tidak valid.", format)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.UpdateRelation(ctx, id, input)
	if err != nil {
		api.logger.Error("devices handler gagal", "path", "/api/devices/relations/{id}",
			"errorClass", fmt.Sprintf("%T", err))
		writeFlat500(w, "Gagal memperbarui relasi perangkat.", err)
		return
	}
	if result.Rejected {
		writeFlatError(w, http.StatusNotFound, result.Message)
		return
	}
	annotateRelationAudit(r, result.Relation)
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool         `json:"success"`
		Message string       `json:"message"`
		Data    relationJSON `json:"data"`
	}{true, result.Message, toRelationJSON(*result.Relation)})
}

func validateUpdateRelation(values map[string]json.RawMessage, isObject bool, kind string) (store.UpdateRelationInput, zodFormat) {
	var input store.UpdateRelationInput
	if !isObject {
		return input, zodFormat{root: []string{
			"Invalid input: expected object, received " + kind}}
	}
	var format zodFormat
	add := func(field string, errs []string) {
		if len(errs) > 0 {
			format.fields = append(format.fields, zodFieldErrors{field, errs})
		}
	}
	if raw, present := values["relationType"]; present {
		if s, isString := jsonString(raw); isString && inEnum(s, relationTypes) {
			input.RelationType = &s
		} else {
			add("relationType", []string{enumDetail("relationType", relationTypes).Message})
		}
	}
	for _, field := range []string{"parentPort", "childPort"} {
		raw, present := values[field]
		if !present {
			continue
		}
		var value *string
		if jsonKind(raw) == "null" {
			value = nil
		} else if s, isString := jsonString(raw); !isString {
			add(field, []string{"Invalid input: expected string, received " + jsonKind(raw)})
			continue
		} else {
			trimmed := fase1.JSTrim(s)
			if fase1.JSStringLength(trimmed) > 100 {
				add(field, []string{"Too big: expected string to have <=100 characters"})
				continue
			}
			value = &trimmed
		}
		if field == "parentPort" {
			input.ParentPort = &value
		} else {
			input.ChildPort = &value
		}
	}
	if raw, present := values["status"]; present {
		if s, isString := jsonString(raw); isString && inEnum(s, relationStatus) {
			input.Status = &s
		} else {
			add("status", []string{enumDetail("status", relationStatus).Message})
		}
	}
	if raw, present := values["details"]; present {
		if jsonKind(raw) != "object" {
			add("details", []string{
				"Invalid input: expected record, received " + jsonKind(raw)})
		} else {
			input.Details = raw
		}
	}
	return input, format
}

func (api *devicesAPI) deleteRelation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeFlatError(w, http.StatusBadRequest, "ID relasi wajib disertakan.")
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.DeleteRelation(ctx, id)
	if err != nil {
		api.logger.Error("devices handler gagal", "path", "/api/devices/relations/{id}",
			"errorClass", fmt.Sprintf("%T", err))
		writeFlat500(w, "Gagal menghapus relasi perangkat.", err)
		return
	}
	if result.Rejected {
		writeFlatError(w, http.StatusNotFound, result.Message)
		return
	}
	annotateRelationAudit(r, result.Relation)
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}{true, result.Message})
}

// --- GET hierarchy/tree ---

type hierarchyNodeJSON struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Type         string              `json:"type"`
	Status       string              `json:"status"`
	Latitude     float64             `json:"latitude"`
	Longitude    float64             `json:"longitude"`
	Capacity     *int                `json:"capacity"`
	UsedCapacity *int                `json:"usedCapacity"`
	ParentID     *string             `json:"parentId"`
	ParentPort   *string             `json:"parentPort"`
	ChildPort    *string             `json:"childPort"`
	RelationType string              `json:"relationType"`
	Children     []hierarchyNodeJSON `json:"children"`
}

func toHierarchyJSON(node *store.HierarchyNode) hierarchyNodeJSON {
	children := make([]hierarchyNodeJSON, 0, len(node.Children))
	for _, child := range node.Children {
		children = append(children, toHierarchyJSON(child))
	}
	return hierarchyNodeJSON{
		node.ID, node.Name, node.Type, node.Status, node.Latitude,
		node.Longitude, node.Capacity, node.UsedCapacity, node.ParentID,
		node.ParentPort, node.ChildPort, node.RelationType, children}
}

// circularJSONMessage meniru pesan TypeError JSON.stringify V8 untuk
// siklus children: mulai di simpul yang berulang, indeks anak pertama
// jalur siklus, elipsis bila siklus >=3 simpul, indeks penutup.
func circularJSONMessage(length, firstIndex, lastIndex int) string {
	var b strings.Builder
	b.WriteString("Converting circular structure to JSON\n" +
		"    --> starting at object with constructor 'Object'\n" +
		"    |     property 'children' -> object with constructor 'Array'\n")
	if length == 2 {
		fmt.Fprintf(&b, "    |     index %d -> object with constructor 'Object'\n"+
			"    |     property 'children' -> object with constructor 'Array'\n",
			firstIndex)
	} else if length >= 3 {
		fmt.Fprintf(&b, "    |     index %d -> object with constructor 'Object'\n"+
			"    |     ...\n"+
			"    |     property 'children' -> object with constructor 'Array'\n",
			firstIndex)
	}
	fmt.Fprintf(&b, "    --- index %d closes the circle", lastIndex)
	return b.String()
}

func (api *devicesAPI) tree(w http.ResponseWriter, r *http.Request) {
	rootID, _ := firstQueryValue(r.URL.RawQuery, "rootId")
	ctx, cancel := batch2Context(r)
	defer cancel()
	roots, err := api.store.HierarchyTree(ctx, rootID)
	if err != nil {
		api.logger.Error("devices handler gagal", "path", "/api/devices/hierarchy/tree",
			"errorClass", fmt.Sprintf("%T", err))
		if errors.Is(err, store.ErrHierarchyCycle) {
			length, first, last := 1, 0, 0
			var cycle *store.HierarchyCycleError
			if errors.As(err, &cycle) {
				length, first, last = cycle.Length, cycle.FirstIndex, cycle.LastIndex
			}
			writeFlat500(w, "Gagal memuat pohon hierarki perangkat.",
				errors.New(circularJSONMessage(length, first, last)))
			return
		}
		writeFlat500(w, "Gagal memuat pohon hierarki perangkat.", err)
		return
	}
	data := make([]hierarchyNodeJSON, 0, len(roots))
	for _, root := range roots {
		data = append(data, toHierarchyJSON(root))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data       []hierarchyNodeJSON `json:"data"`
		TotalRoots int                 `json:"totalRoots"`
	}{data, len(data)})
}

// --- POST /api/devices/test ---

type testInput struct {
	typ      string
	mode     string
	host     string
	port     *int
	username string
	password string
	useTLS   *bool
}

// validateTestInput meniru testDeviceConnectionSchema strict;
// gagal apa pun = 422 tanpa details.
func validateTestInput(values map[string]json.RawMessage, isObject bool) (testInput, bool) {
	var in testInput
	in.mode = "real"
	if !isObject {
		return in, false
	}
	known := map[string]bool{"type": true, "mode": true, "host": true,
		"port": true, "username": true, "password": true, "useTls": true,
		"brand": true, "driver": true}
	for key := range values {
		if !known[key] {
			return in, false
		}
	}
	raw, present := values["type"]
	if !present {
		return in, false
	}
	if s, ok := jsonString(raw); !ok ||
		!inEnum(s, []string{"mikrotik", "olt", "genieacs", "billing"}) {
		return in, false
	} else {
		in.typ = s
	}
	if raw, present := values["mode"]; present {
		s, ok := jsonString(raw)
		if !ok || !inEnum(s, []string{"simulator", "real"}) {
			return in, false
		}
		in.mode = s
	}
	raw, present = values["host"]
	if !present {
		return in, false
	}
	if s, ok := jsonString(raw); !ok {
		return in, false
	} else {
		in.host = fase1.JSTrim(s)
		if n := fase1.JSStringLength(in.host); n < 1 || n > 255 {
			return in, false
		}
	}
	if raw, present := values["port"]; present {
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil ||
			math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) ||
			f < 1 || f > 65535 {
			return in, false
		}
		p := int(f)
		in.port = &p
	}
	if raw, present := values["username"]; present {
		s, ok := jsonString(raw)
		if !ok {
			return in, false
		}
		in.username = fase1.JSTrim(s)
		if fase1.JSStringLength(in.username) > 100 {
			return in, false
		}
	}
	if raw, present := values["password"]; present {
		s, ok := jsonString(raw)
		if !ok || fase1.JSStringLength(s) > 100 {
			return in, false
		}
		in.password = s
	}
	if raw, present := values["useTls"]; present {
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return in, false
		}
		in.useTLS = &b
	}
	for _, field := range []string{"brand", "driver"} {
		if raw, present := values[field]; present {
			s, ok := jsonString(raw)
			if !ok || fase1.JSStringLength(s) > 50 {
				return in, false
			}
			// Diterima validator, dibuang route (paritas).
		}
	}
	return in, true
}

func (api *devicesAPI) test(w http.ResponseWriter, r *http.Request) {
	// Permission sudah diperiksa guard sebelum body/koneksi.
	values, _, isObject, _, ok := readBatch3Body(w, r, devicesBodyCap,
		api.logger, "devices")
	if !ok {
		return
	}
	in, valid := validateTestInput(values, isObject)
	if !valid {
		writeFase1Error(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR",
			"Check the supplied fields.")
		return
	}
	// Wrapper service: presedensi port/TLS janggal ditiru persis.
	target := deviceprobe.ParseTarget(in.host)
	tlsWrapper := in.port != nil && *in.port == 443
	if in.useTLS != nil {
		tlsWrapper = *in.useTLS
	}
	if target != nil && target.UseTLS != nil {
		tlsWrapper = *target.UseTLS
	}
	portWrapper := deviceprobe.DefaultPortFor(in.typ, tlsWrapper)
	if target != nil && target.Port != nil {
		portWrapper = *target.Port
	}
	if in.port != nil {
		portWrapper = *in.port
	}

	ctx, cancel := batch2Context(r)
	defer cancel()
	result := api.prober.Probe(ctx, deviceprobe.Request{
		Type: in.typ, Host: in.host, Port: portWrapper,
		Username: in.username, Password: in.password,
		Mode: in.mode, UseTLS: in.useTLS,
	})

	// Riwayat sesudah probe, gagal simpan ditelan (paritas).
	dbHost := in.host
	if target != nil {
		dbHost = target.Host
	}
	dbHost = deviceprobe.RedactSecrets(dbHost, in.username, in.password)
	var username *string
	if in.username != "" {
		username = &in.username
	}
	details := json.RawMessage(`{}`)
	if result.Data != nil {
		if b, err := json.Marshal(result.Data); err == nil {
			details = b
		}
	}
	_ = api.store.SaveTestResult(ctx, store.TestResultRow{
		DeviceType: in.typ, Host: dbHost, Port: portWrapper,
		Username: username, EndpointTested: result.EndpointTested,
		Mode: in.mode, Status: result.Status, Code: result.Code,
		StatusCode: result.StatusCode, Message: result.Message,
		LatencyMs: result.LatencyMs, OK: result.OK, Details: details,
		TestedAt: time.Unix(result.Timestamp, 0).UTC(),
	})

	auditHost := "-"
	auditPort := portWrapper
	if result.ParsedOK {
		auditHost = result.ProbedHost
		auditPort = result.ProbedPort
	}
	AnnotateAudit(r.Context(), "/api/devices/test", map[string]any{
		"type": in.typ, "host": auditHost, "port": auditPort,
		"mode": in.mode, "code": result.Code,
	})

	// {success:true,data:{...result,type,mode}} urutan kunci persis.
	resultJSON, _ := json.Marshal(result)
	var buf bytes.Buffer
	buf.WriteString(`{"success":true,"data":`)
	buf.Write(resultJSON[:len(resultJSON)-1])
	fmt.Fprintf(&buf, `,"type":%s,"mode":%s}}`,
		mustJSON(in.typ), mustJSON(in.mode))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
