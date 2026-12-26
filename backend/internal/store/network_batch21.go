package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 21 CRUD routers + source-ip + bootstrap Jalur A:
// tulis routers (password_enc dari handler, EncryptCredential
// jalur A DEVICE_SECRET), update parsial, delete force satu
// transaksi persis legacy (hitung customers/alerts/
// network_logs, 409 ROUTER_IN_USE tanpa force ditangani
// handler, force hapus log->alert->pelanggan->router,
// cascade/set-null FK ikut). password_enc tidak masuk DTO
// respons/log; hanya RouterExisting21 untuk dekripsi handler.

type Batch21Store struct {
	pool *pgxpool.Pool
	read *NetworkReadStore
}

func NewBatch21Store(pool *pgxpool.Pool, deviceSecret string) *Batch21Store {
	return &Batch21Store{
		pool: pool,
		read: NewNetworkReadStore(pool, deviceSecret),
	}
}

func (s *Batch21Store) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

const routerPublicCols21 = `id::text, name, host, username, protocol,
	status, last_seen_at, created_at`

func scanRouterPublic21(row pgx.Row) (*RouterPublic, error) {
	var r RouterPublic
	err := row.Scan(&r.ID, &r.Name, &r.Host, &r.Username,
		&r.Protocol, &r.Status, &r.LastSeenAt, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// RouterHostOwner21: id pemilik host kanonik persis, ""
// bila tidak ada (cek duplikat legacy sebelum preflight).
func (s *Batch21Store) RouterHostOwner21(ctx context.Context, host string) (string, error) {
	if err := s.checkPool(); err != nil {
		return "", err
	}
	var id string
	err := s.pool.QueryRow(ctx,
		`SELECT id::text FROM routers WHERE host = $1 LIMIT 1`,
		host).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

// CreateRouter21: insert legacy status aktif, lat/long NULL,
// last_seen_at dari handler (now bila validasi jalan, NULL
// bila validateConnection:false). Balapan duplikat host =
// error unik DB mentah (handler 500, bukan 409).
func (s *Batch21Store) CreateRouter21(ctx context.Context, name, host, username, passwordEnc, protocol string, lastSeenAt *time.Time) (*RouterPublic, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	return scanRouterPublic21(s.pool.QueryRow(ctx, `
		INSERT INTO routers (name, host, username, password_enc,
			protocol, status, last_seen_at)
		VALUES ($1,$2,$3,$4,$5,'aktif',$6)
		RETURNING `+routerPublicCols21,
		name, host, username, passwordEnc, protocol, lastSeenAt))
}

type RouterExisting21 struct {
	ID          string
	Name        string
	Host        string
	Username    string
	PasswordEnc string
	Protocol    string
	Status      string
}

func (s *Batch21Store) RouterExisting21(ctx context.Context, id string) (*RouterExisting21, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var e RouterExisting21
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, host, username, password_enc,
			protocol, status
		FROM routers WHERE id = $1::uuid`, id).Scan(
		&e.ID, &e.Name, &e.Host, &e.Username, &e.PasswordEnc,
		&e.Protocol, &e.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// RouterUpdate21: field terkirim saja; pointer nil = tidak
// diganti. Set kosong tidak sampai store dari handler:
// PATCH {}/mode saja/validateConnection:false saja 500
// generik persis legacy drizzle "No values to set".
// Cabang id=id di bawah hanya defensif store-level.
type RouterUpdate21 struct {
	Name        *string
	Host        *string
	Username    *string
	PasswordEnc *string
	Protocol    *string
	Status      *string
	LastSeenAt  *time.Time
}

// UpdateRouter21: 0 baris (balapan hapus) = nil,nil;
// handler menulis {} persis {data:undefined} legacy.
func (s *Batch21Store) UpdateRouter21(ctx context.Context, id string, up RouterUpdate21) (*RouterPublic, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	sets := []string{}
	args := []any{}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if up.Name != nil {
		add("name", *up.Name)
	}
	if up.Host != nil {
		add("host", *up.Host)
	}
	if up.Username != nil {
		add("username", *up.Username)
	}
	if up.PasswordEnc != nil {
		add("password_enc", *up.PasswordEnc)
	}
	if up.Protocol != nil {
		add("protocol", *up.Protocol)
	}
	if up.Status != nil {
		add("status", *up.Status)
	}
	if up.LastSeenAt != nil {
		add("last_seen_at", *up.LastSeenAt)
	}
	if len(sets) == 0 {
		sets = append(sets, "id = id")
	}
	args = append(args, id)
	return scanRouterPublic21(s.pool.QueryRow(ctx, `
		UPDATE routers SET `+strings.Join(sets, ", ")+`
		WHERE id = $`+fmt.Sprint(len(args))+`::uuid
		RETURNING `+routerPublicCols21, args...))
}

type RouterUsage21 struct {
	Pelanggan   int64
	Alert       int64
	LogJaringan int64
}

// DeleteRouter21 satu transaksi persis legacy. Hasil:
// usage hitungan sebelum hapus; inUse = dipakai tanpa
// force (tidak ada yang terhapus, rollback); deleted =
// baris router terhapus. Router tidak ada = deleted
// false (handler 404). Balapan insert anak FK restrict =
// error mentah rollback (handler 500).
func (s *Batch21Store) DeleteRouter21(ctx context.Context, id string, force bool) (RouterUsage21, bool, bool, error) {
	var usage RouterUsage21
	if err := s.checkPool(); err != nil {
		return usage, false, false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return usage, false, false, err
	}
	defer tx.Rollback(ctx)
	count := func(table string) (int64, error) {
		var n int64
		err := tx.QueryRow(ctx,
			`SELECT count(*) FROM `+table+` WHERE router_id = $1::uuid`,
			id).Scan(&n)
		return n, err
	}
	if usage.Pelanggan, err = count("customers"); err != nil {
		return usage, false, false, err
	}
	if usage.Alert, err = count("alerts"); err != nil {
		return usage, false, false, err
	}
	if usage.LogJaringan, err = count("network_logs"); err != nil {
		return usage, false, false, err
	}
	inUse := usage.Pelanggan > 0 || usage.Alert > 0 || usage.LogJaringan > 0
	if inUse && !force {
		return usage, true, false, nil
	}
	if inUse {
		for _, table := range []string{"network_logs", "alerts", "customers"} {
			if _, err := tx.Exec(ctx,
				`DELETE FROM `+table+` WHERE router_id = $1::uuid`, id); err != nil {
				return usage, false, false, err
			}
		}
	}
	var deletedID string
	err = tx.QueryRow(ctx,
		`DELETE FROM routers WHERE id = $1::uuid RETURNING id::text`,
		id).Scan(&deletedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return usage, false, false, nil
	}
	if err != nil {
		return usage, false, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return usage, false, false, err
	}
	return usage, false, true, nil
}
