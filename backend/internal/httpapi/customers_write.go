package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/netflow"
	"noc-isp/backend/internal/store"
)

// Batch 7 customers mutasi 8 endpoint Jalur A, flag Next
// GO_CUSTOMERS_WRITE literal "1" bawaan mati, independen
// GO_CUSTOMERS_READ (4 kombinasi). Proxy sisipan mutasi saja, GET
// Batch 6 utuh, 502 tanpa fallback. Paritas Q1-Q8 rencana: 6/8
// sesi-saja (role user + api-key write bisa ubah/hapus koordinat
// + sync massal pullFresh; Q1 blocker flag), bot-access
// cpe:manage, capture system:manage, api-key read ditolak mutasi
// guard, origin sesi wajib. Cap grup 16 KiB 413 tercatat, DELETE
// body dibuang proxy (phone di query). Timeout proxy grup 180
// detik; ctx handler lokasi/bot 10 detik, capture durasi+15,
// sync false 30 / true 170 detik (Q3: lewat batas tulisan parsial
// mungkin terjadi). Audit legacy manual di store persis, tanpa
// WithAudit tambahan. Error DB generik se-bentuk endpoint (Q5),
// detail router/secret/PII tidak bocor respons/log (log kelas +
// templat path saja).

const customersWriteBodyCap = 16 << 10

type CustomersWriteStore interface {
	UpdateCustomerLocation(ctx context.Context, rawID string, latitude, longitude float64, actorID string, now time.Time) (*store.UpdatedCustomerLocation, error)
	ClearCustomerLocation(ctx context.Context, rawID, actorID string, now time.Time) (*store.ClearedCustomerLocation, error)
	RemoveBotPhone(ctx context.Context, customerID, phone, actorID string) (bool, error)
	CaptureAuditAttempt(ctx context.Context, actorID, customerID string, durationSeconds int)
	CustomerMapDetail(ctx context.Context, id string) (*store.CustomerDetail, error)
	SyncBillingNames(ctx context.Context, now time.Time) (*store.SyncNamesResult, error)
	PullFreshRunsnet(ctx context.Context, now time.Time) error
}

type customersWriteAPI struct {
	store  CustomersWriteStore
	torch  TorchSource
	logger *slog.Logger
	now    func() time.Time
}

// registerCustomersWrite mendaftarkan 8 mutasi + stub 405 method
// lain path sama. readRegistered menentukan Allow stub (GET Batch
// 6 hidup berdampingan); stub Batch 6 yang bertabrakan dilewati
// registerCustomersRead bila write terdaftar.
func registerCustomersWrite(mux *http.ServeMux, opts Options, readRegistered bool) {
	api := &customersWriteAPI{
		store:  opts.CustomersWrite,
		torch:  opts.Torch,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	cpe := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(h)
	}
	system := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermSystemManage})(h)
	}
	mux.Handle("PATCH /api/customers/{id}", session(api.patchCustomer))
	mux.Handle("DELETE /api/customers/{id}/bot-access", cpe(api.removeBotAccess))
	mux.Handle("POST /api/customers/{id}/capture", system(api.capture))
	mux.Handle("POST /api/customers/{id}/location", session(api.locationUpdate))
	mux.Handle("PUT /api/customers/{id}/location", session(api.locationUpdate))
	mux.Handle("PATCH /api/customers/{id}/location", session(api.locationUpdate))
	mux.Handle("DELETE /api/customers/{id}/location", session(api.locationClear))
	mux.Handle("POST /api/customers/sync-billing-names", session(api.syncNames))

	allowID := "PATCH"
	allowSync := "POST"
	allowLocation := "POST, PUT, PATCH, DELETE"
	allowBot := "DELETE"
	allowCapture := "POST"
	if readRegistered {
		allowID = "GET, HEAD, PATCH"
		allowSync = "GET, HEAD, POST"
		allowLocation = "GET, HEAD, " + allowLocation
		allowBot = "GET, HEAD, DELETE"
		allowCapture = "GET, HEAD, POST"
	}
	// Literal/{id}: method eksplisit (methodless konflik mux Go,
	// pola Batch 6). Subrute: methodless menangkap sisanya.
	for _, method := range []string{"POST", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(method+" /api/customers/{id}", methodNotAllowed(allowID))
	}
	for _, method := range []string{"PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(method+" /api/customers/sync-billing-names",
			methodNotAllowed(allowSync))
	}
	if !readRegistered {
		mux.Handle("GET /api/customers/{id}", methodNotAllowed(allowID))
		mux.Handle("GET /api/customers/sync-billing-names",
			methodNotAllowed(allowSync))
	}
	mux.Handle("/api/customers/{id}/location", methodNotAllowed(allowLocation))
	mux.Handle("/api/customers/{id}/bot-access", methodNotAllowed(allowBot))
	mux.Handle("/api/customers/{id}/capture", methodNotAllowed(allowCapture))
}

