package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 20 CRUD OLT/ONU/CPE/ONT + secrets Jalur A: tulis
// olts (password_enc dari handler, EncryptCredential jalur A),
// pemetaan ONU (match/onu-changes/map) transaksi + audit
// service fail-closed, task CPE (wifi 2 baris + diagnostik),
// upsert ont_web_settings. Audit service target/detail
// mentah persis legacy (tanpa sanitasi Batch 1, agar target
// UUID tetap terbaca recent/skip-operator); pengecualian
// sadar: nilai berkunci mirip-secret di detail diagnostik
// diredaksi handler sebelum sampai sini (nol secret audit).
// password_enc/ciphertext tidak masuk DTO respons/log.

type Batch20Store struct {
	*OltActionsStore
	read *NetworkReadStore
}

func NewBatch20Store(pool *pgxpool.Pool, deviceSecret string) *Batch20Store {
	return &Batch20Store{
		OltActionsStore: NewOltActionsStore(pool, deviceSecret),
		read:            NewNetworkReadStore(pool, deviceSecret),
	}
}

// Baca dipakai ulang Batch 16 persis.
func (s *Batch20Store) OltByID(ctx context.Context, id string) (*OltPublic, error) {
	return s.read.OltByID(ctx, id)
}
func (s *Batch20Store) OnuByID(ctx context.Context, id string) (*OnuRow, error) {
	return s.read.OnuByID(ctx, id)
}
func (s *Batch20Store) UnmappedOnus(ctx context.Context, oltID string) ([]UnmappedOnu, error) {
	return s.read.UnmappedOnus(ctx, oltID)
}
func (s *Batch20Store) ChangeCustomers(ctx context.Context) ([]ChangeCustomer, error) {
	return s.read.ChangeCustomers(ctx)
}
func (s *Batch20Store) BillingRows(ctx context.Context) ([]BillingRow, error) {
	return s.read.BillingRows(ctx)
}
func (s *Batch20Store) ActiveRouterIDs(ctx context.Context) ([]string, error) {
	return s.read.ActiveRouterIDs(ctx)
}
func (s *Batch20Store) OntWebSettings(ctx context.Context) (OntWebSettingsView, error) {
	return s.read.OntWebSettings(ctx)
}

const oltPublicCols = `id::text, name, host, brand, driver, username,
	status, last_seen_at, created_at`

