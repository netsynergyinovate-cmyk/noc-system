package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 32 onboarding 10 endpoint-method (sisa 65->55/370).
// Store baca persis service legacy: count perangkat
// terhubung (routers+olts aktif+pernah terlihat), semua
// routers urut created_at tanpa kolom sandi, count
// olts/whatsapp_recipients/billing_credentials berurutan
// (parsial dipertahankan bila error di tengah, ditelan
// handler), seed onboarding_steps bila kosong + progres
// user, tips lewat TutorialStore Batch 2 yang sama
// (DDL+seed tutorial_content). Nol audit, nol simpan
// kredensial: password tidak pernah dipilih.

type Router32 struct {
	Name       string
	Host       string
	Username   string
	Status     string
	LastSeenAt *time.Time
}

// OnboardingStep32 adalah konstanta langkah mock legacy
// (MOCK_ONBOARDING_STEPS): isi yang dikembalikan steps GET
// selalu konstanta ini dihitung ulang statusnya dari
// progres; baris onboarding_steps tidak dibaca kembali,
// hanya di-seed bila tabel kosong.
type OnboardingStep32 struct {
	ID                 string   `json:"id"`
	Order              int      `json:"order"`
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	Type               string   `json:"type"`
	Status             string   `json:"status"`
	TargetURL          string   `json:"targetUrl"`
	TargetLabel        string   `json:"targetLabel"`
	Prerequisites      []string `json:"prerequisites"`
	PrerequisiteTitles []string `json:"prerequisiteTitles"`
	PrerequisiteID     *string  `json:"prerequisiteId,omitempty"`
	EstimatedMinutes   int      `json:"estimatedMinutes"`
	Category           string   `json:"category"`
	Instruction        string   `json:"instruction"`
	CLICommand         *string  `json:"cliCommand,omitempty"`
}

type OnboardingGuide32 struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Steps   []string `json:"steps"`
}

func str32(s string) *string { return &s }