// --- error helpers se-bentuk endpoint ---

func (api *customersWriteAPI) flatError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("customers-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFlatOKError(w, http.StatusInternalServerError,
		"Terjadi kesalahan. Silakan coba lagi.")
}

func (api *customersWriteAPI) nestedError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("customers-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// readWriteBody: cap 16 KiB 413 bersarang tercatat; Content-Type
// diabaikan persis legacy request.json(). Gagal baca = error
// generik se-bentuk endpoint lewat onError.
func (api *customersWriteAPI) readWriteBody(w http.ResponseWriter, r *http.Request, onError func(error)) ([]byte, bool) {
	body, tooLarge, err := readCappedBody(r, customersWriteBodyCap)
	if err != nil {
		onError(err)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	return trimUTF8BOM(body), true
}

// parseWriteBody meniru request.json() legacy: JSON rusak/kosong =
// kind "invalid" (pemanggil memetakan ke null/{} persis route-nya),
// JSON sah bukan objek = kind zod-nya, objek = values.
func parseWriteBody(body []byte) (values map[string]json.RawMessage, kind string) {
	values, _, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		return nil, "invalid"
	}
	if !isObject {
		return nil, jsonKind(body)
	}
	return values, "object"
}

// --- koordinat: PATCH {id} + POST/PUT/PATCH {id}/location ---

// parseLocationBody meniru updateCustomerLocationSchema: alias
// lat/lng hanya bila latitude/longitude undefined, string numerik
// non-kosong lewat Number() JS (hex/eksponen/spasi lolos, kosong/
// koma/Infinity gagal), field asing dibuang, rentang inklusif.
// Body bukan objek/array -> _errors received <kind>; array ->
// preprocess spread, field latitude/longitude undefined.
func parseLocationBody(body []byte) (latitude, longitude float64, details zodFormat) {
	values, kind := parseWriteBody(body)
	if kind == "invalid" {
		kind = "null" // request.json().catch(() => null)
	}
	if kind != "object" && kind != "array" {
		details.root = []string{
			"Invalid input: expected object, received " + kind}
		return 0, 0, details
	}
	latitude, latErrs := locationField(values, "latitude", "lat",
		"Latitude", -90, 90)
	longitude, lngErrs := locationField(values, "longitude", "lng",
		"Longitude", -180, 180)
	details.fields = []zodFieldErrors{
		{"latitude", latErrs},
		{"longitude", lngErrs},
	}
	return latitude, longitude, details
}

func locationField(values map[string]json.RawMessage, field, alias, label string, min, max float64) (float64, []string) {
	raw, present := values[field]
	if !present {
		raw, present = values[alias]
	}
	invalid := []string{label + " harus berupa angka numerik valid."}
	if !present || len(raw) == 0 {
		return 0, invalid
	}
	var n float64
	if s, isString := jsonString(raw); isString {
		if fase1.JSTrim(s) == "" {
			return 0, invalid
		}
		n = fase1.JSNumberString(s)
	} else if raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9') {
		v, err := strconv.ParseFloat(string(raw), 64)
		if err != nil {
			// 1e999 -> +Inf persis JSON.parse JS, lalu zod menolak.
			if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
				return 0, invalid
			}
		}
		n = v
	} else {
		return 0, invalid
	}
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, invalid
	}
	if n < min {
		return 0, []string{fmt.Sprintf(
			"%s tidak boleh kurang dari %s derajat.",
			label, strconv.FormatFloat(min, 'f', -1, 64))}
	}
	if n > max {
		return 0, []string{fmt.Sprintf(
			"%s tidak boleh lebih dari %s derajat.",
			label, strconv.FormatFloat(max, 'f', -1, 64))}
	}
	return n, nil
}

type updatedLocationJSON struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	PPPoEUsername string  `json:"pppoeUsername"`
	Latitude      float64 `json:"latitude"`
	Longitude     float64 `json:"longitude"`
	LastUpdatedAt string  `json:"lastUpdatedAt"`
}