func scanOltPublic(row pgx.Row) (*OltPublic, error) {
	var o OltPublic
	err := row.Scan(&o.ID, &o.Name, &o.Host, &o.Brand, &o.Driver,
		&o.Username, &o.Status, &o.LastSeenAt, &o.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// CreateOlt20: insert legacy status aktif; host duplikat =
// error DB mentah (handler 500, bukan 409).
func (s *Batch20Store) CreateOlt20(ctx context.Context, name, host, brand, driver, username, passwordEnc string) (*OltPublic, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	return scanOltPublic(s.pool.QueryRow(ctx, `
		INSERT INTO olts (name, host, brand, driver, username, password_enc, status)
		VALUES ($1,$2,$3,$4,$5,$6,'aktif')
		RETURNING `+oltPublicCols, name, host, brand, driver, username, passwordEnc))
}

type OltCreds20 struct {
	Host        string
	Username    string
	PasswordEnc string
}

func (s *Batch20Store) OltCreds20(ctx context.Context, id string) (*OltCreds20, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var c OltCreds20
	err := s.pool.QueryRow(ctx, `
		SELECT host, username, password_enc FROM olts WHERE id = $1::uuid`,
		id).Scan(&c.Host, &c.Username, &c.PasswordEnc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateOlt20: set field terkirim saja (passwordEnc nil =
// tidak diganti). 0 baris = nil (handler 404 sesudah uji).
func (s *Batch20Store) UpdateOlt20(ctx context.Context, id string, fields map[string]string, passwordEnc *string) (*OltPublic, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	allowed := map[string]string{
		"name": "name", "host": "host", "brand": "brand",
		"driver": "driver", "username": "username",
	}
	sets := []string{}
	args := []any{id}
	for _, key := range []string{"name", "host", "brand", "driver", "username"} {
		if v, ok := fields[key]; ok {
			args = append(args, v)
			sets = append(sets, fmt.Sprintf("%s = $%d", allowed[key], len(args)))
		}
	}
	if passwordEnc != nil {
		args = append(args, *passwordEnc)
		sets = append(sets, fmt.Sprintf("password_enc = $%d", len(args)))
	}
	if len(sets) == 0 {
		return s.OltByID(ctx, id)
	}
	return scanOltPublic(s.pool.QueryRow(ctx, `
		UPDATE olts SET `+strings.Join(sets, ", ")+`
		WHERE id = $1::uuid RETURNING `+oltPublicCols, args...))
}

func (s *Batch20Store) DeleteOlt20(ctx context.Context, id string) (bool, error) {
	if err := s.checkPool(); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM olts WHERE id = $1::uuid`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// --- Pemetaan ONU ---

type MatchOnuRow struct {
	ID           string
	Description  *string
	SerialNumber *string
	RxPower      *float64
	Status       string
	Model        *string
}

type FreeCustomerRow struct {
	ID            string
	Name          string
	PppoeUsername string
}

// MatchInputs: kandidat ONU belum terpetakan OLT ini +
// pelanggan bebas + semua nama ONU OLT ini (kode duplikat).
func (s *Batch20Store) MatchInputs(ctx context.Context, oltID string) ([]MatchOnuRow, []FreeCustomerRow, []string, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, description, serial_number,
		       rx_power::float8, status, model
		FROM olt_onus WHERE olt_id = $1::uuid AND customer_id IS NULL`, oltID)
	if err != nil {
		return nil, nil, nil, err
	}
	onus := []MatchOnuRow{}
	for rows.Next() {
		var o MatchOnuRow
		if err := rows.Scan(&o.ID, &o.Description, &o.SerialNumber,
			&o.RxPower, &o.Status, &o.Model); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		onus = append(onus, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	crows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username
		FROM customers c
		LEFT JOIN olt_onus o ON o.customer_id = c.id
		WHERE o.id IS NULL`)
	if err != nil {
		return nil, nil, nil, err
	}
	free := []FreeCustomerRow{}
	for crows.Next() {
		var c FreeCustomerRow
		if err := crows.Scan(&c.ID, &c.Name, &c.PppoeUsername); err != nil {
			crows.Close()
			return nil, nil, nil, err
		}
		free = append(free, c)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, nil, nil, err
	}
	nrows, err := s.pool.Query(ctx, `
		SELECT description FROM olt_onus WHERE olt_id = $1::uuid`, oltID)
	if err != nil {
		return nil, nil, nil, err
	}
	names := []string{}
	for nrows.Next() {
		var d *string
		if err := nrows.Scan(&d); err != nil {
			nrows.Close()
			return nil, nil, nil, err
		}
		if d != nil {
			names = append(names, *d)
		} else {
			names = append(names, "")
		}
	}
	nrows.Close()
	return onus, free, names, nrows.Err()
}

type MatchClaim struct {
	OnuID        string
	CustomerID   string
	RxPower      *float64
	ReleaseOnuID string
	DisplayName  string // "" = tidak isi nama
}

// ApplyMatch20: transaksi legacy autoMatchOnus (lepas lama
// terjaga, set baru tanpa cek null, opticalPower, nama,
// audit onu-auto-matched selalu). namesFilled dihitung di
// dalam transaksi dan detail audit memuatnya: handler
// menyusun detail lewat callback sesudah tahu hitungan?
// Legacy detail = {...result, pairs} dengan namesFilled
// akhir. Di sini detail dibangun store dari ringkasan.
func (s *Batch20Store) ApplyMatch20(ctx context.Context, userID, oltID string,
	claims []MatchClaim, matched, ambiguous, unmatched int, pairs any, now time.Time) (int, error) {
	if err := s.checkPool(); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	namesFilled := 0
	for _, p := range claims {
		if p.ReleaseOnuID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE olt_onus SET customer_id = NULL
				WHERE id = $1::uuid AND customer_id = $2::uuid`,
				p.ReleaseOnuID, p.CustomerID); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE olt_onus SET customer_id = $2::uuid WHERE id = $1::uuid`,
			p.OnuID, p.CustomerID); err != nil {
			return 0, err
		}
		if p.RxPower != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE customers SET optical_power = $2, last_updated_at = $3
				WHERE id = $1::uuid`, p.CustomerID, *p.RxPower, now); err != nil {
				return 0, err
			}
		}
		if p.DisplayName != "" {
			tag, err := tx.Exec(ctx, `
				UPDATE customers SET name = $2
				WHERE id = $1::uuid AND name = pppoe_username`,
				p.CustomerID, p.DisplayName)
			if err != nil {
				return 0, err
			}
			namesFilled += int(tag.RowsAffected())
		}
	}
	detail, err := json.Marshal(map[string]any{
		"matched": matched, "ambiguous": ambiguous,
		"unmatched": unmatched, "namesFilled": namesFilled,
		"pairs": pairs,
	})
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'onu-auto-matched', $2, $3::jsonb)`,
		userID, "/api/olts/"+oltID, detail); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return namesFilled, nil
}

// ApplyOnuChange20: transaksi legacy applyOnuChange.
func (s *Batch20Store) ApplyOnuChange20(ctx context.Context, userID, oltID, onuID, customerID string,
	oldOnuID *string, detail any) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if oldOnuID != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE olt_onus SET customer_id = NULL
			WHERE id = $1::uuid AND customer_id = $2::uuid`,
			*oldOnuID, customerID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE olt_onus SET customer_id = $2::uuid WHERE id = $1::uuid`,
		onuID, customerID); err != nil {
		return err
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'onu-change-applied', $2, $3::jsonb)`,
		userID, "/api/olts/"+oltID, raw); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

var (
	ErrOnuNotFound20      = errors.New("onu tidak ditemukan")
	ErrCustomerNotFound20 = errors.New("pelanggan tidak ditemukan")
	ErrAlreadyMapped20    = errors.New("pelanggan sudah dipetakan")
)

// MapOnu20: transaksi legacy mapOnuToCustomer; respons
// dibaca handler di luar transaksi (getOnu).
func (s *Batch20Store) MapOnu20(ctx context.Context, userID, onuID string,
	customerID *string, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var rx *float64
	var prev *string
	err = tx.QueryRow(ctx, `
		SELECT rx_power::float8, customer_id::text
		FROM olt_onus WHERE id = $1::uuid LIMIT 1`, onuID).Scan(&rx, &prev)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOnuNotFound20
	}
	if err != nil {
		return err
	}
	if customerID != nil {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM customers WHERE id = $1::uuid LIMIT 1`,
			*customerID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCustomerNotFound20
		}
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			SELECT 1 FROM olt_onus
			WHERE customer_id = $1::uuid AND id <> $2::uuid LIMIT 1`,
			*customerID, onuID).Scan(&one)
		if err == nil {
			return ErrAlreadyMapped20
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `
		UPDATE olt_onus SET customer_id = $2::uuid WHERE id = $1::uuid`,
		onuID, customerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOnuNotFound20
	}
	if customerID != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE customers SET optical_power = $2, last_updated_at = $3
			WHERE id = $1::uuid`, *customerID, rx, now); err != nil {
			return err
		}
	} else if prev != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE customers SET optical_power = NULL, last_updated_at = $2
			WHERE id = $1::uuid`, *prev, now); err != nil {
			return err
		}
	}
	action := "onu-unmapped"
	if customerID != nil {
		action = "onu-mapped"
	}
	detail, err := json.Marshal(map[string]any{
		"onuId": onuID, "customerId": customerID,
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, $2, $3, $4::jsonb)`,
		userID, action, "/api/onus/"+onuID, detail); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// --- CPE tasks ---

type CpeTask20Row struct {
	ID         string
	CustomerID string
	Action     string
	Payload    json.RawMessage
	CreatedBy  *string
	Status     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const cpeTaskCols = `id::text, customer_id::text, action, payload,
	created_by, status, created_at, updated_at`

func scanCpeTask(row pgx.Row) (CpeTask20Row, error) {
	var t CpeTask20Row
	err := row.Scan(&t.ID, &t.CustomerID, &t.Action, &t.Payload,
		&t.CreatedBy, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

// CreateWifiTasks20: transaksi legacy enqueueChangeWifi
// (2 task + audit enqueue_change_wifi). customerId bukan
// UUID / tidak ada = error cast/FK mentah (handler 500).
func (s *Batch20Store) CreateWifiTasks20(ctx context.Context, userID, customerID, ssid, password string) ([]CpeTask20Row, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	ssidPayload, _ := json.Marshal(map[string]any{"ssid": ssid})
	passPayload, _ := json.Marshal(map[string]any{"password": password})
	tasks := []CpeTask20Row{}
	for _, ins := range []struct {
		action  string
		payload []byte
	}{{"change_ssid", ssidPayload}, {"change_password", passPayload}} {
		t, err := scanCpeTask(tx.QueryRow(ctx, `
			INSERT INTO cpe_tasks (customer_id, action, payload, created_by, status)
			VALUES ($1::uuid, $2, $3::jsonb, $4, 'pending')
			RETURNING `+cpeTaskCols, customerID, ins.action, ins.payload, userID))
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	detail, _ := json.Marshal(map[string]any{"ssid": ssid})
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, 'enqueue_change_wifi', $2, $3::jsonb)`,
		userID, customerID, detail); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return tasks, nil
}

