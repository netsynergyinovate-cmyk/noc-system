package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/cpe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 18 CPE reboot/wifi/test: semantik legacy
// enqueueDiagnosticTask (customerId->PPPoE->device, task DB +
// audit transaksi, simulator sukses palsu), changeDeviceWifi
// (plan/readback/verify TR-069, simulator selalu 404), dan
// buildGenieacsTestConfig/runGenieacsTest/toStandardTestResult
// diport persis di atas cpe.Client + genieConfig existing.
// cpe.Service.Reboot (cooldown) / ChangeWifi (naif) tidak
// dipakai. Sandi Wi-Fi/NBI tidak masuk respons/audit/log.

// genieFetchArrayError memetakan galat cpe.Client ke pesan
// GenieAcsError legacy fetchArray/request. status 404
// ditangani pemanggil sebagai null.
func genieFetchArrayError(err error, cfg genieConfig) string {
	var statusErr *cpe.StatusError
	if errors.As(err, &statusErr) {
		if statusErr.Status == 401 || statusErr.Status == 403 {
			return fmt.Sprintf("GenieACS menolak kredensial (HTTP %d)", statusErr.Status)
		}
		return fmt.Sprintf("GenieACS membalas HTTP %d", statusErr.Status)
	}
	msg := err.Error()
	if errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(msg, "Client.Timeout") ||
		strings.Contains(msg, "context deadline exceeded") {
		return fmt.Sprintf("GenieACS tidak menjawab dalam %d ms", cfg.timeoutMs)
	}
	if strings.HasPrefix(msg, "decode devices:") {
		if strings.Contains(msg, "cannot unmarshal") {
			return "Balasan GenieACS bukan array"
		}
		return "Balasan GenieACS bukan JSON yang valid"
	}
	// Galat transport (http execute <url>: dial tcp <alamat>:
	// ...) dan galat lain tak dikenal disaring jadi generik
	// legacy "fetch failed" (err.message undici): alamat
	// dial NBI/host pemanggil tidak boleh masuk errorReason
	// task reboot (DB+respons) atau error/message cpe/test
	// (Dewi Batch 18 minor 2).
	return "fetch failed"
}

// rawDeviceNbi: getRawDevice legacy — 404/kosong = tidak
// ditemukan, galat lain diteruskan sebagai pesan legacy.
func rawDeviceNbi(ctx context.Context, client genieNbi, cfg genieConfig, id string) (map[string]any, bool, error) {
	query, err := json.Marshal(map[string]string{"_id": id})
	if err != nil {
		return nil, false, err
	}
	devices, err := client.ListDevices(ctx, string(query))
	if err != nil {
		var statusErr *cpe.StatusError
		if errors.As(err, &statusErr) && statusErr.Status == 404 {
			return nil, false, nil
		}
		return nil, false, errors.New(genieFetchArrayError(err, cfg))
	}
	if len(devices) == 0 {
		return nil, false, nil
	}
	return devices[0], true, nil
}

// postTaskLegacy memetakan hasil cpe.Client.PostTask ke
// {ok,error,status} postTask legacy (pesan generik per
// status, timeout memakai timeoutMs config).
func postTaskLegacy(ctx context.Context, client genieNbi, cfg genieConfig,
	deviceID string, task map[string]any, waitMs int) (bool, string, int) {
	status, _, err := client.PostTask(ctx, deviceID, task, true, waitMs)
	if err == nil {
		return true, "", status
	}
	// Legacy postTask: res.ok (2xx apa pun) = sukses; client
	// Go hanya 200/202 tanpa galat.
	if status >= 200 && status < 300 {
		return true, "", status
	}
	switch status {
	case 404:
		return false, "Perangkat tidak ditemukan di GenieACS (HTTP 404)", status
	case 409:
		return false, "Konflik: task bentrok dengan task lain di GenieACS (HTTP 409)", status
	case 504:
		return false, "Perangkat tidak menjawab connection request, mungkin offline (HTTP 504)", status
	case 401, 403:
		return false, fmt.Sprintf("GenieACS menolak kredensial (HTTP %d)", status), status
	case 0:
		msg := err.Error()
		if errors.Is(err, context.DeadlineExceeded) ||
			strings.Contains(msg, "Client.Timeout") ||
			strings.Contains(msg, "context deadline exceeded") {
			return false, fmt.Sprintf("GenieACS tidak menjawab dalam %d ms", cfg.timeoutMs), 0
		}
		return false, "Gagal terhubung ke GenieACS", 0
	default:
		return false, fmt.Sprintf("GenieACS membalas HTTP %d", status), status
	}
}