// MockOnboardingSteps32 menyalin MOCK_ONBOARDING_STEPS
// persis (8 langkah, 3 wajib/5 opsional, 2 pertama
// berstatus selesai di konstanta mock).
func MockOnboardingSteps32() []OnboardingStep32 {
	return []OnboardingStep32{
		{
			ID: "step-router-mikrotik", Order: 1,
			Title:       "1. Hubungkan Router MikroTik Utama (REST API v7)",
			Description: "Langkah gerbang wajib: Masukkan IP Host, Port 443, Username, dan Password REST RouterOS v7. Uji koneksi sampai status aktif.",
			Type:        "wajib", Status: "selesai",
			TargetURL: "/app/router", TargetLabel: "Buka Pengaturan Router",
			Prerequisites: []string{}, PrerequisiteTitles: []string{},
			EstimatedMinutes: 5, Category: "perangkat",
			Instruction: "Buka menu Router > Tambah Router. Masukkan kredensial REST API v7 dan klik 'Uji Koneksi & Simpan'.",
			CLICommand:  str32("npm run doctor"),
		},
		{
			ID: "step-test-router-polling", Order: 2,
			Title:       "2. Verifikasi Polling Resource & Antrean Queue",
			Description: "Langkah gerbang wajib: Pastikan sistem berhasil memantau utilisasi CPU, memori, antrean simple queues, dan statistik interface router.",
			Type:        "wajib", Status: "selesai",
			TargetURL: "/app/router/queues", TargetLabel: "Periksa Antrean Router",
			Prerequisites:      []string{"step-router-mikrotik"},
			PrerequisiteTitles: []string{"1. Hubungkan Router MikroTik Utama"},
			PrerequisiteID:     str32("step-router-mikrotik"),
			EstimatedMinutes:   3, Category: "perangkat",
			Instruction: "Buka menu Router > Antrean. Pastikan daftar Simple Queue termuat dengan status warna hijau.",
		},
		{
			ID: "step-olt-hsgq", Order: 3,
			Title:       "3. Integrasikan OLT HSGQ & Pemantauan Port PON",
			Description: "Langkah terpandu opsional: Konfigurasikan IP OLT dan pantau redaman optik port PON (TX/RX Power) serta daftar ONU terdaftar.",
			Type:        "opsional", Status: "sedang-berjalan",
			TargetURL: "/app/cpe", TargetLabel: "Kelola OLT & PON",
			Prerequisites:      []string{"step-router-mikrotik", "step-test-router-polling"},
			PrerequisiteTitles: []string{"2. Verifikasi Polling Resource & Antrean"},
			PrerequisiteID:     str32("step-test-router-polling"),
			EstimatedMinutes:   8, Category: "perangkat",
			Instruction: "Buka menu OLT & Optik > Tambah OLT. Masukkan host Web API (port 80) atau Telnet CLI OLT HSGQ dan pastikan redaman ONU terbaca.",
		},
		{
			ID: "step-genieacs-cpe", Order: 4,
			Title:       "4. Sambungkan GenieACS NBI untuk Diagnostik CPE",
			Description: "Langkah terpandu opsional: Hubungkan NBI URL GenieACS untuk membaca parameter modem/CPE pelanggan dan memicu tugas diagnostik.",
			Type:        "opsional", Status: "belum-mulai",
			TargetURL: "/app/genieacs", TargetLabel: "GenieACS (TR-069)",
			Prerequisites:      []string{"step-olt-hsgq"},
			PrerequisiteTitles: []string{"3. Integrasikan OLT HSGQ & Port PON"},
			PrerequisiteID:     str32("step-olt-hsgq"),
			EstimatedMinutes:   10, Category: "perangkat",
			Instruction: "Masukkan URL NBI GenieACS (port 7557) di halaman GenieACS untuk manajemen TR-069.",
		},
		{
			ID: "step-netflow-traffic", Order: 5,
			Title:       "5. Aktifkan NetFlow Collector & Sampel Trafik",
			Description: "Arahkan target NetFlow v5/v9 dari router ke collector port 2055 agar dasbor dapat menyajikan top flow dan anomali lonjakan.",
			Type:        "opsional", Status: "belum-mulai",
			TargetURL: "/app/netflow", TargetLabel: "Buka Papan NetFlow",
			Prerequisites:      []string{"step-router-mikrotik"},
			PrerequisiteTitles: []string{"1. Hubungkan Router MikroTik Utama"},
			PrerequisiteID:     str32("step-router-mikrotik"),
			EstimatedMinutes:   5, Category: "metrik",
			Instruction: "Tambahkan target Traffic Flow di MikroTik mengarah ke IP host server NOC pada port UDP 2055.",
		},
		{
			ID: "step-billing-sync", Order: 6,
			Title:       "6. Sinkronisasi Data Pelanggan & Status Tagihan Billing",
			Description: "Hubungkan scraper / API billing internal ISP untuk otomatis mendeteksi pelanggan terisolir atau selisih tagihan dengan status PPPoE.",
			Type:        "opsional", Status: "belum-mulai",
			TargetURL: "/app/billing", TargetLabel: "Buka Halaman Billing",
			Prerequisites:      []string{"step-router-mikrotik"},
			PrerequisiteTitles: []string{"1. Hubungkan Router MikroTik Utama"},
			PrerequisiteID:     str32("step-router-mikrotik"),
			EstimatedMinutes:   7, Category: "billing",
			Instruction: "Atur variabel BILLING_URL, BILLING_USERNAME, dan BILLING_PASSWORD untuk sinkronisasi otomatis tiap jam.",
		},
		{
			ID: "step-whatsapp-alert", Order: 7,
			Title:       "7. Daftarkan Nomor WhatsApp Teknisi & Bot Notifikasi",
			Description: "Masukkan API key gateway WhatsApp dan tambahkan nomor teknisi siaga untuk menerima tiket alert otomatis saat link putus.",
			Type:        "opsional", Status: "belum-mulai",
			TargetURL: "/app/alert/whatsapp", TargetLabel: "Setup WhatsApp",
			Prerequisites:      []string{"step-router-mikrotik"},
			PrerequisiteTitles: []string{"1. Hubungkan Router MikroTik Utama"},
			PrerequisiteID:     str32("step-router-mikrotik"),
			EstimatedMinutes:   4, Category: "notifikasi",
			Instruction: "Tambahkan nomor WhatsApp penerima alert di menu Alert > WhatsApp dan jalankan tombol 'Kirim Pesan Uji'.",
		},
		{
			ID: "step-deploy-safety", Order: 8,
			Title:       "8. Evaluasi Pengaman Deploy & Verifikasi Go-Live",
			Description: "Jalankan health check menyeluruh, cadangkan snapshot konfigurasi, dan pastikan verifikasi nol data dummy lulus sebelum promosi.",
			Type:        "wajib", Status: "belum-mulai",
			TargetURL: "/app/uji-stack", TargetLabel: "Periksa Uji Stack",
			Prerequisites: []string{"step-router-mikrotik", "step-test-router-polling"},
			PrerequisiteTitles: []string{
				"1. Hubungkan Router MikroTik Utama",
				"2. Verifikasi Polling Resource",
			},
			PrerequisiteID:   str32("step-test-router-polling"),
			EstimatedMinutes: 5, Category: "deploy",
			Instruction: "Buka menu Uji Stack dan pastikan seluruh komponen sistem berstatus SEHAT.",
			CLICommand:  str32("npm run deploy:verify:zero-dummy"),
		},
	}
}