func toUpdatedLocationJSON(u *store.UpdatedCustomerLocation) updatedLocationJSON {
	return updatedLocationJSON{u.ID, u.Name, u.PPPoEUsername,
		u.Latitude, u.Longitude, fase1.FormatISOms(u.LastUpdatedAt)}
}

// updateLocation bersama empat pintu; beda hanya bungkus/pesan
// 400 dan sukses (detail=true untuk PATCH {id}).
func (api *customersWriteAPI) updateLocation(w http.ResponseWriter, r *http.Request, detail bool) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	path := "/api/customers/{id}/location"
	invalidMessage := "Format koordinat tidak valid."
	if detail {
		path = "/api/customers/{id}"
		invalidMessage = "Format koordinat koreksi tidak valid."
	}
	body, ok := api.readWriteBody(w, r, func(err error) {
		api.flatError(w, path, err)
	})
	if !ok {
		return
	}
	latitude, longitude, details := parseLocationBody(body)
	if details.hasErrors() {
		writeFase1JSON(w, http.StatusBadRequest, struct {
			OK      bool      `json:"ok"`
			Error   string    `json:"error"`
			Details zodFormat `json:"details"`
		}{false, invalidMessage, details})
		return
	}
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	updated, err := api.store.UpdateCustomerLocation(ctx, id,
		latitude, longitude, actor.UserID, api.now())
	if errors.Is(err, store.ErrLocationUpdateNoRows) {
		writeFlatOKError(w, http.StatusInternalServerError, fmt.Sprintf(
			"Gagal memperbarui posisi koordinat pelanggan '%s'.", id))
		return
	}
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	if updated == nil {
		writeFlatOKError(w, http.StatusNotFound, fmt.Sprintf(
			"Pelanggan dengan ID '%s' tidak ditemukan di database.", id))
		return
	}
	if detail {
		writeFase1JSON(w, http.StatusOK, struct {
			OK      bool                `json:"ok"`
			Success bool                `json:"success"`
			Data    updatedLocationJSON `json:"data"`
			Message string              `json:"message"`
		}{true, true, toUpdatedLocationJSON(updated), fmt.Sprintf(
			"Koreksi koordinat pelanggan '%s' berhasil disimpan.",
			updated.Name)})
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool                `json:"ok"`
		Data    updatedLocationJSON `json:"data"`
		Message string              `json:"message"`
	}{true, toUpdatedLocationJSON(updated), fmt.Sprintf(
		"Posisi titik pelanggan '%s' berhasil diperbarui di peta dan database.",
		updated.Name)})
}

func (api *customersWriteAPI) patchCustomer(w http.ResponseWriter, r *http.Request) {
	api.updateLocation(w, r, true)
}

func (api *customersWriteAPI) locationUpdate(w http.ResponseWriter, r *http.Request) {
	api.updateLocation(w, r, false)
}

// --- DELETE {id}/location ---

func (api *customersWriteAPI) locationClear(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	cleared, err := api.store.ClearCustomerLocation(ctx, id,
		actor.UserID, api.now())
	if err != nil {
		api.flatError(w, "/api/customers/{id}/location", err)
		return
	}
	if cleared == nil {
		writeFlatOKError(w, http.StatusNotFound, fmt.Sprintf(
			"Pelanggan dengan ID '%s' tidak ditemukan.", id))
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}{true, fmt.Sprintf(
		"Titik koordinat pelanggan '%s' berhasil dihapus dari peta.",
		cleared.Name)})
}

// --- DELETE {id}/bot-access?phone= ---

var botPhoneRe = regexp.MustCompile(`^\d{8,15}$`)

