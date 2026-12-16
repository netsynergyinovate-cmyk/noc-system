package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 7 customers mutasi 8 endpoint Jalur A, flag Next
// GO_CUSTOMERS_WRITE (bawaan mati, independen GO_CUSTOMERS_READ).
// Paritas legacy (Q1-Q8 rencana): 6 sesi-saja termasuk sync massal
// + pullFresh login RunsNet (izin longgar, blocker flag), bot-access
// cpe:manage, capture system:manage. Audit legacy persis manual di
// store, tanpa WithAudit tambahan (dobel = beda hitungan): lokasi
// update/clear fail-open, bot_phone_removed tidak fail-open (gagal
// audit = error walau nomor sudah terhapus), capture tepat 1
// percobaan audit sebelum cek pelanggan/torch lalu torch existing
// menulis audit keduanya, sync nol audit. Non-atomik berurutan
// persis legacy. Error DB naik ke handler -> generik se-bentuk,
// pesan DB/PII/secret tidak bocor ke respons/log.
type CustomersWriteStore struct {
	pool         *pgxpool.Pool
	read         *CustomersReadStore
	deviceSecret string
	runsnetEnv   RunsnetEnvConfig
	// Suntikan tes pullFresh (fake server lokal): klien, jeda retry,
	// timeout per percobaan. Produksi nil/0 = bawaan rfetch legacy.
	pullClient  *http.Client
	pullSleep   func(ctx context.Context, d time.Duration) error
	pullTimeout time.Duration
}

// NewCustomersWriteStore: deviceSecret membuka billing_credentials
// (format sama collector.DecryptCredential), runsnetEnv cadangan
// env RUNSNET_* backend. Fallback kredensial tertanam legacy TIDAK
// disalin (Q2): tanpa config DB/env pullFresh gagal generik.
func NewCustomersWriteStore(pool *pgxpool.Pool, deviceSecret string, runsnetEnv RunsnetEnvConfig) *CustomersWriteStore {
	return &CustomersWriteStore{
		pool:         pool,
		read:         NewCustomersReadStore(pool),
		deviceSecret: deviceSecret,
		runsnetEnv:   runsnetEnv,
	}
}

// CustomerMapDetail dipakai ulang Batch 6 untuk cek pelanggan
// capture persis legacy getCustomerMapDetail (UUID atau PPPoE).
func (s *CustomersWriteStore) CustomerMapDetail(ctx context.Context, id string) (*CustomerDetail, error) {
	return s.read.CustomerMapDetail(ctx, id)
}

// SyncBillingNames dipakai ulang Batch 6 apa adanya (inti
// pullFresh:false, urutan/tiebreak sama).
func (s *CustomersWriteStore) SyncBillingNames(ctx context.Context, now time.Time) (*SyncNamesResult, error) {
	return s.read.SyncBillingNames(ctx, now)
}

// --- PATCH {id} + POST/PUT/PATCH {id}/location ---

type UpdatedCustomerLocation struct {
	ID            string
	Name          string
	PPPoEUsername string
	Latitude      float64
	Longitude     float64
	LastUpdatedAt time.Time
}

// ErrLocationUpdateNoRows: baris hilang antara select dan update
// legacy throw pesan domain (500), bukan error DB generik.
var ErrLocationUpdateNoRows = errors.New("update koordinat pelanggan 0 baris")

type resolvedCustomer struct {
	id, name, pppoe string
	prevLat         *float64
	prevLng         *float64
}

