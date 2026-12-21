package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/customers"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 6 customers baca 15 GET Jalur A, flag GO_CUSTOMERS_READ
// (proxy Next, bawaan mati). Keputusan koordinator: tetap 15
// termasuk GET sync-billing-names yang MENULIS massal tanpa audit
// (api-key read bisa memicu) — paritas persis legacy, Q blocker
// flag wajib ditegaskan pengguna sebelum flag menyala, jangan
// digeser/diperketat diam-diam. GET capture menulis audit
// fail-open persis. Izin: 11 sesi-saja (PII massal ke user/api-key
// read pemilik siapa pun, Q1 paritas), 3 cpe:manage, 1
// system:manage. Kontrak GET /api/customers gateway tidak berubah.
// Error bentuk persis per endpoint, pesan DB generik tidak bocor
// (Q tercatat). forceMock diabaikan persis. Cap grup nominal
// 16 KiB (GET body dibuang proxy, nol 413), timeout proxy 12 dtk /
// handler ctx 10 dtk. Tanpa WithAudit tambahan.

type CustomersReadStore interface {
	ListCustomers(ctx context.Context) ([]store.CustomerListItem, error)
	GeocodedCustomers(ctx context.Context, q store.GeocodedQuery) (*store.GeocodedResult, error)
	CustomerMapDetail(ctx context.Context, id string) (*store.CustomerDetail, error)
	CustomerCoordinates(ctx context.Context, id string) (*store.CustomerCoordinates, error)
	CustomerOnu(ctx context.Context, customerID string) (*store.CustomerOnu, error)
	ListBotPhones(ctx context.Context, customerID string) ([]store.BotPhone, error)
	CpeHosts(ctx context.Context, customerID string) (json.RawMessage, error)
	CpeTasks(ctx context.Context, customerID string) ([]store.CpeTask, error)
	CaptureHistory(ctx context.Context, actorID, customerID string) ([]store.CaptureItem, error)
	SyncBillingNames(ctx context.Context, now time.Time) (*store.SyncNamesResult, error)
	CustomerExists(ctx context.Context, id string) (*store.CustomerRef, error)
	TrafficHistory(ctx context.Context, customerID, rangeID string, nowSec int64) (*store.TrafficHistory, error)
	Evidence(ctx context.Context, customerID, rangeID string, nowSec int64) (*store.CustomerEvidence, error)
	IncidentSeries(ctx context.Context, customerID string, fromSec, toSec int64) ([]store.IncidentSeriesPoint, error)
}

type customersReadAPI struct {
	store   CustomersReadStore
	live    CustomerLiveSource
	routers RouterReader
	demo    bool
	logger  *slog.Logger
	now     func() time.Time
}

// writeRegistered: stub 405 method mutasi Batch 7 dilewati karena
// registerCustomersWrite mendaftarkan rute aslinya + stub sisanya.
func registerCustomersRead(mux *http.ServeMux, opts Options, writeRegistered bool) {
	api := &customersReadAPI{
		store:   opts.CustomersRead,
		routers: opts.Routers,
		demo:    opts.CustomersReadDemo,
		logger:  batch2Logger(opts),
		now:     batch2Now(opts),
	}
	if opts.Customers != nil {
		api.live = opts.Customers.svc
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
	// Literal menang {id} (mux Go). Method lain Go-direct 405
	// tercatat; mutasi Batch 7 terdaftar terpisah bila store-nya
	// terisi, proxy Next yang menentukan flag baca/tulis.
	mux.Handle("GET /api/customers", session(api.list))
	mux.Handle("GET /api/customers/geocoded", session(api.geocoded))
	mux.Handle("GET /api/customers/live-status", session(api.liveStatus))
	mux.Handle("GET /api/customers/sync-billing-names", session(api.syncNames))
	mux.Handle("GET /api/customers/{id}", session(api.detail))
	mux.Handle("GET /api/customers/{id}/detail", session(api.detail))
	mux.Handle("GET /api/customers/{id}/location", session(api.location))
	mux.Handle("GET /api/customers/{id}/onu", session(api.onu))
	mux.Handle("GET /api/customers/{id}/traffic", session(api.traffic))
	mux.Handle("GET /api/customers/{id}/evidence", session(api.evidence))
	mux.Handle("GET /api/customers/{id}/incident-series",
		session(api.incidentSeries))
	mux.Handle("GET /api/customers/{id}/bot-access", cpe(api.botAccess))
	mux.Handle("GET /api/customers/{id}/cpe/hosts", cpe(api.cpeHosts))
	mux.Handle("GET /api/customers/{id}/cpe/tasks", cpe(api.cpeTasks))
	mux.Handle("GET /api/customers/{id}/capture", system(api.capture))
	// Methodless literal/{id} konflik mux Go (pola hierarchy
	// Batch 5): method eksplisit untuk keduanya.
	for _, path := range []string{
		"/api/customers/geocoded", "/api/customers/live-status",
		"/api/customers/sync-billing-names", "/api/customers/{id}",
	} {
		for _, method := range []string{
			"POST", "PATCH", "PUT", "DELETE", "OPTIONS"} {
			// Batch 7 mengklaim sync + {id} seluruh method stub-nya
			// (POST sync + PATCH {id} rute asli, sisanya stub Allow baru).
			if writeRegistered &&
				(path == "/api/customers/sync-billing-names" ||
					path == "/api/customers/{id}") {
				continue
			}
			mux.Handle(method+" "+path, methodNotAllowed("GET, HEAD"))
		}
	}
	for _, path := range []string{
		"/api/customers", "/api/customers/{id}/detail",
		"/api/customers/{id}/location", "/api/customers/{id}/onu",
		"/api/customers/{id}/traffic", "/api/customers/{id}/evidence",
		"/api/customers/{id}/incident-series",
		"/api/customers/{id}/bot-access", "/api/customers/{id}/cpe/hosts",
		"/api/customers/{id}/cpe/tasks", "/api/customers/{id}/capture",
	} {
		// Batch 7 mengklaim location/bot-access/capture methodless.
		if writeRegistered &&
			(path == "/api/customers/{id}/location" ||
				path == "/api/customers/{id}/bot-access" ||
				path == "/api/customers/{id}/capture") {
			continue
		}
		mux.Handle(path, methodNotAllowed("GET, HEAD"))
	}
}

// --- error helpers (bentuk persis per kelompok legacy) ---

// flat: {ok:false,error} route tangkap-sendiri. Pesan DB digenerikkan.
func (api *customersReadAPI) flatError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("customers-read handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1JSON(w, http.StatusInternalServerError, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, "Terjadi kesalahan. Silakan coba lagi."})
}

func writeFlatOKError(w http.ResponseWriter, status int, message string) {
	writeFase1JSON(w, status, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, message})
}

