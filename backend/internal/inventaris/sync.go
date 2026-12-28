package inventaris

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// SyncResult adalah hasil satu putaran sinkron IPAM (log/tes).
type SyncResult struct {
	Skipped  bool
	Routers  int
	Pools    int
	Used     int
	Sessions int
}

type mtPool struct {
	Name     string `json:"name"`
	Ranges   string `json:"ranges"`
	NextPool string `json:"next-pool"`
}
type mtUsed struct {
	Pool    string `json:"pool"`
	Address string `json:"address"`
	Owner   string `json:"owner"`
	Info    string `json:"info"`
}
type mtSession struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	Address string `json:"address"`
	Uptime  string `json:"uptime"`
}
type mtProfile struct {
	Name   string `json:"name"`
	Local  string `json:"local-address"`
	Remote string `json:"remote-address"`
}

// SyncOnce membaca pool/alamat/sesi/profile dari tiap router aktif
// (baca-saja) dan menyimpannya sebagai keadaan IPAM terakhir +
// snapshot utilisasi. Satu penulis per database (advisory lock).
func (s *Store) SyncOnce(ctx context.Context) (SyncResult, error) {
	if err := s.EnsureSchema(ctx); err != nil {
		return SyncResult{}, err
	}
	if s.router == nil {
		return SyncResult{Skipped: true}, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	defer tx.Rollback(ctx)
	var locked bool
	if err := tx.QueryRow(ctx,
		`SELECT pg_try_advisory_xact_lock(hashtext('inventaris_ipam_sync'))`).Scan(&locked); err != nil {
		return SyncResult{}, err
	}
	if !locked {
		return SyncResult{Skipped: true}, nil
	}
	rows, err := tx.Query(ctx,
		`SELECT id::text FROM routers WHERE status='aktif' ORDER BY created_at`)
	if err != nil {
		return SyncResult{}, err
	}
	var routerIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return SyncResult{}, err
		}
		routerIDs = append(routerIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return SyncResult{}, err
	}

	now := s.now().UTC()
	res := SyncResult{Routers: len(routerIDs)}
	for _, rid := range routerIDs {
		pools, used, sessions, profiles, err := s.readRouter(ctx, rid)
		if err != nil {
			// Satu router gagal tidak menggagalkan yang lain; keadaan
			// lama router itu tetap tampil dengan jam sinkron lamanya.
			s.logger.Warn("sinkron IPAM router gagal", "router", rid, "error", err)
			continue
		}
		usedByPool := map[string]int{}
		for _, u := range used {
			usedByPool[u.Pool]++
		}
		gatewayByPool := map[string]string{}
		profilesByPool := map[string][]string{}
		for _, p := range profiles {
			if p.Remote == "" {
				continue
			}
			profilesByPool[p.Remote] = append(profilesByPool[p.Remote], p.Name)
			if p.Local != "" {
				gatewayByPool[p.Remote] = p.Local
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ipam_pools WHERE router_id=$1::uuid`, rid); err != nil {
			return SyncResult{}, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ipam_used_addresses WHERE router_id=$1::uuid`, rid); err != nil {
			return SyncResult{}, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ipam_sessions WHERE router_id=$1::uuid`, rid); err != nil {
			return SyncResult{}, err
		}
		bucket := now.Truncate(5 * time.Minute)
		for _, p := range pools {
			total, _, perr := parseRanges(p.Ranges)
			if perr != nil {
				total = 0
			}
			profs := profilesByPool[p.Name]
			sort.Strings(profs)
			if _, err := tx.Exec(ctx, `
				INSERT INTO ipam_pools (router_id,name,ranges,total,used,next_pool,gateway,profiles,updated_at)
				VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9)`,
				rid, p.Name, p.Ranges, total, usedByPool[p.Name], p.NextPool,
				gatewayByPool[p.Name], strings.Join(profs, ", "), now); err != nil {
				return SyncResult{}, err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO ipam_pool_snapshots (router_id,pool,captured_at,used,total)
				VALUES ($1::uuid,$2,$3,$4,$5)
				ON CONFLICT (router_id,pool,captured_at) DO UPDATE
				SET used=EXCLUDED.used, total=EXCLUDED.total`,
				rid, p.Name, bucket, usedByPool[p.Name], total); err != nil {
				return SyncResult{}, err
			}
			res.Pools++
		}
		for _, u := range used {
			if u.Address == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO ipam_used_addresses (router_id,pool,address,owner,info,updated_at)
				VALUES ($1::uuid,$2,$3::inet,$4,$5,$6)
				ON CONFLICT (router_id,pool,address) DO UPDATE
				SET owner=EXCLUDED.owner, info=EXCLUDED.info, updated_at=EXCLUDED.updated_at`,
				rid, u.Pool, u.Address, u.Owner, u.Info, now); err != nil {
				return SyncResult{}, err
			}
			res.Used++
		}
		for _, ses := range sessions {
			var addr any
			if ses.Address != "" {
				addr = ses.Address
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO ipam_sessions (router_id,username,address,service,uptime,seen_at)
				VALUES ($1::uuid,$2,$3::inet,$4,$5,$6)
				ON CONFLICT (router_id,username) DO UPDATE
				SET address=EXCLUDED.address, service=EXCLUDED.service,
				    uptime=EXCLUDED.uptime, seen_at=EXCLUDED.seen_at`,
				rid, ses.Name, addr, ses.Service, ses.Uptime, now); err != nil {
				return SyncResult{}, err
			}
			res.Sessions++
		}
	}
	// Inventaris CPE disalin dari pembacaan OLT existing.
	if _, err := tx.Exec(ctx, `
		INSERT INTO cpe_inventory (onu_id,customer_id,customer_name,pon_index,onu_index,
			serial_number,model,status,rx_power,updated_at)
		SELECT o.id, o.customer_id, COALESCE(c.name,''), o.pon_index, o.onu_index,
			COALESCE(o.serial_number,''), COALESCE(o.model,''), o.status, o.rx_power, $1
		FROM olt_onus o LEFT JOIN customers c ON c.id=o.customer_id
		ON CONFLICT (onu_id) DO UPDATE SET customer_id=EXCLUDED.customer_id,
			customer_name=EXCLUDED.customer_name, pon_index=EXCLUDED.pon_index,
			onu_index=EXCLUDED.onu_index, serial_number=EXCLUDED.serial_number,
			model=EXCLUDED.model, status=EXCLUDED.status,
			rx_power=EXCLUDED.rx_power, updated_at=EXCLUDED.updated_at`, now); err != nil {
		return SyncResult{}, fmt.Errorf("salin inventaris CPE: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM ipam_pool_snapshots WHERE captured_at < $1::timestamptz - interval '90 days'`, now); err != nil {
		return SyncResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SyncResult{}, err
	}
	return res, nil
}

