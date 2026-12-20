package netflow

import "testing"

func TestAppForFlowRemotePort(t *testing.T) {
	cases := []struct {
		proto, dir string
		src, dst   int
		want       string
	}{
		{"TCP", "down", 443, 51000, "HTTPS"},
		{"TCP", "up", 51000, 443, "HTTPS"},
		{"UDP", "down", 53, 51000, "DNS"},
		{"TCP", "up", 51000, 5222, "WhatsApp"},
		{"ICMP", "down", 0, 0, "ICMP"},
		{"TCP", "up", 51000, 9999, "Lainnya"},
	}
	for _, c := range cases {
		if got := AppForFlow(c.proto, c.dir, c.src, c.dst); got != c.want {
			t.Errorf("AppForFlow(%s,%s,%d,%d)=%s want %s", c.proto, c.dir, c.src, c.dst, got, c.want)
		}
	}
}