// nested: wrapper withApiSession generik persis legacy.
func (api *customersReadAPI) nestedError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("customers-read handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// plain: {error:"..."} 404/502 domain traffic/evidence/incident.
func writePlainError(w http.ResponseWriter, status int, message string) {
	writeFase1JSON(w, status, struct {
		Error string `json:"error"`
	}{message})
}

// validation422: ZodError wrapper persis.
func writeCustomersValidation(w http.ResponseWriter, details []validationDetail) {
	writeValidationWithMessage(w, "Check the supplied fields.", details)
}

func (api *customersReadAPI) dataSource() infraDataSource {
	return infraDataSource{"PostgreSQL Live", true,
		fase1.FormatISOms(api.now())}
}

func queryFirst(r *http.Request, name string) (string, bool) {
	vals, ok := r.URL.Query()[name]
	if !ok || len(vals) == 0 {
		return "", false
	}
	return vals[0], true
}

// zod uuid persis (versi 1-8, varian 89ab, nil/max).
var zodUUIDRe = regexp.MustCompile(
	`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

func enumMessage(options []string) string {
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = strconv.Quote(o)
	}
	return "Invalid option: expected one of " + strings.Join(quoted, "|")
}

// coerceIntZod meniru z.coerce.number().int() + batas, pesan zod v4.
// Mengembalikan nilai + pesan error + terpakai. Batas: minExclusive
// (positive) / minInclusive (nonnegative) / maxInclusive; -1 = absen
// untuk max. Urutan issue zod: int dulu, lalu batas. Nilai integer
// tetap terpakai walau batas dilanggar (zod tetap menjalankan refine
// object dengannya); NaN/Infinity/non-int abort (terpakai=false).
func coerceIntZod(raw string, positive, nonnegative bool, max float64) (float64, []string, bool) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) {
		return 0, []string{"Invalid input: expected number, received NaN"}, false
	}
	if math.IsInf(n, 1) {
		return 0, []string{"Invalid input: expected number, received Infinity"}, false
	}
	if math.IsInf(n, -1) {
		return 0, []string{"Invalid input: expected number, received -Infinity"}, false
	}
	if n != math.Trunc(n) {
		return 0, []string{"Invalid input: expected int, received number"}, false
	}
	var msgs []string
	if n > 9007199254740991 {
		msgs = append(msgs,
			"Too big: expected int to be <=9007199254740991")
	}
	if n < -9007199254740991 {
		msgs = append(msgs,
			"Too small: expected int to be >=-9007199254740991")
	}
	if positive && n <= 0 {
		msgs = append(msgs, "Too small: expected number to be >0")
	}
	if nonnegative && n < 0 {
		msgs = append(msgs, "Too small: expected number to be >=0")
	}
	if max >= 0 && n > max {
		msgs = append(msgs, fmt.Sprintf(
			"Too big: expected number to be <=%s",
			strconv.FormatFloat(max, 'f', -1, 64)))
	}
	return n, msgs, true
}

// --- GET /api/customers + geocoded ---

type customersZodFormat struct {
	fields []zodFieldErrors
}

func (z customersZodFormat) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(`{"_errors":[]`)
	for _, f := range z.fields {
		if len(f.errors) == 0 {
			continue
		}
		buf.WriteByte(',')
		writeJSONNoEscape(&buf, f.field)
		buf.WriteString(`:{"_errors":`)
		writeJSONNoEscape(&buf, f.errors)
		buf.WriteByte('}')
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func writeJSONNoEscape(buf *bytes.Buffer, v any) {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	buf.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
}

func (z customersZodFormat) hasErrors() bool {
	for _, f := range z.fields {
		if len(f.errors) > 0 {
			return true
		}
	}
	return false
}

type geocodedParse struct {
	query   store.GeocodedQuery
	details customersZodFormat
}

func parseGeocodedQuery(r *http.Request) geocodedParse {
	q := store.DefaultGeocodedQuery()
	var details customersZodFormat
	add := func(field string, msgs []string) {
		if len(msgs) > 0 {
			details.fields = append(details.fields,
				zodFieldErrors{field, msgs})
		}
	}
	enumField := func(name string, options []string, dst *string) {
		if v, ok := queryFirst(r, name); ok {
			if inEnum(v, options) {
				*dst = v
			} else {
				add(name, []string{enumMessage(options)})
			}
		}
	}
	trimField := func(name string, dst *string) {
		if v, ok := queryFirst(r, name); ok {
			*dst = fase1.JSTrim(v)
		}
	}
	// Urutan skema zod: status, odp, region, search, q, routerId,
	// billingStatus, opticalStatus, limit, offset.
	enumField("status", []string{"all", "online", "offline", "weak",
		"isolir", "geocoded", "warning", "normal"}, &q.Status)
	trimField("odp", &q.ODP)
	trimField("region", &q.Region)
	trimField("search", &q.Search)
	trimField("q", &q.Q)
	trimField("routerId", &q.RouterID)
	enumField("billingStatus", []string{"all", "lunas", "isolir"},
		&q.BillingStatus)
	enumField("opticalStatus",
		[]string{"all", "normal", "warning", "critical"}, &q.OpticalStatus)
	if v, ok := queryFirst(r, "limit"); ok {
		n, msgs, _ := coerceIntZod(v, true, false, 2000)
		add("limit", msgs)
		if len(msgs) == 0 {
			q.Limit = int(n)
		}
	}
	if v, ok := queryFirst(r, "offset"); ok {
		n, msgs, _ := coerceIntZod(v, false, true, -1)
		add("offset", msgs)
		if len(msgs) == 0 {
			q.Offset = int(n)
		}
	}
	return geocodedParse{q, details}
}

type customerListJSON struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	PPPoEUsername   string   `json:"pppoeUsername"`
	Phones          []string `json:"phones"`
	RouterID        string   `json:"routerId"`
	Address         *string  `json:"address"`
	BillingStatus   string   `json:"billingStatus"`
	OpticalPowerDbm *float64 `json:"opticalPowerDbm"`
	IsOnline        bool     `json:"isOnline"`
	Latitude        *float64 `json:"latitude"`
	Longitude       *float64 `json:"longitude"`
	ODPName         *string  `json:"odpName"`
}

func (api *customersReadAPI) list(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	if v, _ := queryFirst(r, "geocoded"); v == "true" {
		// Cabang geocoded root: query rusak -> default diam-diam
		// (safeParse gagal -> getGeocodedCustomers(undefined)).
		parsed := parseGeocodedQuery(r)
		q := parsed.query
		if parsed.details.hasErrors() {
			q = store.DefaultGeocodedQuery()
		}
		api.writeGeocoded(ctx, w, r, q)
		return
	}
	items, err := api.store.ListCustomers(ctx)
	if err != nil {
		api.flatError(w, "/api/customers", err)
		return
	}
	data := make([]customerListJSON, 0, len(items))
	for _, it := range items {
		data = append(data, customerListJSON{
			it.ID, it.Name, it.PPPoEUsername, it.Phones, it.RouterID,
			it.Address, it.BillingStatus, it.OpticalPowerDbm, it.IsOnline,
			it.Latitude, it.Longitude, it.ODPName,
		})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool               `json:"ok"`
		Success bool               `json:"success"`
		Data    []customerListJSON `json:"data"`
	}{true, true, data})
}

func (api *customersReadAPI) geocoded(w http.ResponseWriter, r *http.Request) {
	parsed := parseGeocodedQuery(r)
	if parsed.details.hasErrors() {
		writeFase1JSON(w, http.StatusBadRequest, struct {
			OK      bool               `json:"ok"`
			Error   string             `json:"error"`
			Details customersZodFormat `json:"details"`
		}{false,
			"Parameter query daftar pelanggan berkoordinat tidak valid.",
			parsed.details})
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	api.writeGeocoded(ctx, w, r, parsed.query)
}

type geocodedItemJSON struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	PPPoEUsername string   `json:"pppoeUsername"`
	RouterID      string   `json:"routerId"`
	RouterName    *string  `json:"routerName"`
	Address       *string  `json:"address"`
	Latitude      float64  `json:"latitude"`
	Longitude     float64  `json:"longitude"`
	ODPName       *string  `json:"odpName"`
	BillingStatus string   `json:"billingStatus"`
	OpticalPower  *float64 `json:"opticalPower"`
	IsOnline      bool     `json:"isOnline"`
	LastUpdatedAt string   `json:"lastUpdatedAt"`
	OnuDetails    *struct {
		SerialNumber *string  `json:"serialNumber"`
		PonIndex     *int     `json:"ponIndex"`
		OnuIndex     *int     `json:"onuIndex"`
		OpticalLevel *float64 `json:"opticalLevel"`
	} `json:"onuDetails"`
}

func (api *customersReadAPI) writeGeocoded(ctx context.Context, w http.ResponseWriter, r *http.Request, q store.GeocodedQuery) {
	result, err := api.store.GeocodedCustomers(ctx, q)
	if err != nil {
		api.flatError(w, "/api/customers/geocoded", err)
		return
	}
	data := make([]geocodedItemJSON, 0, len(result.Items))
	for _, it := range result.Items {
		item := geocodedItemJSON{
			ID: it.ID, Name: it.Name, PPPoEUsername: it.PPPoEUsername,
			RouterID: it.RouterID, RouterName: it.RouterName,
			Address: it.Address, Latitude: it.Latitude,
			Longitude: it.Longitude, ODPName: it.ODPName,
			BillingStatus: it.BillingStatus, OpticalPower: it.OpticalPower,
			IsOnline:      it.IsOnline,
			LastUpdatedAt: fase1.FormatISOms(it.LastUpdatedAt),
		}
		if it.OnuDetails != nil {
			item.OnuDetails = &struct {
				SerialNumber *string  `json:"serialNumber"`
				PonIndex     *int     `json:"ponIndex"`
				OnuIndex     *int     `json:"onuIndex"`
				OpticalLevel *float64 `json:"opticalLevel"`
			}{it.OnuDetails.SerialNumber, it.OnuDetails.PonIndex,
				it.OnuDetails.OnuIndex, it.OnuDetails.OpticalLevel}
		}
		data = append(data, item)
	}
	s := result.Summary
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool               `json:"ok"`
		Success bool               `json:"success"`
		Data    []geocodedItemJSON `json:"data"`
		Summary struct {
			TotalGeocoded    int `json:"totalGeocoded"`
			OnlineCount      int `json:"onlineCount"`
			OfflineCount     int `json:"offlineCount"`
			WeakOpticalCount int `json:"weakOpticalCount"`
			IsolirCount      int `json:"isolirCount"`
			FilteredCount    int `json:"filteredCount"`
			Limit            int `json:"limit"`
			Offset           int `json:"offset"`
		} `json:"summary"`
		DataSource infraDataSource `json:"dataSource"`
	}{true, true, data, struct {
		TotalGeocoded    int `json:"totalGeocoded"`
		OnlineCount      int `json:"onlineCount"`
		OfflineCount     int `json:"offlineCount"`
		WeakOpticalCount int `json:"weakOpticalCount"`
		IsolirCount      int `json:"isolirCount"`
		FilteredCount    int `json:"filteredCount"`
		Limit            int `json:"limit"`
		Offset           int `json:"offset"`
	}{s.TotalGeocoded, s.OnlineCount, s.OfflineCount, s.WeakOpticalCount,
		s.IsolirCount, s.FilteredCount, s.Limit, s.Offset},
		api.dataSource()})
}

// --- GET live-status ---

func (api *customersReadAPI) liveStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	if api.live == nil {
		// Legacy: backend belum dikonfigurasi -> throw -> 500
		// generik wrapper (bukan {data:{}} svc-nil internal Go).
		api.nestedError(w, "/api/customers/live-status",
			fmt.Errorf("live source kosong"))
		return
	}
	data, err := api.live.GetLiveStatus(ctx)
	if err != nil {
		api.nestedError(w, "/api/customers/live-status", err)
		return
	}
	if data == nil {
		data = map[string]customers.CustomerLiveStatus{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool                                    `json:"ok"`
		Data map[string]customers.CustomerLiveStatus `json:"data"`
	}{true, data})
}

// --- GET sync-billing-names (MENULIS) ---

func (api *customersReadAPI) syncNames(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	now := api.now()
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
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Data struct {
			Success          bool            `json:"success"`
			TotalCustomers   int             `json:"totalCustomers"`
			MatchedCount     int             `json:"matchedCount"`
			UpdatedCount     int             `json:"updatedCount"`
			UnmatchedCount   int             `json:"unmatchedCount"`
			Unmatched        []unmatchedJSON `json:"unmatched"`
			UpdatedCustomers []updatedJSON   `json:"updatedCustomers"`
			Message          string          `json:"message"`
			SyncedAt         string          `json:"syncedAt"`
		} `json:"data"`
	}{true, struct {
		Success          bool            `json:"success"`
		TotalCustomers   int             `json:"totalCustomers"`
		MatchedCount     int             `json:"matchedCount"`
		UpdatedCount     int             `json:"updatedCount"`
		UnmatchedCount   int             `json:"unmatchedCount"`
		Unmatched        []unmatchedJSON `json:"unmatched"`
		UpdatedCustomers []updatedJSON   `json:"updatedCustomers"`
		Message          string          `json:"message"`
		SyncedAt         string          `json:"syncedAt"`
	}{
		true, result.TotalCustomers, result.MatchedCount,
		result.UpdatedCount, len(result.Unmatched), unmatched, updated,
		fmt.Sprintf("Berhasil mencocokkan %d dari %d pelanggan dengan ID data RunsNet Billing (%d diperbarui).",
			result.MatchedCount, result.TotalCustomers, result.UpdatedCount),
		fase1.FormatISOms(now),
	}})
}

// --- GET {id} + {id}/detail ---

func (api *customersReadAPI) detail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if fase1.JSTrim(id) == "" {
		writeFlatOKError(w, http.StatusBadRequest,
			"ID pelanggan wajib disertakan.")
		return
	}
	// forceMock/mode=mock ter-parse legacy tetapi diabaikan service.
	ctx, cancel := batch2Context(r)
	defer cancel()
	data, err := api.store.CustomerMapDetail(ctx, fase1.JSTrim(id))
	if err != nil {
		api.flatError(w, "/api/customers/{id}", err)
		return
	}
	if data == nil {
		writeFlatOKError(w, http.StatusNotFound, fmt.Sprintf(
			"Pelanggan dengan identifikasi '%s' tidak ditemukan di sistem.", id))
		return
	}
	type onuJSON struct {
		ID           *string  `json:"id"`
		SerialNumber *string  `json:"serialNumber"`
		PonIndex     *int     `json:"ponIndex"`
		OnuIndex     *int     `json:"onuIndex"`
		OpticalLevel *float64 `json:"opticalLevel"`
		TxPower      *float64 `json:"txPower"`
		Attenuation  *float64 `json:"attenuation"`
		Status       *string  `json:"status"`
		Model        *string  `json:"model"`
		OltID        *string  `json:"oltId"`
		OltName      *string  `json:"oltName"`
	}
	var onu *onuJSON
	if data.OnuDetails != nil {
		o := data.OnuDetails
		onu = &onuJSON{o.ID, o.SerialNumber, o.PonIndex, o.OnuIndex,
			o.OpticalLevel, o.TxPower, o.Attenuation, o.Status, o.Model,
			o.OltID, o.OltName}
	}
	ds := api.dataSource()
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Success bool `json:"success"`
		Data    struct {
			ID            string          `json:"id"`
			Name          string          `json:"name"`
			PPPoEUsername string          `json:"pppoeUsername"`
			Phones        []string        `json:"phones"`
			RouterID      string          `json:"routerId"`
			RouterName    *string         `json:"routerName"`
			Address       *string         `json:"address"`
			Latitude      *float64        `json:"latitude"`
			Longitude     *float64        `json:"longitude"`
			ODPName       *string         `json:"odpName"`
			BillingStatus string          `json:"billingStatus"`
			OpticalPower  *float64        `json:"opticalPower"`
			IsOnline      bool            `json:"isOnline"`
			LastUpdatedAt string          `json:"lastUpdatedAt"`
			OnuDetails    *onuJSON        `json:"onuDetails"`
			DataSource    infraDataSource `json:"dataSource"`
		} `json:"data"`
		DataSource infraDataSource `json:"dataSource"`
	}{true, true, struct {
		ID            string          `json:"id"`
		Name          string          `json:"name"`
		PPPoEUsername string          `json:"pppoeUsername"`
		Phones        []string        `json:"phones"`
		RouterID      string          `json:"routerId"`
		RouterName    *string         `json:"routerName"`
		Address       *string         `json:"address"`
		Latitude      *float64        `json:"latitude"`
		Longitude     *float64        `json:"longitude"`
		ODPName       *string         `json:"odpName"`
		BillingStatus string          `json:"billingStatus"`
		OpticalPower  *float64        `json:"opticalPower"`
		IsOnline      bool            `json:"isOnline"`
		LastUpdatedAt string          `json:"lastUpdatedAt"`
		OnuDetails    *onuJSON        `json:"onuDetails"`
		DataSource    infraDataSource `json:"dataSource"`
	}{
		data.ID, data.Name, data.PPPoEUsername, data.Phones, data.RouterID,
		data.RouterName, data.Address, data.Latitude, data.Longitude,
		data.ODPName, data.BillingStatus, data.OpticalPower, data.IsOnline,
		fase1.FormatISOms(data.LastUpdatedAt), onu, ds,
	}, ds})
}

// --- GET {id}/location ---

func (api *customersReadAPI) location(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	data, err := api.store.CustomerCoordinates(ctx, id)
	if err != nil {
		api.flatError(w, "/api/customers/{id}/location", err)
		return
	}
	if data == nil {
		writeFlatOKError(w, http.StatusNotFound, fmt.Sprintf(
			"Pelanggan dengan ID '%s' tidak ditemukan.", id))
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Data struct {
			ID            string   `json:"id"`
			Name          string   `json:"name"`
			PPPoEUsername string   `json:"pppoeUsername"`
			Latitude      *float64 `json:"latitude"`
			Longitude     *float64 `json:"longitude"`
			ODPName       *string  `json:"odpName"`
			Address       *string  `json:"address"`
		} `json:"data"`
	}{true, struct {
		ID            string   `json:"id"`
		Name          string   `json:"name"`
		PPPoEUsername string   `json:"pppoeUsername"`
		Latitude      *float64 `json:"latitude"`
		Longitude     *float64 `json:"longitude"`
		ODPName       *string  `json:"odpName"`
		Address       *string  `json:"address"`
	}{data.ID, data.Name, data.PPPoEUsername, data.Latitude,
		data.Longitude, data.ODPName, data.Address}})
}

// --- GET {id}/onu ---

// classifyOnuTrouble port onu-trouble-classifier.ts (tanpa distance).
func classifyOnuTrouble(status string, rx *float64) (trouble struct {
	Severity           string  `json:"severity"`
	Category           string  `json:"category"`
	IsTroubled         bool    `json:"isTroubled"`
	BadgeLabel         string  `json:"badgeLabel"`
	TroubleDescription string  `json:"troubleDescription"`
	Recommendation     string  `json:"recommendation"`
	RowClassName       *string `json:"rowClassName,omitempty"`
}) {
	criticalRow := "bg-destructive/5 border-l-4 border-l-destructive"
	warningRow := "bg-warning/5 border-l-4 border-l-warning"
	switch {
	case status == "los":
		trouble.Severity, trouble.Category, trouble.IsTroubled =
			"critical", "optical_los", true
		trouble.BadgeLabel = "Kabel Putus (LOS)"
		trouble.TroubleDescription = "ONU kehilangan sinyal optik (LOS)."
		trouble.Recommendation = "Periksa sambungan kabel drop/pigtail atau ODP"
		trouble.RowClassName = &criticalRow
	case status == "offline":
		trouble.Severity, trouble.Category, trouble.IsTroubled =
			"warning", "power_off", true
		trouble.BadgeLabel = "Modem Mati"
		trouble.TroubleDescription = "ONU offline, kemungkinan tanpa daya."
		trouble.Recommendation = "Konfirmasi listrik pelanggan atau adaptor ONT"
		trouble.RowClassName = &warningRow
	case rx != nil && *rx < -27:
		trouble.Severity, trouble.Category, trouble.IsTroubled =
			"critical", "optical_critical", true
		trouble.BadgeLabel = "Redaman Kritis (< -27 dBm)"
		trouble.TroubleDescription = fmt.Sprintf(
			"RX %s dBm, di bawah batas kritis -27 dBm.",
			jsNumString(*rx))
		trouble.Recommendation = "Cleaning patchcord atau fusion ulang splicing optik"
		trouble.RowClassName = &criticalRow
	case rx != nil && *rx < -25:
		trouble.Severity, trouble.Category, trouble.IsTroubled =
			"warning", "optical_warning", true
		trouble.BadgeLabel = "Sinyal Lemah (< -25 dBm)"
		trouble.TroubleDescription = fmt.Sprintf(
			"RX %s dBm, di bawah batas -25 dBm.", jsNumString(*rx))
		trouble.Recommendation = "Optimasi redaman sebelum pelanggan komplain"
		trouble.RowClassName = &warningRow
	default:
		trouble.Severity, trouble.Category, trouble.IsTroubled =
			"normal", "healthy", false
		trouble.BadgeLabel = "Normal"
		trouble.TroubleDescription = "Tidak ada masalah terdeteksi."
		trouble.Recommendation = "Tidak perlu tindakan"
	}
	return trouble
}

// jsNumString String(number) untuk numeric 2 desimal.
func jsNumString(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (api *customersReadAPI) onu(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		// oltIdSchema.parse di dalam handler: ZodError path [].
		writeCustomersValidation(w, []validationDetail{
			{"", "Invalid UUID"}})
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	data, err := api.store.CustomerOnu(ctx, id)
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/onu", err)
		return
	}
	if data == nil {
		writeFase1JSON(w, http.StatusOK, struct {
			Data any `json:"data"`
		}{nil})
		return
	}
	trouble := classifyOnuTrouble(data.Status, data.RxPower)
	var offlineSince *string
	if data.OfflineSince != nil {
		s := fase1.FormatISOms(*data.OfflineSince)
		offlineSince = &s
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			ID            string   `json:"id"`
			Model         *string  `json:"model"`
			OltID         string   `json:"oltId"`
			OltName       string   `json:"oltName"`
			PonIndex      int      `json:"ponIndex"`
			OnuIndex      int      `json:"onuIndex"`
			Description   *string  `json:"description"`
			SerialNumber  *string  `json:"serialNumber"`
			CustomerID    *string  `json:"customerId"`
			CustomerName  *string  `json:"customerName"`
			PPPoEUsername *string  `json:"pppoeUsername"`
			RxPower       *float64 `json:"rxPower"`
			TxPower       *float64 `json:"txPower"`
			Attenuation   *float64 `json:"attenuation"`
			Status        string   `json:"status"`
			CapturedAt    string   `json:"capturedAt"`
			OfflineSince  *string  `json:"offlineSince"`
			IsWeak        bool     `json:"isWeak"`
			Trouble       any      `json:"trouble"`
			IsTroubled    bool     `json:"isTroubled"`
		} `json:"data"`
	}{struct {
		ID            string   `json:"id"`
		Model         *string  `json:"model"`
		OltID         string   `json:"oltId"`
		OltName       string   `json:"oltName"`
		PonIndex      int      `json:"ponIndex"`
		OnuIndex      int      `json:"onuIndex"`
		Description   *string  `json:"description"`
		SerialNumber  *string  `json:"serialNumber"`
		CustomerID    *string  `json:"customerId"`
		CustomerName  *string  `json:"customerName"`
		PPPoEUsername *string  `json:"pppoeUsername"`
		RxPower       *float64 `json:"rxPower"`
		TxPower       *float64 `json:"txPower"`
		Attenuation   *float64 `json:"attenuation"`
		Status        string   `json:"status"`
		CapturedAt    string   `json:"capturedAt"`
		OfflineSince  *string  `json:"offlineSince"`
		IsWeak        bool     `json:"isWeak"`
		Trouble       any      `json:"trouble"`
		IsTroubled    bool     `json:"isTroubled"`
	}{
		data.ID, data.Model, data.OltID, data.OltName, data.PonIndex,
		data.OnuIndex, data.Description, data.SerialNumber, data.CustomerID,
		data.CustomerName, data.PPPoEUsername, data.RxPower, data.TxPower,
		data.Attenuation, data.Status, fase1.FormatISOms(data.CapturedAt),
		offlineSince, data.IsWeak, trouble, trouble.IsTroubled,
	}})
}

// --- validasi id+range bersama traffic/evidence ---

func validateIDRange(r *http.Request, ranges []string) (string, string, []validationDetail) {
	id := r.PathValue("id")
	rangeID := "24h"
	var details []validationDetail
	if !zodUUIDRe.MatchString(id) {
		details = append(details, validationDetail{"id", "Invalid UUID"})
	}
	if v, ok := queryFirst(r, "range"); ok {
		if inEnum(v, ranges) {
			rangeID = v
		} else {
			details = append(details,
				validationDetail{"range", enumMessage(ranges)})
		}
	}
	return id, rangeID, details
}

// --- GET {id}/traffic ---

func (api *customersReadAPI) traffic(w http.ResponseWriter, r *http.Request) {
	id, rangeID, details := validateIDRange(r,
		[]string{"live", "1h", "6h", "24h", "3d", "7d", "30d", "90d"})
	if len(details) > 0 {
		writeCustomersValidation(w, details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	customer, err := api.store.CustomerExists(ctx, id)
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/traffic", err)
		return
	}
	if customer == nil {
		writePlainError(w, http.StatusNotFound, "Pelanggan tidak ditemukan.")
		return
	}
	if rangeID != "live" {
		history, err := api.store.TrafficHistory(ctx, id, rangeID,
			api.now().Unix())
		if err != nil {
			api.nestedError(w, "/api/customers/{id}/traffic", err)
			return
		}
		writeFase1JSON(w, http.StatusOK, struct {
			Data *store.TrafficHistory `json:"data"`
		}{history})
		return
	}
	live, err := api.liveTraffic(ctx, customer)
	if err != nil {
		// 502 domain legacy, beda body dari 502 proxy flag.
		api.logger.Error("customers-read traffic live gagal",
			"path", "/api/customers/{id}/traffic",
			"errorClass", fmt.Sprintf("%T", err))
		writePlainError(w, http.StatusBadGateway,
			"Router pelanggan tidak bisa dibaca saat ini.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{live})
}

type liveTrafficJSON struct {
	DownloadBps          int64 `json:"downloadBps"`
	UploadBps            int64 `json:"uploadBps"`
	MaxDownloadBps       int64 `json:"maxDownloadBps"`
	MaxUploadBps         int64 `json:"maxUploadBps"`
	SessionDownloadBytes int64 `json:"sessionDownloadBytes"`
	SessionUploadBytes   int64 `json:"sessionUploadBytes"`
	SampledAt            int64 `json:"sampledAt"`
}

// liveTraffic = getCustomerLiveTraffic + getRouterQueues legacy.
// Mesin Go existing: routerproxy.Read (gerbang yang sama yang
// dipakai Next legacy lewat /api/v1/routers/{id}/read), nol klien
// RouterOS baru. Demo/router- prefix -> queue mock kosong -> null
// (generateMockSimpleQueues dengan customers=[]). Router tak ada
// legacy [] -> null tidak terjangkau (FK), status non-aktif ->
// gerbang Go menolak -> 502 domain, sama legacy.
func (api *customersReadAPI) liveTraffic(ctx context.Context, customer *store.CustomerRef) (*liveTrafficJSON, error) {
	if api.demo || strings.HasPrefix(customer.RouterID, "router-") {
		return nil, nil
	}
	if api.routers == nil {
		return nil, fmt.Errorf("gerbang router kosong")
	}
	raw, err := api.routers.Read(ctx, customer.RouterID,
		"/rest/queue/simple", url.Values{})
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "[") {
		return nil, nil // legacy: bukan array -> []
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	name := "<pppoe-" + customer.PPPoEUsername + ">"
	words := strings.Fields(strings.ToLower(customer.PPPoEUsername))
	for _, row := range rows {
		qName := rawString(row["name"])
		haystack := strings.ToLower(qName + " " +
			rawString(row["target"]) + " " + rawString(row["comment"]))
		match := true
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				match = false
				break
			}
		}
		if !match || qName != name {
			continue
		}
		rateUp, rateDown := parseBpsPair(rawString(row["rate"]))
		maxUp, maxDown := parseBpsPair(rawString(row["max-limit"]))
		bytesUp, bytesDown := parseBpsPair(rawString(row["bytes"]))
		return &liveTrafficJSON{
			DownloadBps: rateDown, UploadBps: rateUp,
			MaxDownloadBps: maxDown, MaxUploadBps: maxUp,
			SessionDownloadBytes: bytesDown,
			SessionUploadBytes:   bytesUp,
			SampledAt:            api.now().Unix(),
		}, nil
	}
	return nil, nil
}

func rawString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

var bpsRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)([kKmMgG]?)$`)

// parseBps = router-queues.service.ts parseBps.
func parseBps(v string) int64 {
	m := bpsRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	mult := 1.0
	switch strings.ToLower(m[2]) {
	case "k":
		mult = 1e3
	case "m":
		mult = 1e6
	case "g":
		mult = 1e9
	}
	return int64(math.Floor(n*mult + 0.5))
}

func parseBpsPair(v string) (up, down int64) {
	parts := strings.Split(v, "/")
	up = parseBps(parts[0])
	if len(parts) > 1 {
		down = parseBps(parts[1])
	}
	return up, down
}

// --- GET {id}/evidence ---

func (api *customersReadAPI) evidence(w http.ResponseWriter, r *http.Request) {
	id, rangeID, details := validateIDRange(r,
		[]string{"1h", "6h", "24h", "3d", "7d", "30d", "90d"})
	if len(details) > 0 {
		writeCustomersValidation(w, details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	customer, err := api.store.CustomerExists(ctx, id)
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/evidence", err)
		return
	}
	if customer == nil {
		writePlainError(w, http.StatusNotFound, "Pelanggan tidak ditemukan.")
		return
	}
	data, err := api.store.Evidence(ctx, id, rangeID, api.now().Unix())
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/evidence", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data *store.CustomerEvidence `json:"data"`
	}{data})
}

// --- GET {id}/incident-series ---

func (api *customersReadAPI) incidentSeries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var details []validationDetail
	if !zodUUIDRe.MatchString(id) {
		details = append(details, validationDetail{"id", "Invalid UUID"})
	}
	nowSec := api.now().Unix()
	var fromSec, toSec float64
	fromUsable, toUsable := false, false
	toOpen := false
	fromRaw, fromPresent := queryFirst(r, "from")
	// from absen: coerce undefined -> NaN; "" -> 0 sah.
	if !fromPresent {
		details = append(details, validationDetail{"from",
			"Invalid input: expected number, received NaN"})
	} else {
		v, msgs, usable := coerceIntZod(fromRaw, false, true, -1)
		for _, m := range msgs {
			details = append(details, validationDetail{"from", m})
		}
		fromSec, fromUsable = v, usable
	}
	toRaw, toPresent := queryFirst(r, "to")
	if !toPresent {
		details = append(details,
			validationDetail{"to", "Invalid input"})
	} else if toRaw == "open" {
		toOpen = true
		toSec = float64(nowSec)
		toUsable = true
	} else if v, msgs, usable := coerceIntZod(toRaw, false, true, -1); usable {
		// Union zod: nilai integer cabang angka diteruskan apa
		// adanya, termasuk pesan batasnya.
		for _, m := range msgs {
			details = append(details, validationDetail{"to", m})
		}
		toSec, toUsable = v, true
	} else {
		// Cabang angka abort (NaN/Infinity/non-int): union
		// menjawab "Invalid input" tunggal.
		details = append(details,
			validationDetail{"to", "Invalid input"})
	}
	// Refine zod jalan selama from/to terparse integer (atau
	// to=open), walau id/batas from/to sudah invalid; abort hanya
	// bila from/to tidak terpakai di atas.
	if fromUsable && toUsable {
		if !toOpen && toSec < fromSec {
			details = append(details, validationDetail{"",
				"'to' harus lebih besar atau sama dengan 'from'."})
		}
		if toSec-fromSec > 90*86400 {
			details = append(details, validationDetail{"",
				"Rentang waktu maksimal 90 hari."})
		}
	}
	if len(details) > 0 {
		writeCustomersValidation(w, details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	customer, err := api.store.CustomerExists(ctx, id)
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/incident-series", err)
		return
	}
	if customer == nil {
		writePlainError(w, http.StatusNotFound, "Pelanggan tidak ditemukan.")
		return
	}
	data, err := api.store.IncidentSeries(ctx, id,
		int64(fromSec), int64(toSec))
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/incident-series", err)
		return
	}
	if data == nil {
		data = []store.IncidentSeriesPoint{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []store.IncidentSeriesPoint `json:"data"`
	}{data})
}

// --- GET {id}/bot-access ---

func (api *customersReadAPI) botAccess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeCustomersValidation(w, []validationDetail{
			{"", "Invalid UUID"}})
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	phones, err := api.store.ListBotPhones(ctx, id)
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/bot-access", err)
		return
	}
	type phoneJSON struct {
		Phone string `json:"phone"`
		Role  string `json:"role"`
	}
	out := make([]phoneJSON, 0, len(phones))
	for _, p := range phones {
		out = append(out, phoneJSON{p.Phone, p.Role})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Phones []phoneJSON `json:"phones"`
		} `json:"data"`
	}{struct {
		Phones []phoneJSON `json:"phones"`
	}{out}})
}

