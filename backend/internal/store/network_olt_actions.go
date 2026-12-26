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

// Batch 17 aksi OLT/ONU/ONT Jalur A: query DB untuk plan
// sync-names, kandidat basi unbind, sinkron description,
// transaksi sync-names (update+audit), hapus baris unbind,
// record device_test_results + lastSeenAt, audit service.
// password_enc hanya dibaca jalur test server-side (dekripsi
// collector existing), tidak masuk DTO respons/log/audit.

type OltActionsStore struct {
	pool   *pgxpool.Pool
	secret string
}

func NewOltActionsStore(pool *pgxpool.Pool, deviceSecret string) *OltActionsStore {
	return &OltActionsStore{pool: pool, secret: deviceSecret}
}

func (s *OltActionsStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// OltExists: getOlt legacy (baris apa pun statusnya).
func (s *OltActionsStore) OltExists(ctx context.Context, id string) (bool, error) {
	if err := s.checkPool(); err != nil {
		return false, err
	}
	var one int
	err := s.pool.QueryRow(ctx, `SELECT 1 FROM olts WHERE id = $1::uuid`, id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

type NamePlanRow struct {
	OnuID         string
	Pon           int
	Onu           int
	CurrentName   *string
	SerialNumber  *string
	Status        string
	CustomerID    string
	CustomerName  string
	PppoeUsername string
}

type BillingInfoRow struct {
	CustID       string
	Name         string
	Status       string
	Connectivity *string // nullable runsnet_customers.connectivity
}

// NamePlanData: dua query legacy getOnuNamePlan (billing
// seluruh runsnet_customers + ONU terpetakan urut pon/onu).
func (s *OltActionsStore) NamePlanData(ctx context.Context, oltID string) ([]NamePlanRow, []BillingInfoRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	brows, err := s.pool.Query(ctx, `
		SELECT cust_id, name, status, connectivity FROM runsnet_customers`)
	if err != nil {
		return nil, nil, err
	}
	billing := []BillingInfoRow{}
	for brows.Next() {
		var b BillingInfoRow
		if err := brows.Scan(&b.CustID, &b.Name, &b.Status, &b.Connectivity); err != nil {
			brows.Close()
			return nil, nil, err
		}
		billing = append(billing, b)
	}
	brows.Close()
	if err := brows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.id::text, o.pon_index, o.onu_index, o.description,
		       o.serial_number, o.status, c.id::text, c.name,
		       c.pppoe_username
		FROM olt_onus o INNER JOIN customers c ON c.id = o.customer_id
		WHERE o.olt_id = $1::uuid
		ORDER BY o.pon_index ASC, o.onu_index ASC`, oltID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []NamePlanRow{}
	for rows.Next() {
		var r NamePlanRow
		if err := rows.Scan(&r.OnuID, &r.Pon, &r.Onu, &r.CurrentName,
			&r.SerialNumber, &r.Status, &r.CustomerID, &r.CustomerName,
			&r.PppoeUsername); err != nil {
			return nil, nil, err
		}
		out = append(out, r)
	}
	return out, billing, rows.Err()
}

// SyncDescriptionDB: update legacy sesudah description sukses
// (pemanggil menelan galat, hanya log kelas).
func (s *OltActionsStore) SyncDescriptionDB(ctx context.Context, oltID string, pon, onu int, description string) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE olt_onus SET description = $4
		WHERE olt_id = $1::uuid AND pon_index = $2 AND onu_index = $3`,
		oltID, pon, onu, description)
	return err
}

type NameSyncItem struct {
	OnuID string  `json:"onuId"`
	Pon   int     `json:"pon"`
	Onu   int     `json:"onu"`
	From  *string `json:"from"`
	To    string  `json:"to"`
	OK    bool    `json:"ok"`
	Error string  `json:"error,omitempty"`
}

// sanitizeAuditServiceDetail: detail audit service wajib lewat
// sanitasi Batch 1 (SanitizeDetailE) seperti recordAudit legacy;
// gagal normalisasi = audit gagal, bukan simpan mentah.
func sanitizeAuditServiceDetail(detail any) ([]byte, error) {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	clean, err := audit.SanitizeDetailE(m)
	if err != nil {
		return nil, err
	}
	return json.Marshal(clean)
}

// ApplyNameSync: transaksi legacy syncOnuNames (update per
// ONU ok + satu audit onu-name-synced). Gagal = rollback DB.
// Detail+target disanitasi (S1): string mirip-secret di
// items[].from/to/error/onuId menjadi [REDACTED].
func (s *OltActionsStore) ApplyNameSync(ctx context.Context, userID, oltID string, saved bool, items []NameSyncItem) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, it := range items {
		if !it.OK {
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE olt_onus SET description = $2 WHERE id = $1::uuid`,
			it.OnuID, it.To); err != nil {
			return err
		}
	}
	detail, err := sanitizeAuditServiceDetail(struct {
		Auto  bool           `json:"auto"`
		Saved bool           `json:"saved"`
		Items []NameSyncItem `json:"items"`
	}{false, saved, items})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'onu-name-synced', $2, $3::jsonb)`,
		userID, audit.SanitizeTarget("/api/olts/"+oltID), detail); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// StaleInputs: semua ONU + PPPoE pelanggan (listStaleOnusAny).
func (s *OltActionsStore) StaleInputs(ctx context.Context) ([]StaleOnuInput, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.id::text, o.olt_id::text, o.pon_index, o.onu_index,
		       o.description, o.serial_number, o.status, o.offline_since,
		       c.pppoe_username
		FROM olt_onus o LEFT JOIN customers c ON c.id = o.customer_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StaleOnuInput{}
	for rows.Next() {
		var o StaleOnuInput
		if err := rows.Scan(&o.ID, &o.OltID, &o.PonIndex, &o.OnuIndex,
			&o.Description, &o.SerialNumber, &o.Status, &o.OfflineSince,
			&o.CustomerPppoe); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *OltActionsStore) DeleteOnu(ctx context.Context, id string) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM olt_onus WHERE id = $1::uuid`, id)
	return err
}

// RecordAuditService: recordAudit legacy fail-open (pemanggil
// menelan galat). Detail+target disanitasi Batch 1 (S1:
// SanitizeDetailE/SanitizeTarget), sama recordAudit legacy.
func (s *OltActionsStore) RecordAuditService(ctx context.Context, userID, action, target string, detail any) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	raw, err := sanitizeAuditServiceDetail(detail)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, $2, $3, $4::jsonb)`,
		userID, action, audit.SanitizeTarget(target), raw)
	return err
}

type OltProbeRow struct {
	ID       string
	Name     string
	Host     string
	Driver   string
	Username string
	// Password terdekripsi server-side; kosong bila dekripsi
	// menghasilkan kosong. DecryptErr = DECRYPT_FAILED legacy.
	Password   string
	DecryptErr bool
}

// OltProbeByID: baris OLT untuk ping (tanpa kredensial bila
// withCreds false) / test (dekripsi password_enc).
func (s *OltActionsStore) OltProbeByID(ctx context.Context, id string, withCreds bool) (*OltProbeRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var r OltProbeRow
	var passwordEnc string
	// password_enc hanya dipilih bila withCreds (ping tidak
	// menyentuh ciphertext sama sekali).
	passwordCol := `''::text`
	if withCreds {
		passwordCol = "password_enc"
	}
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, host, driver, username, `+passwordCol+`
		FROM olts WHERE id = $1::uuid`, id).Scan(
		&r.ID, &r.Name, &r.Host, &r.Driver, &r.Username, &passwordEnc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if withCreds {
		pw, derr := collector.DecryptCredential(passwordEnc, s.secret)
		if derr != nil {
			r.DecryptErr = true
		} else {
			r.Password = pw
		}
	}
	return &r, nil
}

// ActorLabel: session.user.name || email legacy untuk testedBy.
func (s *OltActionsStore) ActorLabel(ctx context.Context, userID string) (string, error) {
	if err := s.checkPool(); err != nil {
		return "", err
	}
	var name, email string
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(name,''), COALESCE(email,'') FROM "user" WHERE id = $1`,
		userID).Scan(&name, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if name != "" {
		return name, nil
	}
	return email, nil
}

type DeviceTestRecord struct {
	// Type: device_type; kosong = "olt" (Batch 17), Batch 18
	// mengisi "mikrotik".
	Type           string
	DeviceID       *string
	Host           string
	Port           int
	Username       string
	EndpointTested string
	Mode           string
	Status         string
	Code           string
	StatusCode     *int
	Message        string
	LatencyMs      *int
	OK             bool
	Details        json.RawMessage
	TestedBy       string
	TestedAt       time.Time
}

// SaveDeviceTest: recordClientTestResult legacy (pemanggil
// menelan galat DB). Password tidak pernah masuk.
func (s *OltActionsStore) SaveDeviceTest(ctx context.Context, r DeviceTestRecord) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	details := r.Details
	if details == nil {
		details = json.RawMessage(`{}`)
	}
	var username, testedBy *string
	if r.Username != "" {
		username = &r.Username
	}
	if r.TestedBy != "" {
		testedBy = &r.TestedBy
	}
	typ := r.Type
	if typ == "" {
		typ = "olt"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO device_test_results
		  (device_type, device_id, host, port, username, endpoint_tested,
		   mode, status, code, status_code, message, latency_ms, ok,
		   details, tested_by, tested_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
		        $13, $14, $15, $16)`,
		typ, r.DeviceID, r.Host, r.Port, username, r.EndpointTested,
		r.Mode, r.Status, r.Code, r.StatusCode, r.Message,
		r.LatencyMs, r.OK, details, testedBy, r.TestedAt)
	return err
}

func (s *OltActionsStore) TouchOltLastSeen(ctx context.Context, id string, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE olts SET last_seen_at = $2 WHERE id = $1::uuid`, id, now)
	return err
}
