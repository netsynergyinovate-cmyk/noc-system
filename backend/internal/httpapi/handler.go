// Package httpapi berisi router HTTP backend: endpoint kesehatan sekarang,
// REST dan WebSocket pada task berikutnya.
package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/diagnostics"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/netflow"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/wire"
)

// DiagnosticsService adalah API diagnosa Go. *diagnostics.Service memenuhinya.
type DiagnosticsService interface {
	StartManual(ctx context.Context, customerID, userID, userName string, complaintAt *time.Time) (diagnostics.Run, bool, error)
	StartAutoForAlert(ctx context.Context, alertID, reason string) (diagnostics.Run, bool, error)
	List(ctx context.Context, customerID string, limit int) ([]diagnostics.Run, error)
	Get(ctx context.Context, runID string) (*diagnostics.Run, []diagnostics.Finding, error)
	Policy(ctx context.Context) (diagnostics.Policy, error)
	UpdatePolicy(ctx context.Context, p diagnostics.Policy, updatedBy string) (diagnostics.Policy, error)
	Attach(ctx context.Context, runID, alertID, userName string) (string, error)
	FirewallRules(ctx context.Context, runID string) ([]diagnostics.FirewallRule, error)
}

// NetflowStatusSource adalah status kesehatan penerima NetFlow.
type NetflowStatusSource interface {
	Health() netflow.ReceiverHealth
	Exporters() []netflow.ExporterStatus
}

// NetflowQuerySource menyediakan agregasi dan data sesi NetFlow dari database.
type NetflowQuerySource interface {
	Summary(ctx context.Context, rangeStr string, routerID string) (*netflow.SummaryData, error)
	TopTalkers(ctx context.Context, rangeStr string, routerID string, limit int) ([]netflow.TopTalkerRecord, error)
	CustomerUsage(ctx context.Context, rangeStr string, limit int) ([]netflow.CustomerUsageRecord, error)
	Sessions(ctx context.Context, filter netflow.SessionFilter) ([]netflow.SessionRecord, error)
	Sites(ctx context.Context, rangeStr string, routerID string, customerID string, customerName string) (*netflow.SitesData, error)
}

// TorchSource menjalankan perekaman torch RouterOS secara aman.
type TorchSource interface {
	RunCapture(ctx context.Context, in netflow.TorchCaptureInput) (*netflow.TorchCaptureResult, error)
}

// RouterReader adalah gerbang baca-saja Next.js ke router MikroTik. Semua
// pembacaan monitoring lewat sini; Next.js tidak membuka koneksi sendiri.
type RouterReader interface {
	Read(ctx context.Context, routerID, restPath string, query url.Values) ([]byte, error)
	Measure(ctx context.Context, routerID, restPath string, body map[string]any) ([]byte, error)
	ServiceAddress(ctx context.Context, routerID, service string) (string, error)
}

