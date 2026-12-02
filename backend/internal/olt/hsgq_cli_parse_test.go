package olt

import "testing"

// Keluaran dengan bentuk persis seperti HSGQ-XE08ID (nama pelanggan diganti
// nama rekaan; kolom, spasi, dan tanda derajat rusak dipertahankan).
const fixtureOnuInfo = `
----------------------------------------------------------------------------------------------------
 PON/ONU     Mac-Address    Status   Auth  Cfg     Reg-time            ONU-Name     ONU-Desc
----------------------------------------------------------------------------------------------------
 1/1     28:23:f5:74:40:80 Online    TRUE  TRUE  2026/10/14 17:35:27      1396-BUDI SA NO-DESCRIPTI
 1/2     98:c7:a4:5c:52:f8 Initial   TRUE  FALSE  -                        1773-SITI    NO-DESCRIPTI
 3/1     98:c7:a4:5b:8e:38 Offline   TRUE  TRUE  2026/10/10 17:21:32      1774-PPPoE C NO-DESCRIPTI
 2/17    c4:cd:50:7c:fd:84 Online    TRUE  TRUE  2026/10/14 17:35:01      ONU02/17     NO-DESCRIPTI
----------------------------------------------------------------------------------------------------
  Total: 4  Online:2  Offline:2
----------------------------------------------------------------------------------------------------
`

const fixtureOnuVersion = `
PON/ONU ONU-Name     Mac-Address       Vendor Serial DevType Type     Version          ONU-DESC
----------------------------------------------------------------------------------------------------
    1/1 1396-BUDI SANTOSO 28:23:f5:74:40:80 MTKc   245H   HGU     1ge3fe   V3.0             NO-DESCRIPTION
    1/2 1773-SITI  98:c7:a4:5c:52:f8               SFU     1ge3fe                    NO-DESCRIPTION
    3/1 1774-PPPoE Cust 17060001774 98:c7:a4:5b:8e:38 HSGQ   130W   HGU     1ge3fe   R130S_4714       NO-DESCRIPTION
    2/17 ONU02/17     c4:cd:50:7c:fd:84 CDTC   15CR   HGU     1ge      V4.3.18          NO-DESCRIPTION
`

const fixtureDiag = "PON/ONU ONU-Name     Mac-address       Temperature  Voltage      Bias         Tx power     Rx power    \n" +
	"----------------------------------------------------------------------------------------------------\n" +
	"    1/1 1396-BUDI SANTOSO 28:23:f5:74:40:80  49 Â°C      3.29 V        11 mA       1.9645 dBm   -15.9688 dBm\n" +
	"    1/19 1557-SUYONO  c4:cd:50:0e:9a:66  38 °C      3.24 V        15 mA       1.9468 dBm   -29.2082 dBm\n" +
	"    2/17 ONU02/17     c4:cd:50:7c:fd:84  39 C      3.28 V        12 mA       1.9181 dBm   -inf dBm\n" +
	"----------------------------------------------------------------------------------------------------\n"

const fixturePonInfo = `
 PON Device 1 :
 Device MAC    : 00:13:25:00:00:00
 Device Status : UP
 Port    Status     Online/Total ONUs
 ---------------------------------------------------------------------------------------------------
 PON01   Up         20/23
 PON05   Up         17/17
 PON06   Down       0/0
`

func TestParseOnuInfoReadsStatusAndTreatsInitialAsOffline(t *testing.T) {
	rows := parseOnuInfo(fixtureOnuInfo)
	if len(rows) != 4 {
		t.Fatalf("harus 4 baris (judul, garis, dan Total dilewati), got %d: %+v", len(rows), rows)
	}
	want := []struct {
		pon, onu int
		mac, st  string
	}{
		{1, 1, "28:23:F5:74:40:80", "online"},
		{1, 2, "98:C7:A4:5C:52:F8", "offline"}, // Initial
		{3, 1, "98:C7:A4:5B:8E:38", "offline"},
		{2, 17, "C4:CD:50:7C:FD:84", "online"},
	}
	for i, w := range want {
		r := rows[i]
		if r.Pon != w.pon || r.Onu != w.onu || r.MAC != w.mac || r.Status != w.st {
			t.Errorf("baris %d: %+v, want %+v", i, r, w)
		}
	}
}

