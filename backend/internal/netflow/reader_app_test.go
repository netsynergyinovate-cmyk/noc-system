package netflow

import (
	"context"
	"testing"
	"time"
)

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

func TestCachedDetachedFillsCacheAfterCallerTimeout(t *testing.T) {
	r := NewReader(nil)
	calls := 0
	fn := func(ctx context.Context) (int, error) {
		calls++
		time.Sleep(50 * time.Millisecond)
		return 42, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := cached(r, ctx, "k", fn); err == nil {
		t.Fatal("caller timeout harus error")
	}
	// Query latar tetap jalan dan mengisi cache walau caller timeout.
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := cached(r, context.Background(), "k", fn)
		if err == nil && got == 42 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cache tidak terisi: got=%d err=%v calls=%d", got, err, calls)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls != 1 {
		t.Fatalf("singleflight: calls=%d want 1", calls)
	}
}
