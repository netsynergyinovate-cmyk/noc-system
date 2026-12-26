package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/collector"
)

// Batch 18 aksi/probe routers + CPE Jalur A: baris router
// untuk ping (gerbang dekripsi) + test (dekripsi server-side),
// lastSeenAt, pelanggan + transaksi task reboot CPE (task +
// audit service satu transaksi, fail-closed persis legacy),
// update final task. Record device_test_results + audit
// service + ActorLabel memakai ulang OltActionsStore Batch 17
// (tipe record digeneralisasi, bawaan "olt").
// password_enc hanya dibaca jalur test/ping server-side,
// tidak masuk DTO respons/log/audit.

type RouterCpeActionsStore struct {
	*OltActionsStore
}

func NewRouterCpeActionsStore(pool *pgxpool.Pool, deviceSecret string) *RouterCpeActionsStore {
	return &RouterCpeActionsStore{OltActionsStore: NewOltActionsStore(pool, deviceSecret)}
}

type RouterPingRow struct {
	Host     string
	Username string
	Status   string
	// DecryptErrMsg: pesan galat dekripsi mentah kelas Go
	// (legacy meneruskan pesan dekripsi Next apa adanya ke
	// 400 ping; byte-persis antar-runtime tidak mungkin, Q8).
	DecryptErrMsg string
}

// RouterPingByID: select host/username/password_enc/status
// legacy pingFromRouter + dekripsi gerbang gagal-saja.
func (s *RouterCpeActionsStore) RouterPingByID(ctx context.Context, id string) (*RouterPingRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var r RouterPingRow
	var passwordEnc string
	err := s.pool.QueryRow(ctx, `
		SELECT host, username, password_enc, status
		FROM routers WHERE id = $1::uuid`, id).Scan(
		&r.Host, &r.Username, &passwordEnc, &r.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, derr := collector.DecryptCredential(passwordEnc, s.secret); derr != nil {
		r.DecryptErrMsg = derr.Error()
	}
	return &r, nil
}

type RouterTestRow struct {
	ID       string
	Host     string
	Protocol string
	Username string
	// Password terdekripsi server-side; kosong bila dekripsi
	// menghasilkan kosong. DecryptErr = DECRYPT_FAILED legacy.
	Password   string
	DecryptErr bool
}

// RouterTestByID: baris router penuh tanpa filter status
// (router nonaktif tetap diprobe, paritas Q5) + dekripsi.
func (s *RouterCpeActionsStore) RouterTestByID(ctx context.Context, id string) (*RouterTestRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var r RouterTestRow
	var passwordEnc string
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, host, protocol, username, password_enc
		FROM routers WHERE id = $1::uuid`, id).Scan(
		&r.ID, &r.Host, &r.Protocol, &r.Username, &passwordEnc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pw, derr := collector.DecryptCredential(passwordEnc, s.secret)
	if derr != nil {
		r.DecryptErr = true
	} else {
		r.Password = pw
	}
	return &r, nil
}

func (s *RouterCpeActionsStore) TouchRouterLastSeen(ctx context.Context, id string, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE routers SET last_seen_at = $2 WHERE id = $1::uuid`, id, now)
	return err
}

type CpeCustomerRow struct {
	ID            string
	Name          string
	PppoeUsername string
}

// CpeCustomerByID: select pelanggan legacy
// enqueueDiagnosticTask. Id bukan UUID menabrak cast kolom
// Postgres = error (handler 500, paritas legacy Q9).
func (s *RouterCpeActionsStore) CpeCustomerByID(ctx context.Context, id string) (*CpeCustomerRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var r CpeCustomerRow
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, pppoe_username
		FROM customers WHERE id = $1::uuid`, id).Scan(
		&r.ID, &r.Name, &r.PppoeUsername)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

type CpeRebootTaskRow struct {
	ID         string
	CustomerID string
	Action     string
	Payload    json.RawMessage
	CreatedBy  *string
	Status     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// CreateCpeRebootTask: transaksi legacy enqueueDiagnosticTask
// untuk reboot_device — insert cpe_tasks pending payload
// {parameters:{},customerName,pppoeUsername} + audit
// cpe_diagnostic_reboot_device target customerId detail
// {taskId,action,parameters:{}} dalam transaksi yang sama
// (gagal audit = rollback task, fail-closed). Detail/target
// disanitasi Batch 1 pola S1 Batch 17 (pengetatan sadar
// tercatat; taskId UUID teredaksi sama sanitizeAuditDetail
// legacy).
func (s *RouterCpeActionsStore) CreateCpeRebootTask(ctx context.Context, userID string, customer CpeCustomerRow) (*CpeRebootTaskRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"parameters":    map[string]any{},
		"customerName":  customer.Name,
		"pppoeUsername": customer.PppoeUsername,
	})
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var task CpeRebootTaskRow
	err = tx.QueryRow(ctx, `
		INSERT INTO cpe_tasks (customer_id, action, payload, created_by, status)
		VALUES ($1::uuid, 'reboot_device', $2::jsonb, $3, 'pending')
		RETURNING id::text, customer_id::text, action, payload,
		          created_by, status, created_at, updated_at`,
		customer.ID, payload, userID).Scan(
		&task.ID, &task.CustomerID, &task.Action, &task.Payload,
		&task.CreatedBy, &task.Status, &task.CreatedAt, &task.UpdatedAt)
	if err != nil {
		return nil, err
	}
	detail, err := sanitizeAuditServiceDetail(map[string]any{
		"taskId":     task.ID,
		"action":     "reboot_device",
		"parameters": map[string]any{},
	})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'cpe_diagnostic_reboot_device', $2, $3::jsonb)`,
		userID, audit.SanitizeTarget(customer.ID), detail); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &task, nil
}

// FinishCpeTask: update final legacy (status + payload utuh
// + updatedAt). Gagal = error ke handler (500 sesudah
// perintah mungkin terkirim, paritas legacy).
func (s *RouterCpeActionsStore) FinishCpeTask(ctx context.Context, taskID, status string, payload json.RawMessage, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE cpe_tasks SET status = $2, payload = $3::jsonb, updated_at = $4
		WHERE id = $1::uuid`, taskID, status, payload, now)
	return err
}
