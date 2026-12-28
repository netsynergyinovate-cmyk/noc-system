package lite

// GenieACS per pelanggan dari Lite (tutup celah Tahap 2 #2).
//
// Sumber: Mongo standby BACKUP read-only (aggregate hardcoded, pola
// mongo.go). Inform segar masuk ORI, jadi data ini potret inform
// terakhir standby — dilabeli apa adanya + jam inform, status online
// TIDAK disimpulkan dari _lastInform. Sandi WiFi hanya keluar bila
// pemanggil membawa LITE_OPERATOR_KEY (header X-Lite-Operator-Key);
// tanpa itu hanya hasPassphrase. Sandi tidak masuk halaman /lite,
// log, atau laporan.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WlanInfo satu SSID modem.
type WlanInfo struct {
	Index         int    `json:"index"`
	SSID          string `json:"ssid"`
	Enabled       *bool  `json:"enabled,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Clients       *int   `json:"clients,omitempty"`
	HasPassphrase bool   `json:"hasPassphrase"`
	// Passphrase hanya terisi scope operator (LITE_OPERATOR_KEY).
	Passphrase string `json:"passphrase,omitempty"`
}

// HostInfo satu perangkat terhubung, bernomor + emoji jenisnya.
type HostInfo struct {
	No     int    `json:"no"`
	Emoji  string `json:"emoji"`
	Name   string `json:"name"`
	IP     string `json:"ip,omitempty"`
	Active *bool  `json:"active,omitempty"`
	WiFi   bool   `json:"wifi"`
}

// GenieCustomerResponse respons GET /api/lite/customer/genieacs?q=
type GenieCustomerResponse struct {
	Mode          string     `json:"mode"`
	Found         bool       `json:"found"`
	Ambiguous     bool       `json:"ambiguous"`
	Candidates    []string   `json:"candidates"`
	Name          string     `json:"name,omitempty"`
	DeviceFound   bool       `json:"deviceFound"`
	SerialTail    string     `json:"serialTail,omitempty"`
	Model         string     `json:"model,omitempty"`
	LastInformAt  *time.Time `json:"lastInformAt,omitempty"`
	Wlans         []WlanInfo `json:"wlans"`
	Hosts         []HostInfo `json:"hosts"`
	HostCount     int        `json:"hostCount"`
	Source        string     `json:"source"`
	OperatorLabel string     `json:"operatorLabel"`
	GeneratedAt   time.Time  `json:"generatedAt"`
	LatencyMs     int64      `json:"latencyMs"`
	Note          string     `json:"note,omitempty"`
}

func (h *handler) operatorScope(r *http.Request) bool {
	want := h.opts.Config.OperatorKey
	if want == "" {
		return false
	}
	a := sha256.Sum256([]byte(want))
	b := sha256.Sum256([]byte(r.Header.Get("X-Lite-Operator-Key")))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func (h *handler) customerGenieACS(w http.ResponseWriter, r *http.Request) {
	start := h.opts.Now()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(NormalizeName(q))) < 3 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q_min_3_huruf"})
		return
	}
	cq, ok := h.opts.Querier.(CustomerQuerier)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	all, err := cq.Customers(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	resp := GenieCustomerResponse{
		Mode: "lite", Candidates: []string{}, Wlans: []WlanInfo{}, Hosts: []HostInfo{},
		Source:        "Mongo standby BACKUP (potret inform terakhir standby)",
		OperatorLabel: OperatorLabelBackup, GeneratedAt: h.opts.Now(),
	}
	match, cand := MatchCustomers(all, q)
	resp.Ambiguous = len(cand) > 1
	if cand != nil {
		resp.Candidates = cand
	}
	if match == nil {
		resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Found = true
	resp.Name = match.Name
	addr := h.opts.Config.GenieACSMongoAddr
	if addr == "" {
		resp.Note = "GenieACS belum dipasang di Lite (LITE_GENIEACS_MONGO_ADDR kosong)"
		resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	dev, err := readGenieACSDeviceByPPPoE(ctx, addr, match.PPPoEUsername)
	if err != nil {
		resp.Note = "Mongo standby tidak terbaca: " + err.Error()
		resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if dev == nil {
		resp.Note = "device pelanggan ini tidak ada di Mongo standby (belum pernah inform ke BACKUP / sesudah potret standby)"
		resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.DeviceFound = true
	parseGenieDevice(dev, h.operatorScope(r), &resp)
	resp.Note = "data potret inform terakhir standby; inform segar tetap ORI, jangan simpulkan online dari jam inform ini"
	resp.LatencyMs = h.opts.Now().Sub(start).Milliseconds()
	writeJSON(w, http.StatusOK, resp)
}

// readGenieACSDeviceByPPPoE: aggregate $match PPPoE (3 path existing)
// $sort inform terbaru $limit 1 $project subtree perlu saja supaya
// secret lain modem tidak ikut terbawa.
func readGenieACSDeviceByPPPoE(ctx context.Context, addr, pppoe string) (map[string]any, error) {
	pppoe = strings.TrimSpace(pppoe)
	if pppoe == "" {
		return nil, errors.New("PPPoE pelanggan kosong")
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	hello, err := mongoCommand(conn, 1, bsonDoc{{"hello", int32(1)}, {"$db", "admin"}})
	if err != nil {
		return nil, fmt.Errorf("hello Mongo: %w", err)
	}
	if ok, _ := bsonNumber(hello["ok"]); ok != 1 {
		return nil, errors.New("hello Mongo ditolak server")
	}
	match := bsonDoc{{"$match", bsonDoc{{"$or", bsonArray{
		{{"InternetGatewayDevice.WANDevice.1.WANConnectionDevice.1.WANPPPConnection.1.Username._value", pppoe}},
		{{"InternetGatewayDevice.WANDevice.1.WANConnectionDevice.1.WANPPPConnection.2.Username._value", pppoe}},
		{{"VirtualParameters.pppoeUsername._value", pppoe}},
		{{"Device.PPP.Interface.1.Username._value", pppoe}},
	}}}}}
	project := bsonDoc{{"$project", bsonDoc{
		{"_id", int32(1)}, {"_lastInform", int32(1)},
		{"InternetGatewayDevice.LANDevice.1.WLANConfiguration", int32(1)},
		{"InternetGatewayDevice.LANDevice.1.Hosts", int32(1)},
		{"InternetGatewayDevice.DeviceInfo", int32(1)},
		{"Device.WiFi", int32(1)},
		{"Device.Hosts", int32(1)},
		{"Device.DeviceInfo", int32(1)},
	}}}
	resp, err := mongoCommand(conn, 2, bsonDoc{
		{"aggregate", "devices"},
		{"pipeline", bsonArray{
			match,
			{{"$sort", bsonDoc{{"_lastInform", int32(-1)}}}},
			{{"$limit", int32(1)}},
			project,
		}},
		{"cursor", bsonDoc{}},
		{"$db", "genieacs"},
	})
	if err != nil {
		return nil, fmt.Errorf("aggregate device Mongo: %w", err)
	}
	if ok, _ := bsonNumber(resp["ok"]); ok != 1 {
		return nil, fmt.Errorf("aggregate device Mongo ditolak: %v", resp["errmsg"])
	}
	cursor, _ := resp["cursor"].(map[string]any)
	batch, _ := cursor["firstBatch"].(map[string]any)
	first, _ := batch["0"].(map[string]any)
	return first, nil
}

// --- parser dokumen device (leaf {_value}) ---

func dig(m map[string]any, path ...string) any {
	cur := any(m)
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func leafStr(m map[string]any, path ...string) string {
	v := dig(m, append(path, "_value")...)
	switch s := v.(type) {
	case string:
		return s
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	case int32:
		return strconv.Itoa(int(s))
	case int64:
		return strconv.FormatInt(s, 10)
	case bool:
		return strconv.FormatBool(s)
	}
	return ""
}

func leafBool(m map[string]any, path ...string) *bool {
	v := dig(m, append(path, "_value")...)
	switch b := v.(type) {
	case bool:
		return &b
	case string:
		if b == "true" || b == "1" {
			t := true
			return &t
		}
		if b == "false" || b == "0" {
			f := false
			return &f
		}
	case float64:
		t := b != 0
		return &t
	}
	return nil
}

func leafInt(m map[string]any, path ...string) *int {
	if n, ok := bsonNumber(dig(m, append(path, "_value")...)); ok {
		i := int(n)
		return &i
	}
	if s := leafStr(m, path...); s != "" {
		if i, err := strconv.Atoi(s); err == nil {
			return &i
		}
	}
	return nil
}

// numericKeys kunci "1","2",... terurut angka.
func numericKeys(m map[string]any) []string {
	var keys []string
	for k := range m {
		if _, err := strconv.Atoi(k); err == nil {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, _ := strconv.Atoi(keys[i])
		b, _ := strconv.Atoi(keys[j])
		return a < b
	})
	return keys
}

func hostEmoji(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "iphone"), strings.Contains(n, "android"),
		strings.Contains(n, "samsung"), strings.Contains(n, "xiaomi"),
		strings.Contains(n, "oppo"), strings.Contains(n, "vivo"),
		strings.Contains(n, "realme"), strings.Contains(n, "infinix"),
		strings.Contains(n, "phone"), strings.Contains(n, "hp-"), strings.Contains(n, "redmi"),
		strings.Contains(n, "poco"), strings.Contains(n, "galaxy"):
		return "📱"
	case strings.Contains(n, "laptop"), strings.Contains(n, "notebook"),
		strings.Contains(n, "macbook"), strings.Contains(n, "desktop"),
		strings.Contains(n, "pc-"), strings.Contains(n, "windows"):
		return "💻"
	case strings.Contains(n, "cctv"), strings.Contains(n, "camera"), strings.Contains(n, "ipc"):
		return "📷"
	case strings.Contains(n, "tv"), strings.Contains(n, "stb"), strings.Contains(n, "androidtv"):
		return "📺"
	case strings.Contains(n, "printer"):
		return "🖨️"
	default:
		return "📶"
	}
}

func parseGenieDevice(dev map[string]any, withPassphrase bool, resp *GenieCustomerResponse) {
	if t, ok := dev["_lastInform"].(time.Time); ok {
		resp.LastInformAt = &t
	}
	serial := leafStr(dev, "InternetGatewayDevice", "DeviceInfo", "SerialNumber")
	if serial == "" {
		serial = leafStr(dev, "Device", "DeviceInfo", "SerialNumber")
	}
	if len(serial) > 4 {
		resp.SerialTail = "…" + serial[len(serial)-4:]
	} else {
		resp.SerialTail = serial
	}
	resp.Model = strings.TrimSpace(
		leafStr(dev, "InternetGatewayDevice", "DeviceInfo", "Manufacturer") + " " +
			leafStr(dev, "InternetGatewayDevice", "DeviceInfo", "ProductClass"))
	if resp.Model == "" {
		resp.Model = strings.TrimSpace(
			leafStr(dev, "Device", "DeviceInfo", "Manufacturer") + " " +
				leafStr(dev, "Device", "DeviceInfo", "ProductClass"))
	}

	// WLAN TR-098
	if wlans, ok := dig(dev, "InternetGatewayDevice", "LANDevice", "1", "WLANConfiguration").(map[string]any); ok {
		for _, k := range numericKeys(wlans) {
			w, _ := wlans[k].(map[string]any)
			if w == nil {
				continue
			}
			ssid := leafStr(w, "SSID")
			if ssid == "" {
				continue
			}
			idx, _ := strconv.Atoi(k)
			pass := leafStr(w, "X_CMS_KeyPassphrase")
			if pass == "" {
				pass = leafStr(w, "KeyPassphrase")
			}
			info := WlanInfo{
				Index: idx, SSID: ssid, Enabled: leafBool(w, "Enable"),
				Channel: leafStr(w, "Channel"), Clients: leafInt(w, "TotalAssociations"),
				HasPassphrase: pass != "",
			}
			if withPassphrase {
				info.Passphrase = pass
			}
			resp.Wlans = append(resp.Wlans, info)
		}
	}
	// WLAN TR-181 (tanpa sandi di jalur mana pun existing)
	if len(resp.Wlans) == 0 {
		if ssids, ok := dig(dev, "Device", "WiFi", "SSID").(map[string]any); ok {
			for _, k := range numericKeys(ssids) {
				s, _ := ssids[k].(map[string]any)
				if s == nil || leafStr(s, "SSID") == "" {
					continue
				}
				idx, _ := strconv.Atoi(k)
				resp.Wlans = append(resp.Wlans, WlanInfo{
					Index: idx, SSID: leafStr(s, "SSID"), Enabled: leafBool(s, "Enable"),
				})
			}
		}
	}

	// Host TR-098 lalu TR-181
	addHosts := func(hosts map[string]any, macKey string) {
		for _, k := range numericKeys(hosts) {
			hm, _ := hosts[k].(map[string]any)
			if hm == nil {
				continue
			}
			name := leafStr(hm, "HostName")
			ip := leafStr(hm, "IPAddress")
			if name == "" {
				name = "(tanpa nama)"
			}
			iface := strings.ToLower(leafStr(hm, "InterfaceType") + " " + leafStr(hm, "Layer1Interface"))
			wifi := strings.Contains(iface, "802.11") || strings.Contains(iface, "wlan") ||
				strings.Contains(iface, "wifi") || leafBool(hm, "X_CMS_WirelessTerminal") != nil &&
				*leafBool(hm, "X_CMS_WirelessTerminal")
			resp.Hosts = append(resp.Hosts, HostInfo{
				Emoji: hostEmoji(name), Name: name, IP: ip,
				Active: leafBool(hm, "Active"), WiFi: wifi,
			})
		}
	}
	if hosts, ok := dig(dev, "InternetGatewayDevice", "LANDevice", "1", "Hosts", "Host").(map[string]any); ok {
		addHosts(hosts, "MACAddress")
	}
	if len(resp.Hosts) == 0 {
		if hosts, ok := dig(dev, "Device", "Hosts", "Host").(map[string]any); ok {
			addHosts(hosts, "PhysAddress")
		}
	}
	// Aktif dulu, lalu nama; nomor sesudah urut.
	sort.SliceStable(resp.Hosts, func(i, j int) bool {
		ai := resp.Hosts[i].Active != nil && *resp.Hosts[i].Active
		aj := resp.Hosts[j].Active != nil && *resp.Hosts[j].Active
		if ai != aj {
			return ai
		}
		return resp.Hosts[i].Name < resp.Hosts[j].Name
	})
	for i := range resp.Hosts {
		resp.Hosts[i].No = i + 1
	}
	resp.HostCount = len(resp.Hosts)
}
