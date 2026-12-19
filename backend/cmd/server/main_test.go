package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"noc-isp/backend/internal/state"
	"time"
)

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	return listener
}

func TestServeFinishesInFlightRequestOnShutdown(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "selesai")
	})}
	listener := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- serve(ctx, srv, listener, 5*time.Second) }()

	body := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		body <- string(data)
	}()

	<-started
	cancel() // minta berhenti saat permintaan masih berjalan

	select {
	case err := <-done:
		t.Fatalf("serve selesai sebelum permintaan berjalan tuntas (err = %v)", err)
	case <-time.After(150 * time.Millisecond):
	}

	close(release)
	if got := <-body; got != "selesai" {
		t.Errorf("respons = %q, want %q", got, "selesai")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve error = %v, want nil", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve tidak kembali setelah permintaan selesai")
	}
}

func TestServeGivesUpWhenGraceExpires(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	})}
	defer srv.Close()
	defer close(release)
	listener := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- serve(ctx, srv, listener, 50*time.Millisecond) }()
	go func() {
		if resp, err := http.Get("http://" + listener.Addr().String()); err == nil {
			resp.Body.Close()
		}
	}()

	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("serve error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve tidak menyerah setelah masa tunggu habis")
	}
}

func TestServeReturnsListenerFailure(t *testing.T) {
	listener := listenLocal(t)
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	err := serve(context.Background(), &http.Server{}, listener, time.Second)
	if err == nil {
		t.Fatal("serve error = nil, want error for closed listener")
	}
}

// Database yang belum menyala tidak boleh menghalangi backend naik: pool
// dibuat tanpa langsung terhubung, dan kegagalan baru terasa saat query.
func TestOpenArchivePoolDoesNotConnectUntilNeeded(t *testing.T) {
	started := time.Now()
	pool, err := openArchivePool(context.Background(), "postgres://noc:rahasia-sekali@127.0.0.1:1/noc?connect_timeout=1")
	if err != nil {
		t.Fatalf("openArchivePool = %v; database mati tidak boleh menggagalkan startup", err)
	}
	defer pool.Close()
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("membuka pool memakan %s; seharusnya tidak menunggu koneksi", elapsed)
	}
	if got := pool.Config().MaxConns; got != archiveMaxConns {
		t.Errorf("MaxConns = %d, want %d", got, archiveMaxConns)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err == nil {
		t.Error("Ping ke database mati seharusnya gagal")
	}
}

func TestOpenArchivePoolErrorDoesNotLeakThePassword(t *testing.T) {
	_, err := openArchivePool(context.Background(), "postgres://noc:rahasia-sekali@local host:abc/noc")
	if err == nil {
		t.Fatal("URL yang rusak seharusnya ditolak")
	}
	if strings.Contains(err.Error(), "rahasia-sekali") {
		t.Errorf("error membocorkan kata sandi: %v", err)
	}
}

// Batas baca server: header 5 detik, permintaan utuh (body slow-drip
// jalur langsung) 30 detik, idle 60 detik; tanpa WriteTimeout agar
// handler lama/respons tidak dipotong batas baca.
func TestNewHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer("127.0.0.1:0", http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	if srv.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("ReadHeaderTimeout = %s, want 5s", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 30*time.Second {
		t.Errorf("ReadTimeout = %s, want 30s", srv.ReadTimeout)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Errorf("IdleTimeout = %s, want 60s", srv.IdleTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %s, want 0 (tidak dipasang)", srv.WriteTimeout)
	}
}

// Slow-drip body nyata dipotong ReadTimeout (dipendekkan di tes):
// handler membaca body, klien mengirim 1 dari 10 byte lalu diam;
// koneksi harus berakhir jauh sebelum batas diam klien.
func TestHTTPServerReadTimeoutCutsSlowDripBody(t *testing.T) {
	srv := newHTTPServer("127.0.0.1:0", http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadAll(r.Body); err != nil {
				http.Error(w, "baca gagal", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, "utuh")
		}), slog.New(slog.DiscardHandler))
	srv.ReadTimeout = 150 * time.Millisecond
	listener := listenLocal(t)
	defer srv.Close()
	go func() { _ = srv.Serve(listener) }()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	started := time.Now()
	_, err = io.WriteString(conn,
		"POST /api/notes HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\nx")
	if err != nil {
		t.Fatalf("tulis permintaan: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	data, _ := io.ReadAll(conn)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("slow-drip baru berakhir sesudah %s, want dipotong ReadTimeout", elapsed)
	}
	if strings.Contains(string(data), "utuh") {
		t.Errorf("body tidak utuh dijawab sukses: %q", data)
	}
}

func TestNetflowResolverPrivateSourceSingleRouter(t *testing.T) {
	one := func() []state.Router {
		return []state.Router{{ID: "r1", Host: "103.167.70.136", Active: true}}
	}
	resolve := netflowResolver(nil, one)
	// NAT Docker, WireGuard, CGNAT, loopback: dipetakan ke satu-satunya router.
	for _, ip := range []string{"172.17.0.1", "172.31.250.2", "100.90.25.113", "127.0.0.1", "192.168.1.1", "10.0.15.1"} {
		if id, ok := resolve(netip.MustParseAddr(ip)); !ok || id != "r1" {
			t.Errorf("sumber privat %s = %q,%v want r1,true", ip, id, ok)
		}
	}
	// Host terdaftar persis tetap diterima; IP publik asing ditolak.
	if id, ok := resolve(netip.MustParseAddr("103.167.70.136")); !ok || id != "r1" {
		t.Errorf("host terdaftar = %q,%v want r1,true", id, ok)
	}
	if _, ok := resolve(netip.MustParseAddr("8.8.8.8")); ok {
		t.Error("IP publik tak dikenal harus ditolak")
	}
}

func TestNetflowResolverPrivateSourceAmbiguousOrMapped(t *testing.T) {
	two := func() []state.Router {
		return []state.Router{{ID: "r1", Host: "10.0.0.1"}, {ID: "r2", Host: "10.0.0.2"}}
	}
	if _, ok := netflowResolver(nil, two)(netip.MustParseAddr("172.17.0.1")); ok {
		t.Error("sumber privat dengan dua router harus ditolak (ambigu)")
	}
	// Source-map menang walau banyak router / IP publik.
	mapped := netflowResolver(
		map[netip.Addr]string{netip.MustParseAddr("8.8.4.4"): "r2"}, two)
	if id, ok := mapped(netip.MustParseAddr("8.8.4.4")); !ok || id != "r2" {
		t.Errorf("source-map = %q,%v want r2,true", id, ok)
	}
	if _, ok := netflowResolver(nil, func() []state.Router { return nil })(
		netip.MustParseAddr("172.17.0.1")); ok {
		t.Error("tanpa router terdaftar sumber privat harus ditolak")
	}
}