func genieClientTimeout(cfg genieConfig, waitMs int) int {
	if waitMs > 0 {
		if cfg.timeoutMs > waitMs+3000 {
			return cfg.timeoutMs
		}
		return waitMs + 3000
	}
	return cfg.timeoutMs
}

// --- cpe/{id}/reboot (customerId) ---

func (api *routerCpeAPI) cpeReboot(w http.ResponseWriter, r *http.Request) {
	const template = "/api/cpe/{id}/reboot"
	if _, ok := api.readBodyCap(w, r, template); !ok {
		return
	}
	id := r.PathValue("id")
	AnnotateAudit(r.Context(), "/api/cpe/"+id+"/reboot", nil)
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	customer, err := api.store.CpeCustomerByID(ctx, id)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if customer == nil {
		writeFase1Error(w, 404, "CUSTOMER_NOT_FOUND", "Pelanggan tidak ditemukan.")
		return
	}
	// Target audit service legacy = customerId mentah
	// pemanggil (termasuk huruf besar), bukan id ternormalisasi DB.
	customer.ID = id
	task, err := api.store.CreateCpeRebootTask(ctx, actorID(r), *customer)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	ok := false
	resultSummary := ""
	var latencyMs any
	errorReason := ""
	hasError := false
	cfg, cfgErr := genieConfigFromEnv(api.env)
	if cfgErr != nil {
		errorReason, hasError = cfgErr.Error(), true
	} else {
		client := api.genieClient(cfg, cfg.timeoutMs)
		deviceID := ""
		if cfg.mode == "simulator" {
			deviceID = "sim-" + customer.PppoeUsername
		} else {
			key := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice.1.WANPPPConnection.1.Username._value"
			query, _ := json.Marshal(map[string]string{key: customer.PppoeUsername})
			devices, lerr := client.ListDevicesProjected(ctx, string(query), "_id")
			if lerr != nil {
				var statusErr *cpe.StatusError
				if errors.As(lerr, &statusErr) && statusErr.Status == 404 {
					devices = nil
				} else {
					errorReason, hasError = genieFetchArrayError(lerr, cfg), true
				}
			}
			if !hasError && len(devices) > 0 {
				if found, isStr := devices[0]["_id"].(string); isStr {
					deviceID = found
				}
			}
		}
		if !hasError {
			switch {
			case deviceID == "":
				errorReason = "Perangkat tidak ditemukan di GenieACS atau pelanggan offline."
				hasError = true
			case cfg.mode == "simulator":
				ok = true
				resultSummary = "Perintah reboot berhasil dikirim ke perangkat"
			default:
				taskClient := api.genieClient(cfg, genieClientTimeout(cfg, 5000))
				postOK, postErr, status := postTaskLegacy(ctx, taskClient, cfg,
					deviceID, map[string]any{"name": "reboot"}, 5000)
				ok = postOK
				if !ok {
					errorReason = postErr
					if errorReason == "" {
						errorReason = "Gagal mengirim tugas ke perangkat via GenieACS"
					}
					hasError = true
				} else if status == 202 {
					resultSummary = "Tugas reboot_device diantrekan di GenieACS (menunggu inform perangkat berikutnya)"
				} else {
					resultSummary = "Tugas reboot_device berhasil dieksekusi seketika ke perangkat"
				}
			}
		}
	}
	finalStatus := "failed"
	if ok {
		finalStatus = "success"
	}
	payload := store.NewObj()
	payload.Set("parameters", store.NewObj()).
		Set("customerName", customer.Name).
		Set("pppoeUsername", customer.PppoeUsername).
		Set("resultSummary", resultSummary).
		Set("latencyMs", latencyMs)
	if hasError {
		payload.Set("errorReason", errorReason)
	}
	payload.Set("completedAt", fase1.FormatISOms(api.now()))
	payloadRaw, _ := json.Marshal(payload)
	if err := api.store.FinishCpeTask(ctx, task.ID, finalStatus,
		payloadRaw, api.now()); err != nil {
		api.internal500(w, template, err)
		return
	}
	var createdBy any
	if task.CreatedBy != nil {
		createdBy = *task.CreatedBy
	}
	data := store.NewObj()
	data.Set("id", task.ID).Set("customerId", task.CustomerID).
		Set("action", task.Action).Set("payload", payload).
		Set("status", finalStatus).Set("createdBy", createdBy).
		Set("createdAt", fase1.FormatISOms(task.CreatedAt)).
		Set("updatedAt", fase1.FormatISOms(task.UpdatedAt))
	message := "Perintah reboot berhasil dikirim ke GenieACS."
	status := http.StatusOK
	if !ok {
		status = http.StatusBadRequest
		message = errorReason
		if message == "" {
			message = "GenieACS gagal menjalankan perintah reboot."
		}
	}
	out := store.NewObj()
	out.Set("ok", ok).Set("message", message).Set("data", data)
	writeFase1JSON(w, status, out)
}