func (api *customersWriteAPI) removeBotAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	// Urutan legacy: phone divalidasi dulu, baru id UUID.
	phone, present := queryFirst(r, "phone")
	if !present {
		writeCustomersValidation(w, []validationDetail{
			{"phone", "Invalid input: expected string, received null"}})
		return
	}
	if !botPhoneRe.MatchString(phone) {
		writeCustomersValidation(w, []validationDetail{
			{"phone", "Nomor tidak valid"}})
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeCustomersValidation(w, []validationDetail{
			{"", "Invalid UUID"}})
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	removed, err := api.store.RemoveBotPhone(ctx, id, phone, actor.UserID)
	if err != nil {
		// Termasuk audit gagal sesudah delete: 500 generik wrapper
		// persis legacy, nomor sudah terhapus.
		api.nestedError(w, "/api/customers/{id}/bot-access", err)
		return
	}
	if !removed {
		writeFase1Error(w, http.StatusNotFound, "PHONE_NOT_FOUND",
			"Nomor tidak terdaftar di pelanggan ini.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{true})
}

// --- POST {id}/capture ---

func (api *customersWriteAPI) capture(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	body, ok := api.readWriteBody(w, r, func(err error) {
		api.nestedError(w, "/api/customers/{id}/capture", err)
	})
	if !ok {
		return
	}
	values, kind := parseWriteBody(body)
	if kind == "null" {
		// Bug legacy ditiru: body JSON null -> body.duration
		// TypeError -> 500 generik wrapper, nol audit.
		api.nestedError(w, "/api/customers/{id}/capture",
			errors.New("body null"))
		return
	}
	duration := 0
	if kind == "object" {
		if raw, present := values["duration"]; present &&
			len(raw) > 0 && (raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9')) {
			if n, err := strconv.ParseFloat(string(raw), 64); err == nil &&
				(n == 15 || n == 30 || n == 60) {
				duration = int(n)
			}
		}
	}
	if duration == 0 {
		writeFase1Error(w, http.StatusBadRequest, "VALIDATION_ERROR",
			"Durasi rekam harus 15, 30, atau 60 detik.")
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(),
		time.Duration(duration+15)*time.Second)
	defer cancel()
	// Audit-1 tepat 1 percobaan sebelum cek pelanggan/torch,
	// fail-open di store. Audit-2 ditulis torch existing.
	api.store.CaptureAuditAttempt(ctx, actor.UserID, id, duration)
	detail, err := api.store.CustomerMapDetail(ctx, id)
	if err != nil {
		api.captureError(w, "Terjadi kesalahan. Silakan coba lagi.", err)
		return
	}
	if detail == nil {
		api.captureError(w, "Pelanggan tidak ditemukan.", nil)
		return
	}
	if api.torch == nil {
		api.captureError(w, "Backend realtime belum dikonfigurasi.", nil)
		return
	}
	// Id mentah diteruskan persis legacy: PPPoE lolos cek detail
	// lalu torch cari UUID -> gagal internal_error tercatat.
	// recordedBy = userId aktor persis jalur legacy (operatorName
	// dibuang service, tiket capture:run membawa userId).
	result, err := api.torch.RunCapture(ctx, netflow.TorchCaptureInput{
		CustomerID:      id,
		DurationSeconds: duration,
		UserID:          actor.UserID,
		RecordedBy:      actor.UserID,
	})
	if err != nil {
		// Pesan legacy = kode mentah Go torch (message manusia
		// dibuang service legacy); detail router tidak bocor.
		message := "internal_error"
		switch {
		case errors.Is(err, netflow.ErrCustomerOffline):
			message = "customer_offline"
		case strings.Contains(err.Error(), "not enough permissions"):
			message = "router_permission_denied"
		}
		api.captureError(w, message, err)
		return
	}
	type flowJSON struct {
		Platform      string   `json:"platform"`
		Domain        string   `json:"domain"`
		Category      string   `json:"category"`
		Confidence    *float64 `json:"confidence"`
		PeerIP        string   `json:"peerIp"`
		Port          int      `json:"port"`
		Protocol      string   `json:"protocol"`
		Bytes         int64    `json:"bytes"`
		Packets       int64    `json:"packets"`
		ThroughputBps int64    `json:"throughputBps"`
	}
	flows := make([]flowJSON, 0, len(result.Flows))
	for _, f := range result.Flows {
		flows = append(flows, flowJSON{f.Platform, f.Domain, f.Category,
			f.Confidence, f.PeerIP, f.Port, f.Protocol, f.Bytes,
			f.Packets, f.ThroughputBps})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			ID              string     `json:"id"`
			CustomerID      string     `json:"customerId"`
			CustomerIP      string     `json:"customerIp"`
			DurationSeconds int        `json:"durationSeconds"`
			StartedAt       string     `json:"startedAt"`
			EndedAt         string     `json:"endedAt"`
			TotalBytes      int64      `json:"totalBytes"`
			TotalPackets    int64      `json:"totalPackets"`
			FlowCount       int        `json:"flowCount"`
			TopApp          string     `json:"topApp"`
			RecordedBy      string     `json:"recordedBy"`
			Flows           []flowJSON `json:"flows"`
		} `json:"data"`
	}{struct {
		ID              string     `json:"id"`
		CustomerID      string     `json:"customerId"`
		CustomerIP      string     `json:"customerIp"`
		DurationSeconds int        `json:"durationSeconds"`
		StartedAt       string     `json:"startedAt"`
		EndedAt         string     `json:"endedAt"`
		TotalBytes      int64      `json:"totalBytes"`
		TotalPackets    int64      `json:"totalPackets"`
		FlowCount       int        `json:"flowCount"`
		TopApp          string     `json:"topApp"`
		RecordedBy      string     `json:"recordedBy"`
		Flows           []flowJSON `json:"flows"`
	}{
		result.ID, result.CustomerID, result.CustomerIP,
		result.DurationSeconds,
		// Legacy startedAt/endedAt = JSON time.Time Go torch
		// (RFC3339Nano), bukan ISO ms.
		result.StartedAt.UTC().Format(time.RFC3339Nano),
		result.EndedAt.UTC().Format(time.RFC3339Nano),
		result.TotalBytes, result.TotalPackets, result.FlowCount,
		result.TopApp, result.RecordedBy, flows,
	}})
}

