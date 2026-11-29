package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNoRows      = errors.New("user tidak ditemukan")
	ErrUserBanned  = errors.New("akun ditangguhkan")
	ErrEmailExists = errors.New("email sudah terdaftar")
)

// User merepresentasikan data akun pengguna di sistem.
type User struct {
	ID         string     `json:"id"`
	Username   string     `json:"username"`
	Email      string     `json:"email"`
	Password   string     `json:"-"`
	Role       string     `json:"role"`
	Banned     bool       `json:"banned"`
	BanExpires *time.Time `json:"banExpires,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// IsBanned memeriksa apakah akun pengguna sedang dalam masa penangguhan (banned).
func (u *User) IsBanned() bool {
	if !u.Banned {
		return false
	}
	return u.BanExpires == nil || u.BanExpires.After(time.Now())
}

// UserStore mengelola akses data pengguna menggunakan pool pgx/v5.
type UserStore struct {
	pool *pgxpool.Pool
}

// NewUserStore membuat instance UserStore baru dengan pgxpool.
func NewUserStore(pool *pgxpool.Pool) *UserStore {
	return &UserStore{pool: pool}
}

// GetUserByUsername mencari pengguna berdasarkan email (unik).
func (s *UserStore) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	if s.pool == nil {
		return nil, errors.New("database pool nil")
	}
	email := strings.TrimSpace(username)
	if email == "" {
		return nil, errors.New("username kosong")
	}

	query := `
		SELECT u.id, coalesce(u.name, u.email), u.email, coalesce(a.password, ''), coalesce(u.role, 'user'),
		       coalesce(u.banned, false), u.ban_expires, u.created_at, u.updated_at
		FROM "user" u
		LEFT JOIN account a ON a.user_id = u.id AND a.provider_id = 'credential'
		WHERE lower(u.email) = lower($1)
		ORDER BY (a.password IS NOT NULL AND a.password != '') DESC, u.created_at ASC
		LIMIT 1
	`
	var u User
	err := s.pool.QueryRow(ctx, query, email).Scan(
		&u.ID,
		&u.Username,
		&u.Email,
		&u.Password,
		&u.Role,
		&u.Banned,
		&u.BanExpires,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoRows
		}
		return nil, fmt.Errorf("query user: %w", err)
	}

	return &u, nil
}

// GetUserByID mencari pengguna berdasarkan user ID.
func (s *UserStore) GetUserByID(ctx context.Context, id string) (*User, error) {
	if s.pool == nil {
		return nil, errors.New("database pool nil")
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("id user kosong")
	}

	query := `
		SELECT u.id, coalesce(u.name, u.email), u.email, coalesce(a.password, ''), coalesce(u.role, 'user'),
		       coalesce(u.banned, false), u.ban_expires, u.created_at, u.updated_at
		FROM "user" u
		LEFT JOIN account a ON a.user_id = u.id AND a.provider_id = 'credential'
		WHERE u.id = $1
		LIMIT 1
	`
	var u User
	err := s.pool.QueryRow(ctx, query, id).Scan(
		&u.ID,
		&u.Username,
		&u.Email,
		&u.Password,
		&u.Role,
		&u.Banned,
		&u.BanExpires,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoRows
		}
		return nil, fmt.Errorf("query user by id: %w", err)
	}

	return &u, nil
}

// CreateUser menyimpan data user dan akun password ke database PostgreSQL.
func (s *UserStore) CreateUser(ctx context.Context, u *User) error {
	if s.pool == nil {
		return errors.New("database pool nil")
	}
	if u == nil {
		return errors.New("user nil")
	}
	if u.ID == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		u.ID = hex.EncodeToString(b)
	}
	if u.Role == "" {
		u.Role = "user"
	}
	if u.Email == "" && strings.Contains(u.Username, "@") {
		u.Email = u.Username
	} else if u.Email == "" {
		u.Email = u.Username + "@noc.local"
	}
	now := time.Now()
	u.CreatedAt = now
	u.UpdatedAt = now

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	insertUser := `
		INSERT INTO "user" (id, name, email, email_verified, role, banned, created_at, updated_at)
		VALUES ($1, $2, $3, false, $4, $5, $6, $7)
	`
	if _, err := tx.Exec(ctx, insertUser, u.ID, u.Username, u.Email, u.Role, u.Banned, u.CreatedAt, u.UpdatedAt); err != nil {
		if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique") {
			return ErrEmailExists
		}
		return fmt.Errorf("insert user: %w", err)
	}

	if u.Password != "" {
		accIDBytes := make([]byte, 16)
		_, _ = rand.Read(accIDBytes)
		accID := hex.EncodeToString(accIDBytes)

		insertAcc := `
			INSERT INTO account (id, account_id, provider_id, user_id, password, created_at, updated_at)
			VALUES ($1, $2, 'credential', $3, $4, $5, $6)
			ON CONFLICT (id) DO UPDATE SET
				password = EXCLUDED.password,
				updated_at = EXCLUDED.updated_at
		`
		if _, err := tx.Exec(ctx, insertAcc, accID, u.Email, u.ID, u.Password, u.CreatedAt, u.UpdatedAt); err != nil {
			return fmt.Errorf("insert account: %w", err)
		}
	}

	return tx.Commit(ctx)
}

// SetPassword memperbarui hash kata sandi pengguna di tabel account.
func (s *UserStore) SetPassword(ctx context.Context, userID, passwordHash string) error {
	if s.pool == nil {
		return errors.New("database pool nil")
	}
	now := time.Now()
	tag, err := s.pool.Exec(ctx, `
		UPDATE account
		SET password = $2, updated_at = $3
		WHERE user_id = $1 AND provider_id = 'credential'
	`, userID, passwordHash, now)
	if err != nil {
		return fmt.Errorf("update account password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		accIDBytes := make([]byte, 16)
		_, _ = rand.Read(accIDBytes)
		accID := hex.EncodeToString(accIDBytes)
		_, err := s.pool.Exec(ctx, `
			INSERT INTO account (id, account_id, provider_id, user_id, password, created_at, updated_at)
			SELECT $1, coalesce(u.email, u.id), 'credential', u.id, $2, $3, $3
			FROM "user" u WHERE u.id = $4
		`, accID, passwordHash, now, userID)
		if err != nil {
			return fmt.Errorf("insert account password: %w", err)
		}
	}
	return nil
}

// FindOrCreateOAuthUser mencari pengguna berdasarkan OAuth account atau email terverifikasi,
// dan menautkan akun penyedia OAuth (misal: github/logto) dengan aman.
func (s *UserStore) FindOrCreateOAuthUser(ctx context.Context, provider, accountID, email, name string, emailVerified bool) (*User, error) {
	if s.pool == nil {
		return nil, errors.New("database pool nil")
	}
	email = strings.TrimSpace(email)
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, errors.New("OAuth account ID kosong")
	}

	now := time.Now()

	// 1. Cari berdasarkan identitas akun yang spesifik (provider_id & account_id)
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, coalesce(u.name, u.email), u.email, coalesce(a.password, ''), coalesce(u.role, 'user'),
		       coalesce(u.banned, false), u.ban_expires, u.created_at, u.updated_at
		FROM account a
		JOIN "user" u ON u.id = a.user_id
		WHERE a.provider_id = $1 AND a.account_id = $2
		LIMIT 1
	`, provider, accountID).Scan(
		&u.ID, &u.Username, &u.Email, &u.Password, &u.Role,
		&u.Banned, &u.BanExpires, &u.CreatedAt, &u.UpdatedAt,
	)
	if err == nil {
		return &u, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("query oauth account: %w", err)
	}

	// 2. Bila belum tertaut ke account_id, hanya boleh ditautkan ke akun yang ada jika email diverifikasi oleh provider
	if email != "" && emailVerified {
		err = s.pool.QueryRow(ctx, `
			SELECT u.id, coalesce(u.name, u.email), u.email, coalesce(a.password, ''), coalesce(u.role, 'user'),
			       coalesce(u.banned, false), u.ban_expires, u.created_at, u.updated_at
			FROM "user" u
			LEFT JOIN account a ON a.user_id = u.id AND a.provider_id = 'credential'
			WHERE lower(u.email) = lower($1)
			LIMIT 1
		`, email).Scan(
			&u.ID, &u.Username, &u.Email, &u.Password, &u.Role,
			&u.Banned, &u.BanExpires, &u.CreatedAt, &u.UpdatedAt,
		)
		if err == nil {
			accIDBytes := make([]byte, 16)
			_, _ = rand.Read(accIDBytes)
			accID := hex.EncodeToString(accIDBytes)
			_, err = s.pool.Exec(ctx, `
				INSERT INTO account (id, account_id, provider_id, user_id, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $5)
				ON CONFLICT (id) DO NOTHING
			`, accID, accountID, provider, u.ID, now)
			if err != nil {
				return nil, fmt.Errorf("link oauth account: %w", err)
			}
			return &u, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("query user by email: %w", err)
		}
	}

	// 3. Pengguna baru: Wajib ada email dan pendaftaran mandiri harus diizinkan
	if email == "" {
		return nil, errors.New("email tidak disediakan atau tidak terverifikasi oleh penyedia OAuth")
	}
	if strings.ToLower(strings.TrimSpace(os.Getenv("ALLOW_SIGN_UP"))) != "true" {
		return nil, errors.New("pendaftaran akun publik dimatikan")
	}

	b := make([]byte, 16)
	_, _ = rand.Read(b)
	newUserID := hex.EncodeToString(b)

	if name == "" {
		name = email
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		INSERT INTO "user" (id, name, email, email_verified, role, banned, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'user', false, $5, $5)
	`, newUserID, name, email, emailVerified, now)
	if err != nil {
		return nil, fmt.Errorf("insert user: %w", err)
	}

	accIDBytes := make([]byte, 16)
	_, _ = rand.Read(accIDBytes)
	accID := hex.EncodeToString(accIDBytes)

	_, err = tx.Exec(ctx, `
		INSERT INTO account (id, account_id, provider_id, user_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
	`, accID, accountID, provider, newUserID, now)
	if err != nil {
		return nil, fmt.Errorf("insert account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return &User{
		ID:        newUserID,
		Username:  name,
		Email:     email,
		Role:      "user",
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// DeveloperEmail membentuk email akun Developer: "nama+developer@domain", atau
// "github-<id>+developer@github.local" bila provider tidak memberi email. Akun ini
// terpisah dari akun email/password pemilik yang sama (perilaku Logto dulu).
func DeveloperEmail(email, accountID string) string {
	email = strings.TrimSpace(email)
	if at := strings.LastIndex(email, "@"); at > 0 {
		return email[:at] + "+developer@" + email[at+1:]
	}
	return "github-" + accountID + "+developer@github.local"
}

// FindOrCreateDeveloperOAuthUser masuk sebagai akun Developer untuk login yang
// sudah lolos daftar izin pemanggil. Tidak bergantung ALLOW_SIGN_UP. Akun yang
// sudah superadmin/admin tidak diturunkan.
func (s *UserStore) FindOrCreateDeveloperOAuthUser(ctx context.Context, provider, accountID, email, name string) (*User, error) {
	if s.pool == nil {
		return nil, errors.New("database pool nil")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, errors.New("OAuth account ID kosong")
	}
	devEmail := DeveloperEmail(email, accountID)
	if name = strings.TrimSpace(name); name == "" {
		name = "Developer"
	}
	if !strings.Contains(name, "Developer") {
		name += " (Developer)"
	}
	now := time.Now()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var u User
	scan := func(row pgx.Row) error {
		return row.Scan(&u.ID, &u.Username, &u.Email, &u.Role, &u.Banned, &u.BanExpires, &u.CreatedAt, &u.UpdatedAt)
	}
	const cols = `u.id, coalesce(u.name, u.email), u.email, coalesce(u.role, 'user'), coalesce(u.banned, false), u.ban_expires, u.created_at, u.updated_at`

	err = scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM account a JOIN "user" u ON u.id = a.user_id
		WHERE a.provider_id = $1 AND a.account_id = $2 LIMIT 1`, provider, accountID))
	linked := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("query oauth account: %w", err)
	}
	if !linked {
		err = scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM "user" u WHERE lower(u.email) = lower($1) LIMIT 1`, devEmail))
		if errors.Is(err, pgx.ErrNoRows) {
			b := make([]byte, 16)
			_, _ = rand.Read(b)
			u = User{ID: hex.EncodeToString(b), Username: name, Email: devEmail, Role: "developer", CreatedAt: now, UpdatedAt: now}
			_, err = tx.Exec(ctx, `INSERT INTO "user" (id, name, email, email_verified, role, banned, created_at, updated_at)
				VALUES ($1, $2, $3, true, 'developer', false, $4, $4)`, u.ID, name, devEmail, now)
			if err != nil {
				return nil, fmt.Errorf("insert user: %w", err)
			}
		} else if err != nil {
			return nil, fmt.Errorf("query developer user: %w", err)
		}
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		if _, err = tx.Exec(ctx, `INSERT INTO account (id, account_id, provider_id, user_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $5)`, hex.EncodeToString(b), accountID, provider, u.ID, now); err != nil {
			return nil, fmt.Errorf("insert account: %w", err)
		}
	}

	if !hasAnyRole(u.Role, "superadmin", "admin", "developer") {
		if _, err = tx.Exec(ctx, `UPDATE "user" SET role = 'developer', updated_at = $2 WHERE id = $1`, u.ID, now); err != nil {
			return nil, fmt.Errorf("set developer role: %w", err)
		}
		u.Role = "developer"
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return &u, nil
}

// hasAnyRole membaca kolom role yang bisa berisi beberapa peran dipisah koma.
func hasAnyRole(role string, names ...string) bool {
	for _, r := range strings.Split(role, ",") {
		for _, n := range names {
			if strings.EqualFold(strings.TrimSpace(r), n) {
				return true
			}
		}
	}
	return false
}
