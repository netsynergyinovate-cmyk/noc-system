package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/cpe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// CPE 5 + ont-web settings 1 port persis cpe-devices/cpe-detail
// service + genieacs client/config/device-detail legacy.
// Klien GenieACS Go existing dipakai ulang (ListDevices/
// PostTask/DeleteTask); shaping diport. Q1: payload cpe/tasks
// persis legacy (bisa sandi Wi-Fi pending) sesi-saja, flag
// GO_CPE_READ ditahan penegasan. Q2: detail refresh GET-menulis
// task TR-069 sesi-saja tanpa audit, flag terakhir. Sandi
// tidak pernah keluar jalur detail/list (hasPassphrase saja).

type genieConfig struct {
	url       string
	username  string
	password  string
	timeoutMs int
	mode      string // real|simulator
}

func sanitizeGenieURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" {
		return "", fmt.Errorf("GENIEACS_NBI_URL harus http:// atau https://")
	}
	u.User = nil
	if u.Path == "" {
		u.Path = "/"
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

func (api *networkReadAPI) genieConfig() (genieConfig, error) {
	return genieConfigFromEnv(api.env)
}

// genieConfigFromEnv: getGenieacsConfig legacy, dipakai ulang
// Batch 16 + Batch 18 (env dibaca per permintaan).
func genieConfigFromEnv(env func(string) string) (genieConfig, error) {
	timeoutMs := 5000
	if raw := env("GENIEACS_TIMEOUT_MS"); strings.TrimSpace(raw) != "" {
		n := fase1.JSNumberString(raw)
		if n == math.Trunc(n) && n >= 500 && n <= 60000 {
			timeoutMs = int(n)
		}
	}
	rawURL := strings.TrimSpace(env("GENIEACS_NBI_URL"))
	if env("DASHBOARD_DATA") != "live" || rawURL == "" {
		return genieConfig{
			url:       "http://genieacs-simulator.local:7557",
			timeoutMs: timeoutMs, mode: "simulator"}, nil
	}
	sanitized, err := sanitizeGenieURL(rawURL)
	if err != nil {
		return genieConfig{}, err
	}
	cfg := genieConfig{url: sanitized, timeoutMs: timeoutMs, mode: "real"}
	username := strings.TrimSpace(env("GENIEACS_NBI_USER"))
	password := env("GENIEACS_NBI_PASSWORD")
	if username != "" && password != "" {
		cfg.username, cfg.password = username, password
	}
	return cfg, nil
}

func (cfg genieConfig) client(timeoutMs int) *cpe.Client {
	return cpe.NewClient(cpe.Config{
		BaseURL: cfg.url, Username: cfg.username,
		Password: cfg.password,
		Timeout:  time.Duration(timeoutMs) * time.Millisecond})
}

// --- helper raw GenieACS (client.ts) ---

func isObj(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func unwrap(v any) any {
	if m, ok := v.(map[string]any); ok {
		if val, exists := m["_value"]; exists {
			return val
		}
		return nil
	}
	if _, ok := v.([]any); ok {
		return nil
	}
	return v
}

const undefinedSentinel = "\x00undefined"

func readRaw(raw map[string]any, path string) any {
	if v, exists := raw[path]; exists {
		return unwrap(v)
	}
	var node any = raw
	for _, seg := range strings.Split(path, ".") {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		v, exists := m[seg]
		if !exists {
			return nil
		}
		node = v
	}
	return unwrap(node)
}

var genieRoots = []string{"InternetGatewayDevice", "Device"}

func readAny(raw map[string]any, paths ...string) any {
	for _, p := range paths {
		for _, root := range genieRoots {
			v := readRaw(raw, root+"."+p)
			if v != nil && v != "" {
				return v
			}
		}
	}
	return nil
}

func genieIndexes(raw map[string]any, prefix string) []int {
	set := map[int]bool{}
	var node any = raw
	for _, seg := range strings.Split(prefix, ".") {
		if m, ok := node.(map[string]any); ok {
			node = m[seg]
		} else {
			node = nil
		}
	}
	if m, ok := node.(map[string]any); ok {
		for k := range m {
			if regexp.MustCompile(`^\d+$`).MatchString(k) {
				n, _ := strconv.Atoi(k)
				set[n] = true
			}
		}
	}
	flat := prefix + "."
	for k := range raw {
		if strings.HasPrefix(k, flat) {
			m := regexp.MustCompile(`^(\d+)(\.|$)`).
				FindStringSubmatch(k[len(flat):])
			if m != nil {
				n, _ := strconv.Atoi(m[1])
				set[n] = true
			}
		}
	}
	out := make([]int, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

func jsString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return store.JSNumberToString(t)
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			if item == nil {
				parts[i] = ""
			} else {
				parts[i] = jsString(item)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

func genieNum(v any) *float64 {
	if v == nil || v == "" {
		return nil
	}
	n := fase1.JSNumber(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func genieBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	s := strings.ToLower(jsString(v))
	return s == "true" || s == "1" || s == "up" || s == "enabled"
}

func epochSeconds(v any) int64 {
	if v == nil || v == "" {
		return 0
	}
	if n, ok := v.(float64); ok {
		if n > 1e11 {
			return int64(math.Floor(n / 1000))
		}
		return int64(math.Floor(n))
	}
	s := jsString(v)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339,
		"2006-01-02T15:04:05.000Z07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// --- CpeDevice shaping ---

type cpeHostJSON struct {
	Hostname      string `json:"hostname"`
	IP            string `json:"ip"`
	Mac           string `json:"mac"`
	InterfaceType string `json:"interfaceType"`
	Active        bool   `json:"active"`
}

type cpeWifiJSON struct {
	SSID           string  `json:"ssid"`
	Enabled        bool    `json:"enabled"`
	Channel        float64 `json:"channel"`
	Security       string  `json:"security"`
	RadioFrequency string  `json:"radioFrequency"`
	ClientCount    int     `json:"clientCount"`
}

type cpeOpticalJSON struct {
	RxDbm        *float64 `json:"rxDbm"`
	TxDbm        *float64 `json:"txDbm"`
	BiasMa       *float64 `json:"biasMa"`
	VoltageV     *float64 `json:"voltageV"`
	TemperatureC *float64 `json:"temperatureC"`
}

type cpeTempJSON struct {
	Name    string  `json:"name"`
	Celsius float64 `json:"celsius"`
}

type cpeHealthJSON struct {
	CpuPercent    *float64      `json:"cpuPercent"`
	MemoryFreeKb  *float64      `json:"memoryFreeKb"`
	MemoryTotalKb *float64      `json:"memoryTotalKb"`
	Temperatures  []cpeTempJSON `json:"temperatures"`
}

type cpeDeviceJSON struct {
	ID              string         `json:"id"`
	DeviceID        string         `json:"deviceId"`
	CustomerID      string         `json:"customerId"`
	CustomerName    string         `json:"customerName"`
	PppoeUsername   string         `json:"pppoeUsername"`
	Address         string         `json:"address"`
	OdpName         string         `json:"odpName"`
	RouterID        string         `json:"routerId"`
	Model           string         `json:"model"`
	Manufacturer    string         `json:"manufacturer"`
	OUI             string         `json:"oui"`
	ProductClass    string         `json:"productClass"`
	SerialNumber    string         `json:"serialNumber"`
	HardwareVersion string         `json:"hardwareVersion"`
	SoftwareVersion string         `json:"softwareVersion"`
	UptimeSeconds   int64          `json:"uptimeSeconds"`
	UptimeText      string         `json:"uptimeText"`
	WanIP           string         `json:"wanIp"`
	LanIP           string         `json:"lanIp"`
	MacAddress      string         `json:"macAddress"`
	IsOnline        bool           `json:"isOnline"`
	LastInformAt    int64          `json:"lastInformAt"`
	OpticalPowerDbm float64        `json:"opticalPowerDbm"`
	Optical         cpeOpticalJSON `json:"optical"`
	Health          cpeHealthJSON  `json:"health"`
	Wifi            cpeWifiJSON    `json:"wifi"`
	Hosts           []cpeHostJSON  `json:"hosts"`
	Acs             struct {
		URL                  string   `json:"url"`
		InformEnabled        bool     `json:"informEnabled"`
		InformIntervalSec    *float64 `json:"informIntervalSec"`
		ConnectionRequestURL string   `json:"connectionRequestUrl"`
	} `json:"acs"`
}

var junkMacRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^00:00:00:00:00:`),
	regexp.MustCompile(`(?i)^00[:-]00[:-]00[:-]00[:-]00[:-]00$`),
}

func isJunkMac(mac string) bool {
	if mac == "" {
		return false
	}
	for _, re := range junkMacRes {
		if re.MatchString(mac) {
			return true
		}
	}
	return false
}

func hostInterfaceType(typ, layer1 string) string {
	t := strings.ToLower(typ + " " + layer1)
	if strings.Contains(t, "802.11") || strings.Contains(t, "wifi") ||
		strings.Contains(t, "wlan") || strings.Contains(t, "ssid") {
		if strings.Contains(t, "5g") || strings.Contains(t, "5ghz") {
			return "wifi_5g"
		}
		return "wifi_2.4g"
	}
	return "ethernet"
}

func parseCpeHosts(raw map[string]any) []cpeHostJSON {
	hosts := []cpeHostJSON{}
	associated := map[string]bool{}
	wlanBase := "InternetGatewayDevice.LANDevice.1.WLANConfiguration"
	for _, w := range genieIndexes(raw, wlanBase) {
		assocBase := fmt.Sprintf("%s.%d.AssociatedDevice", wlanBase, w)
		for _, a := range genieIndexes(raw, assocBase) {
			p := fmt.Sprintf("%s.%d", assocBase, a)
			mac := strings.ToLower(firstNonEmpty(
				jsString(readRaw(raw, p+".AssociatedDeviceMACAddress")),
				jsString(readRaw(raw, p+".MACAddress"))))
			if mac != "" && !isJunkMac(mac) {
				associated[mac] = true
			}
		}
	}
	for _, base := range []string{
		"InternetGatewayDevice.LANDevice.1.Hosts.Host",
		"Device.Hosts.Host"} {
		for _, i := range genieIndexes(raw, base) {
			p := fmt.Sprintf("%s.%d", base, i)
			ip := jsString(readRaw(raw, p+".IPAddress"))
			mac := strings.ToLower(firstNonEmpty(
				jsString(readRaw(raw, p+".MACAddress")),
				jsString(readRaw(raw, p+".PhysAddress"))))
			if (ip == "" && mac == "") || isJunkMac(mac) {
				continue
			}
			activeRaw := readRaw(raw, p+".Active")
			active := (mac != "" && associated[mac]) ||
				activeRaw == nil || genieBool(activeRaw)
			hostname := jsString(readRaw(raw, p+".HostName"))
			if hostname == "" {
				hostname = "(tanpa nama)"
			}
			hosts = append(hosts, cpeHostJSON{hostname, ip, mac,
				hostInterfaceType(
					jsString(readRaw(raw, p+".InterfaceType")),
					jsString(readRaw(raw, p+".Layer1Interface"))),
				active})
		}
	}
	return hosts
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseCpeWifi(raw map[string]any, hostCount int) cpeWifiJSON {
	wifi := cpeWifiJSON{RadioFrequency: "2.4GHz", ClientCount: hostCount}
	tr098 := "InternetGatewayDevice.LANDevice.1.WLANConfiguration"
	for _, i := range genieIndexes(raw, tr098) {
		p := fmt.Sprintf("%s.%d", tr098, i)
		if jsString(readRaw(raw, p+".SSID")) == "" {
			continue
		}
		wifi.SSID = jsString(readRaw(raw, p+".SSID"))
		wifi.Enabled = genieBool(readRaw(raw, p+".Enable"))
		if n := genieNum(readRaw(raw, p+".Channel")); n != nil {
			wifi.Channel = *n
		}
		wifi.Security = firstNonEmpty(
			jsString(readRaw(raw, p+".BeaconType")),
			jsString(readRaw(raw, p+".WPAAuthenticationMode")))
		band := jsString(readRaw(raw, p+".OperatingFrequencyBand"))
		if strings.HasPrefix(band, "5") || i >= 5 {
			wifi.RadioFrequency = "5GHz"
		}
		return wifi
	}
	for _, i := range genieIndexes(raw, "Device.WiFi.SSID") {
		p := fmt.Sprintf("Device.WiFi.SSID.%d", i)
		if jsString(readRaw(raw, p+".SSID")) == "" {
			continue
		}
		wifi.SSID = jsString(readRaw(raw, p+".SSID"))
		wifi.Enabled = genieBool(readRaw(raw, p+".Enable"))
		if radios := genieIndexes(raw, "Device.WiFi.Radio"); len(radios) > 0 {
			r := fmt.Sprintf("Device.WiFi.Radio.%d", radios[0])
			if n := genieNum(readRaw(raw, r+".Channel")); n != nil {
				wifi.Channel = *n
			}
			if strings.HasPrefix(jsString(readRaw(raw,
				r+".OperatingFrequencyBand")), "5") {
				wifi.RadioFrequency = "5GHz"
			}
		}
		if aps := genieIndexes(raw, "Device.WiFi.AccessPoint"); len(aps) > 0 {
			wifi.Security = jsString(readRaw(raw, fmt.Sprintf(
				"Device.WiFi.AccessPoint.%d.Security.ModeEnabled", aps[0])))
		}
		break
	}
	return wifi
}

func firstWanIP(raw map[string]any) string {
	base := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice"
	for _, i := range genieIndexes(raw, base) {
		for _, kind := range []string{"WANPPPConnection", "WANIPConnection"} {
			prefix := fmt.Sprintf("%s.%d.%s", base, i, kind)
			for _, j := range genieIndexes(raw, prefix) {
				ip := jsString(readRaw(raw, fmt.Sprintf(
					"%s.%d.ExternalIPAddress", prefix, j)))
				if ip != "" && ip != "0.0.0.0" {
					return ip
				}
			}
		}
	}
	for _, i := range genieIndexes(raw, "Device.IP.Interface") {
		prefix := fmt.Sprintf("Device.IP.Interface.%d.IPv4Address", i)
		for _, j := range genieIndexes(raw, prefix) {
			ip := jsString(readRaw(raw,
				fmt.Sprintf("%s.%d.IPAddress", prefix, j)))
			if ip != "" && !strings.HasPrefix(ip, "127.") &&
				!strings.HasPrefix(ip, "192.168.") {
				return ip
			}
		}
	}
	for _, i := range genieIndexes(raw, "Device.PPP.Interface") {
		ip := jsString(readRaw(raw, fmt.Sprintf(
			"Device.PPP.Interface.%d.IPCP.LocalIPAddress", i)))
		if ip != "" && ip != "0.0.0.0" {
			return ip
		}
	}
	for _, path := range []string{"VirtualParameters.ipPppoe",
		"VirtualParameters.ipTr069"} {
		if ip := jsString(readRaw(raw, path)); ip != "" && ip != "0.0.0.0" {
			return ip
		}
	}
	crURL := jsString(readAny(raw, "ManagementServer.ConnectionRequestURL"))
	if m := regexp.MustCompile(`(?i)^https?://([^:/]+)`).
		FindStringSubmatch(crURL); m != nil && m[1] != "0.0.0.0" {
		return m[1]
	}
	return ""
}

func readPppoeUsername(raw map[string]any) string {
	base := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice"
	for _, i := range genieIndexes(raw, base) {
		prefix := fmt.Sprintf("%s.%d.WANPPPConnection", base, i)
		for _, j := range genieIndexes(raw, prefix) {
			if u := jsString(readRaw(raw,
				fmt.Sprintf("%s.%d.Username", prefix, j))); u != "" {
				return u
			}
		}
	}
	for _, i := range genieIndexes(raw, "Device.PPP.Interface") {
		if u := jsString(readRaw(raw, fmt.Sprintf(
			"Device.PPP.Interface.%d.Username", i))); u != "" {
			return u
		}
	}
	return ""
}

var numUnitRe = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

func numWithUnit(v any) *float64 {
	if v == nil || v == "" {
		return nil
	}
	m := numUnitRe.FindString(jsStringRaw(v))
	if m == "" {
		return nil
	}
	n, err := strconv.ParseFloat(m, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func jsStringRaw(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsString(v)
}

func round2(n float64) float64 { return jsRoundD(n, 2) }

func dbmTenths(v any) *float64 {
	n := genieNum(v)
	if n == nil || *n <= 0 {
		return nil
	}
	r := round2(10 * math.Log10(*n*0.0001))
	return &r
}

func parseCpeOptical(raw map[string]any) cpeOpticalJSON {
	empty := cpeOpticalJSON{}
	for _, root := range genieRoots {
		p := root + ".X_ALU_OntOpticalParam"
		rx := numWithUnit(readRaw(raw, p+".RXPower"))
		if rx == nil {
			continue
		}
		return cpeOpticalJSON{rx,
			numWithUnit(readRaw(raw, p+".TXPower")),
			numWithUnit(readRaw(raw, p+".BiasCurrent")),
			numWithUnit(readRaw(raw, p+".SupplyVottage")),
			numWithUnit(readRaw(raw, p+".TransceiverTemperature"))}
	}
	for _, root := range genieRoots {
		p := root + ".DeviceInfo.XponInterface"
		rx := numWithUnit(readRaw(raw, p+".RXPower"))
		if rx == nil {
			continue
		}
		out := empty
		out.RxDbm = rx
		out.TxDbm = numWithUnit(readRaw(raw, p+".TXPower"))
		out.TemperatureC = numWithUnit(
			readRaw(raw, p+".TransceiverTemperature"))
		return out
	}
	for _, suffix := range []string{
		".WANDevice.1.X_CT-COM_EponInterfaceConfig",
		".WANDevice.1.X_CT-COM_GponInterfaceConfig"} {
		for _, root := range genieRoots {
			p := root + suffix
			rx := dbmTenths(readRaw(raw, p+".RXPower"))
			if rx == nil {
				continue
			}
			return rawOptical(raw, p, rx)
		}
	}
	for _, root := range genieRoots {
		for _, typ := range []string{"Epon", "Gpon"} {
			p := fmt.Sprintf("%s.WANDevice.1.X_CMCC_%sInterfaceConfig",
				root, typ)
			rx := dbmTenths(readRaw(raw, p+".RXPower"))
			if rx == nil {
				continue
			}
			return rawOptical(raw, p, rx)
		}
	}
	for _, root := range genieRoots {
		p := root + ".Optical.Interface.1"
		rawSignal := genieNum(readRaw(raw, p+".OpticalSignalLevel"))
		if rawSignal == nil {
			continue
		}
		rx := round2(*rawSignal)
		if math.Abs(*rawSignal) > 100 {
			rx = round2(*rawSignal * 0.001)
		}
		var tx *float64
		if rawTx := genieNum(readRaw(raw, p+".TransmitOpticalLevel")); rawTx != nil {
			v := round2(*rawTx)
			if math.Abs(*rawTx) > 100 {
				v = round2(*rawTx * 0.001)
			}
			tx = &v
		}
		out := empty
		out.RxDbm, out.TxDbm = &rx, tx
		return out
	}
	if vpRx := genieNum(readAny(raw, "VirtualParameters.rxPower")); vpRx != nil {
		out := empty
		rx := round2(*vpRx)
		out.RxDbm = &rx
		if vpTx := genieNum(readAny(raw, "VirtualParameters.txPower")); vpTx != nil {
			tx := round2(*vpTx)
			out.TxDbm = &tx
		}
		return out
	}
	return empty
}

func rawOptical(raw map[string]any, p string, rx *float64) cpeOpticalJSON {
	out := cpeOpticalJSON{RxDbm: rx,
		TxDbm: dbmTenths(readRaw(raw, p+".TXPower"))}
	if bias := genieNum(readRaw(raw, p+".BiasCurrent")); bias != nil {
		v := round2(*bias / 1000)
		out.BiasMa = &v
	}
	if volt := genieNum(readRaw(raw, p+".SupplyVottage")); volt != nil {
		v := round2(*volt / 10000)
		out.VoltageV = &v
	}
	if temp := genieNum(readRaw(raw, p+".TransceiverTemperature")); temp != nil && *temp != 0 {
		v := round2(*temp / 256)
		out.TemperatureC = &v
	}
	return out
}

func parseCpeHealth(raw map[string]any) cpeHealthJSON {
	health := cpeHealthJSON{
		CpuPercent: genieNum(readAny(raw,
			"DeviceInfo.ProcessStatus.CPUUsage")),
		MemoryFreeKb: genieNum(readAny(raw,
			"DeviceInfo.MemoryStatus.Free")),
		MemoryTotalKb: genieNum(readAny(raw,
			"DeviceInfo.MemoryStatus.Total")),
		Temperatures: []cpeTempJSON{},
	}
	for _, root := range genieRoots {
		base := root + ".DeviceInfo.TemperatureStatus.TemperatureSensor"
		for _, i := range genieIndexes(raw, base) {
			celsius := genieNum(readRaw(raw,
				fmt.Sprintf("%s.%d.Value", base, i)))
			if celsius == nil {
				continue
			}
			name := jsString(readRaw(raw,
				fmt.Sprintf("%s.%d.Name", base, i)))
			if name == "" {
				name = fmt.Sprintf("Sensor %d", i)
			}
			health.Temperatures = append(health.Temperatures,
				cpeTempJSON{name, *celsius})
		}
		if len(health.Temperatures) > 0 {
			break
		}
	}
	return health
}

func readCpeMac(raw map[string]any) string {
	if mgmt := jsString(readAny(raw, "ManagementServer.mac")); mgmt != "" {
		return mgmt
	}
	base := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice"
	for _, i := range genieIndexes(raw, base) {
		for _, kind := range []string{"WANPPPConnection", "WANIPConnection"} {
			prefix := fmt.Sprintf("%s.%d.%s", base, i, kind)
			for _, j := range genieIndexes(raw, prefix) {
				if mac := jsString(readRaw(raw, fmt.Sprintf(
					"%s.%d.MACAddress", prefix, j))); mac != "" {
					return mac
				}
			}
		}
	}
	return ""
}

func formatUptimeText(seconds int64) string {
	if seconds <= 0 {
		return "—"
	}
	d := seconds / 86400
	h := (seconds % 86400) / 3600
	m := (seconds % 3600) / 60
	if d > 0 {
		return fmt.Sprintf("%d hari %d jam", d, h)
	}
	if h > 0 {
		return fmt.Sprintf("%d jam %d menit", h, m)
	}
	return fmt.Sprintf("%d menit", m)
}

func mapGenieToCpe(raw map[string]any, nowSeconds int64) cpeDeviceJSON {
	if raw == nil {
		raw = map[string]any{}
	}
	idObj, _ := raw["_deviceId"].(map[string]any)
	deviceID := jsString(raw["_id"])
	decoded, err := url.PathUnescape(deviceID)
	if err != nil {
		decoded = deviceID
	}
	idParts := strings.Split(decoded, "-")
	oui, productClass, serialFromID := "", "", ""
	if len(idParts) >= 3 {
		oui = idParts[0]
		productClass = strings.Join(idParts[1:len(idParts)-1], "-")
		serialFromID = idParts[len(idParts)-1]
	}
	if v := jsString(idObj["_OUI"]); v != "" {
		oui = v
	}
	if v := jsString(idObj["_ProductClass"]); v != "" {
		productClass = v
	}
	serial := firstNonEmpty(
		jsString(readAny(raw, "DeviceInfo.SerialNumber")),
		jsString(idObj["_SerialNumber"]), serialFromID)
	manufacturer := firstNonEmpty(
		jsString(readAny(raw, "DeviceInfo.Manufacturer")),
		jsString(idObj["_Manufacturer"]))
	model := firstNonEmpty(
		jsString(readAny(raw, "DeviceInfo.ModelName")),
		jsString(readAny(raw, "DeviceInfo.ProductClass")),
		productClass)
	uptime := int64(0)
	if n := genieNum(readAny(raw, "DeviceInfo.UpTime")); n != nil {
		uptime = int64(math.Max(0, math.Floor(*n)))
	}
	lastInformRaw := raw["_lastInform"]
	if lastInformRaw == nil {
		lastInformRaw = readAny(raw, "ManagementServer.LastInform")
	}
	lastInform := epochSeconds(lastInformRaw)
	hosts := parseCpeHosts(raw)
	optical := parseCpeOptical(raw)
	health := parseCpeHealth(raw)
	if len(health.Temperatures) == 0 && optical.TemperatureC != nil {
		health.Temperatures = append(health.Temperatures,
			cpeTempJSON{"Modul optik", *optical.TemperatureC})
	}
	activeHosts := 0
	for _, h := range hosts {
		if h.Active {
			activeHosts++
		}
	}
	id := ""
	if deviceID != "" {
		id = "cpe-" + deviceID
	}
	opticalPower := 0.0
	if optical.RxDbm != nil {
		opticalPower = *optical.RxDbm
	}
	device := cpeDeviceJSON{
		ID: id, DeviceID: deviceID,
		PppoeUsername: readPppoeUsername(raw),
		Model:         model, Manufacturer: manufacturer, OUI: oui,
		ProductClass: productClass, SerialNumber: serial,
		HardwareVersion: jsString(readAny(raw,
			"DeviceInfo.HardwareVersion")),
		SoftwareVersion: jsString(readAny(raw,
			"DeviceInfo.SoftwareVersion")),
		UptimeSeconds: uptime, UptimeText: formatUptimeText(uptime),
		WanIP: firstWanIP(raw),
		LanIP: firstNonEmpty(
			jsString(readRaw(raw,
				"InternetGatewayDevice.LANDevice.1.LANHostConfigManagement.IPInterface.1.IPInterfaceIPAddress")),
			jsString(readRaw(raw,
				"Device.IP.Interface.1.IPv4Address.1.IPAddress"))),
		MacAddress:   readCpeMac(raw),
		IsOnline:     lastInform > 0 && nowSeconds-lastInform <= 900,
		LastInformAt: lastInform, OpticalPowerDbm: opticalPower,
		Optical: optical, Health: health,
		Wifi: parseCpeWifi(raw, activeHosts), Hosts: hosts,
	}
	device.Acs.URL = jsString(readAny(raw, "ManagementServer.URL"))
	device.Acs.InformEnabled = genieBool(readAny(raw,
		"ManagementServer.PeriodicInformEnable"))
	device.Acs.InformIntervalSec = genieNum(readAny(raw,
		"ManagementServer.PeriodicInformInterval"))
	device.Acs.ConnectionRequestURL = jsString(readAny(raw,
		"ManagementServer.ConnectionRequestURL"))
	return device
}

func deviceCandidates(id string) []string {
	out := []string{id}
	if decoded, err := url.PathUnescape(id); err == nil && decoded != id {
		out = append(out, decoded)
	}
	return out
}

// rawDevice: found=false untuk kosong/404 NBI (fetchArray null).
func rawDevice(ctx context.Context, client *cpe.Client, id string) (map[string]any, bool, error) {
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
		return nil, false, err
	}
	if len(devices) == 0 {
		return nil, false, nil
	}
	return devices[0], true, nil
}

func writeCpeNotFound(w http.ResponseWriter) {
	writeFase1JSON(w, http.StatusNotFound, struct {
		Error string `json:"error"`
	}{"Perangkat CPE tidak ditemukan"})
}

var cpeIntRe = regexp.MustCompile(`^\d+$`)

func cpeIntParam(v string, present bool) (float64, bool) {
	if !present || !cpeIntRe.MatchString(v) {
		return 0, false
	}
	return fase1.JSNumberString(v), true
}

func positiveInt(v float64, present bool, fallback, max float64) float64 {
	if !present || v != math.Trunc(v) || v < 1 {
		return fallback
	}
	return math.Min(v, max)
}

func (api *networkReadAPI) cpeList(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/cpe") {
		return
	}
	cfg, err := api.genieConfig()
	if err != nil {
		api.internal500(w, "/api/cpe", err)
		return
	}
	q := r.URL.Query()
	status := q.Get("status")
	if status != "all" && status != "online" && status != "offline" {
		status = "all"
	}
	pageRaw, pagePresent := q["page"]
	limitRaw, limitPresent := q["limit"]
	pageV, pageOK := cpeIntParam(firstOf(pageRaw), pagePresent)
	limitV, limitOK := cpeIntParam(firstOf(limitRaw), limitPresent)
	page := positiveInt(pageV, pageOK, 1, math.MaxFloat64)
	limit := positiveInt(limitV, limitOK, 20, 100)
	var devices []cpeDeviceJSON
	if cfg.mode == "simulator" {
		devices = []cpeDeviceJSON{}
	} else {
		ctx, cancel := liveCtx(r)
		defer cancel()
		rawDevices, err := cfg.client(cfg.timeoutMs).ListDevices(ctx, "")
		if err != nil {
			// Termasuk 404: listDevices legacy melempar 500.
			api.internal500(w, "/api/cpe", err)
			return
		}
		now := api.now().Unix()
		for _, raw := range rawDevices {
			devices = append(devices, mapGenieToCpe(raw, now))
		}
	}
	needle := ""
	if search, ok := q["search"]; ok && len(search) > 0 {
		needle = strings.ToLower(jsTrim(search[0]))
	}
	filtered := []cpeDeviceJSON{}
	for _, d := range devices {
		if status != "all" && d.IsOnline != (status == "online") {
			continue
		}
		if needle != "" {
			match := false
			for _, field := range []string{d.CustomerName,
				d.PppoeUsername, d.SerialNumber, d.DeviceID,
				d.WanIP, d.LanIP, d.Model} {
				if field != "" &&
					strings.Contains(strings.ToLower(field), needle) {
					match = true
				}
			}
			if !match {
				continue
			}
		}
		filtered = append(filtered, d)
	}
	offset := (page - 1) * limit
	data := []cpeDeviceJSON{}
	if offset < float64(len(filtered)) {
		end := math.Min(offset+limit, float64(len(filtered)))
		data = filtered[int(offset):int(end)]
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data  []cpeDeviceJSON `json:"data"`
		Total int             `json:"total"`
		Page  float64         `json:"page"`
		Limit float64         `json:"limit"`
	}{data, len(filtered), page, limit})
}

func firstOf(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (api *networkReadAPI) cpeDevice(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/cpe/{id}") {
		return
	}
	cfg, err := api.genieConfig()
	if err != nil {
		api.internal500(w, "/api/cpe/{id}", err)
		return
	}
	if cfg.mode == "simulator" {
		writeCpeNotFound(w)
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	client := cfg.client(cfg.timeoutMs)
	for _, candidate := range deviceCandidates(r.PathValue("id")) {
		raw, found, err := rawDevice(ctx, client, candidate)
		if err != nil {
			api.internal500(w, "/api/cpe/{id}", err)
			return
		}
		if found {
			writeFase1JSON(w, http.StatusOK, struct {
				Data cpeDeviceJSON `json:"data"`
			}{mapGenieToCpe(raw, api.now().Unix())})
			return
		}
	}
	writeCpeNotFound(w)
}

// --- Detail ---

func readParam(raw any, path string) any {
	node := raw
	for _, key := range strings.Split(path, ".") {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		v, exists := m[key]
		if !exists {
			return nil
		}
		node = v
	}
	if m, ok := node.(map[string]any); ok {
		return m["_value"]
	}
	return nil
}

func hasNode(raw any, path string) bool {
	node := raw
	for _, key := range strings.Split(path, ".") {
		m, ok := node.(map[string]any)
		if !ok {
			return false
		}
		v, exists := m[key]
		if !exists {
			return false
		}
		node = v
	}
	_, ok := node.(map[string]any)
	return ok
}

type instance struct {
	index string
	node  map[string]any
}

func instances(raw any, path string) []instance {
	node := raw
	for _, key := range strings.Split(path, ".") {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = m[key]
	}
	m, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	var keys []string
	for k, v := range m {
		if regexp.MustCompile(`^\d+$`).MatchString(k) {
			if _, ok := v.(map[string]any); ok {
				keys = append(keys, k)
			}
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, _ := strconv.Atoi(keys[i])
		b, _ := strconv.Atoi(keys[j])
		return a < b
	})
	out := make([]instance, 0, len(keys))
	for _, k := range keys {
		out = append(out, instance{k, m[k].(map[string]any)})
	}
	return out
}

func detailText(v any) string { return jsString(v) }

var parseFloatRe = regexp.MustCompile(
	`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?`)

func detailNum(v any) *float64 {
	s := detailText(v)
	m := parseFloatRe.FindString(s)
	if m == "" {
		if strings.HasPrefix(s, "Infinity") ||
			strings.HasPrefix(s, "+Infinity") {
			return nil
		}
		return nil
	}
	n, err := strconv.ParseFloat(m, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func detailBool(v any) bool {
	return v == true || v == "true" || v == float64(1) || v == "1"
}

func subParam(node map[string]any, path string) any {
	return readParam(node, path)
}

type detailWan struct {
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Username      string   `json:"username"`
	Status        string   `json:"status"`
	IP            string   `json:"ip"`
	Mac           string   `json:"mac"`
	UptimeSeconds *float64 `json:"uptimeSeconds"`
}

type detailWlan struct {
	Index         int      `json:"index"`
	SSID          string   `json:"ssid"`
	Enabled       bool     `json:"enabled"`
	Channel       *float64 `json:"channel"`
	Standard      string   `json:"standard"`
	Clients       float64  `json:"clients"`
	HasPassphrase bool     `json:"hasPassphrase"`
}

type detailHost struct {
	Hostname      string `json:"hostname"`
	IP            string `json:"ip"`
	Mac           string `json:"mac"`
	InterfaceType string `json:"interfaceType"`
	Band          string `json:"band"`
	Active        bool   `json:"active"`
}

type detailEthernet struct {
	Index     int      `json:"index"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	LinkUp    bool     `json:"linkUp"`
	SpeedMbps *float64 `json:"speedMbps"`
	Enabled   bool     `json:"enabled"`
}

type cpeDetailJSON struct {
	DeviceID        string   `json:"deviceId"`
	SerialNumber    string   `json:"serialNumber"`
	Manufacturer    string   `json:"manufacturer"`
	OUI             string   `json:"oui"`
	ProductClass    string   `json:"productClass"`
	HardwareVersion string   `json:"hardwareVersion"`
	SoftwareVersion string   `json:"softwareVersion"`
	PonType         string   `json:"ponType"`
	PppoeUsername   string   `json:"pppoeUsername"`
	WanIP           string   `json:"wanIp"`
	Tr069IP         string   `json:"tr069Ip"`
	MacAddress      string   `json:"macAddress"`
	UptimeSeconds   *float64 `json:"uptimeSeconds"`
	LastInform      string   `json:"lastInform"`
	Registered      string   `json:"registered"`
	Acs             struct {
		URL                  string   `json:"url"`
		Username             string   `json:"username"`
		InformEnabled        bool     `json:"informEnabled"`
		InformInterval       *float64 `json:"informInterval"`
		ConnectionRequestURL string   `json:"connectionRequestUrl"`
	} `json:"acs"`
	Optical struct {
		RxDbm        *float64 `json:"rxDbm"`
		TxDbm        *float64 `json:"txDbm"`
		LossDb       *float64 `json:"lossDb"`
		TemperatureC *float64 `json:"temperatureC"`
		BiasMa       *float64 `json:"biasMa"`
		VoltageV     *float64 `json:"voltageV"`
	} `json:"optical"`
	Health struct {
		CpuPercent    *float64      `json:"cpuPercent"`
		MemoryFreeKb  *float64      `json:"memoryFreeKb"`
		MemoryTotalKb *float64      `json:"memoryTotalKb"`
		Temperatures  []cpeTempJSON `json:"temperatures"`
	} `json:"health"`
	Wans          []detailWan      `json:"wans"`
	Wlans         []detailWlan     `json:"wlans"`
	Hosts         []detailHost     `json:"hosts"`
	Ethernet      []detailEthernet `json:"ethernet"`
	ActiveClients float64          `json:"activeClients"`
}

func parseDeviceDetail(raw map[string]any) cpeDetailJSON {
	if raw == nil {
		raw = map[string]any{}
	}
	const igd = "InternetGatewayDevice"
	rid := func(key string) string {
		if idObj, ok := raw["_deviceId"].(map[string]any); ok {
			if v := detailText(idObj["_"+key]); v != "" {
				return v
			}
		}
		if v := detailText(readParam(raw, "DeviceID."+key)); v != "" {
			return v
		}
		if idObj, ok := raw["DeviceID"].(map[string]any); ok {
			return detailText(idObj["_"+key])
		}
		return ""
	}
	wans := []detailWan{}
	for _, dev := range instances(raw, igd+".WANDevice") {
		for _, conn := range instances(dev.node, "WANConnectionDevice") {
			for _, kind := range []string{"WANPPPConnection", "WANIPConnection"} {
				for _, w := range instances(conn.node, kind) {
					kindName := "IPoE"
					if kind == "WANPPPConnection" {
						kindName = "PPPoE"
					}
					wans = append(wans, detailWan{
						Name:     detailText(subParam(w.node, "Name")),
						Username: detailText(subParam(w.node, "Username")),
						Status: detailText(subParam(w.node,
							"ConnectionStatus")),
						IP: detailText(subParam(w.node,
							"ExternalIPAddress")),
						Mac: strings.ToLower(detailText(
							subParam(w.node, "MACAddress"))),
						UptimeSeconds: detailNum(subParam(w.node, "Uptime")),
						Kind:          kindName})
				}
			}
		}
	}
	var pppoe, wanWithIP *detailWan
	for i := range wans {
		if pppoe == nil && wans[i].Kind == "PPPoE" && wans[i].Username != "" {
			pppoe = &wans[i]
		}
		if wanWithIP == nil && wans[i].IP != "" && wans[i].IP != "0.0.0.0" {
			wanWithIP = &wans[i]
		}
	}
	if pppoe == nil {
		for i := range wans {
			if wans[i].Username != "" {
				pppoe = &wans[i]
				break
			}
		}
	}
	connReq := detailText(readParam(raw,
		igd+".ManagementServer.ConnectionRequestURL"))
	tr069IP := ""
	if m := regexp.MustCompile(`(?i)^https?://([^:/]+)`).
		FindStringSubmatch(connReq); m != nil {
		tr069IP = m[1]
	}
	wlans := []detailWlan{}
	hosts := []detailHost{}
	ethernet := []detailEthernet{}
	lans := instances(raw, igd+".LANDevice")
	if len(lans) > 0 {
		lan := lans[0]
		for _, e := range instances(lan.node, "LANEthernetInterfaceConfig") {
			status := detailText(subParam(e.node, "Status"))
			name := detailText(subParam(e.node, "Name"))
			if name == "" {
				name = "LAN" + e.index
			}
			enableRaw := subParam(e.node, "Enable")
			idx, _ := strconv.Atoi(e.index)
			ethernet = append(ethernet, detailEthernet{
				Index: idx, Name: name, Status: status,
				LinkUp:    regexp.MustCompile(`(?i)^up$`).MatchString(status),
				SpeedMbps: detailNum(subParam(e.node, "MaxBitRate")),
				Enabled:   enableRaw == nil || detailBool(enableRaw)})
		}
		associated := map[string]bool{}
		var associatedHosts []detailHost
		for _, w := range instances(lan.node, "WLANConfiguration") {
			pass := firstNonEmpty(
				detailText(subParam(w.node, "X_CMS_KeyPassphrase")),
				detailText(subParam(w.node, "KeyPassphrase")))
			assocs := instances(w.node, "AssociatedDevice")
			for _, a := range assocs {
				mac := strings.ToLower(firstNonEmpty(
					detailText(subParam(a.node,
						"AssociatedDeviceMACAddress")),
					detailText(subParam(a.node, "MACAddress"))))
				ip := firstNonEmpty(
					detailText(subParam(a.node,
						"AssociatedDeviceIPAddress")),
					detailText(subParam(a.node, "IPAddress")))
				rssi := detailNum(subParam(a.node, "RSSI"))
				if mac != "" && !isJunkMac(mac) {
					associated[mac] = true
					band := "Wi-Fi"
					if rssi != nil {
						band = fmt.Sprintf("Wi-Fi (%s dBm)", jsNum(*rssi))
					}
					associatedHosts = append(associatedHosts, detailHost{
						IP: ip, Mac: mac, InterfaceType: "802.11",
						Band: band, Active: true})
				}
			}
			clients := float64(len(assocs))
			if n := detailNum(subParam(w.node, "TotalAssociations")); n != nil {
				clients = math.Max(clients, *n)
			}
			idx, _ := strconv.Atoi(w.index)
			wlans = append(wlans, detailWlan{
				Index:    idx,
				SSID:     detailText(subParam(w.node, "SSID")),
				Enabled:  detailBool(subParam(w.node, "Enable")),
				Channel:  detailNum(subParam(w.node, "Channel")),
				Standard: detailText(subParam(w.node, "Standard")),
				Clients:  clients, HasPassphrase: pass != ""})
		}
		for _, h := range instances(lan.node, "Hosts.Host") {
			mac := strings.ToLower(detailText(subParam(h.node, "MACAddress")))
			if isJunkMac(mac) {
				continue
			}
			activeRaw := subParam(h.node, "Active")
			hosts = append(hosts, detailHost{
				Hostname:      detailText(subParam(h.node, "HostName")),
				IP:            detailText(subParam(h.node, "IPAddress")),
				Mac:           mac,
				InterfaceType: detailText(subParam(h.node, "InterfaceType")),
				Band: detailText(subParam(h.node,
					"X_CMS_WirelessTerminal")),
				Active: associated[mac] || activeRaw == nil ||
					detailBool(activeRaw)})
		}
		for _, ah := range associatedHosts {
			found := false
			for i := range hosts {
				if hosts[i].Mac == ah.Mac {
					hosts[i].Active = true
					if hosts[i].Band == "" {
						hosts[i].Band = ah.Band
					}
					found = true
					break
				}
			}
			if !found {
				hosts = append(hosts, ah)
			}
		}
	}
	temps := []cpeTempJSON{}
	for _, s := range instances(raw,
		igd+".DeviceInfo.TemperatureStatus.TemperatureSensor") {
		celsius := detailNum(subParam(s.node, "Value"))
		if celsius == nil {
			continue
		}
		name := detailText(subParam(s.node, "Name"))
		if name == "" {
			name = "Sensor " + s.index
		}
		temps = append(temps, cpeTempJSON{name, *celsius})
	}
	epon := igd + ".WANDevice.1.X_CT-COM_EponInterfaceConfig"
	gpon := igd + ".WANDevice.1.X_CT-COM_GponInterfaceConfig"
	cmccEpon := igd + ".WANDevice.1.X_CMCC_EponInterfaceConfig"
	cmccGpon := igd + ".WANDevice.1.X_CMCC_GponInterfaceConfig"
	ponType := ""
	if readParam(raw, epon+".Status") != nil ||
		readParam(raw, cmccEpon+".Status") != nil {
		ponType = "EPON"
	} else if readParam(raw, gpon+".Status") != nil ||
		readParam(raw, cmccGpon+".Status") != nil {
		ponType = "GPON"
	}
	alu := igd + ".X_ALU_OntOpticalParam"
	xpon := igd + ".DeviceInfo.XponInterface"
	rawDbm := func(path string) *float64 {
		v := detailNum(readParam(raw, path))
		if v == nil || *v <= 0 {
			return nil
		}
		r := round2(10 * math.Log10(*v*0.0001))
		return &r
	}
	firstNum := func(values ...*float64) *float64 {
		for _, v := range values {
			if v != nil {
				return v
			}
		}
		return nil
	}
	rx := firstNum(detailNum(readParam(raw, alu+".RXPower")),
		detailNum(readParam(raw, xpon+".RXPower")),
		rawDbm(epon+".RXPower"), rawDbm(gpon+".RXPower"),
		rawDbm(cmccEpon+".RXPower"), rawDbm(cmccGpon+".RXPower"))
	tx := firstNum(detailNum(readParam(raw, alu+".TXPower")),
		detailNum(readParam(raw, xpon+".TXPower")),
		rawDbm(epon+".TXPower"), rawDbm(gpon+".TXPower"),
		rawDbm(cmccEpon+".TXPower"), rawDbm(cmccGpon+".TXPower"))
	rawTemp := firstNum(
		detailNum(readParam(raw, epon+".TransceiverTemperature")),
		detailNum(readParam(raw, cmccEpon+".TransceiverTemperature")))
	temp := firstNum(detailNum(readParam(raw, alu+".TransceiverTemperature")),
		detailNum(readParam(raw, xpon+".TransceiverTemperature")))
	if temp == nil && rawTemp != nil && *rawTemp != 0 {
		v := round2(*rawTemp / 256)
		temp = &v
	}
	var biasMa, voltageV *float64
	if aluBias := detailNum(readParam(raw, alu+".BiasCurrent")); aluBias != nil {
		v := *aluBias
		if v > 1000 {
			v /= 1000
		}
		v = round2(v)
		biasMa = &v
	} else if b := detailNum(readParam(raw, epon+".BiasCurrent")); b != nil {
		v := round2(*b / 1000)
		biasMa = &v
	}
	if aluVolt := detailNum(readParam(raw, alu+".SupplyVottage")); aluVolt != nil {
		v := round2(*aluVolt)
		voltageV = &v
	} else if v := detailNum(readParam(raw, epon+".SupplyVottage")); v != nil {
		r := round2(*v / 10000)
		voltageV = &r
	}
	detail := cpeDetailJSON{
		DeviceID: detailText(raw["_id"]),
		SerialNumber: firstNonEmpty(
			detailText(readParam(raw, igd+".DeviceInfo.SerialNumber")),
			rid("SerialNumber")),
		Manufacturer: firstNonEmpty(
			detailText(readParam(raw, igd+".DeviceInfo.Manufacturer")),
			rid("Manufacturer")),
		OUI: rid("OUI"), ProductClass: rid("ProductClass"),
		HardwareVersion: detailText(readParam(raw,
			igd+".DeviceInfo.HardwareVersion")),
		SoftwareVersion: detailText(readParam(raw,
			igd+".DeviceInfo.SoftwareVersion")),
		PonType: ponType, Tr069IP: tr069IP,
		UptimeSeconds: detailNum(readParam(raw, igd+".DeviceInfo.UpTime")),
		LastInform:    detailText(raw["_lastInform"]),
		Registered:    detailText(raw["_registered"]),
		Wans:          wans, Wlans: wlans, Hosts: hosts, Ethernet: ethernet,
	}
	if pppoe != nil {
		detail.PppoeUsername = pppoe.Username
		detail.WanIP = pppoe.IP
	}
	if detail.WanIP == "" && wanWithIP != nil {
		detail.WanIP = wanWithIP.IP
	}
	detail.MacAddress = strings.ToLower(detailText(readParam(raw,
		igd+".LANDevice.1.LANEthernetInterfaceConfig.1.MACAddress")))
	if detail.MacAddress == "" && len(wans) > 0 {
		detail.MacAddress = wans[0].Mac
	}
	detail.Acs.URL = detailText(readParam(raw, igd+".ManagementServer.URL"))
	detail.Acs.Username = detailText(readParam(raw,
		igd+".ManagementServer.Username"))
	detail.Acs.InformEnabled = detailBool(readParam(raw,
		igd+".ManagementServer.PeriodicInformEnable"))
	detail.Acs.InformInterval = detailNum(readParam(raw,
		igd+".ManagementServer.PeriodicInformInterval"))
	detail.Acs.ConnectionRequestURL = connReq
	detail.Optical.RxDbm, detail.Optical.TxDbm = rx, tx
	if rx != nil && tx != nil {
		loss := round2(*tx - *rx)
		detail.Optical.LossDb = &loss
	}
	detail.Optical.TemperatureC = temp
	detail.Optical.BiasMa, detail.Optical.VoltageV = biasMa, voltageV
	detail.Health.CpuPercent = detailNum(readParam(raw,
		igd+".DeviceInfo.ProcessStatus.CPUUsage"))
	detail.Health.MemoryFreeKb = detailNum(readParam(raw,
		igd+".DeviceInfo.MemoryStatus.Free"))
	detail.Health.MemoryTotalKb = detailNum(readParam(raw,
		igd+".DeviceInfo.MemoryStatus.Total"))
	detail.Health.Temperatures = temps
	if len(temps) == 0 && temp != nil {
		detail.Health.Temperatures = []cpeTempJSON{
			{"Modul optik", *temp}}
	}
	active := 0.0
	for _, w := range wlans {
		active += w.Clients
	}
	for _, h := range hosts {
		if h.Active && !strings.Contains(h.InterfaceType, "802.11") {
			active++
		}
	}
	detail.ActiveClients = active
	return detail
}

func (api *networkReadAPI) refreshCpe(ctx context.Context, cfg genieConfig, id string) bool {
	if cfg.mode == "simulator" {
		return false
	}
	client := cfg.client(cfg.timeoutMs)
	for _, candidate := range deviceCandidates(id) {
		raw, found, err := rawDevice(ctx, client, candidate)
		if err != nil {
			return false
		}
		if !found {
			continue
		}
		resolvedID := candidate
		if v, ok := raw["_id"].(string); ok {
			resolvedID = v
		}
		var paramNames []string
		opticalFamilies := []struct {
			base string
			temp bool
		}{
			{"InternetGatewayDevice.X_ALU_OntOpticalParam", true},
			{"InternetGatewayDevice.DeviceInfo.XponInterface", true},
			{"InternetGatewayDevice.WANDevice.1.X_CT-COM_EponInterfaceConfig", false},
			{"InternetGatewayDevice.WANDevice.1.X_CT-COM_GponInterfaceConfig", false},
		}
		for _, family := range opticalFamilies {
			if readParam(raw, family.base+".RXPower") == nil {
				continue
			}
			paramNames = append(paramNames,
				family.base+".RXPower", family.base+".TXPower")
			if family.temp && readParam(raw,
				family.base+".TransceiverTemperature") != nil {
				paramNames = append(paramNames,
					family.base+".TransceiverTemperature")
			}
			break
		}
		for i := 1; i <= 5; i++ {
			path := fmt.Sprintf(
				"InternetGatewayDevice.LANDevice.1.WLANConfiguration.%d.TotalAssociations", i)
			if readParam(raw, path) != nil {
				paramNames = append(paramNames, path)
			}
		}
		for i := 1; i <= 4; i++ {
			for _, leaf := range []string{"Status", "MaxBitRate"} {
				path := fmt.Sprintf(
					"InternetGatewayDevice.LANDevice.1.LANEthernetInterfaceConfig.%d.%s",
					i, leaf)
				if readParam(raw, path) != nil {
					paramNames = append(paramNames, path)
				}
			}
		}
		if readParam(raw, "InternetGatewayDevice.DeviceInfo.UpTime") != nil {
			paramNames = append(paramNames,
				"InternetGatewayDevice.DeviceInfo.UpTime")
		}
		var objects []string
		if hasNode(raw, "InternetGatewayDevice.LANDevice.1.Hosts") {
			objects = append(objects,
				"InternetGatewayDevice.LANDevice.1.Hosts.Host")
		} else if hasNode(raw, "Device.Hosts") {
			objects = append(objects, "Device.Hosts.Host")
		}
		for i := 1; i <= 5; i++ {
			path := fmt.Sprintf(
				"InternetGatewayDevice.LANDevice.1.WLANConfiguration.%d.AssociatedDevice", i)
			if hasNode(raw, path) {
				objects = append(objects, path)
			}
		}
		var tasks []map[string]any
		if len(paramNames) > 0 {
			tasks = append(tasks, map[string]any{
				"name":           "getParameterValues",
				"parameterNames": paramNames})
		}
		for _, object := range objects {
			tasks = append(tasks, map[string]any{
				"name": "refreshObject", "objectName": object})
		}
		if len(tasks) == 0 {
			return false
		}
		var posted []string
		applied := false
		for i, task := range tasks {
			isLast := i == len(tasks)-1
			taskClient := client
			waitMs := 0
			if isLast {
				waitMs = 15000
				timeout := cfg.timeoutMs
				if timeout < 18000 {
					timeout = 18000
				}
				taskClient = cfg.client(timeout)
			}
			status, taskID, _ := taskClient.PostTask(ctx, resolvedID,
				task, isLast, waitMs)
			// Legacy postTask hanya mengembalikan taskId
			// pada res.ok; task gagal (500/404) tidak
			// di-DELETE sesudahnya.
			if taskID != "" && (status == 200 || status == 202) {
				posted = append(posted, taskID)
			}
			if isLast && status == 200 {
				applied = true
			}
		}
		if !applied {
			for _, taskID := range posted {
				_ = client.DeleteTask(ctx, taskID)
			}
		}
		return applied
	}
	return false
}

func (api *networkReadAPI) cpeDetail(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/cpe/{id}/detail") {
		return
	}
	cfg, err := api.genieConfig()
	if err != nil {
		// Konstruktor klien legacy di dalam try route: config
		// rusak bukan GenieAcsError -> 500 generik.
		api.internal500(w, "/api/cpe/{id}/detail", err)
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	refreshed := false
	refresh := r.URL.Query().Get("refresh")
	if refresh == "true" || refresh == "1" {
		refreshed = api.refreshCpe(ctx, cfg, r.PathValue("id"))
	}
	if cfg.mode == "simulator" {
		writeCpeNotFound(w)
		return
	}
	client := cfg.client(cfg.timeoutMs)
	for _, candidate := range deviceCandidates(r.PathValue("id")) {
		raw, found, err := rawDevice(ctx, client, candidate)
		if err != nil {
			api.logErr("/api/cpe/{id}/detail", err)
			writeFase1Error(w, http.StatusBadGateway,
				"GENIEACS_UNAVAILABLE", "GenieACS tidak dapat dihubungi.")
			return
		}
		if found {
			writeFase1JSON(w, http.StatusOK, struct {
				Data      cpeDetailJSON `json:"data"`
				Refreshed bool          `json:"refreshed"`
			}{parseDeviceDetail(raw), refreshed})
			return
		}
	}
	writeCpeNotFound(w)
}

// --- Config / tasks / settings ---

func (api *networkReadAPI) cpeConfig(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/cpe/config") {
		return
	}
	cfg, err := api.genieConfig()
	if err != nil {
		api.internal500(w, "/api/cpe/config", err)
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	settings, err := api.store.OntWebSettings(ctx)
	if err != nil {
		api.internal500(w, "/api/cpe/config", err)
		return
	}
	var uiURL *string
	if raw := strings.TrimSpace(api.env("GENIEACS_UI_URL")); raw != "" {
		sanitized, err := sanitizeGenieURL(raw)
		if err != nil {
			api.internal500(w, "/api/cpe/config", err)
			return
		}
		uiURL = &sanitized
	}
	var tunnelHost *string
	if raw := api.env("GENIEACS_TUNNEL_TARGET"); true {
		parts := strings.Split(raw, "@")
		host := strings.TrimSpace(parts[len(parts)-1])
		if host != "" {
			tunnelHost = &host
		}
	}
	acsURL := ""
	var informInterval *int
	if settings.Configured {
		acsURL = settings.AcsURL
		informInterval = &settings.InformInterval
	}
	type data struct {
		Mode           string  `json:"mode"`
		NbiURL         string  `json:"nbiUrl"`
		TunnelHost     *string `json:"tunnelHost"`
		UIURL          *string `json:"uiUrl"`
		AcsConfigured  bool    `json:"acsConfigured"`
		AcsURL         string  `json:"acsUrl"`
		InformInterval *int    `json:"informInterval"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Data data `json:"data"`
	}{true, data{cfg.mode, cfg.url, tunnelHost, uiURL,
		settings.Configured, acsURL, informInterval}})
}

func (api *networkReadAPI) cpeTasks(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/cpe/tasks") {
		return
	}
	q := queryLast(r)
	var details []validationDetail
	var p store.ListCpeTasksParams
	p.Limit, p.Offset = 50, 0
	if v, ok := q["customerId"]; ok {
		trimmed := jsTrim(v)
		if !zodUUIDRe.MatchString(trimmed) {
			details = append(details,
				validationDetail{"customerId", "Invalid UUID"})
		} else {
			p.CustomerID = trimmed
		}
	}
	if v, ok := q["action"]; ok {
		p.Action = jsTrim(v)
	}
	if v, ok := q["status"]; ok {
		if v != "pending" && v != "running" && v != "success" &&
			v != "failed" {
			details = append(details, validationDetail{"status",
				enumMessage([]string{"pending", "running", "success",
					"failed"})})
		} else {
			p.Status = v
		}
	}
	if v, ok := q["limit"]; ok {
		n, msgs, usable := coerceIntZod(v, false, false, 200)
		if usable && n < 1 {
			msgs = append(msgs, "Too small: expected number to be >=1")
		}
		for _, msg := range msgs {
			details = append(details, validationDetail{"limit", msg})
		}
		if usable && len(msgs) == 0 {
			p.Limit = int(n)
		}
	}
	if v, ok := q["offset"]; ok {
		n, msgs, usable := coerceIntZod(v, false, true, -1)
		for _, msg := range msgs {
			details = append(details, validationDetail{"offset", msg})
		}
		if usable && len(msgs) == 0 {
			p.Offset = int(n)
		}
	}
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	items, total, err := api.store.ListCpeTasks(ctx, p)
	if err != nil {
		api.internal500(w, "/api/cpe/tasks", err)
		return
	}
	type item struct {
		ID           string          `json:"id"`
		CustomerID   string          `json:"customerId"`
		CustomerName *string         `json:"customerName"`
		Action       string          `json:"action"`
		Status       string          `json:"status"`
		Payload      json.RawMessage `json:"payload"`
		CreatedBy    *string         `json:"createdBy"`
		CreatedAt    string          `json:"createdAt"`
		UpdatedAt    string          `json:"updatedAt"`
	}
	out := []item{}
	for _, t := range items {
		payload := t.Payload
		if len(payload) == 0 {
			payload = json.RawMessage("null")
		}
		out = append(out, item{t.ID, t.CustomerID, t.CustomerName,
			t.Action, t.Status, payload, t.CreatedBy,
			isoTime(t.CreatedAt), isoTime(t.UpdatedAt)})
	}
	type data struct {
		Items []item `json:"items"`
		Total int64  `json:"total"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data data `json:"data"`
	}{data{out, total}})
}

func (api *networkReadAPI) ontWebSettings(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/ont-web/settings") {
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	v, err := api.store.OntWebSettings(ctx)
	if err != nil {
		api.internal500(w, "/api/ont-web/settings", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Configured         bool   `json:"configured"`
		AcsURL             string `json:"acsUrl"`
		AcsUsername        string `json:"acsUsername"`
		HasAcsPassword     bool   `json:"hasAcsPassword"`
		InformInterval     int    `json:"informInterval"`
		WebUsername        string `json:"webUsername"`
		HasWebPassword     bool   `json:"hasWebPassword"`
		ZimlinkUsername    string `json:"zimlinkUsername"`
		HasZimlinkPassword bool   `json:"hasZimlinkPassword"`
		GgclinkUsername    string `json:"ggclinkUsername"`
		HasGgclinkPassword bool   `json:"hasGgclinkPassword"`
		F609Username       string `json:"f609Username"`
		HasF609Password    bool   `json:"hasF609Password"`
	}{v.Configured, v.AcsURL, v.AcsUsername, v.HasAcsPassword,
		v.InformInterval, v.WebUsername, v.HasWebPassword,
		v.ZimlinkUsername, v.HasZimlinkPassword, v.GgclinkUsername,
		v.HasGgclinkPassword, v.F609Username, v.HasF609Password})
}
