package store

// Metadata mock 15 tag (0000-0014) persis
// MOCK_SCHEMA_MIGRATIONS legacy
// (src/lib/dashboard/schema-migrations.ts): hanya
// name/description/durationMs/statementsSummary yang
// dipakai getRealSchemaMigrationsData. Data karangan
// ini diparitas apa adanya (Q6 explorer); tag di luar
// daftar memakai turunan mekanis. MOCK_FAILED sample
// 0015 TIDAK masuk peta legacy, jadi tidak di sini.

type mockMeta34 struct {
	name, description string
	durationMs        int64
	summary           []string
}

var mockMetaByTag34 = map[string]mockMeta34{
	"0000_auth": {
		name:        "Autentikasi & Akun Pengguna",
		description: "Inisialisasi tabel Better Auth: user, session, account, verification",
		durationMs:  42,
		summary:     []string{"CREATE TABLE IF NOT EXISTS user", "CREATE TABLE IF NOT EXISTS session", "CREATE TABLE IF NOT EXISTS account", "CREATE TABLE IF NOT EXISTS verification", "CREATE INDEX session_user_id_idx", "CREATE INDEX account_user_id_idx"},
	},
	"0001_notes": {
		name:        "Tabel Catatan & Memo",
		description: "Tabel catatan operator dan pencatatan perbaikan konfigurasi",
		durationMs:  18,
		summary:     []string{"CREATE TABLE IF NOT EXISTS notes", "CREATE INDEX notes_user_id_idx"},
	},
	"0002_roles": {
		name:        "Peran & Hak Akses Pengguna",
		description: "Penambahan kolom role pada tabel user untuk RBAC admin & viewer",
		durationMs:  15,
		summary:     []string{"ALTER TABLE user ADD COLUMN role text DEFAULT 'user'", "CREATE INDEX user_role_idx"},
	},
	"0003_noc_core": {
		name:        "Infrastruktur Inti NOC (Router, OLT, PON, ONU)",
		description: "Tabel inventaris perangkat jaringan: routers, olts, olt_pon_ports, olt_onus",
		durationMs:  78,
		summary:     []string{"CREATE TABLE IF NOT EXISTS routers", "CREATE TABLE IF NOT EXISTS olts", "CREATE TABLE IF NOT EXISTS olt_pon_ports", "CREATE TABLE IF NOT EXISTS olt_onus", "CREATE INDEX olt_pon_ports_olt_id_idx", "CREATE INDEX olt_onus_pon_port_id_idx"},
	},
	"0004_traffic_archive": {
		name:        "Partisi Arsip Trafik & TimescaleDB",
		description: "Tabel sampel trafik berkala traffic_samples dengan retensi 30 hari",
		durationMs:  95,
		summary:     []string{"CREATE TABLE IF NOT EXISTS traffic_samples", "SELECT create_hypertable('traffic_samples', 'time', if_not_exists => TRUE)", "SELECT add_retention_policy('traffic_samples', INTERVAL '30 days')", "CREATE INDEX traffic_samples_time_idx"},
	},
	"0005_customer_odp": {
		name:        "Pemetaan Pelanggan & Lokasi ODP",
		description: "Tabel pelanggan customers dan pengikatan ke titik distribusi optik ODP",
		durationMs:  34,
		summary:     []string{"CREATE TABLE IF NOT EXISTS customers", "ALTER TABLE olt_onus ADD COLUMN customer_id uuid REFERENCES customers(id)", "CREATE INDEX customers_pppoe_user_idx", "CREATE INDEX customers_odp_idx"},
	},
	"0006_billing_sync": {
		name:        "Sinkronisasi Status Tagihan Billing",
		description: "Tabel log sinkron billing_sync_runs dan status pembayaran billing_status",
		durationMs:  51,
		summary:     []string{"CREATE TABLE IF NOT EXISTS billing_sync_runs", "CREATE TABLE IF NOT EXISTS billing_status", "CREATE TABLE IF NOT EXISTS billing_mismatches", "CREATE INDEX billing_status_customer_id_idx"},
	},
	"0007_classy_doctor_doom": {
		name:        "Log Insiden & Ambang Alert",
		description: "Pencatatan gangguan network_logs dan konfigurasi batas alert_thresholds",
		durationMs:  39,
		summary:     []string{"CREATE TABLE IF NOT EXISTS network_logs", "CREATE TABLE IF NOT EXISTS alert_thresholds", "CREATE INDEX network_logs_status_idx", "CREATE INDEX alert_thresholds_kind_idx"},
	},
	"0008_chemical_black_queen": {
		name:        "Jejak Aktivitas Operator & Audit Log",
		description: "Tabel audit_log untuk merekam tindakan operator dan perubahan data",
		durationMs:  28,
		summary:     []string{"CREATE TABLE IF NOT EXISTS audit_log", "CREATE INDEX audit_log_created_at_idx", "CREATE INDEX audit_log_action_idx"},
	},
	"0009_opposite_starhawk": {
		name:        "Notifikasi Alert WhatsApp",
		description: "Penerima notifikasi whatsapp_recipients dan log riwayat whatsapp_logs",
		durationMs:  44,
		summary:     []string{"CREATE TABLE IF NOT EXISTS whatsapp_recipients", "CREATE TABLE IF NOT EXISTS whatsapp_logs", "CREATE INDEX whatsapp_logs_status_idx", "CREATE INDEX whatsapp_logs_sent_at_idx"},
	},
	"0010_naive_deathbird": {
		name:        "Inspeksi Aliran Trafik NetFlow",
		description: "Tabel netflow_samples untuk menangkap aliran paket IP dan protokol",
		durationMs:  62,
		summary:     []string{"CREATE TABLE IF NOT EXISTS netflow_samples", "CREATE INDEX netflow_samples_router_id_idx", "CREATE INDEX netflow_samples_started_at_idx"},
	},
	"0011_modern_mongoose": {
		name:        "Kredensial Billing & Token",
		description: "Penyimpanan kredensial billing terenkripsi dan token sesi penyelarasan",
		durationMs:  25,
		summary:     []string{"CREATE TABLE IF NOT EXISTS billing_credentials", "CREATE INDEX billing_credentials_provider_idx"},
	},
	"0012_mean_miek": {
		name:        "Log Hasil Uji Koneksi Perangkat",
		description: "Tabel device_test_results untuk mencatat riwayat ping/preflight Router & OLT",
		durationMs:  31,
		summary:     []string{"CREATE TABLE IF NOT EXISTS device_test_results", "CREATE INDEX device_test_results_device_id_idx", "CREATE INDEX device_test_results_created_at_idx"},
	},
	"0013_public_spot": {
		name:        "Tugas Diagnostik CPE & Riwayat",
		description: "Tabel cpe_tasks untuk manajemen pekerjaan teknisi lapangan & diagnostik",
		durationMs:  36,
		summary:     []string{"CREATE TABLE IF NOT EXISTS cpe_tasks", "CREATE INDEX cpe_tasks_customer_id_idx", "CREATE INDEX cpe_tasks_status_idx"},
	},
	"0014_rich_rhodey": {
		name:        "Indeks Laporan Terintegrasi & Pengarsipan",
		description: "Penambahan indeks gabungan untuk agregasi ekspor dan audit performa",
		durationMs:  29,
		summary:     []string{"CREATE INDEX IF NOT EXISTS traffic_samples_router_time_idx", "CREATE INDEX IF NOT EXISTS network_logs_type_status_idx"},
	},
}