// --- cpe/{id}/wifi (deviceId) ---

type wifiPlan struct {
	parameterValues []any
	readBack        []string
	ssidPath        string
	ssidValue       string
	hasSSID         bool
	passPaths       []string
	passValue       string
	hasPass         bool
}

func wifiNode(raw any, path string) map[string]any {
	node := raw
	for _, key := range strings.Split(path, ".") {
		m, isObj := node.(map[string]any)
		if !isObj {
			return nil
		}
		node = m[key]
	}
	m, _ := node.(map[string]any)
	return m
}

var passphraseParams = []string{
	"X_CMS_KeyPassphrase", "KeyPassphrase", "PreSharedKey.1.KeyPassphrase",
}

// planWifiChange18: port planWifiChange legacy persis.
func planWifiChange18(raw map[string]any, index int,
	ssid, password *string) (*wifiPlan, string, string) {
	base := fmt.Sprintf("InternetGatewayDevice.LANDevice.1.WLANConfiguration.%d", index)
	wlan := wifiNode(raw, base)
	if wlan == nil {
		return nil, "WLAN_NOT_FOUND",
			fmt.Sprintf("Modem ini tidak punya SSID nomor %d.", index)
	}
	plan := &wifiPlan{}
	if ssid != nil {
		path := base + ".SSID"
		plan.parameterValues = append(plan.parameterValues,
			[]any{path, *ssid, "xsd:string"})
		plan.readBack = append(plan.readBack, path)
		plan.ssidPath, plan.ssidValue, plan.hasSSID = path, *ssid, true
	}
	if password != nil {
		for _, rel := range passphraseParams {
			node := wifiNode(wlan, rel)
			if node == nil {
				continue
			}
			if _, hasValue := node["_value"]; !hasValue {
				continue
			}
			if writable, present := node["_writable"]; present && writable == false {
				continue
			}
			plan.passPaths = append(plan.passPaths, base+"."+rel)
		}
		if len(plan.passPaths) == 0 {
			return nil, "NO_PASSPHRASE_PARAM",
				"Modem ini tidak punya parameter sandi Wi-Fi yang bisa diubah lewat TR-069."
		}
		for _, path := range plan.passPaths {
			plan.parameterValues = append(plan.parameterValues,
				[]any{path, *password, "xsd:string"})
		}
		plan.readBack = append(plan.readBack, plan.passPaths...)
		plan.passValue, plan.hasPass = *password, true
	}
	if len(plan.parameterValues) == 0 {
		return nil, "NOTHING_TO_CHANGE", "Isi SSID baru atau sandi baru."
	}
	return plan, "", ""
}