// --- GET {id}/cpe/hosts + tasks ---

func (api *customersReadAPI) cpeHosts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	hosts, err := api.store.CpeHosts(ctx, r.PathValue("id"))
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/cpe/hosts", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data json.RawMessage `json:"data"`
	}{hosts})
}

func (api *customersReadAPI) cpeTasks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	tasks, err := api.store.CpeTasks(ctx, r.PathValue("id"))
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/cpe/tasks", err)
		return
	}
	type taskJSON struct {
		ID        string `json:"id"`
		Action    string `json:"action"`
		Status    string `json:"status"`
		CreatedAt string `json:"createdAt"`
		UpdatedAt string `json:"updatedAt"`
	}
	out := make([]taskJSON, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, taskJSON{t.ID, t.Action, t.Status,
			fase1.FormatISOms(t.CreatedAt), fase1.FormatISOms(t.UpdatedAt)})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []taskJSON `json:"data"`
	}{out})
}

// --- GET {id}/capture ---

func (api *customersReadAPI) capture(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	ctx, cancel := batch2Context(r)
	defer cancel()
	history, err := api.store.CaptureHistory(ctx, actor.UserID,
		r.PathValue("id"))
	if err != nil {
		api.nestedError(w, "/api/customers/{id}/capture", err)
		return
	}
	type captureJSON struct {
		ID              string          `json:"id"`
		CustomerID      string          `json:"customerId"`
		CustomerIP      string          `json:"customerIp"`
		DurationSeconds int             `json:"durationSeconds"`
		StartedAt       string          `json:"startedAt"`
		EndedAt         string          `json:"endedAt"`
		TotalBytes      int64           `json:"totalBytes"`
		TotalPackets    int             `json:"totalPackets"`
		FlowCount       int             `json:"flowCount"`
		TopApp          string          `json:"topApp"`
		RecordedBy      string          `json:"recordedBy"`
		Flows           json.RawMessage `json:"flows"`
	}
	out := make([]captureJSON, 0, len(history))
	for _, it := range history {
		out = append(out, captureJSON{
			it.ID, it.CustomerID, it.CustomerIP, it.DurationSeconds,
			fase1.FormatISOms(it.StartedAt), fase1.FormatISOms(it.EndedAt),
			it.TotalBytes, it.TotalPackets, it.FlowCount, it.TopApp,
			it.RecordedBy, it.Flows,
		})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []captureJSON `json:"data"`
	}{out})
}
