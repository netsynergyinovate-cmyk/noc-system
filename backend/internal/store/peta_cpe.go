package store

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
)

// Batch 8 peta CPE: port persis lib/genieacs (config+client) +
// listCpeDevices untuk detail pelanggan. Real hanya
// DASHBOARD_DATA=live persis + GENIEACS_NBI_URL non-kosong; selain
// itu simulator daftar kosong (cpe:null, bukan unavailable).
// Kredensial tidak pernah masuk log/respons/error. Cap badan
// balasan 64 MiB (legacy tanpa cap) selisih keamanan Q9/Q10:
// lewat cap = bagian cpe gagal (unavailable), bukan OOM.

const cpeMaxBody = 64 << 20

type cpeDevice struct {
	model, manufacturer, serial, software string
	online                                bool
	uptimeText                            string
	wanIP, lanIP, mac                     string
	lastInformAt                          float64
	rxDbm, txDbm, tempC                   *float64
	wifi                                  *Obj
	hosts                                 []*Obj
	pppoe, deviceID                       string
	customerName                          string
}

type genieConfig struct {
	url       string
	auth      string
	timeoutMs int
	real      bool
}

func genieacsConfig() (genieConfig, error) {
	timeout := 5000
	if raw := os.Getenv("GENIEACS_TIMEOUT_MS"); fase1.JSTrim(raw) != "" {
		n := fase1.JSNumberString(raw)
		if n == math.Trunc(n) && n >= 500 && n <= 60000 {
			timeout = int(n)
		}
	}
	rawURL := fase1.JSTrim(os.Getenv("GENIEACS_NBI_URL"))
	if os.Getenv("DASHBOARD_DATA") != "live" || rawURL == "" {
		return genieConfig{timeoutMs: timeout}, nil
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" {
		return genieConfig{}, errors.New("GENIEACS_NBI_URL tidak sah")
	}
	u.User = nil
	sanitized := strings.TrimSuffix(u.String(), "/")
	cfg := genieConfig{url: sanitized, timeoutMs: timeout, real: true}
	user := fase1.JSTrim(os.Getenv("GENIEACS_NBI_USER"))
	pass := os.Getenv("GENIEACS_NBI_PASSWORD")
	if user != "" && pass != "" {
		cfg.auth = "Basic " + base64.StdEncoding.EncodeToString(
			[]byte(user+":"+pass))
	}
	return cfg, nil
}

// listCpeForDetail = listCpeDevices({search: username, limit:5})
// lalu cari pppoeUsername persis; nil bila tak ada.
func (s *PetaReadStore) listCpeForDetail(ctx context.Context, username string) (*cpeDevice, error) {
	cfg, err := genieacsConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.real {
		return nil, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx,
		time.Duration(cfg.timeoutMs)*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		cfg.url+"/devices/", nil)
	if err != nil {
		return nil, errors.New("Gagal terhubung ke GenieACS")
	}
	req.Header.Set("Accept", "application/json")
	if cfg.auth != "" {
		req.Header.Set("Authorization", cfg.auth)
	}
	client := s.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Gagal terhubung ke GenieACS")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errors.New("Endpoint /devices/ tidak ditemukan (HTTP 404)")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("GenieACS membalas HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, cpeMaxBody+1))
	if err != nil || len(body) > cpeMaxBody {
		return nil, errors.New("Balasan GenieACS terlalu besar/tidak terbaca")
	}
	parsed, err := ParseJSJSON(body)
	if err != nil {
		return nil, errors.New("Balasan GenieACS bukan JSON yang valid")
	}
	items, ok := parsed.([]any)
	if !ok {
		return nil, errors.New("Balasan GenieACS bukan array")
	}
	needle := JSLower(fase1.JSTrim(username))
	nowSec := s.now().Unix()
	var filtered []*cpeDevice
	for _, item := range items {
		d := mapGenieToCpe(item, nowSec)
		if needle == "" || cpeMatches(d, needle) {
			filtered = append(filtered, d)
		}
	}
	if len(filtered) > 5 {
		filtered = filtered[:5]
	}
	for _, d := range filtered {
		if d.pppoe == username {
			return d, nil
		}
	}
	return nil, nil
}

func cpeMatches(d *cpeDevice, needle string) bool {
	for _, f := range []string{d.customerName, d.pppoe, d.serial,
		d.deviceID, d.wanIP, d.lanIP, d.model} {
		if f != "" && strings.Contains(JSLower(f), needle) {
			return true
		}
	}
	return false
}