// resolveCustomerForLocation meniru condition legacy: id regex UUID
// longgar cocok customers.id ATAU pppoe_username persis, selain itu
// PPPoE persis case-sensitive, tanpa trim. Ambigu (PPPoE seseorang =
// UUID orang lain) legacy limit 1 tanpa order; tiebreak sadar Q6:
// cocok-UUID dulu, lalu id.
func (s *CustomersWriteStore) resolveCustomerForLocation(ctx context.Context, rawID string) (*resolvedCustomer, error) {
	var c resolvedCustomer
	var err error
	if looseUUIDRe.MatchString(rawID) {
		err = s.pool.QueryRow(ctx, `
			SELECT id::text, name, pppoe_username,
				latitude::float8, longitude::float8
			FROM customers
			WHERE id = $1::uuid OR pppoe_username = $2
			ORDER BY (id = $1::uuid) DESC, id ASC
			LIMIT 1`, rawID, rawID).Scan(
			&c.id, &c.name, &c.pppoe, &c.prevLat, &c.prevLng)
	} else {
		err = s.pool.QueryRow(ctx, `
			SELECT id::text, name, pppoe_username,
				latitude::float8, longitude::float8
			FROM customers
			WHERE pppoe_username = $1
			LIMIT 1`, rawID).Scan(
			&c.id, &c.name, &c.pppoe, &c.prevLat, &c.prevLng)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateCustomerLocation: select -> update RETURNING -> audit
// fail-open, tanpa transaksi persis legacy. Kolom numeric(9,6)
// membulatkan input >6 desimal di DB, respons nilai bulat; audit
// newCoordinates nilai input mentah. nil,nil = tidak ketemu.
func (s *CustomersWriteStore) UpdateCustomerLocation(ctx context.Context, rawID string, latitude, longitude float64, actorID string, now time.Time) (*UpdatedCustomerLocation, error) {
	prev, err := s.resolveCustomerForLocation(ctx, rawID)
	if err != nil || prev == nil {
		return nil, err
	}
	var out UpdatedCustomerLocation
	err = s.pool.QueryRow(ctx, `
		UPDATE customers
		SET latitude = $2, longitude = $3, last_updated_at = $4
		WHERE id = $1::uuid
		RETURNING id::text, name, pppoe_username,
			latitude::float8, longitude::float8, last_updated_at`,
		prev.id, latitude, longitude, now).Scan(
		&out.ID, &out.Name, &out.PPPoEUsername,
		&out.Latitude, &out.Longitude, &out.LastUpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrLocationUpdateNoRows
	}
	if err != nil {
		return nil, err
	}
	// Audit fail-open persis legacy; detail PII hanya di DB.
	detail, _ := json.Marshal(struct {
		CustomerName    string      `json:"customerName"`
		PPPoEUsername   string      `json:"pppoeUsername"`
		PrevCoordinates [2]*float64 `json:"prevCoordinates"`
		NewCoordinates  [2]float64  `json:"newCoordinates"`
	}{prev.name, prev.pppoe,
		[2]*float64{prev.prevLat, prev.prevLng},
		[2]float64{latitude, longitude}})
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'update_customer_location', $2, $3::jsonb)`,
		actorID, "customer:"+rawID, detail)
	return &out, nil
}

// --- DELETE {id}/location ---

type ClearedCustomerLocation struct {
	ID   string
	Name string
}

// ClearCustomerLocation: koordinat -> NULL, hasil update tidak
// dicek legacy (baris hilang di tengah tetap sukses, sudah NULL
// tetap update+audit). Audit fail-open tanpa koordinat lama.
// nil,nil = tidak ketemu.
func (s *CustomersWriteStore) ClearCustomerLocation(ctx context.Context, rawID, actorID string, now time.Time) (*ClearedCustomerLocation, error) {
	prev, err := s.resolveCustomerForLocation(ctx, rawID)
	if err != nil || prev == nil {
		return nil, err
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE customers
		SET latitude = NULL, longitude = NULL, last_updated_at = $2
		WHERE id = $1::uuid`, prev.id, now); err != nil {
		return nil, err
	}
	detail, _ := json.Marshal(struct {
		CustomerName string `json:"customerName"`
	}{prev.name})
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'clear_customer_location', $2, $3::jsonb)`,
		actorID, "customer:"+rawID, detail)
	return &ClearedCustomerLocation{ID: prev.id, Name: prev.name}, nil
}

// --- DELETE {id}/bot-access?phone= ---

// RemoveBotPhone meniru removeBotPhoneAny tanpa transaksi:
// delete RETURNING -> promosi anggota tertua bila primary habis ->
// audit TIDAK fail-open (gagal audit/promosi = error walau delete
// sudah terjadi, retry 404). false,nil = nomor tidak terdaftar
// (pelanggan tak ada tak terbedakan). Tiebreak promosi legacy
// created_at saja; PK bot_phones adalah phone (bukan id), jadi
// tiebreak deterministik created_at, phone (Q6 dicatat).
// bot_sessions tidak disentuh.
func (s *CustomersWriteStore) RemoveBotPhone(ctx context.Context, customerID, phone, actorID string) (bool, error) {
	var deleted string
	err := s.pool.QueryRow(ctx, `
		DELETE FROM bot_phones
		WHERE customer_id = $1::uuid AND phone = $2
		RETURNING phone`, customerID, phone).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE bot_phones SET role = 'primary'
		WHERE phone = (
			SELECT phone FROM bot_phones
			WHERE customer_id = $1::uuid
			ORDER BY created_at ASC, phone ASC
			LIMIT 1)
		AND NOT EXISTS (
			SELECT 1 FROM bot_phones
			WHERE customer_id = $1::uuid AND role = 'primary')`,
		customerID); err != nil {
		return false, err
	}
	detail, _ := json.Marshal(struct {
		Phone string `json:"phone"`
	}{phone})
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'bot_phone_removed', $2, $3::jsonb)`,
		actorID, customerID, detail); err != nil {
		return false, err
	}
	return true, nil
}

// --- POST {id}/capture (audit pertama) ---

// CaptureAuditAttempt: tepat 1 percobaan insert audit SEBELUM cek
// pelanggan/torch, kegagalan ditelan persis legacy (id non-UUID/
// hilang gagal FK/cast diam-diam). Audit kedua ditulis torch
// existing sesudah capture sukses; jangan tambah audit lain.
func (s *CustomersWriteStore) CaptureAuditAttempt(ctx context.Context, actorID, customerID string, durationSeconds int) {
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO browsing_access_audit (user_id, customer_id, reason)
		VALUES ($1, $2::uuid, $3)`,
		actorID, customerID,
		fmt.Sprintf("Menjalankan inspeksi tangkapan langsung pelanggan selama %d detik", durationSeconds))
}
