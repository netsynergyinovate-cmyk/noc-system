package lite

import (
	"strings"
	"testing"
	"time"
)

func TestParseGenieDeviceSandiScope(t *testing.T) {
	leaf := func(v any) map[string]any { return map[string]any{"_value": v} }
	dev := map[string]any{
		"_lastInform": time.Date(2026, 12, 24, 7, 3, 0, 0, time.UTC),
		"InternetGatewayDevice": map[string]any{
			"DeviceInfo": map[string]any{
				"SerialNumber": leaf("ABC123456789"),
				"Manufacturer": leaf("ZTE"), "ProductClass": leaf("F609"),
			},
			"LANDevice": map[string]any{"1": map[string]any{
				"WLANConfiguration": map[string]any{"1": map[string]any{
					"SSID": leaf("NETSI-RUMAH"), "Enable": leaf(true),
					"Channel": leaf("6"), "TotalAssociations": leaf(float64(3)),
					"KeyPassphrase": leaf("rahasia-uji"),
				}},
				"Hosts": map[string]any{"Host": map[string]any{
					"1": map[string]any{
						"HostName": leaf("iPhone-Budi"), "IPAddress": leaf("192.168.1.5"),
						"Active": leaf(true), "InterfaceType": leaf("802.11"),
					},
					"2": map[string]any{
						"HostName": leaf("LAPTOP-ANI"), "IPAddress": leaf("192.168.1.6"),
						"Active": leaf(false), "InterfaceType": leaf("Ethernet"),
					},
				}},
			}},
		},
	}
	resp := &GenieCustomerResponse{Wlans: []WlanInfo{}, Hosts: []HostInfo{}}
	parseGenieDevice(dev, false, resp)
	if len(resp.Wlans) != 1 || resp.Wlans[0].SSID != "NETSI-RUMAH" || !resp.Wlans[0].HasPassphrase {
		t.Fatalf("wlan salah: %+v", resp.Wlans)
	}
	if resp.Wlans[0].Passphrase != "" {
		t.Fatal("sandi keluar tanpa scope operator")
	}
	if resp.HostCount != 2 || resp.Hosts[0].No != 1 || resp.Hosts[0].Emoji != "📱" || !resp.Hosts[0].WiFi {
		t.Fatalf("hosts salah: %+v", resp.Hosts)
	}
	if strings.Contains(resp.SerialTail, "ABC12345") {
		t.Fatalf("serial utuh bocor: %s", resp.SerialTail)
	}
	resp2 := &GenieCustomerResponse{Wlans: []WlanInfo{}, Hosts: []HostInfo{}}
	parseGenieDevice(dev, true, resp2)
	if resp2.Wlans[0].Passphrase != "rahasia-uji" {
		t.Fatal("sandi tidak keluar dengan scope operator")
	}
}

func TestHostEmoji(t *testing.T) {
	cases := map[string]string{
		"Redmi-Note": "📱", "DESKTOP-XYZ": "💻", "SmartTV": "📺",
		"CCTV-DEPAN": "📷", "unknown": "📶",
	}
	for name, want := range cases {
		if got := hostEmoji(name); got != want {
			t.Errorf("%s: %s != %s", name, got, want)
		}
	}
}