func verifyWifiChange18(raw map[string]any, plan *wifiPlan) (any, any) {
	var ssidVerified, passVerified any
	if plan.hasSSID {
		ssidVerified = detailText(readParam(raw, plan.ssidPath)) == plan.ssidValue
	}
	if plan.hasPass {
		var reported []string
		for _, path := range plan.passPaths {
			if v := detailText(readParam(raw, path)); v != "" {
				reported = append(reported, v)
			}
		}
		if len(reported) > 0 {
			all := true
			for _, v := range reported {
				if v != plan.passValue {
					all = false
				}
			}
			passVerified = all
		}
	}
	return ssidVerified, passVerified
}

var (
	wifiPasswordRe = regexp.MustCompile(`^[ -~]{8,63}$`)
	wifiHexRe      = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

func (api *routerCpeAPI) cpeWifi(w http.ResponseWriter, r *http.Request) {
	const template = "/api/cpe/{id}/wifi"
	raw, ok := api.readJsonLegacy18(w, r, template)
	if !ok {
		return
	}
	// changeDeviceWifiSchema strict + refine, details persis.
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	index := 0
	var ssid, password *string
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
	} else {
		details = append(details, unrecognizedKeyDetails(obj,
			map[string]bool{"index": true, "ssid": true, "password": true})...)
		if v, present := obj["index"]; !present {
			details = append(details, validationDetail{"index",
				"Invalid input: expected number, received undefined"})
		} else if n, isNum := v.(float64); !isNum {
			details = append(details, validationDetail{"index",
				"Invalid input: expected number, received " + jsTypeName(v)})
		} else if n != math.Trunc(n) {
			details = append(details, validationDetail{"index",
				"Invalid input: expected int, received number"})
		} else {
			index = int(n)
			if n < 1 {
				details = append(details, validationDetail{"index",
					"Too small: expected number to be >=1"})
			}
			if n > 8 {
				details = append(details, validationDetail{"index",
					"Too big: expected number to be <=8"})
			}
		}
		if v, present := obj["ssid"]; present {
			if s, isStr := v.(string); !isStr {
				details = append(details, validationDetail{"ssid",
					"Invalid input: expected string, received " + jsTypeName(v)})
			} else {
				ssid = &s
				if fase1.JSTrim(s) != s {
					details = append(details, validationDetail{"ssid",
						"SSID tidak boleh diawali/diakhiri spasi"})
				}
				if fase1.JSStringLength(s) < 1 || len([]byte(s)) > 32 {
					details = append(details, validationDetail{"ssid", "SSID 1-32 byte"})
				}
				for _, ch := range s {
					if ch <= 0x1f || ch == 0x7f {
						details = append(details, validationDetail{"ssid",
							"SSID tidak boleh memuat karakter kontrol"})
						break
					}
				}
			}
		}
		if v, present := obj["password"]; present {
			if s, isStr := v.(string); !isStr {
				details = append(details, validationDetail{"password",
					"Invalid input: expected string, received " + jsTypeName(v)})
			} else {
				password = &s
				if !wifiPasswordRe.MatchString(s) && !wifiHexRe.MatchString(s) {
					details = append(details, validationDetail{"password",
						"Sandi Wi-Fi 8-63 karakter ASCII (huruf, angka, simbol) atau 64 digit heksadesimal"})
				}
			}
		}
		if _, hasSSID := obj["ssid"]; !hasSSID {
			if _, hasPass := obj["password"]; !hasPass {
				details = append(details, validationDetail{"",
					"Isi SSID baru atau sandi baru"})
			}
		}
	}
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	id := r.PathValue("id")
	fields := []string{}
	if ssid != nil {
		fields = append(fields, "ssid")
	}
	if password != nil {
		fields = append(fields, "sandi")
	}
	// Target audit legacy "wifi#1" dipotong sanitasi audit
	// Go di "#" (fragment) sehingga index/field hilang;
	// pemisah diganti "wifi-1" agar info audit utuh —
	// deviasi format tercatat Q8. SSID/sandi tidak masuk.
	AnnotateAudit(r.Context(),
		fmt.Sprintf("cpe:%s wifi-%d (%s)", id, index, strings.Join(fields, "+")), nil)
	ctx, cancel := ctxTimeout(r, 55*time.Second)
	defer cancel()
	cfg, err := genieConfigFromEnv(api.env)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if cfg.mode == "simulator" {
		writeCpeNotFound(w)
		return
	}
	client := api.genieClient(cfg, cfg.timeoutMs)
	var rawDevice map[string]any
	deviceID := ""
	for _, candidate := range deviceCandidates(id) {
		found, isFound, lerr := rawDeviceNbi(ctx, client, cfg, candidate)
		if lerr != nil {
			api.internal500(w, template, lerr)
			return
		}
		if isFound {
			rawDevice, deviceID = found, candidate
			break
		}
	}
	if rawDevice == nil {
		writeCpeNotFound(w)
		return
	}
	plan, errCode, errMessage := planWifiChange18(rawDevice, index, ssid, password)
	if plan == nil {
		status := 422
		if errCode == "WLAN_NOT_FOUND" {
			status = 404
		}
		writeFase1Error(w, status, errCode, errMessage)
		return
	}
	taskClient := api.genieClient(cfg, genieClientTimeout(cfg, 20000))
	sentOK, sentErr, sentStatus := postTaskLegacy(ctx, taskClient, cfg,
		deviceID, map[string]any{
			"name":            "setParameterValues",
			"parameterValues": plan.parameterValues,
		}, 20000)
	if !sentOK {
		status := 502
		if sentStatus == 504 {
			status = 504
		}
		message := sentErr
		if message == "" {
			message = "GenieACS menolak perintah."
		}
		writeFase1Error(w, status, "WIFI_CHANGE_FAILED", message)
		return
	}
	verified := store.NewObj()
	if sentStatus == 202 {
		verified.Set("ssid", nil).Set("password", nil)
		out := store.NewObj()
		out.Set("ok", true).Set("status", "queued").Set("verified", verified).
			Set("message", "Perintah tersimpan di GenieACS dan akan dijalankan saat modem menghubungi ACS (modem tidak menjawab sekarang).")
		writeFase1JSON(w, http.StatusOK, out)
		return
	}
	readBack := make([]any, len(plan.readBack))
	for i, path := range plan.readBack {
		readBack[i] = path
	}
	readClient := api.genieClient(cfg, genieClientTimeout(cfg, 15000))
	_, _, _ = postTaskLegacy(ctx, readClient, cfg, deviceID,
		map[string]any{
			"name":           "getParameterValues",
			"parameterNames": readBack,
		}, 15000)
	after, _, lerr := rawDeviceNbi(ctx, client, cfg, deviceID)
	if lerr != nil {
		api.internal500(w, template, lerr)
		return
	}
	ssidVerified, passVerified := verifyWifiChange18(after, plan)
	if ssidVerified == false || passVerified == false {
		writeFase1Error(w, 502, "WIFI_CHANGE_FAILED",
			"Modem menerima perintah tetapi nilainya tidak berubah. Periksa karakter SSID/sandi atau coba lagi.")
		return
	}
	verified.Set("ssid", ssidVerified).Set("password", passVerified)
	message := "Wi-Fi diubah. Perangkat yang terhubung akan terputus dan perlu memakai nama Wi-Fi baru."
	if password != nil {
		message = "Wi-Fi diubah. Perangkat yang terhubung akan terputus dan perlu memakai sandi baru."
	}
	out := store.NewObj()
	out.Set("ok", true).Set("status", "applied").Set("verified", verified).
		Set("message", message)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- cpe/test uji NBI ---

type genieTestInput struct {
	host     *string
	port     *int
	username *string
	password *string
	mode     *string
}

var schemeRe = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
var httpSchemeRe = regexp.MustCompile(`(?i)^https?://`)

// buildGenieTestConfig18: port buildGenieacsTestConfig legacy.
func (api *routerCpeAPI) buildGenieTestConfig18(input genieTestInput) (genieConfig, error) {
	host := ""
	if input.host != nil {
		host = fase1.JSTrim(*input.host)
	}
	username := ""
	if input.username != nil {
		username = fase1.JSTrim(*input.username)
	}
	base, err := genieConfigFromEnv(api.env)
	if err != nil {
		return genieConfig{}, err
	}
	password := ""
	if input.password != nil {
		password = *input.password
	}
	mode := ""
	if input.mode != nil {
		mode = *input.mode
	}
	if host == "" && username == "" && password == "" &&
		mode == "" && input.port == nil {
		return base, nil
	}
	if mode == "simulator" {
		return genieConfig{
			url:       "http://genieacs-simulator.local:7557",
			timeoutMs: base.timeoutMs, mode: "simulator"}, nil
	}
	if host == "" {
		if mode == "real" {
			return genieConfig{}, errors.New("Host wajib diisi untuk mode real.")
		}
		return base, nil
	}
	if schemeRe.MatchString(host) && !httpSchemeRe.MatchString(host) {
		return genieConfig{}, errors.New("Protokol harus http atau https.")
	}
	withScheme := host
	if !httpSchemeRe.MatchString(host) {
		withScheme = "http://" + host
	}
	parsed, perr := url.Parse(withScheme)
	if perr != nil || parsed.Host == "" || parsed.Hostname() == "" ||
		strings.ContainsAny(host, " \t\r\n") {
		return genieConfig{}, errors.New("Host tidak valid.")
	}
	if parsed.Port() != "" {
		p, _ := strconv.Atoi(parsed.Port())
		if p < 1 || p > 65535 {
			return genieConfig{}, errors.New("Host tidak valid.")
		}
	}
	if input.port != nil && parsed.Port() == "" {
		parsed.Host = parsed.Hostname() + ":" + fmt.Sprint(*input.port)
		if strings.Contains(parsed.Hostname(), ":") {
			parsed.Host = "[" + parsed.Hostname() + "]:" + fmt.Sprint(*input.port)
		}
	}
	// Normalisasi new URL legacy: hostname huruf kecil,
	// port bawaan skema dibuang, kredensial tertanam dibuang,
	// path/query dipertahankan.
	parsed.User = nil
	hostname := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") ||
		(parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(hostname, ":") {
		hostname = "[" + hostname + "]"
	}
	if port != "" {
		parsed.Host = hostname + ":" + port
	} else {
		parsed.Host = hostname
	}
	sanitized, serr := sanitizeGenieURL(parsed.String())
	if serr != nil {
		return genieConfig{}, serr
	}
	cfg := genieConfig{url: sanitized, timeoutMs: base.timeoutMs, mode: "real"}
	if username != "" && password != "" {
		cfg.username, cfg.password = username, password
	}
	return cfg, nil
}

var credURLScrubRe = regexp.MustCompile(`//[^/@\s]*:[^/@\s]*@`)

// scrubSecrets18: scrubSecrets legacy (password, header
// Basic, kredensial URL -> ***).
func scrubSecrets18(text string, cfg genieConfig) string {
	out := text
	if cfg.username != "" && cfg.password != "" {
		b64 := base64.StdEncoding.EncodeToString(
			[]byte(cfg.username + ":" + cfg.password))
		for _, secret := range []string{cfg.password, "Basic " + b64, b64} {
			if secret != "" {
				out = strings.ReplaceAll(out, secret, "***")
			}
		}
	} else if cfg.password != "" {
		out = strings.ReplaceAll(out, cfg.password, "***")
	}
	return credURLScrubRe.ReplaceAllString(out, "//***@")
}

var (
	timeoutTextRe = regexp.MustCompile(`(?i)timeout|timed? ?out|abort`)
	authTextRe    = regexp.MustCompile(`\b40[13]\b`)
)

func (api *routerCpeAPI) cpeTest(w http.ResponseWriter, r *http.Request) {
	const template = "/api/cpe/test"
	var input genieTestInput
	if _, hasBody := r.Header["Content-Type"]; hasBody {
		raw, ok := api.readJsonLegacy18(w, r, template)
		if !ok {
			return
		}
		obj, isObj := raw.(map[string]any)
		var details []validationDetail
		if !isObj {
			details = append(details, expectedObjectDetail(raw))
		} else {
			details = append(details, unrecognizedKeyDetails(obj,
				map[string]bool{"host": true, "port": true, "username": true,
					"password": true, "mode": true})...)
			for _, key := range []string{"host", "username", "password"} {
				if v, present := obj[key]; present {
					if s, isStr := v.(string); !isStr {
						details = append(details, validationDetail{key,
							"Invalid input: expected string, received " + jsTypeName(v)})
					} else {
						value := s
						switch key {
						case "host":
							input.host = &value
						case "username":
							input.username = &value
						case "password":
							input.password = &value
						}
					}
				}
			}
			if v, present := obj["port"]; present {
				if n, isNum := v.(float64); !isNum {
					details = append(details, validationDetail{"port",
						"Invalid input: expected number, received " + jsTypeName(v)})
				} else if n != math.Trunc(n) {
					details = append(details, validationDetail{"port",
						"Invalid input: expected int, received number"})
				} else {
					p := int(n)
					input.port = &p
					if n < 1 {
						details = append(details, validationDetail{"port",
							"Too small: expected number to be >=1"})
					}
					if n > 65535 {
						details = append(details, validationDetail{"port",
							"Too big: expected number to be <=65535"})
					}
				}
			}
			if v, present := obj["mode"]; present {
				if s, isStr := v.(string); isStr &&
					(s == "simulator" || s == "real") {
					input.mode = &s
				} else {
					details = append(details, validationDetail{"mode",
						enumMessage([]string{"simulator", "real"})})
				}
			}
		}
		if len(details) > 0 {
			writeValidationWithMessage(w, "Check the supplied fields.", details)
			return
		}
	} else {
		if _, ok := api.readBodyCap(w, r, template); !ok {
			return
		}
	}
	cfg, err := api.buildGenieTestConfig18(input)
	if err != nil {
		writeFase1Error(w, 422, "INVALID_HOST",
			"Host GenieACS tidak valid (harus http/https).")
		return
	}
	ctx, cancel := ctxTimeout(r, 62*time.Second)
	defer cancel()
	okResult := false
	latencyMs := int64(0)
	errorText := ""
	hasError := false
	deviceCount := 0
	hasCount := false
	if cfg.mode == "simulator" {
		okResult, latencyMs, deviceCount, hasCount = true, 15, 0, true
	} else {
		started := time.Now()
		client := api.genieClient(cfg, cfg.timeoutMs)
		devices, lerr := client.ListDevicesProjected(ctx, "{}", "_id")
		latencyMs = time.Since(started).Milliseconds()
		if lerr != nil {
			var statusErr *cpe.StatusError
			if errors.As(lerr, &statusErr) && statusErr.Status == 404 {
				errorText = "Endpoint /devices/ tidak ditemukan (HTTP 404)"
			} else {
				errorText = genieFetchArrayError(lerr, cfg)
			}
			hasError = true
		} else {
			okResult, deviceCount, hasCount = true, len(devices), true
		}
	}
	if hasError {
		errorText = scrubSecrets18(errorText, cfg)
	}
	timedOut := !okResult && timeoutTextRe.MatchString(errorText)
	authFailed := !okResult && authTextRe.MatchString(errorText)
	status := "error"
	code := "HTTP_ERROR"
	if okResult {
		status, code = "connected", "OK"
	} else if timedOut {
		status, code = "timeout", "TIMEOUT"
	} else if authFailed {
		code = "AUTH_FAILED"
	}
	message := errorText
	if okResult {
		message = fmt.Sprintf("Sukses: NBI GenieACS /devices menjawab (%d perangkat).", deviceCount)
	} else if !hasError {
		message = "Gagal terhubung ke GenieACS"
	}
	standard := store.NewObj()
	standard.Set("ok", okResult).Set("latencyMs", latencyMs)
	if hasError {
		standard.Set("error", errorText)
	}
	if hasCount {
		standard.Set("deviceCount", deviceCount)
	}
	standard.Set("mode", cfg.mode).Set("status", status).Set("code", code).
		Set("message", message).
		Set("endpointTested", "GET "+strings.TrimRight(cfg.url, "/")+"/devices/").
		Set("timestamp", api.now().Unix())
	out := standard.Clone()
	out.Set("success", true).Set("data", standard)
	writeFase1JSON(w, http.StatusOK, out)
}
