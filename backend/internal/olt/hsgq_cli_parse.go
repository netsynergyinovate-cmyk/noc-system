package olt

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Pembaca keluaran CLI OLT HSGQ (seri XE, EPON). Murni: hanya teks masuk, data
// keluar, supaya bisa diuji dengan keluaran nyata tanpa perangkat. Format tabel
// ditentukan dari perangkat HSGQ-XE08ID (firmware V3.4.3ID); baris yang tidak
// dikenali dilewati, bukan ditebak.

const macPattern = `[0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5}`

// oltTimeLayout: jam OLT apa adanya (zona OLT); hanya dibandingkan dengan jam
// OLT lain, tidak pernah dengan jam server.
const oltTimeLayout = "2006/01/02 15:04:05"

var (
	// " 1/1     28:23:f5:74:40:80 Online    TRUE  TRUE  2026/10/14 17:35:27      1396-MOHAMMA NO-DESCRIPTI"
	reOnuInfo = regexp.MustCompile(`^\s*(\d+)/(\d+)\s+(` + macPattern + `)\s+(\S+)\s+(TRUE|FALSE)\s+(TRUE|FALSE)\b(?:\s+(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}))?`)
	// "    1/1 1396-MOHAMMAD TOHID 28:23:f5:74:40:80 MTKc   245H   HGU     1ge3fe   V3.0   NO-DESCRIPTION"
	// Nama boleh memuat spasi, jadi diambil lazy sampai MAC.
	reOnuVersion = regexp.MustCompile(`^\s*(\d+)/(\d+)\s+(.*?)\s*(` + macPattern + `)\s*(.*)$`)
	// "    1/1 NAMA 28:23:f5:74:40:80  49 °C      3.29 V        11 mA       1.9645 dBm   -15.9688 dBm"
	// Tanda derajat bisa terbaca rusak (Â°); jadi \S{1,3} sebelum "C".
	reOpticalDiag = regexp.MustCompile(`^\s*(\d+)/(\d+)\s+(.*?)\s*(` + macPattern + `)\s+(-?\d+(?:\.\d+)?)\s*\S{0,3}C\s+(-?\d+(?:\.\d+)?)\s*V\s+(-?\d+(?:\.\d+)?)\s*mA\s+(\S+)\s*dBm\s+(\S+)\s*dBm\s*$`)
	// " PON01   Up         20/23"
	rePonInfo = regexp.MustCompile(`^\s*PON(\d+)\s+(Up|Down)\s+(\d+)/(\d+)\b`)
	// " 957   [2026/12/02 14:55:48]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 Onu deregister, Reason:Laser out "
	// " 959   [2026/12/02 14:55:47]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 ONU dying gasp "
	reAlarmOnu = regexp.MustCompile(`^\s*\d+\s+\[(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})\]\s+\w+:\s+ONU (\d+)/(\d+)\s+(` + macPattern + `)\s+(.+?)\s*$`)
)

// cliOnu adalah satu ONU dari tabel CLI (gabungan beberapa perintah).
type cliOnu struct {
	Pon, Onu int
	MAC      string
	Status   string // "online", "offline"; "Initial" (terdaftar, belum dikonfigurasi) dibaca offline
	RegTime  string // jam OLT registrasi terakhir; kosong bila "-" (belum pernah terdaftar)
	Name     string
	Model    string
	RxDbm    *float64
	TxDbm    *float64
}

func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// dbm membaca angka dBm; "-inf", "N/A", atau kosong berarti tidak terbaca (nil).
func dbm(s string) *float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	// ParseFloat menerima "inf" dan "nan" sebagai angka sah; keduanya bukan bacaan.
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return nil
	}
	return &v
}

func normalizeMAC(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// cliStatus memetakan kolom Status ke online atau offline. Hanya "Online" yang
// online: "Offline" dan "Initial" (ONU terdaftar tetapi belum aktif) tidak
// membawa trafik pelanggan.
func cliStatus(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "online") {
		return "online"
	}
	return "offline"
}

func key(pon, onu int) [2]int { return [2]int{pon, onu} }

// parseOnuInfo membaca "show onu-info all".
func parseOnuInfo(out string) []cliOnu {
	var rows []cliOnu
	for _, line := range strings.Split(out, "\n") {
		m := reOnuInfo.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rows = append(rows, cliOnu{
			Pon: atoiOr(m[1], 0), Onu: atoiOr(m[2], 0),
			MAC: normalizeMAC(m[3]), Status: cliStatus(m[4]), RegTime: m[7],
		})
	}
	return rows
}

// onuVersion adalah nama dan model dari "show onu-version all".
type onuVersion struct {
	MAC, Name, Model string
}

// parseOnuVersion membaca "show onu-version all". Kolom vendor dan serial kosong
// pada ONU yang belum pernah online (baris SFU tanpa vendor), jadi model dibaca
// dari token sebelum tipe perangkat (HGU/SFU/...).
func parseOnuVersion(out string) map[[2]int]onuVersion {
	res := map[[2]int]onuVersion{}
	for _, line := range strings.Split(out, "\n") {
		m := reOnuVersion.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		tail := strings.Fields(m[5])
		model := ""
		for i, tok := range tail {
			if isDevType(tok) {
				if i >= 2 {
					model = tail[i-2] + " " + tail[i-1]
				}
				break
			}
		}
		res[key(atoiOr(m[1], 0), atoiOr(m[2], 0))] = onuVersion{
			MAC:   normalizeMAC(m[4]),
			Name:  strings.Join(strings.Fields(m[3]), " "),
			Model: model,
		}
	}
	return res
}

