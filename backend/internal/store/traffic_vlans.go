package store

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
)

// Batch 14 collector VLAN: ticker 2 detik persis
// startVlanBackgroundCollector legacy (tick dilewati bila tick
// sebelumnya belum selesai, error ditelan, tidak menahan proses).
// Hanya jalan bila pemanggil (main.go) melihat
// GO_TRAFFIC_VLANS=="1" di backend DAN pool ada; flag sama di app
// mematikan collector Next + mem-proxy endpoint, jadi tepat satu
// penulis tick. Rollback = kosongkan flag + restart app+backend.
// Tick memanggil mesin yang sama (range live): seed/persist/
// estimasi persis legacy, termasuk menulis estimasi saat router
// mati dan no-op tulis saat demo.

const TrafficVlansCollectorInterval = 2 * time.Second

// StartTrafficVlansCollector menjalankan ticker sampai ctx selesai.
// flag bukan literal "1" = tidak jalan, return false.
func StartTrafficVlansCollector(ctx context.Context, s *PetaReadStore, flag string, logger *slog.Logger) bool {
	if flag != "1" || s == nil {
		return false
	}
	go runTrafficVlansCollector(ctx, TrafficVlansCollectorInterval,
		func(tickCtx context.Context) error {
			_, err := s.TrafficVlans(tickCtx, "live")
			return err
		}, logger)
	return true
}

func runTrafficVlansCollector(ctx context.Context, interval time.Duration,
	tick func(context.Context) error, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var running atomic.Bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !running.CompareAndSwap(false, true) {
				continue // tick sebelumnya belum selesai: lewati
			}
			go func() {
				defer running.Store(false)
				tickCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				defer cancel()
				if err := tick(tickCtx); err != nil && logger != nil {
					logger.Warn("collector traffic-vlans gagal",
						"errorClass", errorClass(err))
				}
			}()
		}
	}
}

// errorClass hanya kelas error ke log, tanpa pesan (detail DB).
func errorClass(err error) string { return fmt.Sprintf("%T", err) }