// --- parser TR-098/TR-181 atas nilai JS ---

func cpeIsObj(v any) (*Obj, bool) {
	o, ok := v.(*Obj)
	return o, ok
}

func cpeUnwrap(v any) any {
	if o, ok := v.(*Obj); ok {
		if val, ok := o.Get("_value"); ok {
			return val
		}
		return nil // undefined penanda: pemanggil cek cpeDefined
	}
	return v
}

// cpeDefined membedakan undefined dari null: read mengembalikan
// (nilai, ada). Nilai null tetap ada.
func cpeRead(raw *Obj, path string) (any, bool) {
	if v, ok := raw.Get(path); ok {
		if o, isObj := v.(*Obj); isObj {
			val, has := o.Get("_value")
			return val, has
		}
		return v, true
	}
	var node any = raw
	for _, seg := range strings.Split(path, ".") {
		o, ok := node.(*Obj)
		if !ok {
			return nil, false
		}
		v, ok := o.Get(seg)
		if !ok {
			return nil, false
		}
		node = v
	}
	if o, isObj := node.(*Obj); isObj {
		val, has := o.Get("_value")
		return val, has
	}
	return node, true
}

func cpeReadAny(raw *Obj, paths ...string) (any, bool) {
	for _, p := range paths {
		for _, root := range []string{"InternetGatewayDevice", "Device"} {
			if v, ok := cpeRead(raw, root+"."+p); ok && v != nil &&
				v != "" {
				return v, true
			}
		}
	}
	return nil, false
}

var cpeIndexRe = regexp.MustCompile(`^\d+$`)
var cpeFlatIndexRe = regexp.MustCompile(`^(\d+)(\.|$)`)