func (api *customersWriteAPI) captureError(w http.ResponseWriter, message string, err error) {
	if err != nil {
		// Kelas saja: pesan torch bisa memuat username PPPoE.
		api.logger.Error("customers-write capture gagal",
			"path", "/api/customers/{id}/capture",
			"errorClass", fmt.Sprintf("%T", err))
	}
	writeFase1Error(w, http.StatusConflict, "CAPTURE_ERROR", message)
}

// --- POST /api/customers/sync-billing-names ---

func (api *customersWriteAPI) syncNames(w http.ResponseWriter, r *http.Request) {
	body, ok := api.readWriteBody(w, r, func(err error) {
		api.flatError(w, "/api/customers/sync-billing-names", err)
	})
	if !ok {
		return
	}
	// Body kosong/rusak/bukan objek/pullFresh bukan boolean = false
	// persis legacy; field asing diabaikan.
	pullFresh := false
	if values, kind := parseWriteBody(body); kind == "object" {
		if raw, present := values["pullFresh"]; present &&
			strings.TrimSpace(string(raw)) == "true" {
			pullFresh = true
		}
	}
	timeout := 30 * time.Second
	if pullFresh {
		timeout = 170 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	now := api.now()
	if pullFresh {
		if err := api.store.PullFreshRunsnet(ctx, now); err != nil {
			api.flatError(w, "/api/customers/sync-billing-names", err)
			return
		}
	}
	result, err := api.store.SyncBillingNames(ctx, now)
	if err != nil {
		api.flatError(w, "/api/customers/sync-billing-names", err)
		return
	}
	type unmatchedJSON struct {
		ID            string `json:"id"`
		PPPoEUsername string `json:"pppoeUsername"`
		CurrentName   string `json:"currentName"`
	}
	type updatedJSON struct {
		ID            string `json:"id"`
		PPPoEUsername string `json:"pppoeUsername"`
		OldName       string `json:"oldName"`
		NewName       string `json:"newName"`
		BillingStatus string `json:"billingStatus"`
	}
	unmatched := make([]unmatchedJSON, 0, len(result.Unmatched))
	for _, u := range result.Unmatched {
		unmatched = append(unmatched,
			unmatchedJSON{u.ID, u.PPPoEUsername, u.CurrentName})
	}
	updated := make([]updatedJSON, 0, len(result.UpdatedCustomers))
	for _, u := range result.UpdatedCustomers {
		updated = append(updated, updatedJSON{u.ID, u.PPPoEUsername,
			u.OldName, u.NewName, u.BillingStatus})
	}
	message := fmt.Sprintf("Berhasil mencocokkan %d dari %d pelanggan dengan ID data RunsNet Billing (%d diperbarui).",
		result.MatchedCount, result.TotalCustomers, result.UpdatedCount)
	type syncDataJSON struct {
		Success          bool            `json:"success"`
		TotalCustomers   int             `json:"totalCustomers"`
		MatchedCount     int             `json:"matchedCount"`
		UpdatedCount     int             `json:"updatedCount"`
		UnmatchedCount   int             `json:"unmatchedCount"`
		Unmatched        []unmatchedJSON `json:"unmatched"`
		UpdatedCustomers []updatedJSON   `json:"updatedCustomers"`
		Message          string          `json:"message"`
		SyncedAt         string          `json:"syncedAt"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool         `json:"ok"`
		Data    syncDataJSON `json:"data"`
		Message string       `json:"message"`
	}{true, syncDataJSON{
		true, result.TotalCustomers, result.MatchedCount,
		result.UpdatedCount, len(result.Unmatched), unmatched, updated,
		message, fase1.FormatISOms(api.now()),
	}, message})
}