func TestParseOnuVersionKeepsFullNamesAndModels(t *testing.T) {
	v := parseOnuVersion(fixtureOnuVersion)
	if len(v) != 4 {
		t.Fatalf("len=%d %+v", len(v), v)
	}
	if g := v[key(1, 1)]; g.Name != "1396-BUDI SANTOSO" || g.Model != "MTKc 245H" || g.MAC != "28:23:F5:74:40:80" {
		t.Errorf("1/1: %+v", g)
	}
	if g := v[key(1, 2)]; g.Name != "1773-SITI" || g.Model != "" {
		t.Errorf("ONU tanpa vendor tidak boleh diberi model karangan: %+v", g)
	}
	if g := v[key(3, 1)]; g.Name != "1774-PPPoE Cust 17060001774" || g.Model != "HSGQ 130W" {
		t.Errorf("3/1: %+v", g)
	}
	if g := v[key(2, 17)]; g.Name != "ONU02/17" || g.Model != "CDTC 15CR" {
		t.Errorf("2/17: %+v", g)
	}
}

func TestParseOpticalDiagHandlesMojibakeAndNoReading(t *testing.T) {
	d := parseOpticalDiag(fixtureDiag)
	if len(d) != 3 {
		t.Fatalf("len=%d %+v", len(d), d)
	}
	a := d[key(1, 1)]
	if a.Name != "1396-BUDI SANTOSO" || a.RxDbm == nil || *a.RxDbm != -15.9688 || a.TxDbm == nil || *a.TxDbm != 1.9645 || a.TempC == nil || *a.TempC != 49 {
		t.Errorf("1/1: %+v", a)
	}
	if b := d[key(1, 19)]; b.RxDbm == nil || *b.RxDbm != -29.2082 {
		t.Errorf("tanda derajat normal: %+v", b)
	}
	if c := d[key(2, 17)]; c.RxDbm != nil || c.TxDbm == nil {
		t.Errorf("'-inf' berarti tidak terbaca (nil), bukan angka: %+v", c)
	}
}

func TestParsePonInfo(t *testing.T) {
	p := parsePonInfo(fixturePonInfo)
	if len(p) != 3 {
		t.Fatalf("len=%d %+v", len(p), p)
	}
	if p[0] != (cliPon{Index: 1, Up: true, Online: 20, Total: 23}) || p[2] != (cliPon{Index: 6, Up: false}) {
		t.Errorf("%+v", p)
	}
}

func TestParsersIgnoreGarbageAndEmpty(t *testing.T) {
	junk := "vty% Command incomplete.\n\nOLT-X(config)#\n<html>login</html>\n"
	if len(parseOnuInfo(junk)) != 0 || len(parseOnuVersion(junk)) != 0 || len(parseOpticalDiag(junk)) != 0 || len(parsePonInfo(junk)) != 0 {
		t.Error("keluaran sampah tidak boleh menghasilkan baris")
	}
	if len(parseOnuInfo("")) != 0 {
		t.Error("kosong tidak menghasilkan baris")
	}
}

// Keluaran nyata HSGQ-XE08 (2 Des 2026) dari "show alarm-history keyword
// deregister" lalu "keyword dying"; nomor history diberi ulang per keyword,
// jadi nomor dying gasp (959) bukan urutan relatif terhadap deregister (957).
const fixtureAlarmDeregister = `
 vty alarm history :
 history id      information     
 1022            [2026/12/02 16:01:34]  Info: ONU 2/3 90:88:a9:02:f8:40 Onu deregister, Reason:Laser out 
 1021            [2026/12/02 15:49:46]  Info: ONU 1/1 28:23:f5:74:40:80 Onu deregister, Reason:Laser out 
 1013            [2026/12/02 15:49:46]  Info: ONU 2/13 90:88:a9:05:5f:18 Onu deregister, Reason:Laser out 
 959             [2026/12/02 15:41:22]  Info: ONU 5/11 d0:5f:af:d3:c6:a5 Onu deregister, Reason:Laser out 
 957             [2026/12/02 14:55:48]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 Onu deregister, Reason:Laser out 
 913             [2026/12/02 14:45:04]  Info: ONU 5/11 d0:5f:af:d3:c6:a5 Onu deregister, Reason:Laser out 
 891             [2026/12/02 14:45:02]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 Onu deregister, Reason:Laser out 
 889             [2026/12/02 14:15:12]  Info: ONU 5/7 90:88:a9:04:0f:38 Onu deregister, Reason:Laser out 
 888             [2026/12/02 14:13:28]  Info: ONU 5/15 c4:cd:50:0e:a6:8c Onu deregister, Reason:Laser out 
 840             [2026/12/01 17:46:56]  Info: ONU 5/15 c4:cd:50:0e:a6:8c Onu deregister, Reason:Laser out 
 801             [2026/12/01 07:42:00]  Info: ONU 3/1 98:c7:a4:5b:8e:38 Onu deregister, Reason:Laser out 
`