// FinishWifiTasks20: update status kedua task lalu
// bersihkan payload password (dua update legacy berurutan;
// updated_at tidak disentuh legacy di jalur wifi).
func (s *Batch20Store) FinishWifiTasks20(ctx context.Context, tasks []CpeTask20Row, status string) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	ids := []string{}
	passIDs := []string{}
	for _, t := range tasks {
		ids = append(ids, t.ID)
		if t.Action == "change_password" {
			passIDs = append(passIDs, t.ID)
		}
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE cpe_tasks SET status = $2 WHERE id = ANY($1::uuid[])`,
		ids, status); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE cpe_tasks SET payload = '{}'::jsonb WHERE id = ANY($1::uuid[])`,
		passIDs)
	return err
}

// CpeCustomer20: pelanggan diagnostik/wifi (id cast uuid).
func (s *Batch20Store) CpeCustomer20(ctx context.Context, id string) (*CpeCustomerRow, error) {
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

// CreateDiagnosticTask20: transaksi legacy
// enqueueDiagnosticTask (task pending + audit
// cpe_diagnostic_{action}); detail parameters sudah
// diredaksi secret-like oleh handler.
func (s *Batch20Store) CreateDiagnosticTask20(ctx context.Context, userID string,
	customer CpeCustomerRow, action string, parameters any, auditParameters any) (*CpeTask20Row, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"parameters": parameters, "customerName": customer.Name,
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
	task, err := scanCpeTask(tx.QueryRow(ctx, `
		INSERT INTO cpe_tasks (customer_id, action, payload, created_by, status)
		VALUES ($1::uuid, $2, $3::jsonb, $4, 'pending')
		RETURNING `+cpeTaskCols, customer.ID, action, payload, userID))
	if err != nil {
		return nil, err
	}
	detail, err := json.Marshal(map[string]any{
		"taskId": task.ID, "action": action, "parameters": auditParameters,
	})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES ($1, $2, $3, $4::jsonb)`,
		userID, "cpe_diagnostic_"+action, customer.ID, detail); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &task, nil
}

// FinishCpeTask20: update final diagnostik legacy.
func (s *Batch20Store) FinishCpeTask20(ctx context.Context, taskID, status string, payload json.RawMessage, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE cpe_tasks SET status = $2, payload = $3::jsonb, updated_at = $4
		WHERE id = $1::uuid`, taskID, status, payload, now)
	return err
}