func (s *Store) readRouter(ctx context.Context, rid string) ([]mtPool, []mtUsed, []mtSession, []mtProfile, error) {
	read := func(path, proplist string, out any) error {
		q := url.Values{}
		if proplist != "" {
			q.Set(".proplist", proplist)
		}
		body, err := s.router.Read(ctx, rid, path, q)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("jawaban %s tidak valid: %w", path, err)
		}
		return nil
	}
	var pools []mtPool
	var used []mtUsed
	var sessions []mtSession
	var profiles []mtProfile
	if err := read("/rest/ip/pool", "name,ranges,next-pool", &pools); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := read("/rest/ip/pool/used", "pool,address,owner,info", &used); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := read("/rest/ppp/active", "name,service,address,uptime", &sessions); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := read("/rest/ppp/profile", "name,local-address,remote-address", &profiles); err != nil {
		return nil, nil, nil, nil, err
	}
	return pools, used, sessions, profiles, nil
}

// SecretCount menghitung secret PPPoE lokal (nama saja yang diminta,
// kata sandi tidak pernah dibaca). 0 = autentikasi RADIUS.
func (s *Store) SecretCount(ctx context.Context) (int, error) {
	if s.router == nil {
		return 0, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM routers WHERE status='aktif'`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var rid string
		if err := rows.Scan(&rid); err != nil {
			return 0, err
		}
		body, err := s.router.Read(ctx, rid, "/rest/ppp/secret",
			url.Values{".proplist": {"name"}})
		if err != nil {
			return 0, err
		}
		var secrets []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(body, &secrets); err != nil {
			return 0, err
		}
		total += len(secrets)
	}
	return total, rows.Err()
}

// Run menjalankan sinkron berkala sampai ctx selesai.
func (s *Store) Run(ctx context.Context) {
	for {
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		res, err := s.SyncOnce(cctx)
		cancel()
		switch {
		case err != nil && ctx.Err() == nil:
			s.logger.Warn("sinkron IPAM gagal, coba lagi 5 menit", "error", err)
		case res.Skipped:
			s.logger.Debug("sinkron IPAM dilewati: penulis lain aktif")
		default:
			s.logger.Info("sinkron IPAM tersimpan", "pool", res.Pools,
				"terpakai", res.Used, "sesi", res.Sessions)
		}
		t := time.NewTimer(SyncEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
