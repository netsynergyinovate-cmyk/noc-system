package httpapi

// Batch 31 bot inbound cutover POST /api/bot/inbound
// 1 endpoint (sisa 66->65/370). Flag GO_BOT_INBOUND
// literal "1" app-saja, paling akhir sesudah shadow
// + dedupe; backend tidak membaca flag, rute selalu
// terdaftar pola Batch 28-30 (Q10 port 8090). Guard
// cpe:manage sebelum baca body persis legacy (api-key
// gateway read-write / sesi berhak; api-key read
// ditolak mutasi fondasi; fromOwner bukan guard).
// Validator strict persis botInboundSchema: phone
// digit 8-15, text maks 4000, name maks 100,
// fromOwner boolean, messageId 1-255, field asing
// ditolak; 415/400/422 sebelum efek apa pun. Cap
// 64 KiB + timeout ctx 175 dtk (proxy 180) deviasi
// tercatat Q8 dari legacy nol cap/nol timeout:
// payload sah terbesar ter-escape penuh +-26 KiB,
// cabang terlama wifi GenieACS 2x(20+15) + resolve,
// ont refresh 15 + detail, settle Kasir 45 + struk.
// Proxy 502 tanpa fallback/retry, status sah Go
// (termasuk 500/404 ApiError legacy) diteruskan.
// Efek keluar nyata di sini di atas mesin existing:
// GenieACS cpe.Client + planWifiChange18/verify +
// refreshCpe + parseDeviceDetail (ontInfo mapping),
// queue live Routers existing. Simulator = teks
// penolakan persis legacy, nol panggilan keluar.
// Log hanya templat path + kelas error; nomor/nama/
// teks/sandi/messageId/token tidak masuk log.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/botengine"
	"noc-isp/backend/internal/cpe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

const batch31InboundCap = 64 * 1024

type Batch31Store interface {
	HandleInbound31(ctx context.Context,
		in store.InboundInput31, userID string,
		effects store.InboundEffects31) (
		store.InboundResult31, error)
	Customer31ByID(ctx context.Context,
		id string) (*store.Customer31, error)
	AuditWifi31(ctx context.Context, userID,
		customerID string, ssidPresent bool,
		status string) error
	RebootRecent31(ctx context.Context, customerID string,
		now time.Time) (bool, error)
	CreateRebootTask31(ctx context.Context, userID string,
		customer *store.Customer31) (*store.RebootTask31, error)
	FinishRebootTask31(ctx context.Context, taskID,
		status string, payload json.RawMessage,
		now time.Time) error
}

type batch31API struct {
	store   Batch31Store
	logger  *slog.Logger
	env     func(string) string
	routers RouterReader
	demo    bool
	now     func() time.Time
	// genieClient suntik tes mock NBI; kosong =
	// cfg.client existing.
	genieClient func(cfg genieConfig, timeoutMs int) genieNbi
}

func registerBatch31(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch31API{store: opts.Batch31,
		logger: batch2Logger(opts), env: env,
		routers: opts.Routers,
		demo:    opts.CustomersReadDemo,
		now:     batch2Now(opts),
		genieClient: func(cfg genieConfig,
			timeoutMs int) genieNbi {
			return cfg.client(timeoutMs)
		}}
	cpePerm := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermCPEManage})
	mux.Handle("POST /api/bot/inbound",
		cpePerm(http.HandlerFunc(api.inbound)))
	mux.Handle("/api/bot/inbound", methodNotAllowed("POST"))
}