// RouterPreflight menguji koneksi fisik router sebelum disimpan.
type RouterPreflight interface {
	Preflight(ctx context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult
}

// TelemetrySource adalah telemetri terakhir yang dihitung backend; *telemetry.Service memenuhinya.
type TelemetrySource interface {
	Latest() wire.Telemetry
	VlanHistory() []wire.VlanHistory
}

// Options mengatur handler. Logger wajib diisi.
type Options struct {
	Logger  *slog.Logger
	Version string
	// WebSocket melayani /ws bila diisi; kosong berarti endpoint itu tidak ada.
	WebSocket http.Handler

	// PPPWebhook melayani /hooks/ppp bila diisi. Ia memeriksa tokennya sendiri
	// (token router, bukan tiket login dashboard).
	PPPWebhook http.Handler

	// Data dan Verifier mengaktifkan endpoint REST /api/v1/. Keduanya wajib diisi:
	// tanpa pemeriksaan tiket, data jaringan tidak boleh dilayani. AllowedOrigins
	// adalah origin browser yang boleh memanggil API ini.
	Data           DashboardData
	Verifier       auth.Verifier
	AllowedOrigins []string

	// History menjawab /api/v1/traffic/history dari arsip. Bila kosong (belum ada
	// database), endpoint itu menjawab 503 history_unavailable.
	History HistorySource

	// Billing dan BillingNextRun mengaktifkan /api/v1/billing dan
	// /api/v1/billing/sync. Keduanya diisi bersama hanya bila sinkron billing
	// benar-benar berjalan di proses ini: BillingNextRun adalah
	// Scheduler.NextRunAt, jadwal yang sama dengan yang dijalankan. Bila salah
	// satunya kosong, kedua endpoint menjawab 503 billing_disabled (lihat
	// billing.go).
	Billing        BillingSource
	BillingNextRun func(now time.Time) time.Time
	// BillingTrigger melayani POST /api/v1/billing/sync (sinkron manual).
	// Bila kosong, POST itu menjawab 503 billing_disabled. *billing.Scheduler
	// memenuhinya.
	BillingTrigger BillingTrigger

	// OltBind melayani POST /api/v1/olts/{oltId}/onus/{pon}/{onu}/tr069-bind.
	// Kosong (tanpa DATABASE_URL) berarti rute itu tidak terdaftar sama sekali,
	// bukan menjawab error: 404 generik dari mux dashboard di belakangnya.
	OltBind *OltBindAPI

	// OntWeb melayani POST /api/v1/ont-web/tr069 (pasang GenieACS lewat halaman
	// web admin modem). Kosong (ONT_ACS_URL tidak diisi) berarti rute tidak
	// terdaftar: 404 generik.
	OntWeb *OntWebAPI
	// Cpe melayani operasi CPE TR-069 via GenieACS. Kosong berarti rute tidak terdaftar.
	Cpe     *CpeAPI
	Scanner *ScannerAPI
	// Customers melayani data status langsung pelanggan dari GenieACS, MikroTik, dan OLT.
	Customers *CustomersAPI

	// Telemetry melayani GET /api/v1/dashboard/telemetry (isi yang sama dengan pesan
	// WebSocket "telemetry"). Kosong berarti rute itu tidak terdaftar.
	Telemetry TelemetrySource

	// DashboardPanels melayani GET /api/v1/dashboard/panels (agregat BOT/WA/
	// aktivitas/ping platform, cache 20 detik). Kosong = rute tidak terdaftar.
	DashboardPanels DashboardPanelsSource

	// OpticalHistory melayani GET /api/v1/optical/history (Riwayat
	// Redaman FTTH tahap 1, backend Go penuh). Kosong = rute tidak
	// terdaftar.
	OpticalHistory OpticalHistorySource

	// Sla melayani GET /api/v1/sla (SLA & Riwayat Gangguan FTTH
	// tahap 2, backend Go penuh). Kosong = rute tidak terdaftar.
	Sla SlaSource
	// Cuaca melayani GET /api/v1/cuaca (cuaca real BMKG Tunggal
	// Jaya + frame radar, backend Go penuh). Kosong = rute tidak
	// terdaftar.
	Cuaca CuacaSource

	// Inventaris melayani /api/v1/inventaris* (Inventaris & IPAM
	// lengkap, backend Go penuh). Kosong = rute tidak terdaftar.
	Inventaris InventarisSource

	// Netflow melayani GET /api/v1/netflow/status dan /healthz/netflow bila diisi.
	Netflow NetflowStatusSource
	// NetflowQuery melayani agregasi dan data sesi NetFlow dari database bila diisi.
	NetflowQuery NetflowQuerySource
	// Torch menjalankan perekaman torch langsung bila diisi.
	Torch TorchSource
	// Routers melayani baca-saja ke MikroTik untuk Next.js (satu gateway).
	// Kosong berarti rute /api/v1/routers/{id}/... tidak terdaftar.
	Routers RouterReader
	// Diagnostics menjalankan diagnosa pelanggan sepenuhnya di Go. Kosong berarti
	// rute /api/v1/diagnostics tidak terdaftar.
	Diagnostics DiagnosticsService
	// RouterPreflight menguji koneksi router sebelum disimpan.
	RouterPreflight RouterPreflight
	// Fase1 melayani endpoint internal /internal/fase1/... untuk proxy
	// tipis Next (tiket perm "fase1:proxy"). Terdaftar hanya bila Verifier
	// juga terisi; tanpa REALTIME_TOKEN_SECRET endpoint itu tidak ada.
	Fase1 *fase1.Service
	// Auth melayani endpoint autentikasi native JWT (/api/v1/auth/login, logout, me).
	Auth *AuthAPI
	// Guard adalah fondasi mutasi Go (Batch 1). Batch 2 memakainya untuk
	// rute notes/admin/tutorial Jalur A; rute domain hanya terdaftar bila
	// Guard dan store domain itu sama-sama terisi.
	Guard *Guard
	// Notes melayani notes 5 + admin/notes 2 (Batch 2). Kosong berarti
	// rute itu tidak terdaftar.
	Notes NotesStore
	// Tutorial melayani tutorial/content 2 (Batch 2). Kosong berarti
	// rute itu tidak terdaftar.
	Tutorial TutorialStore
	// Thresholds melayani thresholds 3 (Batch 3). Kosong berarti rute
	// itu tidak terdaftar.
	Thresholds ThresholdsStore
	// FeatureMarkers melayani feature-markers 5 (Batch 3). Kosong
	// berarti rute itu tidak terdaftar.
	FeatureMarkers FeatureMarkersStore
	// Devices melayani devices 8 (Batch 4). Kosong berarti rute itu
	// tidak terdaftar.
	Devices DevicesStore
	// DeviceProber mesin probe devices/test; kosong = bawaan
	// deviceprobe.New().
	DeviceProber DeviceProber
	// Alignment melayani alignment 3 (Batch 4). Kosong berarti rute
	// itu tidak terdaftar.
	Alignment AlignmentStore
	// Infrastructure melayani infrastructure 14 (Batch 5). Kosong
	// berarti rute itu tidak terdaftar.
	Infrastructure InfrastructureStore
	// CustomersRead melayani customers baca 15 GET (Batch 6). Kosong
	// berarti rute itu tidak terdaftar. Live-status memakai svc
	// Customers existing, traffic-live memakai Routers existing.
	CustomersRead CustomersReadStore
	// CustomersReadDemo = DashboardMode "demo": traffic-live queue
	// mock kosong -> data null persis legacy demo.
	CustomersReadDemo bool
	// CustomersWrite melayani customers mutasi 8 (Batch 7). Kosong
	// berarti rute itu tidak terdaftar. Capture memakai Torch
	// existing in-process; torch kosong = 409 pesan legacy.
	CustomersWrite CustomersWriteStore
	// MapDrawingWrite melayani drawing-layers mutasi 7 (Batch 9),
	// PetaLayersWrite peta layers mutasi 3 (Batch 9). Kosong
	// berarti rute grup itu tidak terdaftar; flag Next
	// GO_MAP_DRAWING_WRITE / GO_PETA_LAYERS_WRITE menentukan
	// trafik publik, independen flag baca Batch 8.
	MapDrawingWrite MapDrawingWriteStore
	PetaLayersWrite PetaLayersWriteStore
	// MapLocationWrite melayani map location 3 + hierarchy 1
	// (Batch 10), PetaLocationWrite peta location/port 2
	// (Batch 10). Kosong berarti rute grup itu tidak terdaftar;
	// flag Next GO_MAP_LOCATION_WRITE / GO_PETA_LOCATION_WRITE
	// menentukan trafik publik, independen flag baca/drawing.
	MapLocationWrite  MapLocationWriteStore
	PetaLocationWrite PetaLocationWriteStore
	// MapInfrastructureWrite melayani map infrastructure mutasi
	// 10 (Batch 11), PetaDevicesWrite peta devices mutasi 6
	// (Batch 11). Kosong berarti rute grup itu tidak terdaftar;
	// flag Next GO_MAP_INFRASTRUCTURE_WRITE /
	// GO_PETA_DEVICES_WRITE menentukan trafik publik, independen
	// flag baca Batch 8.
	MapInfrastructureWrite MapInfrastructureWriteStore
	PetaDevicesWrite       PetaDevicesWriteStore
	// MapCablesRoutesWrite melayani map cables/routes mutasi 6
	// (Batch 12), PetaRoutesWrite peta routes/segments/snap/
	// undo mutasi 6 (Batch 12). Kosong berarti rute grup itu
	// tidak terdaftar; flag Next GO_MAP_CABLES_ROUTES_WRITE /
	// GO_PETA_ROUTES_WRITE menentukan trafik publik,
	// independen flag baca Batch 8.
	MapCablesRoutesWrite MapCablesRoutesWriteStore
	PetaRoutesWrite      PetaRoutesWriteStore
	// ExportReports melayani export/reports/v1-export 6 +
	// v1/data 1 (Batch 13). Kosong berarti rute itu tidak
	// terdaftar; flag Next GO_EXPORT_REPORTS / GO_V1_DATA
	// menentukan trafik publik, independen satu sama lain.
	// v1/audit memakai Fase1 existing (flag GO_V1_AUDIT).
	ExportReports ExportReportsStore
	// ConfigStatus mengaktifkan GET /api/config/status
	// (Batch 13, flag GO_CONFIG_STATUS). Tanpa DB: membaca
	// env proses backend (compose whitelist app+backend).
	ConfigStatus bool
	// ConfigStatusEnv sumber env config/status; kosong =
	// os.Getenv. Tes mengisinya agar canary redaksi tetap.
	ConfigStatusEnv func(string) string
	// TrafficVlans melayani GET /api/traffic/vlans (Batch 14).
	// Kosong berarti rute tidak terdaftar; flag GO_TRAFFIC_VLANS
	// dibaca app (proxy+collector Next mati) dan backend
	// (collector Go hidup) — pengecualian kepemilikan collector.
	TrafficVlans TrafficVlansStore
	// NetworkRead melayani jaringan baca 24 GET (Batch 16:
	// routers/olts/onus/cpe/ont-web settings). Kosong berarti
	// rute tidak terdaftar; 8 flag Next GO_*_READ bawaan mati
	// yang menentukan trafik publik. Routers existing dipakai
	// in-process untuk MikroTik hidup.
	NetworkRead NetworkReadStore
	// NetworkReadDemo = DashboardMode "demo" (mock/simulator
	// legacy routers/olts; CPE memakai env DASHBOARD_DATA
	// mentah persis getGenieacsConfig).
	NetworkReadDemo bool
	// OltActions melayani aksi OLT/ONU/ONT 11 endpoint
	// (Batch 17). Kosong berarti rute tidak terdaftar; 8 flag
	// Next GO_OLT_*/GO_ONU_*/GO_TR069_*/GO_ONT_WEB_* bawaan
	// mati yang menentukan. Mesin OltBind/OntWeb existing
	// dipakai in-process.
	OltActions OltActionsStore
	// OltActionMachine/OltProber: fake tes; kosong = mesin
	// OltBind/OntWeb + transport probe nyata.
	OltActionMachine OltActionMachine
	OltProber        *oltProber
	// RouterCpeActions melayani aksi/probe routers + CPE 7
	// endpoint POST (Batch 18). Kosong berarti rute tidak
	// terdaftar; 6 flag Next GO_CPE_TEST/GO_ROUTER_DISCOVER/
	// GO_ROUTER_TEST/GO_ROUTER_PING/GO_CPE_WIFI/GO_CPE_REBOOT
	// bawaan mati yang menentukan. Routers/RouterPreflight
	// existing dipakai in-process; env GenieACS dari
	// NetworkReadEnv per permintaan.
	RouterCpeActions RouterCpeActionsStore
	// Fake tes Batch 18; kosong = cpe.Client nyata, probe
	// REST nyata, /proc nyata.
	RouterCpeGenieClient func(cfg genieConfig, timeoutMs int) genieNbi
	// Batch20 melayani CRUD OLT/ONU/CPE/ONT + secrets 11
	// endpoint. Kosong berarti rute tidak terdaftar; 6 flag
	// Next GO_ONU_MAP/GO_OLT_MATCH_CHANGES/GO_CPE_TASKS/
	// GO_OLT_CRUD/GO_ONT_WEB_SETTINGS/GO_CPE_SECRETS bawaan
	// mati yang menentukan. Env kunci dibaca per permintaan
	// dari NetworkReadEnv (DEVICE_SECRET/ROUTER_SECRET_KEY).
	Batch20 Batch20Store
	// Fake tes Batch 20; kosong = transport nyata.
	Batch20GenieClient func(cfg genieConfig, timeoutMs int) genieNbi
	Batch20TelnetLogin func(ctx context.Context, host, username, password string) telnetLoginResult
	Batch20OltHTTPTest func(ctx context.Context, host string, port int, tls bool, username, password string) oltHTTP20Result
	Batch20RawNBI      func(ctx context.Context, nbiURL, deviceID string, taskName, parameterValues any) (int, any, error)
	// Batch21 melayani CRUD routers + source-ip + bootstrap
	// 7 endpoint. Kosong berarti rute tidak terdaftar; 3 flag
	// Next GO_ROUTER_SOURCE_IP/GO_ROUTERS_CRUD/
	// GO_ROUTER_BOOTSTRAP bawaan mati yang menentukan.
	// Kunci jalur A dibaca handler dari NetworkReadEnv
	// (DEVICE_SECRET saja); preflight in-process.
	Batch21 Batch21Store
	// Fake tes Batch 21; kosong = transport nyata.
	Batch21Preflight   func(ctx context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult
	Batch21Lookup      func(ctx context.Context, host string) ([]net.IP, error)
	Batch21Dial        func(ctx context.Context, ip net.IP, port int) (net.Conn, error)
	Batch21PublicIP    func(ctx context.Context) *string
	Batch21InContainer *bool
	Batch21SourceUDP   func(ctx context.Context, host string, port int) *string
	// Batch22 melayani anomalies inti 9 endpoint. Kosong
	// berarti rute tidak terdaftar; 5 flag Next
	// GO_ANOMALIES_READ/GO_DIAGNOSTICS_COMPARE/
	// GO_ANOMALIES_DETECT/GO_CUSTOMER_INCIDENTS/
	// GO_ANOMALIES_WRITE bawaan mati yang menentukan.
	// Compare juga butuh Diagnostics existing terisi.
	Batch22 Batch22Store
	// Batch23 melayani alerts + tickets 9 endpoint. Kosong
	// berarti rute tidak terdaftar; 4 flag Next
	// GO_ALERTS_READ/GO_ALERTS_TICKET/GO_ALERTS_HANDLE/
	// GO_ALERTS_NOTIFY bawaan mati yang menentukan.
	// WHATSAPP_API_KEY/DASHBOARD_DATA dibaca handler dari
	// NetworkReadEnv per permintaan; diagnosa tiket memakai
	// Diagnostics existing in-process.
	Batch23 Batch23Store
	// Fake tes Batch 23; kosong = gateway fonnte nyata
	// (simulasi legacy bila WHATSAPP_API_KEY kosong).
	Batch23WASender func(ctx context.Context, apiKey, target, message string) WASendResult23
	// Batch24 melayani billing baca 9 GET. Kosong berarti
	// rute tidak terdaftar; 6 flag Next GO_BILLING_READ/
	// GO_BILLING_RUNSNET_READ/GO_BILLING_INVOICE_WA/
	// GO_BILLING_RUNSNET_SETTINGS/GO_BILLING_MISMATCH_READ/
	// GO_BILLING_RUNSNET_LIVE bawaan mati yang menentukan.
	// Overview/history memakai Billing/BillingNextRun
	// existing (Reader+scheduler) bila terisi.
	Batch24 Batch24Store
	// Batch25 melayani billing mutasi 11 endpoint. Kosong
	// berarti rute tidak terdaftar; 6 flag Next
	// GO_BILLING_MISMATCH_WRITE/GO_BILLING_SYNC/
	// GO_BILLING_RUNSNET_SETTINGS_WRITE/GO_BILLING_TEST/
	// GO_BILLING_RUNSNET_SETTINGS_TEST/
	// GO_BILLING_RUNSNET_SYNC bawaan mati yang menentukan.
	// Store wajib membungkus Batch24Store yang sama (Map
	// mismatch bersama); billing/sync memakai
	// BillingTrigger existing, billing/test DeviceProber
	// existing, env BILLING_*/DASHBOARD_DATA dari
	// NetworkReadEnv per permintaan.
	Batch25 Batch25Store
	// Batch26 melayani payment 6 endpoint. Kosong
	// berarti rute tidak terdaftar; 5 flag Next
	// GO_PAYMENT_METHODS_READ/GO_PAYMENT_METHODS_WRITE/
	// GO_KASIR_CUSTOMERS_PUT/GO_KASIR_SYNC/
	// GO_BOT_PAYMENT_PROOF bawaan mati yang menentukan.
	// Store membungkus Batch25Store yang sama; env Kasir/
	// brand/verify dibaca store per panggilan dari env
	// proses backend (Q6/Q7 blocker flag).
	Batch26 Batch26Store
	// Batch27 shadow bot internal (0 endpoint publik):
	// rute POST /internal/bot/shadow hanya terdaftar
	// bila Batch27ShadowEnabled (backend GO_BOT_SHADOW
	// literal "1") + store + guard terisi; flag mati =
	// rute absen 404. GO_BOT_DEDUPE app-saja, backend
	// tidak membacanya.
	Batch27              Batch27ShadowStore
	Batch27ShadowEnabled bool
	// Batch28 melayani bot baca/admin 14 GET. Kosong
	// berarti rute tidak terdaftar; 6 flag Next
	// GO_BOT_READ_BILLING/GO_BOT_READ_ADMIN/
	// GO_BOT_READ_QUEUE/GO_BOT_READ_REMINDER/
	// GO_BOT_READ_SETTINGS/GO_BOT_INVOICE_IMAGE bawaan
	// mati literal "1" app-saja yang menentukan.
	// Store membungkus Batch26Store yang sama; env
	// brand/verify/secret proses backend (Q2/Q7).
	Batch28 Batch28Store
	// Batch29 melayani bot mutasi non-inbound 11
	// endpoint. Kosong berarti rute tidak terdaftar;
	// 6 flag Next GO_BOT_WRITE_SESSIONS/PHONES/
	// SETTINGS/QUERY/NOTICES/OUTBOX bawaan mati
	// literal "1" app-saja yang menentukan. Store
	// membungkus Batch28Store yang sama; env secret/
	// brand/verify proses backend (Q8 receipts).
	Batch29 Batch29Store
	// Batch30 melayani WhatsApp + v1/wa 12 endpoint.
	// Kosong berarti rute tidak terdaftar; 6 flag Next
	// GO_WHATSAPP_READ/GO_WHATSAPP_RECIPIENTS/
	// GO_V1_WA_READ/GO_V1_WA_SEND/GO_WHATSAPP_SEND/
	// GO_WHATSAPP_RETRY bawaan mati literal "1"
	// app-saja yang menentukan (send+logs POST satu
	// grup, retry terakhir). Store membungkus
	// Batch29Store yang sama; WHATSAPP_API_KEY dibaca
	// handler dari NetworkReadEnv per permintaan
	// (mock suntik Batch23WASender yang sama), env
	// secret/brand/verify/RunsNet proses backend
	// wajib sama app sebelum flag kirim/v1 (Q5/Q6).
	Batch30 Batch30Store
	// Batch31 melayani bot inbound cutover 1 endpoint
	// POST /api/bot/inbound. Kosong berarti rute tidak
	// terdaftar; flag Next GO_BOT_INBOUND bawaan mati
	// literal "1" app-saja yang menentukan, paling
	// akhir sesudah shadow + dedupe. Store membungkus
	// Batch30Store yang sama; env GenieACS/Kasir/
	// brand/BOT_PACKAGE_INFO/RunsNet proses backend
	// wajib sama app sebelum flag (Q9).
	Batch31 Batch31Store
	// Batch32 melayani onboarding 10 endpoint-method.
	// Kosong berarti rute tidak terdaftar; 3 flag Next
	// GO_ONBOARDING_READ/WRITE/MIKROTIK bawaan mati
	// literal "1" app-saja yang menentukan (mikrotik
	// probe terakhir). Env mode-live/integrasi/mikrotik
	// proses backend wajib sama efektif app sebelum
	// flag (Q9); kredensial probe hanya transit.
	Batch32 Batch32Store
	// Batch32Preflight suntik tes probe onboarding;
	// kosong = Batch21Preflight/preflighter existing.
	Batch32Preflight func(ctx context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult
	// Batch33 melayani settings/api-keys/realtime-ticket
	// 9 endpoint-method. Kosong berarti rute tidak
	// terdaftar; 5 flag Next GO_SETTINGS_READ/
	// GO_REALTIME_TICKET/GO_API_KEYS_READ/
	// GO_SETTINGS_WRITE/GO_API_KEYS_WRITE bawaan mati
	// literal "1" app-saja yang menentukan (api-keys
	// write terakhir). Batch33Tokens nil =
	// REALTIME_TOKEN_SECRET absen, tiket 503 persis
	// legacy; BACKEND_URL/BETTER_AUTH_URL dibaca dari
	// NetworkReadEnv per permintaan, nilai efektif
	// wajib sama app sebelum flag (Q6).
	Batch33       Batch33Store
	Batch33Tokens *auth.Tokens
	// Batch34 melayani migrations 7 endpoint-method.
	// Kosong berarti rute tidak terdaftar; 6 flag Next
	// GO_MIGRATIONS_STATUS/READ/VERSION_READ/VERIFY/
	// VERSION_APPLY/RUN bawaan mati literal "1"
	// app-saja yang menentukan (run terakhir).
	// APP_VERSION/NEXT_PUBLIC_APP_VERSION dibaca dari
	// NetworkReadEnv per permintaan, nilai efektif
	// wajib sama app sebelum flag (Q8); katalog SQL
	// embed salinan byte-identik drizzle/ atau folder
	// DRIZZLE_MIGRATIONS_DIR store.
	Batch34 Batch34Store
	// Batch35 melayani transfer + sheets-agent 5
	// endpoint-method. Kosong berarti rute tidak
	// terdaftar; 3 flag Next GO_TRANSFER_READ/
	// GO_TRANSFER_RUN/GO_SHEETS_AGENT bawaan mati
	// literal "1" app-saja yang menentukan
	// (sheets-agent tanpa auth terakhir, Q2).
	// Env transfer/sheets proses backend wajib
	// sama efektif app sebelum flag (Q6), secret
	// tidak disalin.
	Batch35 Batch35Store
	// Batch36 deploy baca + OPTIONS 18 endpoint;
	// 5 flag GO_DEPLOY_* app-saja literal "1"
	// (access-info terakhir Q4), guard 5 kelas
	// persis legacy bukan hanya developer.
	Batch36 Batch36Store
	// Batch37 deploy mutasi/SSH/execute/rollback 15
	// endpoint; 9 flag GO_DEPLOY_* app-saja literal
	// "1" (execute terakhir), guard 3 kelas persis
	// legacy, audit nol 15/15. Store yang sama
	// dengan Batch36 (in-memory/single-flight era
	// Go konsisten).
	Batch37                Batch37Store
	RouterCpeDiscoverProbe func(ctx context.Context, ip string, port int, tls bool) *restProbe
	RouterCpeReadProc      func(path string) ([]byte, error)
	// NetworkReadEnv sumber env CPE/config; kosong =
	// os.Getenv. Nilai env tidak dicatat di log.
	NetworkReadEnv func(string) string
	// MapRead melayani map baca 21 GET (Batch 8), PetaRead peta
	// baca 6 GET (Batch 8). Kosong berarti rute grup itu tidak
	// terdaftar; dua grup independen, flag Next GO_MAP_READ /
	// GO_PETA_READ yang menentukan trafik publik.
	MapRead  MapReadStore
	PetaRead PetaReadStore
	// BillingWA melayani GET /api/billing/invoice-wa (Antrean Kirim,
	// flag Next GO_BILLING_WA). Kosong berarti rute tidak terdaftar.
	BillingWA BillingWAStore
	// Now adalah jam untuk jawaban yang memuat waktu (nextRunAt pada endpoint
	// billing). Bawaannya time.Now; tes mengisinya agar jawabannya tetap. Pemeriksaan
	// tiket tetap memakai jam sistem.
	Now func() time.Time
}

type healthResponse struct {
	Status        string `json:"status"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
}

type errorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

// NewHandler membangun router lengkap dengan middleware.
func NewHandler(opts Options) http.Handler {
	started := time.Now()
	mux := http.NewServeMux()

	// Batch 38: /api/health tanpa syarat persis /healthz
	// (tanpa store/guard/Options), paritas legacy Next.
	mux.HandleFunc("/api/health", handleHealthBatch38)

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method_not_allowed"})
			return
		}
		writeJSON(w, http.StatusOK, healthResponse{
			Status:        "ok",
			Version:       opts.Version,
			UptimeSeconds: int64(time.Since(started).Seconds()),
		})
	})

	if opts.Netflow != nil {
		mux.HandleFunc("/healthz/netflow", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method_not_allowed"})
				return
			}
			writeJSON(w, http.StatusOK, opts.Netflow.Health())
		})
	}

	if opts.WebSocket != nil {
		mux.Handle("/ws", opts.WebSocket)
	}

	if opts.PPPWebhook != nil {
		mux.Handle("/hooks/ppp", opts.PPPWebhook)
	}
	if opts.Auth != nil {
		authMux := http.NewServeMux()
		opts.Auth.Register(authMux)
		mux.Handle("/api/v1/auth/", withCORSMethods(opts.AllowedOrigins, "GET, HEAD, POST, OPTIONS", authMux))
	}

	if opts.Verifier != nil && opts.Fase1 != nil {
		registerFase1(mux, opts)
	}

	// Batch 2 pilot Jalur A: per domain terpisah, hanya bila guard dan
	// store domain itu terisi. Store tanpa guard tidak pernah dilayani
	// tanpa auth: rute absen + peringatan satu baris.
	if opts.Notes != nil {
		if opts.Guard != nil {
			registerNotes(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute notes Batch 2 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Tutorial != nil {
		if opts.Guard != nil {
			registerTutorial(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute tutorial Batch 2 tidak didaftarkan: guard kosong")
		}
	}
	// Batch 3 Jalur A: pola sama per domain.
	if opts.Thresholds != nil {
		if opts.Guard != nil {
			registerThresholds(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute thresholds Batch 3 tidak didaftarkan: guard kosong")
		}
	}
	if opts.FeatureMarkers != nil {
		if opts.Guard != nil {
			registerFeatureMarkers(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute feature-markers Batch 3 tidak didaftarkan: guard kosong")
		}
	}

	// Batch 4 Jalur A: pola sama per domain.
	if opts.Devices != nil {
		if opts.Guard != nil {
			registerDevices(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute devices Batch 4 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Alignment != nil {
		if opts.Guard != nil {
			registerAlignment(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute alignment Batch 4 tidak didaftarkan: guard kosong")
		}
	}
	// Batch 5 Jalur A: pola sama per domain.
	if opts.Infrastructure != nil {
		if opts.Guard != nil {
			registerInfrastructure(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute infrastructure Batch 5 tidak didaftarkan: guard kosong")
		}
	}
	// Batch 6+7 Jalur A: pola sama per domain. Registrasi write
	// menggantikan stub 405 Batch 6 terkait (path sama), jadi
	// keduanya dikoordinasikan di sini.
	readRegistered := opts.CustomersRead != nil && opts.Guard != nil
	writeRegistered := opts.CustomersWrite != nil && opts.Guard != nil
	if opts.CustomersRead != nil {
		if opts.Guard != nil {
			registerCustomersRead(mux, opts, writeRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute customers-read Batch 6 tidak didaftarkan: guard kosong")
		}
	}
	if opts.CustomersWrite != nil {
		if opts.Guard != nil {
			registerCustomersWrite(mux, opts, readRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute customers-write Batch 7 tidak didaftarkan: guard kosong")
		}
	}

	// Batch 8+9: stub 405 path sama dikoordinasikan antar grup
	// baca/tulis (Allow gabungan, pola customers Batch 6+7).
	mapReadRegistered := opts.MapRead != nil && opts.Guard != nil
	drawingWriteRegistered := opts.MapDrawingWrite != nil && opts.Guard != nil
	petaReadRegistered := opts.PetaRead != nil && opts.Guard != nil
	petaWriteRegistered := opts.PetaLayersWrite != nil && opts.Guard != nil
	locationWriteRegistered := opts.MapLocationWrite != nil && opts.Guard != nil
	infraWriteRegistered := opts.MapInfrastructureWrite != nil && opts.Guard != nil
	cablesRoutesWriteRegistered := opts.MapCablesRoutesWrite != nil && opts.Guard != nil
	if opts.MapDrawingWrite != nil {
		if opts.Guard != nil {
			registerMapDrawingWrite(mux, opts, mapReadRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute map-drawing-write Batch 9 tidak didaftarkan: guard kosong")
		}
	}
	if opts.PetaLayersWrite != nil {
		if opts.Guard != nil {
			registerPetaLayersWrite(mux, opts, petaReadRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute peta-layers-write Batch 9 tidak didaftarkan: guard kosong")
		}
	}

	if opts.MapRead != nil {
		if opts.Guard != nil {
			registerMapRead(mux, opts, drawingWriteRegistered, locationWriteRegistered, infraWriteRegistered, cablesRoutesWriteRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute map-read Batch 8 tidak didaftarkan: guard kosong")
		}
	}
	if opts.PetaRead != nil {
		if opts.Guard != nil {
			registerPetaRead(mux, opts, petaWriteRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute peta-read Batch 8 tidak didaftarkan: guard kosong")
		}
	}
	if opts.BillingWA != nil {
		if opts.Guard != nil {
			registerBillingWA(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute billing-wa tidak didaftarkan: guard kosong")
		}
	}
	if opts.MapLocationWrite != nil {
		if opts.Guard != nil {
			registerMapLocationWrite(mux, opts, mapReadRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute map-location-write Batch 10 tidak didaftarkan: guard kosong")
		}
	}
	if opts.PetaLocationWrite != nil {
		if opts.Guard != nil {
			registerPetaLocationWrite(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute peta-location-write Batch 10 tidak didaftarkan: guard kosong")
		}
	}
	if opts.MapInfrastructureWrite != nil {
		if opts.Guard != nil {
			registerMapInfrastructureWrite(mux, opts, mapReadRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute map-infrastructure-write Batch 11 tidak didaftarkan: guard kosong")
		}
	}
	if opts.PetaDevicesWrite != nil {
		if opts.Guard != nil {
			registerPetaDevicesWrite(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute peta-devices-write Batch 11 tidak didaftarkan: guard kosong")
		}
	}
	if opts.MapCablesRoutesWrite != nil {
		if opts.Guard != nil {
			registerMapCablesRoutesWrite(mux, opts, mapReadRegistered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute map-cables-routes-write Batch 12 tidak didaftarkan: guard kosong")
		}
	}
	if opts.PetaRoutesWrite != nil {
		if opts.Guard != nil {
			registerPetaRoutesWrite(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute peta-routes-write Batch 12 tidak didaftarkan: guard kosong")
		}
	}
	// Batch 13 Jalur A di mux induk: pola spesifik
	// /api/v1/export|audit|data menang subtree dashboard
	// bertiket /api/v1/ di bawah, auth guard sesi/api-key.
	if opts.ExportReports != nil {
		if opts.Guard != nil {
			registerExportReports(mux, opts)
			registerV1Data(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute export-reports/v1-data Batch 13 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Fase1 != nil {
		if opts.Guard != nil {
			registerV1Audit(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute v1-audit Batch 13 tidak didaftarkan: guard kosong")
		}
	}
	if opts.TrafficVlans != nil {
		if opts.Guard != nil {
			registerTrafficVlans(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute traffic-vlans Batch 14 tidak didaftarkan: guard kosong")
		}
	}
	// Batch 15 Jalur A diagnostics 6 di mux induk; mesin v1
	// bertiket + auto di bawah tidak berubah. Diagnostics
	// terisi tapi guard kosong = rute absen + warn (flag
	// menyala = proxy 502 eksplisit, tanpa fallback).
	if opts.Diagnostics != nil {
		if opts.Guard != nil {
			registerAnomaliesDiagnostics(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute diagnostics Batch 15 tidak didaftarkan: guard kosong")
		}
	}
	if opts.NetworkRead != nil {
		if opts.Guard != nil {
			registerNetworkRead(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute network-read Batch 16 tidak didaftarkan: guard kosong")
		}
	}
	if opts.OltActions != nil {
		if opts.Guard != nil {
			registerOltActions(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute olt-actions Batch 17 tidak didaftarkan: guard kosong")
		}
	}
	if opts.RouterCpeActions != nil {
		if opts.Guard != nil {
			registerRouterCpeActions(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute router-cpe-actions Batch 18 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch20 != nil {
		if opts.Guard != nil {
			registerBatch20(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch20 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch22 != nil {
		if opts.Guard != nil {
			registerBatch22(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch22 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch23 != nil {
		if opts.Guard != nil {
			registerBatch23(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch23 tidak didaftarkan: guard kosong")
		}
	}
	batch25Registered := opts.Batch25 != nil && opts.Guard != nil
	if opts.Batch24 != nil {
		if opts.Guard != nil {
			registerBatch24(mux, opts, batch25Registered)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch24 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch25 != nil {
		if opts.Guard != nil {
			registerBatch25(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch25 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch26 != nil {
		if opts.Guard != nil {
			registerBatch26(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch26 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch27ShadowEnabled {
		if opts.Batch27 != nil && opts.Guard != nil {
			registerBatch27(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute shadow batch27 tidak didaftarkan: store/guard kosong")
		}
	}
	if opts.Batch28 != nil {
		if opts.Guard != nil {
			registerBatch28(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch28 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch29 != nil {
		if opts.Guard != nil {
			registerBatch29(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch29 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch30 != nil {
		if opts.Guard != nil {
			registerBatch30(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch30 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch31 != nil {
		if opts.Guard != nil {
			registerBatch31(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch31 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch32 != nil {
		if opts.Guard != nil {
			registerBatch32(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch32 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch33 != nil {
		if opts.Guard != nil {
			registerBatch33(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch33 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch34 != nil {
		if opts.Guard != nil {
			registerBatch34(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch34 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch35 != nil {
		if opts.Guard != nil {
			registerBatch35(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch35 tidak didaftarkan: guard kosong")
		}
	}
	if opts.Batch36 != nil {
		if opts.Guard != nil {
			registerBatch36(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch36 tidak didaftarkan: store/guard kosong")
		}
	}
	if opts.Batch37 != nil {
		if opts.Guard != nil {
			registerBatch37(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute batch37 tidak didaftarkan: store/guard kosong")
		}
	}

	if opts.ConfigStatus {
		if opts.Guard != nil {
			registerConfigStatus(mux, opts)
		} else if opts.Logger != nil {
			opts.Logger.Warn("rute config-status Batch 13 tidak didaftarkan: guard kosong")
		}
	}

	if opts.Data != nil && opts.Verifier != nil {
		// Rute billing didaftarkan lebih dulu pada mux induk; sisanya (dan semua
		// 404 di bawah /api/v1/) dilayani mux dashboard.
		api := http.NewServeMux()
		registerDiagnostics(api, opts.Diagnostics, opts.Verifier)
		billingAPI := newBillingAPI(opts.Billing, opts.BillingNextRun, opts.Logger)
		billingAPI.trigger = opts.BillingTrigger
		if opts.Now != nil {
			billingAPI.now = opts.Now
		}
		billingAPI.register(api)
		if opts.OltBind != nil {
			opts.OltBind.register(api)
		}
		if opts.OntWeb != nil {
			opts.OntWeb.register(api)
		}
		if opts.Cpe != nil {
			opts.Cpe.register(api)
		}
		if opts.Scanner != nil {
			opts.Scanner.register(api)
		}
		if opts.Customers != nil {
			opts.Customers.register(api)
		}
		if opts.Telemetry != nil {
			api.Handle("/api/v1/dashboard/vlans/history", readOnly(func(w http.ResponseWriter, r *http.Request) {
				if _, err := parseQuery(r); err != nil {
					badRequest(w, err)
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[[]wire.VlanHistory]{Data: opts.Telemetry.VlanHistory()})
			}))
			api.Handle("/api/v1/dashboard/telemetry", readOnly(func(w http.ResponseWriter, r *http.Request) {
				if _, err := parseQuery(r); err != nil {
					badRequest(w, err)
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[wire.Telemetry]{Data: opts.Telemetry.Latest()})
			}))
		}
		if opts.DashboardPanels != nil {
			newDashboardPanelsAPI(opts.DashboardPanels).register(api)
		}
		if opts.OpticalHistory != nil {
			opticalHistoryAPI{source: opts.OpticalHistory}.register(api)
		}
		if opts.Sla != nil {
			slaAPI{source: opts.Sla}.register(api)
		}
		if opts.Cuaca != nil {
			cuacaAPI{source: opts.Cuaca}.register(api)
		}
		if opts.Inventaris != nil {
			inventarisAPI{source: opts.Inventaris}.register(api)
		}
		if opts.NetflowQuery != nil {
			api.Handle("/api/v1/netflow/summary", readOnly(func(w http.ResponseWriter, r *http.Request) {
				q, err := parseQuery(r, "range", "router_id")
				if err != nil {
					badRequest(w, err)
					return
				}
				rangeStr := q.Get("range")
				routerID := q.Get("router_id")
				res, err := opts.NetflowQuery.Summary(r.Context(), rangeStr, routerID)
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
					return
				}
				writeJSONGzip(w, r, http.StatusOK, dataResponse[*netflow.SummaryData]{Data: res})
			}))
			api.Handle("/api/v1/netflow/top-talkers", readOnly(func(w http.ResponseWriter, r *http.Request) {
				q, err := parseQuery(r, "range", "router_id", "limit")
				if err != nil {
					badRequest(w, err)
					return
				}
				rangeStr := q.Get("range")
				routerID := q.Get("router_id")
				limit, err := intParam(q, "limit", 10, 1, 100)
				if err != nil {
					badRequest(w, err)
					return
				}
				res, err := opts.NetflowQuery.TopTalkers(r.Context(), rangeStr, routerID, limit)
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
					return
				}
				writeJSONGzip(w, r, http.StatusOK, dataResponse[[]netflow.TopTalkerRecord]{Data: res})
			}))
			api.Handle("/api/v1/netflow/customers/usage", readOnly(func(w http.ResponseWriter, r *http.Request) {
				q, err := parseQuery(r, "range", "limit")
				if err != nil {
					badRequest(w, err)
					return
				}
				rangeStr := q.Get("range")
				limit, err := intParam(q, "limit", 50, 1, 500)
				if err != nil {
					badRequest(w, err)
					return
				}
				res, err := opts.NetflowQuery.CustomerUsage(r.Context(), rangeStr, limit)
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
					return
				}
				writeJSONGzip(w, r, http.StatusOK, dataResponse[[]netflow.CustomerUsageRecord]{Data: res})
			}))
			api.Handle("/api/v1/netflow/sessions", readOnly(func(w http.ResponseWriter, r *http.Request) {
				q, err := parseQuery(r, "range", "router_id", "customer_id", "pon_port", "protocol", "q", "limit", "offset")
				if err != nil {
					badRequest(w, err)
					return
				}
				// Frontend memuat 5.000 baris bucket untuk 13 tab NetFlow
				// (loadNetflow limit=5000, Reader mendukung maks 5000).
				// Batas 500 membuat setiap polling sessions 400 dan semua
				// tab kosong walau bucket ada di database.
				limit, err := intParam(q, "limit", 50, 1, 5000)
				if err != nil {
					badRequest(w, err)
					return
				}
				offset, err := intParam(q, "offset", 0, 0, 1000000)
				if err != nil {
					badRequest(w, err)
					return
				}
				filter := netflow.SessionFilter{
					RangeStr:   q.Get("range"),
					RouterID:   q.Get("router_id"),
					CustomerID: q.Get("customer_id"),
					PonPort:    q.Get("pon_port"),
					Protocol:   q.Get("protocol"),
					Query:      q.Get("q"),
					Limit:      limit,
					Offset:     offset,
				}
				res, err := opts.NetflowQuery.Sessions(r.Context(), filter)
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
					return
				}
				writeJSONGzip(w, r, http.StatusOK, dataResponse[[]netflow.SessionRecord]{Data: res})
			}))
			api.Handle("/api/v1/netflow/sites", readOnly(func(w http.ResponseWriter, r *http.Request) {
				q, err := parseQuery(r, "range", "router_id", "customer_id", "customer_name")
				if err != nil {
					badRequest(w, err)
					return
				}
				res, err := opts.NetflowQuery.Sites(r.Context(), q.Get("range"), q.Get("router_id"), q.Get("customer_id"), q.Get("customer_name"))
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
					return
				}
				writeJSONGzip(w, r, http.StatusOK, dataResponse[*netflow.SitesData]{Data: res})
			}))
		}
		if opts.Netflow != nil {
			api.Handle("/api/v1/netflow/status", readOnly(func(w http.ResponseWriter, r *http.Request) {
				if _, err := parseQuery(r); err != nil {
					badRequest(w, err)
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[netflow.ReceiverHealth]{Data: opts.Netflow.Health()})
			}))
			api.Handle("/api/v1/netflow/exporters", readOnly(func(w http.ResponseWriter, r *http.Request) {
				if _, err := parseQuery(r); err != nil {
					badRequest(w, err)
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[[]netflow.ExporterStatus]{Data: opts.Netflow.Exporters()})
			}))
		}
		if opts.Torch != nil && opts.Verifier != nil {
			api.Handle("/api/v1/netflow/torch", requirePerm(opts.Verifier, "capture:run", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method_not_allowed"})
					return
				}
				identity, _ := identityFrom(r.Context())
				var req struct {
					CustomerID      string `json:"customerId"`
					DurationSeconds int    `json:"durationSeconds"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					badRequest(w, err)
					return
				}
				if req.CustomerID == "" {
					badRequest(w, errors.New("customerId wajib"))
					return
				}
				if req.DurationSeconds != 15 && req.DurationSeconds != 30 && req.DurationSeconds != 60 {
					badRequest(w, errors.New("durationSeconds harus 15, 30, atau 60"))
					return
				}
				res, err := opts.Torch.RunCapture(r.Context(), netflow.TorchCaptureInput{
					CustomerID:      req.CustomerID,
					DurationSeconds: req.DurationSeconds,
					UserID:          identity.UserID,
					RecordedBy:      identity.UserID,
				})
				if err != nil {
					opts.Logger.Error("torch run capture gagal", "error", err)
					if errors.Is(err, netflow.ErrCustomerOffline) {
						writeJSON(w, http.StatusConflict, errorResponse{Error: "customer_offline", Message: "Pelanggan sedang offline (sesi PPPoE tidak aktif)"})
						return
					}
					if strings.Contains(err.Error(), "not enough permissions") {
						writeJSON(w, http.StatusBadGateway, errorResponse{Error: "router_permission_denied", Message: "RouterOS menolak izin (not enough permissions). Pastikan grup user API memiliki izin: read,write,test,sniff,api,rest-api."})
						return
					}
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[*netflow.TorchCaptureResult]{Data: res})
			})))
		}
		if opts.RouterPreflight != nil {
			api.Handle("POST /api/v1/routers/preflight", requirePerm(opts.Verifier, "router:manage", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in routerproxy.PreflightInput
				dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&in); err != nil || strings.TrimSpace(in.Host) == "" || strings.TrimSpace(in.Username) == "" {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request", Message: "host dan username wajib"})
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[routerproxy.PreflightResult]{Data: opts.RouterPreflight.Preflight(r.Context(), in)})
			})))
		}
		if opts.Routers != nil {
			// Gerbang baca-saja: Next.js mengirim path /rest/... dan filter query.
			api.HandleFunc("GET /api/v1/routers/{id}/service", func(w http.ResponseWriter, r *http.Request) {
				routerID := r.PathValue("id")
				service := r.URL.Query().Get("name")
				if routerID == "" || (service != "www" && service != "api") {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request", Message: "id router dan name (www/api) wajib"})
					return
				}
				address, err := opts.Routers.ServiceAddress(r.Context(), routerID, service)
				if err != nil {
					writeJSON(w, http.StatusBadGateway, errorResponse{Error: "router_service_failed", Message: err.Error()})
					return
				}
				writeJSON(w, http.StatusOK, dataResponse[struct {
					Address string `json:"address"`
				}]{Data: struct {
					Address string `json:"address"`
				}{Address: address}})
			})
			api.HandleFunc("GET /api/v1/routers/{id}/read", func(w http.ResponseWriter, r *http.Request) {
				routerID := r.PathValue("id")
				restPath := r.URL.Query().Get("path")
				if routerID == "" || !strings.HasPrefix("/"+strings.TrimPrefix(restPath, "/"), "/rest/") {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request", Message: "id router dan path /rest/ wajib"})
					return
				}
				data, err := opts.Routers.Read(r.Context(), routerID, restPath, r.URL.Query())
				if err != nil {
					writeJSON(w, http.StatusBadGateway, errorResponse{Error: "router_read_failed", Message: err.Error()})
					return
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write(data)
			})
			api.HandleFunc("POST /api/v1/routers/{id}/measure", func(w http.ResponseWriter, r *http.Request) {
				routerID := r.PathValue("id")
				var req struct {
					Path string         `json:"path"`
					Body map[string]any `json:"body"`
				}
				dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&req); err != nil || routerID == "" || req.Path == "" {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request", Message: "id router dan path wajib"})
					return
				}
				data, err := opts.Routers.Measure(r.Context(), routerID, req.Path, req.Body)
				if err != nil {
					writeJSON(w, http.StatusBadGateway, errorResponse{Error: "router_measure_failed", Message: err.Error()})
					return
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write(data)
			})
		}
		api.Handle("/", newDashboardMux(opts.Data, newHistoryAPI(opts.History, opts.Logger)))
		// CORS paling luar agar preflight (yang tidak membawa tiket) bisa lewat.
		mux.Handle("/api/v1/", withCORS(opts.AllowedOrigins, requireTicket(opts.Verifier, api)))
	}
	// Ingest log VPS (token env, pola terpanjang menang atas /api/v1/).
	if opts.DashboardPanels != nil {
		RegisterDashboardIngest(mux, opts.DashboardPanels)
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not_found"})
	})

	return logRequests(opts.Logger, secureHeaders(mux))
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// Error saat menulis berarti klien sudah pergi; tidak ada yang bisa diperbaiki.
	_ = json.NewEncoder(w).Encode(body)
}

// writeJSONGzip untuk payload besar (Situs 24 jam ±3,9 MB mentah):
// gzip memangkas transfer ±85% supaya frontend tidak menunggu/
// jatuh ke cadangan. Klien tanpa Accept-Encoding gzip tetap JSON biasa.
func writeJSONGzip(w http.ResponseWriter, r *http.Request, status int, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if len(raw) > 4096 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		var buf bytes.Buffer
		gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		_, _ = gz.Write(raw)
		_ = gz.Close()
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
		w.WriteHeader(status)
		_, _ = w.Write(buf.Bytes())
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}