const fixtureAlarmDying = `
 vty alarm history :
 history id      information     
 1003            [2026/12/02 15:49:45]  Info: ONU 1/1 28:23:f5:74:40:80 ONU dying gasp 
 961             [2026/12/02 15:41:21]  Info: ONU 5/11 d0:5f:af:d3:c6:a5 ONU dying gasp 
 959             [2026/12/02 14:55:47]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 ONU dying gasp 
 838             [2026/12/01 17:46:55]  Info: ONU 5/15 c4:cd:50:0e:a6:8c ONU dying gasp 
`

func TestParseDownCausesPairsDyingGaspWithDeregisterByMacAndTime(t *testing.T) {
	downs := parseDownCauses(fixtureAlarmDeregister + fixtureAlarmDying)
	for _, tc := range []struct {
		pon, onu int
		want     string
		why      string
	}{
		{2, 16, "dying_gasp", "dying gasp 1 dtk sebelum deregister terakhir"},
		{5, 11, "dying_gasp", "deregister terakhir (15:41:22), bukan yang 14:45"},
		{1, 1, "dying_gasp", "pemadaman massal 15:49"},
		{5, 7, "laser_out", "Laser out tanpa dying gasp"},
		{5, 15, "laser_out", "dying gasp 1 Des milik putus lama, bukan putus 2 Des"},
		{2, 13, "laser_out", "satu-satunya ONU tanpa dying gasp di pemadaman 15:49"},
	} {
		if got := downs[key(tc.pon, tc.onu)].Cause; got != tc.want {
			t.Errorf("ONU %d/%d: %q, mau %q (%s)", tc.pon, tc.onu, got, tc.want, tc.why)
		}
	}
	if d := downs[key(5, 11)]; d.MAC != "D0:5F:AF:D3:C6:A5" || d.At.Format(oltTimeLayout) != "2026/12/02 15:41:22" {
		t.Errorf("5/11 harus deregister terakhir dengan MAC besar: %+v", d)
	}
	if got := parseDownCauses(" 5  [2026/12/02 10:00:00]  Info: ONU 1/9 aa:bb:cc:dd:ee:ff Onu deregister, Reason:Mpcp timeout ")[key(1, 9)].Cause; got != "" {
		t.Errorf("alasan yang belum pernah terlihat tidak boleh ditebak, got %q", got)
	}
}

func TestDownCauseForOnlyNamesTheCurrentOutage(t *testing.T) {
	downs := parseDownCauses(fixtureAlarmDeregister + fixtureAlarmDying)
	rows := parseOnuInfo(`
 2/16    98:c7:a4:5b:c3:c0 Offline   TRUE  TRUE  2026/12/02 14:50:27      1716-ATIK MA NO-DESCRIPTI
 5/7     90:88:a9:04:0f:38 Offline   TRUE  TRUE  2026/12/01 19:11:12      1561-MAS PEN NO-DESCRIPTI
 1/1     28:23:f5:74:40:80 Online    TRUE  TRUE  2026/12/02 15:55:37      1396-BUDI SA NO-DESCRIPTI
 3/1     98:c7:a4:5b:8e:38 Initial   TRUE  FALSE  -                        1774-PPPoE C NO-DESCRIPTI
 2/3     11:22:33:44:55:66 Offline   TRUE  TRUE  2026/12/01 08:00:00      ONU02/03     NO-DESCRIPTI
 5/15    c4:cd:50:0e:a6:8c Offline   TRUE  TRUE  2026/12/02 14:20:00      1845-MULYONO NO-DESCRIPTI
`)
	want := map[[2]int]string{
		key(2, 16): "dying_gasp", // deregister 14:55:48 sesudah registrasi 14:50:27
		key(5, 7):  "laser_out",
		key(1, 1):  "",           // online: alasan lama tidak berlaku
		key(3, 1):  "",           // Initial ("-"): belum pernah terdaftar
		key(2, 3):  "",           // slot dipakai ONU lain (MAC beda)
		key(5, 15): "",           // deregister 14:13:28 terjadi sebelum registrasi 14:20:00
	}
	if len(rows) != len(want) {
		t.Fatalf("baris onu-info: %+v", rows)
	}
	for _, r := range rows {
		if got := downCauseFor(r, downs); got != want[key(r.Pon, r.Onu)] {
			t.Errorf("ONU %d/%d: %q, mau %q", r.Pon, r.Onu, got, want[key(r.Pon, r.Onu)])
		}
	}
}