func cpeIndexes(raw *Obj, prefix string) []int {
	set := map[int]bool{}
	var node any = raw
	for _, seg := range strings.Split(prefix, ".") {
		o, ok := node.(*Obj)
		if !ok {
			node = nil
			break
		}
		v, ok := o.Get(seg)
		if !ok {
			node = nil
			break
		}
		node = v
	}
	if o, ok := node.(*Obj); ok {
		for _, k := range o.Keys() {
			if cpeIndexRe.MatchString(k) {
				n, _ := strconv.Atoi(k)
				set[n] = true
			}
		}
	}
	flat := prefix + "."
	for _, k := range raw.Keys() {
		if strings.HasPrefix(k, flat) {
			if m := cpeFlatIndexRe.FindStringSubmatch(k[len(flat):]); m != nil {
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

func cpeStr(v any, ok bool) string {
	if !ok || v == nil {
		return ""
	}
	return fase1.JSTrim(JSString(v))
}

func cpeNum(v any, ok bool) *float64 {
	if !ok || v == nil || v == "" {
		return nil
	}
	n := JSNumberOf(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func cpeBool(v any, ok bool) bool {
	if !ok {
		return false
	}
	if b, isBool := v.(bool); isBool {
		return b
	}
	s := JSLower(cpeStr(v, true))
	return s == "true" || s == "1" || s == "up" || s == "enabled"
}

func cpeEpochSeconds(v any, ok bool) float64 {
	if !ok || v == nil || v == "" {
		return 0
	}
	if n, isNum := v.(float64); isNum {
		if n > 1e11 {
			return math.Floor(n / 1000)
		}
		return math.Floor(n)
	}
	t, err := time.Parse(time.RFC3339Nano, JSString(v))
	if err != nil {
		// Date.parse longgar; bentuk GenieACS ISO. Gagal -> 0.
		if t2, err2 := time.Parse("2006-01-02T15:04:05.000Z",
			JSString(v)); err2 == nil {
			return float64(t2.Unix())
		}
		return 0
	}
	return float64(t.Unix())
}

var (
	cpeZeroMacPrefix = regexp.MustCompile(`(?i)^00:00:00:00:00:`)
	cpeZeroMacFull   = regexp.MustCompile(`(?i)^00[:-]00[:-]00[:-]00[:-]00[:-]00$`)
	cpeNumUnitRe     = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	cpeCrURLRe       = regexp.MustCompile(`(?i)^https?://([^:/]+)`)
)

func cpeHostInterface(typ, layer1 string) string {
	t := JSLower(typ + " " + layer1)
	if strings.Contains(t, "802.11") || strings.Contains(t, "wifi") ||
		strings.Contains(t, "wlan") || strings.Contains(t, "ssid") {
		if strings.Contains(t, "5g") || strings.Contains(t, "5ghz") {
			return "wifi_5g"
		}
		return "wifi_2.4g"
	}
	return "ethernet"
}

func cpeParseHosts(raw *Obj) []*Obj {
	hosts := []*Obj{}
	associated := map[string]bool{}
	wlanBase := "InternetGatewayDevice.LANDevice.1.WLANConfiguration"
	for _, w := range cpeIndexes(raw, wlanBase) {
		assocBase := fmt.Sprintf("%s.%d.AssociatedDevice", wlanBase, w)
		for _, a := range cpeIndexes(raw, assocBase) {
			p := fmt.Sprintf("%s.%d", assocBase, a)
			mac := JSLower(cpeStr(cpeRead(raw,
				p+".AssociatedDeviceMACAddress")))
			if mac == "" {
				mac = JSLower(cpeStr(cpeRead(raw, p+".MACAddress")))
			}
			if mac != "" && !cpeZeroMacPrefix.MatchString(mac) &&
				!cpeZeroMacFull.MatchString(mac) {
				associated[mac] = true
			}
		}
	}
	for _, base := range []string{
		"InternetGatewayDevice.LANDevice.1.Hosts.Host",
		"Device.Hosts.Host",
	} {
		for _, i := range cpeIndexes(raw, base) {
			p := fmt.Sprintf("%s.%d", base, i)
			ip := cpeStr(cpeRead(raw, p+".IPAddress"))
			mac := JSLower(cpeStr(cpeRead(raw, p+".MACAddress")))
			if mac == "" {
				mac = JSLower(cpeStr(cpeRead(raw, p+".PhysAddress")))
			}
			if (ip == "" && mac == "") ||
				(mac != "" && (cpeZeroMacPrefix.MatchString(mac) ||
					cpeZeroMacFull.MatchString(mac))) {
				continue
			}
			activeRaw, hasActive := cpeRead(raw, p+".Active")
			active := (mac != "" && associated[mac]) ||
				(!hasActive || cpeBool(activeRaw, true))
			hostname := cpeStr(cpeRead(raw, p+".HostName"))
			if hostname == "" {
				hostname = "(tanpa nama)"
			}
			o := NewObj()
			o.Set("hostname", hostname)
			o.Set("ip", ip)
			o.Set("mac", mac)
			o.Set("interfaceType", cpeHostInterface(
				cpeStr(cpeRead(raw, p+".InterfaceType")),
				cpeStr(cpeRead(raw, p+".Layer1Interface"))))
			o.Set("active", active)
			hosts = append(hosts, o)
		}
	}
	return hosts
}

func cpeParseWifi(raw *Obj, hostCount int) *Obj {
	wifi := NewObj()
	wifi.Set("ssid", "")
	wifi.Set("enabled", false)
	wifi.Set("channel", 0)
	wifi.Set("security", "")
	wifi.Set("radioFrequency", "2.4GHz")
	wifi.Set("clientCount", hostCount)
	tr098 := "InternetGatewayDevice.LANDevice.1.WLANConfiguration"
	for _, w := range cpeIndexes(raw, tr098) {
		p := fmt.Sprintf("%s.%d", tr098, w)
		ssid := cpeStr(cpeRead(raw, p+".SSID"))
		if ssid == "" {
			continue
		}
		wifi.Set("ssid", ssid)
		wifi.Set("enabled", cpeBool(cpeRead(raw, p+".Enable")))
		if ch := cpeNum(cpeRead(raw, p+".Channel")); ch != nil {
			wifi.Set("channel", *ch)
		}
		security := cpeStr(cpeRead(raw, p+".BeaconType"))
		if security == "" {
			security = cpeStr(cpeRead(raw, p+".WPAAuthenticationMode"))
		}
		wifi.Set("security", security)
		band := cpeStr(cpeRead(raw, p+".OperatingFrequencyBand"))
		if strings.HasPrefix(band, "5") || w >= 5 {
			wifi.Set("radioFrequency", "5GHz")
		}
		return wifi
	}
	for _, idx := range cpeIndexes(raw, "Device.WiFi.SSID") {
		ssid := cpeStr(cpeRead(raw,
			fmt.Sprintf("Device.WiFi.SSID.%d.SSID", idx)))
		if ssid == "" {
			continue
		}
		wifi.Set("ssid", ssid)
		wifi.Set("enabled", cpeBool(cpeRead(raw,
			fmt.Sprintf("Device.WiFi.SSID.%d.Enable", idx))))
		if radios := cpeIndexes(raw, "Device.WiFi.Radio"); len(radios) > 0 {
			r := fmt.Sprintf("Device.WiFi.Radio.%d", radios[0])
			if ch := cpeNum(cpeRead(raw, r+".Channel")); ch != nil {
				wifi.Set("channel", *ch)
			}
			if strings.HasPrefix(cpeStr(cpeRead(raw,
				r+".OperatingFrequencyBand")), "5") {
				wifi.Set("radioFrequency", "5GHz")
			}
		}
		if aps := cpeIndexes(raw, "Device.WiFi.AccessPoint"); len(aps) > 0 {
			wifi.Set("security", cpeStr(cpeRead(raw, fmt.Sprintf(
				"Device.WiFi.AccessPoint.%d.Security.ModeEnabled", aps[0]))))
		}
		break
	}
	return wifi
}

func cpeFirstWanIP(raw *Obj) string {
	base := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice"
	for _, i := range cpeIndexes(raw, base) {
		for _, kind := range []string{"WANPPPConnection", "WANIPConnection"} {
			kindBase := fmt.Sprintf("%s.%d.%s", base, i, kind)
			for _, j := range cpeIndexes(raw, kindBase) {
				ip := cpeStr(cpeRead(raw, fmt.Sprintf(
					"%s.%d.ExternalIPAddress", kindBase, j)))
				if ip != "" && ip != "0.0.0.0" {
					return ip
				}
			}
		}
	}
	for _, i := range cpeIndexes(raw, "Device.IP.Interface") {
		addrBase := fmt.Sprintf("Device.IP.Interface.%d.IPv4Address", i)
		for _, j := range cpeIndexes(raw, addrBase) {
			ip := cpeStr(cpeRead(raw,
				fmt.Sprintf("%s.%d.IPAddress", addrBase, j)))
			if ip != "" && !strings.HasPrefix(ip, "127.") &&
				!strings.HasPrefix(ip, "192.168.") {
				return ip
			}
		}
	}
	for _, i := range cpeIndexes(raw, "Device.PPP.Interface") {
		ip := cpeStr(cpeRead(raw, fmt.Sprintf(
			"Device.PPP.Interface.%d.IPCP.LocalIPAddress", i)))
		if ip != "" && ip != "0.0.0.0" {
			return ip
		}
	}
	if v := cpeStr(cpeRead(raw, "VirtualParameters.ipPppoe")); v != "" &&
		v != "0.0.0.0" {
		return v
	}
	if v := cpeStr(cpeRead(raw, "VirtualParameters.ipTr069")); v != "" &&
		v != "0.0.0.0" {
		return v
	}
	crURL := cpeStr(cpeReadAny(raw, "ManagementServer.ConnectionRequestURL"))
	if crURL != "" {
		if m := cpeCrURLRe.FindStringSubmatch(crURL); m != nil &&
			m[1] != "0.0.0.0" {
			return m[1]
		}
	}
	return ""
}

func cpePppoeUsername(raw *Obj) string {
	base := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice"
	for _, i := range cpeIndexes(raw, base) {
		kindBase := fmt.Sprintf("%s.%d.WANPPPConnection", base, i)
		for _, j := range cpeIndexes(raw, kindBase) {
			u := cpeStr(cpeRead(raw,
				fmt.Sprintf("%s.%d.Username", kindBase, j)))
			if u != "" {
				return u
			}
		}
	}
	for _, i := range cpeIndexes(raw, "Device.PPP.Interface") {
		u := cpeStr(cpeRead(raw,
			fmt.Sprintf("Device.PPP.Interface.%d.Username", i)))
		if u != "" {
			return u
		}
	}
	return ""
}

func cpeNumWithUnit(v any, ok bool) *float64 {
	if !ok || v == nil || v == "" {
		return nil
	}
	m := cpeNumUnitRe.FindString(JSString(v))
	if m == "" {
		return nil
	}
	n, err := strconv.ParseFloat(m, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func cpeRound2(n float64) float64 { return JSRound(n*100) / 100 }

func cpeDbmFromRaw(v any, ok bool) *float64 {
	n := cpeNum(v, ok)
	if n == nil || *n <= 0 {
		return nil
	}
	r := cpeRound2(10 * math.Log10(*n*0.0001))
	return &r
}

type cpeOptical struct{ rx, tx, temp *float64 }

func cpeParseOptical(raw *Obj) cpeOptical {
	roots := []string{"InternetGatewayDevice", "Device"}
	for _, root := range roots {
		p := root + ".X_ALU_OntOpticalParam"
		rx := cpeNumWithUnit(cpeRead(raw, p+".RXPower"))
		if rx == nil {
			continue
		}
		return cpeOptical{rx,
			cpeNumWithUnit(cpeRead(raw, p+".TXPower")),
			cpeNumWithUnit(cpeRead(raw, p+".TransceiverTemperature"))}
	}
	for _, root := range roots {
		p := root + ".DeviceInfo.XponInterface"
		rx := cpeNumWithUnit(cpeRead(raw, p+".RXPower"))
		if rx == nil {
			continue
		}
		return cpeOptical{rx,
			cpeNumWithUnit(cpeRead(raw, p+".TXPower")),
			cpeNumWithUnit(cpeRead(raw, p+".TransceiverTemperature"))}
	}
	rawPaths := []string{
		"WANDevice.1.X_CT-COM_EponInterfaceConfig",
		"WANDevice.1.X_CT-COM_GponInterfaceConfig",
		"WANDevice.1.X_CMCC_EponInterfaceConfig",
		"WANDevice.1.X_CMCC_GponInterfaceConfig",
	}
	// Urutan legacy: CT-COM EPON (kedua root), CT-COM GPON,
	// CMCC EPON/GPON per root. Path di atas per keluarga.
	for _, family := range rawPaths[:2] {
		for _, root := range roots {
			p := root + "." + family
			rx := cpeDbmFromRaw(cpeRead(raw, p+".RXPower"))
			if rx == nil {
				continue
			}
			var temp *float64
			if t := cpeNum(cpeRead(raw,
				p+".TransceiverTemperature")); t != nil && *t != 0 {
				r := cpeRound2(*t / 256)
				temp = &r
			}
			return cpeOptical{rx,
				cpeDbmFromRaw(cpeRead(raw, p+".TXPower")), temp}
		}
	}
	for _, root := range roots {
		for _, family := range rawPaths[2:] {
			p := root + "." + family
			rx := cpeDbmFromRaw(cpeRead(raw, p+".RXPower"))
			if rx == nil {
				continue
			}
			var temp *float64
			if t := cpeNum(cpeRead(raw,
				p+".TransceiverTemperature")); t != nil && *t != 0 {
				r := cpeRound2(*t / 256)
				temp = &r
			}
			return cpeOptical{rx,
				cpeDbmFromRaw(cpeRead(raw, p+".TXPower")), temp}
		}
	}
	for _, root := range roots {
		p := root + ".Optical.Interface.1"
		signal := cpeNum(cpeRead(raw, p+".OpticalSignalLevel"))
		if signal == nil {
			continue
		}
		rx := *signal
		if math.Abs(rx) > 100 {
			rx = cpeRound2(rx * 0.001)
		} else {
			rx = cpeRound2(rx)
		}
		var tx *float64
		if rawTx := cpeNum(cpeRead(raw,
			p+".TransmitOpticalLevel")); rawTx != nil {
			v := *rawTx
			if math.Abs(v) > 100 {
				v = cpeRound2(v * 0.001)
			} else {
				v = cpeRound2(v)
			}
			tx = &v
		}
		return cpeOptical{&rx, tx, nil}
	}
	if vpRx := cpeNum(cpeReadAny(raw, "VirtualParameters.rxPower")); vpRx != nil {
		rx := cpeRound2(*vpRx)
		var tx *float64
		if vpTx := cpeNum(cpeReadAny(raw,
			"VirtualParameters.txPower")); vpTx != nil {
			v := cpeRound2(*vpTx)
			tx = &v
		}
		return cpeOptical{&rx, tx, nil}
	}
	return cpeOptical{}
}

func cpeReadMac(raw *Obj) string {
	if mgmt := cpeStr(cpeReadAny(raw, "ManagementServer.mac")); mgmt != "" {
		return mgmt
	}
	base := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice"
	for _, i := range cpeIndexes(raw, base) {
		for _, kind := range []string{"WANPPPConnection", "WANIPConnection"} {
			kindBase := fmt.Sprintf("%s.%d.%s", base, i, kind)
			for _, j := range cpeIndexes(raw, kindBase) {
				mac := cpeStr(cpeRead(raw,
					fmt.Sprintf("%s.%d.MACAddress", kindBase, j)))
				if mac != "" {
					return mac
				}
			}
		}
	}
	return ""
}

func formatUptimeID(seconds float64) string {
	s := int64(math.Max(0, math.Floor(seconds)))
	d := s / 86400
	h := (s % 86400) / 3600
	m := (s % 3600) / 60
	if d > 0 {
		return fmt.Sprintf("%d hari %d jam", d, h)
	}
	if h > 0 {
		return fmt.Sprintf("%d jam %d menit", h, m)
	}
	return fmt.Sprintf("%d menit", m)
}

// mapGenieToCpe = mapGenieAcsToCpe (field yang dipakai detail +
// search). nowSeconds untuk online window 15 menit.
func mapGenieToCpe(item any, nowSeconds int64) *cpeDevice {
	raw, ok := item.(*Obj)
	if !ok {
		raw = NewObj()
	}
	var idObj *Obj
	if v, ok := raw.Get("_deviceId"); ok {
		idObj, _ = v.(*Obj)
	}
	if idObj == nil {
		idObj = NewObj()
	}
	deviceID := ""
	if v, ok := raw.Get("_id"); ok && v != nil {
		deviceID = fase1.JSTrim(JSString(v))
	}
	decoded := deviceID
	if d, err := url.PathUnescape(deviceID); err == nil {
		decoded = d
	}
	parts := strings.Split(decoded, "-")
	oui := cpeStr(idObj.Get("_OUI"))
	if oui == "" && len(parts) >= 3 {
		oui = parts[0]
	}
	productClass := cpeStr(idObj.Get("_ProductClass"))
	if productClass == "" && len(parts) >= 3 {
		productClass = strings.Join(parts[1:len(parts)-1], "-")
	}
	serial := cpeStr(cpeReadAny(raw, "DeviceInfo.SerialNumber"))
	if serial == "" {
		serial = cpeStr(idObj.Get("_SerialNumber"))
	}
	if serial == "" && len(parts) >= 3 {
		serial = parts[len(parts)-1]
	}
	manufacturer := cpeStr(cpeReadAny(raw, "DeviceInfo.Manufacturer"))
	if manufacturer == "" {
		manufacturer = cpeStr(idObj.Get("_Manufacturer"))
	}
	model := cpeStr(cpeReadAny(raw, "DeviceInfo.ModelName"))
	if model == "" {
		model = cpeStr(cpeReadAny(raw, "DeviceInfo.ProductClass"))
	}
	if model == "" {
		model = productClass
	}
	_ = oui
	uptime := 0.0
	if n := cpeNum(cpeReadAny(raw, "DeviceInfo.UpTime")); n != nil {
		uptime = math.Max(0, math.Floor(*n))
	}
	var lastInform float64
	if v, ok := raw.Get("_lastInform"); ok && v != nil {
		lastInform = cpeEpochSeconds(v, true)
	} else {
		lastInform = cpeEpochSeconds(
			cpeReadAny(raw, "ManagementServer.LastInform"))
	}
	hosts := cpeParseHosts(raw)
	activeHosts := 0
	for _, h := range hosts {
		if v, ok := h.Get("active"); ok && v == true {
			activeHosts++
		}
	}
	lanIP := cpeStr(cpeRead(raw,
		"InternetGatewayDevice.LANDevice.1.LANHostConfigManagement.IPInterface.1.IPInterfaceIPAddress"))
	if lanIP == "" {
		lanIP = cpeStr(cpeRead(raw,
			"Device.IP.Interface.1.IPv4Address.1.IPAddress"))
	}
	optical := cpeParseOptical(raw)
	uptimeText := "—"
	if uptime > 0 {
		uptimeText = formatUptimeID(uptime)
	}
	return &cpeDevice{
		model: model, manufacturer: manufacturer, serial: serial,
		software: cpeStr(cpeReadAny(raw, "DeviceInfo.SoftwareVersion")),
		online: lastInform > 0 &&
			float64(nowSeconds)-lastInform <= 15*60,
		uptimeText:   uptimeText,
		wanIP:        cpeFirstWanIP(raw),
		lanIP:        lanIP,
		mac:          cpeReadMac(raw),
		lastInformAt: lastInform,
		rxDbm:        optical.rx, txDbm: optical.tx, tempC: optical.temp,
		wifi:     cpeParseWifi(raw, activeHosts),
		hosts:    hosts,
		pppoe:    cpePppoeUsername(raw),
		deviceID: deviceID,
	}
}