// MockOnboardingGuides32 menyalin MOCK_ONBOARDING_GUIDES persis.
func MockOnboardingGuides32() []OnboardingGuide32 {
	return []OnboardingGuide32{
		{
			ID:      "guide-start-from-scratch",
			Title:   "Panduan Cepat: Menyalakan Aplikasi dari Nol",
			Summary: "Ikuti 4 langkah dasar untuk menyalakan kontainer dan masuk ke dasbor operasional pertama kali.",
			Steps: []string{
				"Jalankan `npm run predev` atau siapkan file `.env` dari `.env.example`.",
				"Nyalakan database PostgreSQL via Docker Compose `npm run db:up`.",
				"Terapkan skema migrasi database otomatis `npm run db:migrate`.",
				"Buat akun operator awal via `npm run seed:accounts` lalu login di `/sign-in`.",
			},
		},
		{
			ID:      "guide-mandatory-gate",
			Title:   "Aturan Gerbang Konfigurasi Wajib (Gatekeeper)",
			Summary: "Mengapa sebagian fitur tertahan? Pahami mekanisme pengaman gerbang konfigurasi awal.",
			Steps: []string{
				"Aplikasi menahan navigasi metrik langsung ke dasbor live bila router belum terhubung.",
				"Badge notifikasi 'Konfigurasi Belum Selesai' akan terus muncul di header hingga Router MikroTik lulus uji koneksi.",
				"Begitu Router terhubung (status aktif), gerbang otomatis terbuka dan seluruh modul opsional dapat diakses.",
				"Di lingkungan uji lokal (DASHBOARD_DATA=demo), gerbang ini dapat ditinjau tanpa memblokir inspeksi antarmuka.",
			},
		},
		{
			ID:      "guide-troubleshooting",
			Title:   "Tips Mengatasi Kendala Umum Integrasi",
			Summary: "Solusi cepat jika router atau perangkat jaringan gagal terhubung saat uji koneksi.",
			Steps: []string{
				"Periksa apakah port REST API MikroTik (biasanya 443 atau 80) dapat dijangkau dari server aplikasi.",
				"Pastikan user MikroTik memiliki grup akses `read` dan `api` atau `write`.",
				"Jika koneksi OLT gagal, periksa apakah mode simulator aktif atau IP OLT berada pada segmen VLAN manajemen yang tepat.",
				"Lihat log detail pada menu 'Jejak Aktivitas' untuk memeriksa kode kesalahan respons perangkat.",
			},
		},
	}
}

type Batch32Store struct {
	pool     *pgxpool.Pool
	tutorial *TutorialStore
	seed     []Tip
}

func NewBatch32Store(pool *pgxpool.Pool, tutorialSeed []Tip) *Batch32Store {
	return &Batch32Store{pool: pool,
		tutorial: NewTutorialStore(pool, tutorialSeed), seed: tutorialSeed}
}