func isDevType(s string) bool {
	switch strings.ToUpper(s) {
	case "HGU", "SFU", "SBU", "MDU", "HGU-V", "CATV":
		return true
	}
	return false
}

// opticalReading adalah satu baris "show optical-diag <pon>".
type opticalReading struct {
	MAC   string
	RxDbm *float64
	TxDbm *float64
	TempC *float64
	Name  string
}

// parseOpticalDiag membaca "show optical-diag <pon>". Rx adalah daya yang
// DITERIMA ONU dari OLT (dBm), Tx daya pancar ONU.
func parseOpticalDiag(out string) map[[2]int]opticalReading {
	res := map[[2]int]opticalReading{}
	for _, line := range strings.Split(out, "\n") {
		m := reOpticalDiag.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		res[key(atoiOr(m[1], 0), atoiOr(m[2], 0))] = opticalReading{
			MAC:   normalizeMAC(m[4]),
			Name:  strings.Join(strings.Fields(m[3]), " "),
			TempC: dbm(m[5]),
			TxDbm: dbm(m[8]),
			RxDbm: dbm(m[9]),
		}
	}
	return res
}

// cliPon adalah satu baris tabel port dari "show pon-info".
type cliPon struct {
	Index         int
	Up            bool
	Online, Total int
}

func parsePonInfo(out string) []cliPon {
	var ports []cliPon
	for _, line := range strings.Split(out, "\n") {
		m := rePonInfo.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ports = append(ports, cliPon{
			Index: atoiOr(m[1], 0), Up: strings.EqualFold(m[2], "up"),
			Online: atoiOr(m[3], 0), Total: atoiOr(m[4], 0),
		})
	}
	return ports
}

// Alasan putus ONU yang dilaporkan OLT (nilai olt_onus.last_down_cause).
const (
	downCauseDyingGasp = "dying_gasp" // ONU melapor kehilangan daya sesaat sebelum putus
	downCauseLaserOut  = "laser_out"  // ONU berhenti memancar tanpa dying gasp
)

// dyingGaspWindow: di OLT nyata dying gasp tercatat 1 detik sebelum deregister
// ONU yang sama (2 Des 2026); 5 detik memberi ruang tanpa menyambar dying gasp
// dari putus sebelumnya.
const dyingGaspWindow = 5 * time.Second

// onuDown adalah putus terakhir satu ONU menurut riwayat alarm OLT.
type onuDown struct {
	MAC   string
	At    time.Time // jam OLT
	Cause string    // downCause*, atau kosong bila alasan OLT tidak dikenal
}

// parseDownCauses membaca keluaran "show alarm-history keyword deregister" dan
// "show alarm-history keyword dying" (digabung) menjadi putus terakhir per ONU.
// Nomor history diberi ulang pada tiap hasil keyword, jadi event dipasangkan
// lewat MAC dan jam, bukan nomor. Deregister "Reason:Laser out" yang didahului
// dying gasp ONU yang sama = dying_gasp; tanpa dying gasp = laser_out. Alasan
// deregister lain belum pernah terlihat di OLT nyata dan dibiarkan kosong.
func parseDownCauses(out string) map[[2]int]onuDown {
	last := map[[2]int]onuDown{}
	gasps := map[string][]time.Time{}
	for _, line := range strings.Split(out, "\n") {
		m := reAlarmOnu.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		at, err := time.Parse(oltTimeLayout, m[1])
		if err != nil {
			continue
		}
		mac, msg := normalizeMAC(m[4]), strings.ToLower(m[5])
		switch {
		case strings.Contains(msg, "dying gasp"):
			gasps[mac] = append(gasps[mac], at)
		case strings.Contains(msg, "deregister"):
			k := key(atoiOr(m[2], 0), atoiOr(m[3], 0))
			if prev, ok := last[k]; ok && !at.After(prev.At) {
				continue
			}
			cause := ""
			if _, reason, ok := strings.Cut(msg, "reason:"); ok && strings.TrimSpace(reason) == "laser out" {
				cause = downCauseLaserOut
			}
			last[k] = onuDown{MAC: mac, At: at, Cause: cause}
		}
	}
	for k, d := range last {
		for _, g := range gasps[d.MAC] {
			if gap := d.At.Sub(g); gap >= 0 && gap <= dyingGaspWindow {
				d.Cause = downCauseDyingGasp
				last[k] = d
				break
			}
		}
	}
	return last
}

// downCauseFor memberi alasan putus ONU offline r, hanya dari deregister ONU yang
// sama (MAC) sesudah registrasi terakhirnya: putus yang sedang berlangsung. ONU
// yang belum pernah terdaftar ("-") tidak diberi alasan.
func downCauseFor(r cliOnu, downs map[[2]int]onuDown) string {
	d, ok := downs[key(r.Pon, r.Onu)]
	if !ok || r.Status == "online" || d.MAC != r.MAC || r.RegTime == "" {
		return ""
	}
	reg, err := time.Parse(oltTimeLayout, r.RegTime)
	if err != nil || d.At.Before(reg) {
		return ""
	}
	return d.Cause
}