func (api *batch31API) inbound(w http.ResponseWriter,
	r *http.Request) {
	values, order, isObject, kind, ok := readBatch3Body(
		w, r, batch31InboundCap, api.logger, "batch31")
	if !ok {
		return
	}
	if !isObject {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid input: expected object, received " + kind}})
		return
	}
	obj := rawMapToObj25(values, order)
	issues := []fieldIssue25{}
	phone, _ := str29(obj, "phone", false, -1, -1,
		phoneRe29, "Nomor tidak valid", true, &issues)
	text, _ := str29(obj, "text", false, -1, 4000,
		nil, "", true, &issues)
	name, _ := str29(obj, "name", false, -1, 100,
		nil, "", false, &issues)
	var fromOwner bool
	if raw, present := obj.Get("fromOwner"); present {
		b, isBool := raw.(bool)
		if !isBool {
			issues = append(issues, fieldIssue25{"fromOwner",
				zodInvalidType("boolean", raw, true)})
		} else {
			fromOwner = b
		}
	}
	messageID, _ := str29(obj, "messageId", false, 1, 255,
		nil, "", false, &issues)
	unknown29(obj, map[string]bool{
		"phone": true, "text": true, "name": true,
		"fromOwner": true, "messageId": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		175*time.Second)
	defer cancel()
	result, err := api.store.HandleInbound31(ctx,
		store.InboundInput31{Phone: *phone, Text: *text,
			Name: name, FromOwner: fromOwner,
			MessageID: messageID,
			// Gerbang korpus: escape lone surrogate
			// raw (decode Go jadi U+FFFD, jsonb
			// legacy menolak 500 di upsert sesi).
			TextLoneSurrogate: rawLoneSurrogate29(
				values["text"], -1),
			NameLoneSurrogate: rawLoneSurrogate29(
				values["name"], -1)},
		actorID(r), &batch31Effects{api: api})
	if err != nil {
		if errors.Is(err, store.ErrCustomerNotFound31) {
			writeFase1Error(w, http.StatusNotFound,
				"CUSTOMER_NOT_FOUND",
				"Pelanggan tidak ditemukan.")
			return
		}
		api.logger.Error("batch31 handler gagal",
			"path", "/api/bot/inbound",
			"errorClass", fmt.Sprintf("%T", err))
		writeFase1Error(w, http.StatusInternalServerError,
			"INTERNAL_ERROR", "Something went wrong. Try again.")
		return
	}
	writeFase1JSON(w, http.StatusOK, result)
}

// --- efek keluar nyata ---

type batch31Effects struct{ api *batch31API }

// resolveDevice31 persis resolveDeviceId legacy mode
// real (simulator sudah ditolak pemanggil): pelanggan
// absen / device absen = ""; error NBI selain 404
// dilempar (di luar try legacy = 500).
func (e *batch31Effects) resolveDevice31(ctx context.Context,
	cfg genieConfig, customerID string) (string, error) {
	customer, err := e.api.store.Customer31ByID(ctx, customerID)
	if err != nil {
		return "", err
	}
	if customer == nil {
		return "", nil
	}
	client := e.api.genieClient(cfg, cfg.timeoutMs)
	key := "InternetGatewayDevice.WANDevice.1." +
		"WANConnectionDevice.1.WANPPPConnection.1." +
		"Username._value"
	query, _ := json.Marshal(
		map[string]string{key: customer.Pppoe})
	devices, err := client.ListDevicesProjected(
		ctx, string(query), "_id")
	if err != nil {
		var statusErr *cpe.StatusError
		if errors.As(err, &statusErr) &&
			statusErr.Status == 404 {
			return "", nil
		}
		return "", errors.New(genieFetchArrayError(err, cfg))
	}
	if len(devices) > 0 {
		if id, isStr := devices[0]["_id"].(string); isStr {
			return id, nil
		}
	}
	return "", nil
}

type wifiOutcome31 struct {
	status   string // applied | queued
	notFound bool
	planErr  bool // WifiChangeError legacy
	failed   bool // WifiChangeFailed / error lain di try
}

// changeDeviceWifi31 persis changeDeviceWifi legacy:
// raw absen = notFound, plan gagal = planErr
// (WifiChangeError), postTask gagal / verify gagal =
// failed (WifiChangeFailed), 202 = queued tanpa
// readback, 200 = readback + verify.
func (e *batch31Effects) changeDeviceWifi31(
	ctx context.Context, cfg genieConfig, deviceID string,
	index int, ssid *string, password string) wifiOutcome31 {
	client := e.api.genieClient(cfg, cfg.timeoutMs)
	var raw map[string]any
	resolvedID := ""
	for _, candidate := range deviceCandidates(deviceID) {
		found, isFound, err := rawDeviceNbi(
			ctx, client, cfg, candidate)
		if err != nil {
			return wifiOutcome31{failed: true}
		}
		if isFound {
			raw, resolvedID = found, candidate
			break
		}
	}
	if raw == nil {
		return wifiOutcome31{notFound: true}
	}
	pw := password
	plan, _, _ := planWifiChange18(raw, index, ssid, &pw)
	if plan == nil {
		return wifiOutcome31{planErr: true}
	}
	taskClient := e.api.genieClient(cfg,
		genieClientTimeout(cfg, 20000))
	sentOK, _, sentStatus := postTaskLegacy(ctx, taskClient,
		cfg, resolvedID, map[string]any{
			"name":            "setParameterValues",
			"parameterValues": plan.parameterValues,
		}, 20000)
	if !sentOK {
		return wifiOutcome31{failed: true}
	}
	if sentStatus == 202 {
		return wifiOutcome31{status: "queued"}
	}
	readBack := make([]any, len(plan.readBack))
	for i, p := range plan.readBack {
		readBack[i] = p
	}
	readClient := e.api.genieClient(cfg,
		genieClientTimeout(cfg, 15000))
	_, _, _ = postTaskLegacy(ctx, readClient, cfg,
		resolvedID, map[string]any{
			"name":           "getParameterValues",
			"parameterNames": readBack,
		}, 15000)
	after, _, err := rawDeviceNbi(ctx, client, cfg, resolvedID)
	if err != nil {
		return wifiOutcome31{failed: true}
	}
	ssidVerified, passVerified := verifyWifiChange18(after, plan)
	if ssidVerified == false || passVerified == false {
		return wifiOutcome31{failed: true}
	}
	return wifiOutcome31{status: "applied"}
}

// ChangeWifi31 persis deps changeWifi legacy.
func (e *batch31Effects) ChangeWifi31(ctx context.Context,
	customerID string, ssid *string, password,
	userID string) (string, error) {
	cfg, err := genieConfigFromEnv(e.api.env)
	if err != nil {
		return "", err
	}
	if cfg.mode == "simulator" {
		return "Maaf, ganti WiFi otomatis belum tersambung " +
			"ke sistem modem kami. Ketik ADMIN agar dibantu " +
			"petugas.", nil
	}
	deviceID, err := e.resolveDevice31(ctx, cfg, customerID)
	if err != nil {
		return "", err
	}
	if deviceID == "" {
		return "Modem Anda belum terdaftar di sistem " +
			"pengelolaan jarak jauh kami. Ketik ADMIN agar " +
			"dibantu petugas.", nil
	}
	r := e.changeDeviceWifi31(ctx, cfg, deviceID, 1,
		ssid, password)
	switch {
	case r.notFound:
		return "Modem tidak ditemukan. Ketik ADMIN agar " +
			"dibantu petugas.", nil
	case r.planErr:
		return "Modem Anda belum mendukung ganti WiFi " +
			"jarak jauh. Ketik ADMIN agar dibantu petugas.", nil
	case r.failed:
		return "Gagal menghubungi modem (mungkin sedang " +
			"offline). Coba lagi nanti atau ketik ADMIN.", nil
	}
	if r.status == "applied" {
		// WLAN 5 best-effort: WifiChangeError ditelan,
		// raw absen = changeDeviceWifi legacy return
		// null (bukan throw) jadi lanjut audit + teks
		// sukses (m1 Dewi, gerbang korpus); kegagalan
		// lain = teks gagal generik legacy (throw di
		// dalam try), audit tidak ditulis.
		r5 := e.changeDeviceWifi31(ctx, cfg, deviceID, 5,
			ssid, password)
		if r5.failed {
			return "Gagal menghubungi modem (mungkin " +
				"sedang offline). Coba lagi nanti atau " +
				"ketik ADMIN.", nil
		}
	}
	if err := e.api.store.AuditWifi31(ctx, userID,
		customerID, ssid != nil && *ssid != "",
		r.status); err != nil {
		// Audit di dalam try legacy: gagal = teks
		// gagal generik, bukan 500.
		return "Gagal menghubungi modem (mungkin sedang " +
			"offline). Coba lagi nanti atau ketik ADMIN.", nil
	}
	if r.status == "queued" {
		return "Perintah sudah tersimpan, tapi modem sedang " +
			"tidak merespons. Perubahan diterapkan otomatis " +
			"saat modem online lagi.", nil
	}
	text := "Selesai! ✅ "
	if ssid != nil && *ssid != "" {
		text += "Nama WiFi: *" + *ssid + "*. "
	}
	return text + "Sandi WiFi sudah diganti. Perangkat " +
		"Anda akan terputus, sambungkan ulang dengan " +
		"sandi baru.", nil
}

// Reboot31 persis deps reboot + enqueueDiagnosticTask
// legacy: simulator penolakan, jeda 5 menit cpe_tasks,
// task+audit transaksi, eksekusi GenieACS, status
// task menentukan teks. Pelanggan absen = 404 legacy.
func (e *batch31Effects) Reboot31(ctx context.Context,
	customerID, userID string) (string, error) {
	cfg, err := genieConfigFromEnv(e.api.env)
	if err != nil {
		return "", err
	}
	if cfg.mode == "simulator" {
		return "Maaf, restart otomatis belum tersambung ke " +
			"sistem modem kami. Ketik ADMIN agar dibantu " +
			"petugas.", nil
	}
	recent, err := e.api.store.RebootRecent31(
		ctx, customerID, e.api.now())
	if err != nil {
		return "", err
	}
	if recent {
		return "Modem baru saja di-restart. Tunggu 5 menit " +
			"sebelum restart lagi ya.", nil
	}
	customer, err := e.api.store.Customer31ByID(ctx, customerID)
	if err != nil {
		return "", err
	}
	if customer == nil {
		return "", store.ErrCustomerNotFound31
	}
	task, err := e.api.store.CreateRebootTask31(
		ctx, userID, customer)
	if err != nil {
		return "", err
	}
	ok := false
	resultSummary := ""
	errorReason := ""
	hasError := false
	deviceID, rerr := e.resolveDevice31(ctx, cfg, customerID)
	if rerr != nil {
		errorReason, hasError = rerr.Error(), true
	} else if deviceID == "" {
		errorReason = "Perangkat tidak ditemukan di " +
			"GenieACS atau pelanggan offline."
		hasError = true
	} else {
		taskClient := e.api.genieClient(cfg,
			genieClientTimeout(cfg, 5000))
		postOK, postErr, status := postTaskLegacy(ctx,
			taskClient, cfg, deviceID,
			map[string]any{"name": "reboot"}, 5000)
		ok = postOK
		if !ok {
			errorReason = postErr
			if errorReason == "" {
				errorReason = "Gagal mengirim tugas ke " +
					"perangkat via GenieACS"
			}
			hasError = true
		} else if status == 202 {
			resultSummary = "Tugas reboot_device diantrekan " +
				"di GenieACS (menunggu inform perangkat " +
				"berikutnya)"
		} else {
			resultSummary = "Tugas reboot_device berhasil " +
				"dieksekusi seketika ke perangkat"
		}
	}
	finalStatus := "failed"
	if ok {
		finalStatus = "success"
	}
	payload := store.NewObj()
	payload.Set("parameters", store.NewObj()).
		Set("customerName", customer.Name).
		Set("pppoeUsername", customer.Pppoe).
		Set("resultSummary", resultSummary).
		Set("latencyMs", nil)
	if hasError {
		payload.Set("errorReason", errorReason)
	}
	payload.Set("completedAt",
		fase1.FormatISOms(e.api.now()))
	payloadRaw, _ := json.Marshal(payload)
	if err := e.api.store.FinishRebootTask31(ctx, task.ID,
		finalStatus, payloadRaw, e.api.now()); err != nil {
		return "", err
	}
	if finalStatus == "success" {
		return "Perintah restart terkirim. 🔄 Modem " +
			"menyala ulang 1-3 menit; tunggu lampu " +
			"indikator stabil lalu coba lagi.", nil
	}
	return "Modem tidak bisa dihubungi untuk restart " +
		"(mungkin offline). Ketik GANGGUAN untuk cek, " +
		"atau ADMIN.", nil
}

// Ont31 persis deps ont legacy: simulator / belum
// terdaftar = string alasan, fresh refresh best-effort
// (gagal = laporan terakhir), detail absen = string,
// error baca detail dilempar (500).
func (e *batch31Effects) Ont31(ctx context.Context,
	customerID string, fresh bool) (*botengine.OntInfo,
	string, error) {
	cfg, err := genieConfigFromEnv(e.api.env)
	if err != nil {
		return nil, "", err
	}
	if cfg.mode == "simulator" {
		return nil, "modem belum tersambung ke sistem " +
			"pemantauan jarak jauh kami.", nil
	}
	deviceID, err := e.resolveDevice31(ctx, cfg, customerID)
	if err != nil {
		return nil, "", err
	}
	if deviceID == "" {
		return nil, "modem Kakak belum terdaftar di sistem " +
			"pemantauan jarak jauh kami.", nil
	}
	refreshed := false
	if fresh {
		// refreshCpe existing menelan error jadi false,
		// hasil sama legacy catch->refreshed false.
		refreshed = (&networkReadAPI{env: e.api.env}).
			refreshCpe(ctx, cfg, deviceID)
	}
	client := e.api.genieClient(cfg, cfg.timeoutMs)
	var raw map[string]any
	for _, candidate := range deviceCandidates(deviceID) {
		found, isFound, lerr := rawDeviceNbi(
			ctx, client, cfg, candidate)
		if lerr != nil {
			return nil, "", lerr
		}
		if isFound {
			raw = found
			break
		}
	}
	if raw == nil {
		return nil, "modem tidak ditemukan di sistem " +
			"pemantauan.", nil
	}
	return ontInfo31(parseDeviceDetail(raw), refreshed),
		"", nil
}

var (
	connectedRe31 = regexp.MustCompile(`(?i)^connected$`)
	wifiHostRe31  = regexp.MustCompile(
		`(?i)802\.11|wi-?fi|wlan`)
)

// ontInfo31 cermin ontInfo lib/bot/ont.ts atas
// parseDeviceDetail existing.
func ontInfo31(d cpeDetailJSON,
	fresh bool) *botengine.OntInfo {
	var wan *detailWan
	for i := range d.Wans {
		if d.Wans[i].IP != "" && d.Wans[i].Kind == "PPPoE" {
			wan = &d.Wans[i]
			break
		}
	}
	if wan == nil {
		for i := range d.Wans {
			if d.Wans[i].IP != "" {
				wan = &d.Wans[i]
				break
			}
		}
	}
	if wan == nil && len(d.Wans) > 0 {
		wan = &d.Wans[0]
	}
	model := d.Manufacturer
	if d.ProductClass != "" {
		if model != "" {
			model += " "
		}
		model += d.ProductClass
	}
	var lastInform *string
	if d.LastInform != "" {
		v := d.LastInform
		lastInform = &v
	}
	wanStatus := ""
	wanIP := d.WanIP
	if wan != nil {
		wanStatus = wan.Status
		if connectedRe31.MatchString(wan.Status) {
			wanStatus = "Terhubung"
		}
		if wan.IP != "" {
			wanIP = wan.IP
		}
	}
	temp := d.Optical.TemperatureC
	if temp == nil && len(d.Health.Temperatures) > 0 {
		v := d.Health.Temperatures[0].Celsius
		temp = &v
	}
	out := &botengine.OntInfo{
		Model: model, Firmware: d.SoftwareVersion,
		Serial:        d.SerialNumber,
		UptimeSeconds: d.UptimeSeconds,
		LastInform:    lastInform, Fresh: fresh,
		WanStatus: wanStatus, WanIP: wanIP,
		RxDbm: d.Optical.RxDbm, TxDbm: d.Optical.TxDbm,
		TemperatureC: temp,
		CPUPercent:   d.Health.CpuPercent,
	}
	for _, w := range d.Wlans {
		out.Wlans = append(out.Wlans, botengine.OntWlan{
			SSID: w.SSID, Clients: int(w.Clients),
			Enabled: w.Enabled})
	}
	if out.Wlans == nil {
		out.Wlans = []botengine.OntWlan{}
	}
	for _, eth := range d.Ethernet {
		out.Lan.Total++
		if eth.LinkUp {
			out.Lan.Up++
		}
	}
	for _, h := range d.Hosts {
		if !h.Active {
			continue
		}
		out.Hosts = append(out.Hosts, botengine.OntHost{
			Name: h.Hostname, IP: h.IP,
			Wifi: wifiHostRe31.MatchString(
				h.InterfaceType + " " + h.Band)})
	}
	if out.Hosts == nil {
		out.Hosts = []botengine.OntHost{}
	}
	return out
}

// UsageLive31 persis getCustomerLiveTraffic legacy di
// atas Routers existing: demo/router- mock kosong =
// null, router bukan UUID / queue absen = null,
// router tak terjangkau = error (ditelan pemanggil).
func (e *batch31Effects) UsageLive31(ctx context.Context,
	customer *store.Customer31) (*store.LiveUsage31, error) {
	if e.api.demo ||
		strings.HasPrefix(customer.RouterID, "router-") {
		return nil, nil
	}
	if e.api.routers == nil {
		return nil, errors.New("gerbang router kosong")
	}
	raw, err := e.api.routers.Read(ctx, customer.RouterID,
		"/rest/queue/simple", url.Values{})
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "[") {
		return nil, nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	name := "<pppoe-" + customer.Pppoe + ">"
	words := strings.Fields(strings.ToLower(customer.Pppoe))
	for _, row := range rows {
		qName := rawString(row["name"])
		haystack := strings.ToLower(qName + " " +
			rawString(row["target"]) + " " +
			rawString(row["comment"]))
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
		rateUp, rateDown := parseBpsPair(
			rawString(row["rate"]))
		maxUp, maxDown := parseBpsPair(
			rawString(row["max-limit"]))
		return &store.LiveUsage31{
			DownloadBps:    float64(rateDown),
			UploadBps:      float64(rateUp),
			MaxDownloadBps: float64(maxDown),
			MaxUploadBps:   float64(maxUp),
		}, nil
	}
	return nil, nil
}