func (s *Batch32Store) checkPool32() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// Connected32 = hasConnectedDevice legacy: router aktif +
// last_seen_at terisi ATAU OLT aktif + last_seen_at terisi.
// Error diteruskan (gate GET 500; badge menelannya).
func (s *Batch32Store) Connected32(ctx context.Context) (bool, error) {
	if err := s.checkPool32(); err != nil {
		return false, err
	}
	var routers, olts int64
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM "routers" WHERE "status" = 'aktif' AND "last_seen_at" IS NOT NULL`,
	).Scan(&routers); err != nil {
		return false, fmt.Errorf("count routers terhubung: %w", err)
	}
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM "olts" WHERE "status" = 'aktif' AND "last_seen_at" IS NOT NULL`,
	).Scan(&olts); err != nil {
		return false, fmt.Errorf("count olts terhubung: %w", err)
	}
	return routers+olts > 0, nil
}

// Routers32 = query status mikrotik legacy: semua baris
// urut created_at, tanpa kolom sandi. Error diteruskan
// (handler menelan jadi nol/null persis legacy).
func (s *Batch32Store) Routers32(ctx context.Context) ([]Router32, error) {
	if err := s.checkPool32(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT "name", "host", "username", "status", "last_seen_at"
		FROM "routers"
		ORDER BY "created_at" ASC`)
	if err != nil {
		return nil, fmt.Errorf("query routers onboarding: %w", err)
	}
	defer rows.Close()
	out := []Router32{}
	for rows.Next() {
		var r Router32
		if err := rows.Scan(&r.Name, &r.Host, &r.Username, &r.Status, &r.LastSeenAt); err != nil {
			return nil, fmt.Errorf("scan routers onboarding: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query routers onboarding: %w", err)
	}
	return out, nil
}

// IntegrationCounts32 menjalankan 3 count berurutan persis
// legacy hanya untuk item yang belum ber-override
// (need*): olts, whatsapp_recipients, billing_credentials.
// Error di tengah menghentikan urutan; hasil parsial yang
// sudah terisi tetap dikembalikan bersama error (handler
// menelan error, mempertahankan parsial).
func (s *Batch32Store) IntegrationCounts32(ctx context.Context,
	needOLT, needWA, needBilling bool) (map[string]bool, error) {
	out := map[string]bool{}
	if err := s.checkPool32(); err != nil {
		return out, err
	}
	steps := []struct {
		need  bool
		id    string
		table string
	}{
		{needOLT, "opt-olt-hsgq", "olts"},
		{needWA, "opt-whatsapp-gateway", "whatsapp_recipients"},
		{needBilling, "opt-billing-sync", "billing_credentials"},
	}
	for _, step := range steps {
		if !step.need {
			continue
		}
		var c int64
		if err := s.pool.QueryRow(ctx,
			`SELECT COUNT(*) AS c FROM "`+step.table+`"`).Scan(&c); err != nil {
			return out, fmt.Errorf("count %s onboarding: %w", step.table, err)
		}
		if c > 0 {
			out[step.id] = true
		}
	}
	return out, nil
}

// seedSteps32 = ensureDefaultOnboardingStepsSeeded legacy:
// error ditelan di sini persis legacy (try/catch sendiri),
// seed 8 langkah hanya bila tabel kosong.
func (s *Batch32Store) seedSteps32(ctx context.Context) {
	var count int64
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) AS count FROM "onboarding_steps"`).Scan(&count); err != nil {
		return
	}
	if count != 0 {
		return
	}
	for _, step := range MockOnboardingSteps32() {
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO "onboarding_steps"
			("id", "step_number", "type", "title", "description", "target_url", "target_label", "prerequisite_step_ids", "estimated_minutes")
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT ("id") DO NOTHING`,
			step.ID, step.Order, step.Type, step.Title, step.Description,
			step.TargetURL, step.TargetLabel, step.Prerequisites,
			step.EstimatedMinutes); err != nil {
			return
		}
	}
}

// Steps32 = getOnboardingStepsWithPrerequisites sisi DB:
// koneksi luar dipegang selagi seed (client kedua legacy),
// lalu progres user. Error koneksi/progres diteruskan
// (handler fallback mock selesai persis legacy); error
// seed saja ditelan seedSteps32. Urutan completedStepIds
// = urutan baris progres, dedup kemunculan pertama (Set JS).
func (s *Batch32Store) Steps32(ctx context.Context, userID string) ([]string, error) {
	if err := s.checkPool32(); err != nil {
		return nil, err
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire onboarding steps: %w", err)
	}
	defer conn.Release()
	s.seedSteps32(ctx)
	completed := []string{}
	if userID == "" {
		return completed, nil
	}
	rows, err := conn.Query(ctx,
		`SELECT "step_id", "status" FROM "onboarding_progress" WHERE "user_id" = $1`,
		userID)
	if err != nil {
		return nil, fmt.Errorf("query onboarding_progress: %w", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var stepID, status string
		if err := rows.Scan(&stepID, &status); err != nil {
			return nil, fmt.Errorf("scan onboarding_progress: %w", err)
		}
		if status == "selesai" && !seen[stepID] {
			seen[stepID] = true
			completed = append(completed, stepID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query onboarding_progress: %w", err)
	}
	return completed, nil
}

// ensureTips32 = ensureTutorialContentTable legacy persis:
// DDL + seed registry bila kosong di TIAP panggilan tips,
// error ditelan (query sesudahnya yang menentukan hasil).
// Store tutorial Batch 2 ensure sekali per proses; tanpa
// ini tabel yang hilang/dikosongkan sesudah panggilan
// pertama tidak pernah pulih di era Go sedangkan legacy
// memulihkannya (blocker korpus gerbang Batch 32).
func (s *Batch32Store) ensureTips32(ctx context.Context) {
	if s == nil || s.pool == nil {
		return
	}
	if _, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS "tutorial_content" (
			id text PRIMARY KEY,
			page_title text NOT NULL,
			summary text NOT NULL,
			metrics jsonb NOT NULL DEFAULT '[]',
			troubleshooting jsonb NOT NULL DEFAULT '[]',
			created_at timestamp with time zone DEFAULT now() NOT NULL,
			updated_at timestamp with time zone DEFAULT now() NOT NULL
		)`); err != nil {
		return
	}
	var count int64
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) AS c FROM "tutorial_content"`).Scan(&count); err != nil {
		return
	}
	if count != 0 {
		return
	}
	for _, tip := range s.seed {
		if _, err := s.pool.Exec(ctx,
			`INSERT INTO "tutorial_content" (id, page_title, summary, metrics, troubleshooting)
			 VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id) DO NOTHING`,
			tip.PagePath, tip.PageTitle, tip.Summary,
			rawOrEmptyArray(tip.Metrics),
			rawOrEmptyArray(tip.Troubleshooting)); err != nil {
			return
		}
	}
}

// GetTip/ListTips: tips onboarding identik tutorial/content
// legacy; DDL+seed tiap panggilan (ensureTips32) lalu
// baca store Batch 2 yang sama.
func (s *Batch32Store) GetTip(ctx context.Context, pagePath string) (*Tip, error) {
	if s == nil || s.tutorial == nil {
		return nil, errors.New("database pool nil")
	}
	s.ensureTips32(ctx)
	return s.tutorial.GetTip(ctx, pagePath)
}

func (s *Batch32Store) ListTips(ctx context.Context) ([]Tip, error) {
	if s == nil || s.tutorial == nil {
		return nil, errors.New("database pool nil")
	}
	s.ensureTips32(ctx)
	return s.tutorial.ListTips(ctx)
}

// SaveTip delegasi store tutorial yang sama; rute
// onboarding tidak mengeksposnya (tips GET saja).
func (s *Batch32Store) SaveTip(ctx context.Context, tip Tip) error {
	if s == nil || s.tutorial == nil {
		return errors.New("database pool nil")
	}
	s.ensureTips32(ctx)
	return s.tutorial.SaveTip(ctx, tip)
}