// --- ONT web settings ---

type OntWebSave20 struct {
	AcsURL          string
	AcsUsername     *string
	InformInterval  int
	WebUsername     *string
	ZimlinkUsername *string
	GgclinkUsername *string
	F609Username    *string
	// PasswordEnc per kolom: nil = pertahankan (insert:
	// NULL), penunjuk ke nil-string tidak dipakai; pakai
	// pasangan Has+Value agar ""->NULL terbedakan.
	AcsPassword     *string
	WebPassword     *string
	ZimlinkPassword *string
	GgclinkPassword *string
	F609Password    *string
	// SetX: kolom password ikut ditulis (termasuk NULL).
	SetAcs, SetWeb, SetZimlink, SetGgclink, SetF609 bool
}

// SaveOntWebSettings20: upsert singleton legacy persis.
func (s *Batch20Store) SaveOntWebSettings20(ctx context.Context, userID string, in OntWebSave20, now time.Time) (OntWebSettingsView, error) {
	if err := s.checkPool(); err != nil {
		return OntWebSettingsView{}, err
	}
	sets := []string{
		"acs_url = EXCLUDED.acs_url",
		"acs_username = EXCLUDED.acs_username",
		"inform_interval = EXCLUDED.inform_interval",
		"web_username = EXCLUDED.web_username",
		"zimlink_username = EXCLUDED.zimlink_username",
		"ggclink_username = EXCLUDED.ggclink_username",
		"f609_username = EXCLUDED.f609_username",
		"updated_by = EXCLUDED.updated_by",
		"updated_at = EXCLUDED.updated_at",
	}
	if in.SetAcs {
		sets = append(sets, "acs_password_enc = EXCLUDED.acs_password_enc")
	}
	if in.SetWeb {
		sets = append(sets, "web_password_enc = EXCLUDED.web_password_enc")
	}
	if in.SetZimlink {
		sets = append(sets, "zimlink_password_enc = EXCLUDED.zimlink_password_enc")
	}
	if in.SetGgclink {
		sets = append(sets, "ggclink_password_enc = EXCLUDED.ggclink_password_enc")
	}
	if in.SetF609 {
		sets = append(sets, "f609_password_enc = EXCLUDED.f609_password_enc")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ont_web_settings
		  (id, acs_url, acs_username, acs_password_enc, inform_interval,
		   web_username, web_password_enc, zimlink_username,
		   zimlink_password_enc, ggclink_username, ggclink_password_enc,
		   f609_username, f609_password_enc, updated_by, updated_at)
		VALUES ('default',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (id) DO UPDATE SET `+strings.Join(sets, ", "),
		in.AcsURL, in.AcsUsername, in.AcsPassword, in.InformInterval,
		in.WebUsername, in.WebPassword, in.ZimlinkUsername, in.ZimlinkPassword,
		in.GgclinkUsername, in.GgclinkPassword, in.F609Username, in.F609Password,
		userID, now)
	if err != nil {
		return OntWebSettingsView{}, err
	}
	return s.OntWebSettings(ctx)
}
