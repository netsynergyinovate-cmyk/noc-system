// Command server menjalankan backend NOC ISP: pengumpul data, rule engine,
// dan WebSocket hub untuk dashboard.
package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"noc-isp/backend/internal/archive"
	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/billing"
	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/config"
	"noc-isp/backend/internal/cpe"
	"noc-isp/backend/internal/cuaca"
	"noc-isp/backend/internal/customers"
	"noc-isp/backend/internal/diagnostics"
	"noc-isp/backend/internal/engine"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/httpapi"
	"noc-isp/backend/internal/hub"
	"noc-isp/backend/internal/inventaris"
	"noc-isp/backend/internal/lite"
	"noc-isp/backend/internal/netflow"
	"noc-isp/backend/internal/olt"
	"noc-isp/backend/internal/ontweb"
	"noc-isp/backend/internal/optical"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/scanner"
	"noc-isp/backend/internal/sla"
	"noc-isp/backend/internal/state"
	"noc-isp/backend/internal/store"
	"noc-isp/backend/internal/telemetry"
	"noc-isp/backend/internal/wire"
)

// version diisi saat build: go build -ldflags "-X main.version=1.0.0".
var version = "dev"

// shutdownGrace adalah batas waktu menunggu permintaan berjalan saat berhenti.
const shutdownGrace = 10 * time.Second

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "backend berhenti karena error:", err)
		os.Exit(1)
	}
}

func run() error {
	// BACKUP Lite tahap 1: bercabang PALING AWAL, sebelum konfigurasi dan
	// collector/scheduler/syslog/netflow/billing watcher apa pun dibuat.
	// Proses Lite hanya HTTP baca (nol collector dobel, nol tulis DB).
	// Tanpa LITE_MODE=1 perilaku existing di bawah tidak berubah sama sekali.
	if strings.TrimSpace(os.Getenv("LITE_MODE")) == "1" {
		return lite.Run()
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("baca konfigurasi: %w", err)
	}
	// Konfigurasi billing diperiksa sekarang, sebelum ada yang berjalan, supaya
	// setengah konfigurasi atau menit yang salah menghentikan backend dengan
	// pesan yang jelas seperti kesalahan konfigurasi lainnya.
	billingCfg, err := loadBillingSettings(os.Getenv)
	if err != nil {
		return fmt.Errorf("baca konfigurasi billing: %w", err)
	}
	// Dibaca sekali di sini (bukan di dalam startRouterPolling) karena dipakai
	// DUA tempat: AutoBinder (pengikatan ONU baru) dan endpoint manual
	// POST .../tr069-bind (profileID-nya harus sama).
	bindCfg, err := olt.AutoBindConfigFromEnv(os.Getenv)
	if err != nil {
		// Tidak menghentikan backend: fitur ini opsional dan bawaannya mati;
		// salah ketik di env hanya berarti fitur tetap mati, dicatat jelas.
		fmt.Fprintln(os.Stderr, "peringatan: konfigurasi pengikatan TR-069 tidak valid, fitur dimatikan:", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Data jaringan di memori; collector mengisinya pada task berikutnya.
	manager := state.NewManager()
	apiOptions := httpapi.Options{Logger: logger, Version: version, AllowedOrigins: cfg.AllowedOrigins}
	// Cuaca header dashboard (backend Go penuh): BMKG Tunggal Jaya +
	// frame radar real, tanpa database.
	apiOptions.Cuaca = cuaca.NewService(logger)
	// notify memberi tahu hub bila status pelanggan berubah; tanpa hub (WebSocket
	// mati) perubahan tetap tersimpan di state.
	notify := func(state.Change) {}
	// publishEvents mengirim gangguan yang mulai atau selesai ke dashboard.
	publishEvents := func([]wire.Event) {}
	// publishTelemetry mengirim resource router, OLT, latensi, optik, dan alert ke dashboard.
	publishTelemetry := func(wire.Telemetry) {}
	// realtimeTokens dipakai hub/verifier + penerbit tiket
	// Batch 33 yang sama; nil = secret absen (tiket 503).
	var realtimeTokens *auth.Tokens
	if cfg.RealtimeSecret == "" {
		logger.Warn("WebSocket dan REST /api/v1 dimatikan: isi REALTIME_TOKEN_SECRET untuk mengaktifkannya")
	} else {
		tokens, err := auth.NewTokens(cfg.RealtimeSecret)
		if err != nil {
			return fmt.Errorf("siapkan tiket login: %w", err)
		}
		realtimeTokens = tokens
		dashboardHub := hub.New(manager, hub.Options{
			Verifier:       tokens,
			Logger:         logger,
			AllowedOrigins: cfg.AllowedOrigins,
			// Perubahan online/offline sampai ke dashboard dalam ~0,1 detik,
			// tidak menunggu delta per detik.
			StatusFlush: 100 * time.Millisecond,
		})
		go dashboardHub.Run(ctx)
		notify = dashboardHub.NotifyChange
		publishEvents = dashboardHub.PublishEvents
		publishTelemetry = dashboardHub.PublishTelemetry
		apiOptions.WebSocket = dashboardHub
		apiOptions.Data = manager
		apiOptions.Verifier = tokens
		apiOptions.AllowedOrigins = cfg.AllowedOrigins
		apiOptions.RouterPreflight = routerproxy.NewPreflighter(logger)
	}

	// Telemetri dashboard (resource router, OLT, VLAN PON, latensi, optik, alert): dihitung
	// di sini dan didorong ke browser lewat hub; browser tidak melakukan polling. Database
	// dipasang di bawah bila ada.
	telemetrySvc := telemetry.New(telemetry.Options{Source: manager, Logger: logger, Publish: publishTelemetry, ExtraTargets: latencyEnvTargets()})

	// Arsip traffic (histori). Koneksi dibuat saat dibutuhkan, jadi database yang
	// belum siap tidak menghalangi backend naik; pemantauan real-time tidak
	// bergantung padanya.
	var (
		pool          *pgxpool.Pool
		routerClients *collector.ClientPool
		billingDB     billing.DB              // nil bila DATABASE_URL kosong
		billingRead   billing.ReadDB          // pool yang sama, untuk endpoint /api/v1/billing
		thresholdDB   engine.Querier          // pool yang sama, untuk ambang alert
		alertDB       engine.Execer           // pool yang sama, untuk menyimpan alert engine
		syslogDB      collector.Execer        // pool yang sama, untuk menyimpan log router & NetFlow
		sessions      *collector.SessionIndex // IP sesi -> pelanggan, untuk NetFlow
	)
	if cfg.DatabaseURL == "" {
		logger.Info("histori traffic dimatikan: isi DATABASE_URL untuk mengaktifkan /api/v1/traffic/history")
		apiOptions.Auth = httpapi.NewAuthAPI(nil)
	} else {
		var err error
		pool, err = openArchivePool(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		// Satu pool client per router dipakai poller, impor, diagnosa, dan API
		// baca. Setelah koneksi pertama, aksi berikutnya tidak login lagi.
		routerClients = collector.NewClientPool()
		defer pool.Close()
		if nR, nC, err := collector.SyncDatabaseState(ctx, pool, manager, logger); err != nil {
			logger.Warn("gagal memuat data awal router dan pelanggan dari database", "error", err)
		} else {
			logger.Info("data awal router dan pelanggan dimuat ke memori", "routers", nR, "customers", nC)
		}
		go collector.StartDatabaseWatcher(ctx, pool, manager, 15*time.Second, logger)
		// Status online dari polling, webhook, dan syslog ikut ditulis ke
		// customers.is_online; hub tetap menerima perubahan yang sama.
		syslogDB = pool
		onlineWriter := collector.NewOnlineWriter(pool, logger)
		go onlineWriter.Run(ctx)
		notifyHub := notify
		notify = func(c state.Change) {
			notifyHub(c)
			onlineWriter.Notify(c)
		}
		sessions = collector.NewSessionIndex(manager)
		telemetrySvc.SetDB(pool)
		startRouterPolling(ctx, cfg.DeviceSecret, pool, routerClients, manager, notify, logger, bindCfg, sessions.Update, telemetrySvc.SetVlans)
		// Endpoint manual "Daftarkan ke GenieACS" (POST .../tr069-bind): sengaja
		// tetap dipasang walau bindCfg.Mode == off, supaya operator bisa mengikat
		// satu ONU lewat tombol tanpa menyalakan pengikatan otomatis untuk semua.
		apiOptions.OltBind = httpapi.NewOltBindAPI(pool, cfg.DeviceSecret, bindCfg.ProfileID, olt.NewPGBindStore(pool), logger)
		// "Pasang GenieACS lewat web ONT": ACS dan kredensial dibaca dari tabel
		// ont_web_settings per permintaan; hanya batas jaringan modem dari env.
		if ontNets, err := ontweb.PolicyFromEnv(os.Getenv); err != nil {
			fmt.Fprintln(os.Stderr, "peringatan: ONT_WEB_ALLOWED_CIDRS tidak valid, pasang TR-069 lewat web ONT dimatikan:", err)
		} else {
			apiOptions.OntWeb = httpapi.NewOntWebAPI(pool, cfg.DeviceSecret, ontNets, logger)
		}
		apiOptions.History = archive.NewPGStore(pool)
		apiOptions.DashboardPanels = store.NewDashboardPanelsStore(pool)
		// Riwayat Redaman FTTH tahap 1 (backend Go penuh): collector
		// snapshot Rx/Tx 5 menit dari olt_onus + rollup jam/hari +
		// API /api/v1/optical/history. Satu penulis lewat advisory
		// lock; BACKUP standby tidak menjalankan backend ini.
		opticalStore := optical.NewStore(pool, logger)
		apiOptions.OpticalHistory = opticalStore
		go opticalStore.Run(ctx)
		// SLA & Riwayat Gangguan FTTH tahap 2 (backend Go penuh):
		// agregat customer_connection_events + alerts existing,
		// isolir dipisah, cache 5 menit, tanpa collector baru.
		apiOptions.Sla = sla.NewStore(pool, logger)
		netflowReader := netflow.NewReader(pool)
		apiOptions.NetflowQuery = netflowReader
		go netflowReader.Warm(ctx)
		apiOptions.Scanner = httpapi.NewScannerAPI(&scanner.Store{Pool: pool})
		apiOptions.Torch = netflow.NewTorchRunner(pool, cfg.DeviceSecret, logger)
		// Satu gateway: Next.js membaca router lewat backend Go, bukan koneksi
		// REST/API sendiri.
		if proxy := routerproxy.NewWithPool(pool, cfg.DeviceSecret, logger, routerClients); proxy != nil {
			apiOptions.Routers = proxy
		}
		var cpeClient *cpe.Client
		genieURL := os.Getenv("GENIEACS_NBI_URL")
		if genieURL != "" {
			cpeClient = cpe.NewClient(cpe.Config{
				BaseURL:  genieURL,
				Username: os.Getenv("GENIEACS_NBI_USER"),
				Password: os.Getenv("GENIEACS_NBI_PASSWORD"),
			})
			apiOptions.Cpe = httpapi.NewCpeAPI(cpe.NewService(cpeClient, logger), apiOptions.Routers, pool, logger)
			logger.Info("cpe genieacs API Go aktif", "nbi_url", genieURL)
		}
		// Inventaris & IPAM lengkap (ACC 28 Des 2026): sinkron pool/
		// sesi MikroTik baca-saja lewat gerbang routerproxy existing,
		// CPE/rekonsiliasi dari customers+olt_onus, reservasi/stok di
		// database NOC. Jumlah GenieACS dari NBI bila terhubung.
		var genieCounter inventaris.GenieCounter
		if cpeClient != nil {
			genieCounter = func(ctx context.Context) (int, error) {
				devices, err := cpeClient.ListDevicesProjected(ctx, "{}", "_id")
				return len(devices), err
			}
		}
		var invRouter inventaris.RouterReader
		if apiOptions.Routers != nil {
			invRouter = apiOptions.Routers
		}
		inventarisStore := inventaris.NewStore(pool, logger, invRouter, genieCounter)
		apiOptions.Inventaris = inventarisStore
		go inventarisStore.Run(ctx)
		custSvc := customers.NewService(pool, sessions, cpeClient, logger)
		apiOptions.Customers = httpapi.NewCustomersAPI(custSvc)
		logger.Info("customers live status Go API aktif", "genieacs", cpeClient != nil)
		userStore := store.NewUserStore(pool)
		apiOptions.Auth = httpapi.NewAuthAPI(userStore)
		// Fondasi mutasi Go (Batch 1) + rute Batch 2 pilot
		// notes/admin/tutorial Jalur A. Flag Next GO_NOTES/GO_TUTORIAL
		// (bawaan mati) yang menentukan trafik publik; rute Go sendiri
		// selalu dilindungi guard yang sama. Gagal konstruksi guard
		// hanya mematikan rute Batch 2 dengan peringatan (tanpa nilai
		// secret/origin); backend tetap jalan.
		apiOptions.Notes = store.NewNotesStore(pool)
		apiOptions.Tutorial = store.NewTutorialStore(pool, httpapi.TutorialRegistry())
		apiOptions.Thresholds = store.NewThresholdsStore(pool)
		apiOptions.FeatureMarkers = store.NewFeatureMarkersStore(pool)
		apiOptions.Devices = store.NewDevicesStore(pool)
		apiOptions.Alignment = store.NewAlignmentStore(pool)
		apiOptions.Infrastructure = store.NewInfrastructureStore(pool, cfg.DashboardMode == "demo")
		apiOptions.CustomersRead = store.NewCustomersReadStore(pool)
		apiOptions.CustomersReadDemo = cfg.DashboardMode == "demo"
		// Batch 7 mutasi: config RunsNet DB/env saja, tanpa fallback
		// tertanam; nilai secret tidak dicatat di log.
		apiOptions.CustomersWrite = store.NewCustomersWriteStore(pool,
			cfg.DeviceSecret, store.RunsnetEnvConfig{
				URL:      os.Getenv("RUNSNET_URL"),
				Username: os.Getenv("RUNSNET_USERNAME"),
				Password: os.Getenv("RUNSNET_PASSWORD"),
				Target:   os.Getenv("RUNSNET_TARGET"),
			})
		// Batch 8 map+peta baca: env map/tile/GenieACS dibaca store
		// dari environment proses (compose meneruskan whitelist yang
		// sama ke app+backend); secret tidak dicatat di log.
		// Peta memakai routerproxy existing (router aktif saja,
		// selisih Q tercatat vs legacy router-ada).
		// Batch 9 drawing/peta layers mutasi: flag Next
		// GO_MAP_DRAWING_WRITE/GO_PETA_LAYERS_WRITE bawaan mati
		// yang menentukan; isi shapes tidak dicatat di log.
		apiOptions.MapDrawingWrite = store.NewMapDrawingWriteStore(pool)
		apiOptions.PetaLayersWrite = store.NewPetaLayersWriteStore(pool)
		logger.Info("rute Batch 9 map-drawing-write/peta-layers-write terdaftar, flag Next GO_MAP_DRAWING_WRITE/GO_PETA_LAYERS_WRITE yang menentukan")
		apiOptions.MapRead = store.NewMapReadStore(pool)
		petaReadStore := store.NewPetaReadStore(pool, apiOptions.Routers)
		apiOptions.PetaRead = petaReadStore
		// Antrean Kirim Billing baca-saja; flag Next GO_BILLING_WA
		// (bawaan mati) yang menentukan trafik publik.
		apiOptions.BillingWA = store.NewBillingWAStore(pool)
		// Batch 10 location/hierarchy mutasi: flag Next
		// GO_MAP_LOCATION_WRITE/GO_PETA_LOCATION_WRITE bawaan
		// mati yang menentukan. Demo hierarchy dari env mentah
		// DASHBOARD_DATA persis service legacy; peta berbagi
		// PetaReadStore agar data gabungan sama Batch 8.
		apiOptions.MapLocationWrite = store.NewMapLocationWriteStore(pool,
			os.Getenv("DASHBOARD_DATA") == "demo")
		apiOptions.PetaLocationWrite = store.NewPetaLocationWriteStore(petaReadStore)
		// Batch 11 map infrastructure + peta devices mutasi: flag
		// Next GO_MAP_INFRASTRUCTURE_WRITE/GO_PETA_DEVICES_WRITE
		// bawaan mati yang menentukan. Map memakai ulang
		// InfrastructureStore Batch 5; peta berbagi
		// PetaReadStore agar data gabungan sama Batch 8, snap
		// OSRM dari env OSRM_BASE_URL.
		apiOptions.MapInfrastructureWrite = apiOptions.Infrastructure.(*store.InfrastructureStore)
		petaDevicesWriteStore := store.NewPetaDevicesWriteStore(petaReadStore)
		apiOptions.PetaDevicesWrite = petaDevicesWriteStore
		// Batch 12 map cables/routes + peta routes/segments/
		// snap/undo mutasi: flag Next
		// GO_MAP_CABLES_ROUTES_WRITE/GO_PETA_ROUTES_WRITE
		// bawaan mati yang menentukan. Peta berbagi
		// PetaReadStore + PetaDevicesWriteStore agar data
		// gabungan/snap/undo sama Batch 8/11.
		apiOptions.MapCablesRoutesWrite = store.NewMapCablesRoutesWriteStore(pool)
		apiOptions.PetaRoutesWrite = store.NewPetaRoutesWriteStore(petaReadStore, petaDevicesWriteStore)
		// Batch 13 export/reports/v1-export + v1/data +
		// config/status: flag Next GO_EXPORT_REPORTS /
		// GO_V1_AUDIT / GO_V1_DATA / GO_CONFIG_STATUS bawaan
		// mati yang menentukan. v1/audit memakai Fase1
		// existing; config/status membaca env proses ini
		// (compose whitelist yang sama app+backend, secret
		// teredaksi, tidak dicatat di log).
		apiOptions.ExportReports = store.NewExportReportsStore(pool)
		apiOptions.ConfigStatus = true
		// Batch 14 traffic vlans: berbagi PetaReadStore (satu
		// cache/buffer/penulis dengan peta Batch 8). Flag
		// GO_TRAFFIC_VLANS literal "1" di backend menyalakan
		// collector ticker Go; flag sama di app mem-proxy
		// endpoint + mematikan collector Next (tepat satu
		// penulis tick). Mati = collector Next legacy utuh.
		apiOptions.TrafficVlans = petaReadStore
		// Batch 16 jaringan baca 24 GET: 8 flag Next
		// GO_ONUS_READ/GO_OLTS_DB_READ/GO_ROUTERS_READ/
		// GO_ONT_WEB_SETTINGS_READ/GO_CPE_READ/
		// GO_ROUTERS_LIVE_READ/GO_OLTS_LIVE_READ/
		// GO_CPE_DETAIL_READ bawaan mati yang menentukan;
		// backend tidak membaca flag. Env CPE dibaca per
		// request dari environment proses (compose whitelist
		// app+backend), nilai tidak dicatat di log.
		apiOptions.NetworkRead = store.NewNetworkReadStore(pool,
			cfg.DeviceSecret)
		apiOptions.NetworkReadDemo = cfg.DashboardMode == "demo"
		// Batch 17 aksi OLT/ONU/ONT 11 endpoint: 8 flag Next
		// GO_OLT_SYNC_NAMES_READ/GO_OLT_PROBE/
		// GO_OLT_PROBE_ADHOC/GO_ONU_DESCRIPTION/
		// GO_TR069_PROVISION/GO_OLT_SYNC_NAMES_WRITE/
		// GO_ONU_REBOOT/GO_ONU_UNBIND bawaan mati yang
		// menentukan; backend tidak membaca flag. Mesin
		// OltBind/OntWeb existing dipakai in-process.
		apiOptions.OltActions = store.NewOltActionsStore(pool,
			cfg.DeviceSecret)
		// Batch 18 aksi/probe routers + CPE 7 endpoint POST:
		// 6 flag Next GO_CPE_TEST/GO_ROUTER_DISCOVER/
		// GO_ROUTER_TEST/GO_ROUTER_PING/GO_CPE_WIFI/
		// GO_CPE_REBOOT bawaan mati yang menentukan; backend
		// tidak membaca flag. Mesin routerproxy + cpe.Client
		// existing dipakai in-process.
		apiOptions.RouterCpeActions = store.NewRouterCpeActionsStore(pool,
			cfg.DeviceSecret)
		// Batch 20 CRUD OLT/ONU/CPE/ONT + secrets 11 endpoint:
		// 6 flag Next GO_ONU_MAP/GO_OLT_MATCH_CHANGES/
		// GO_CPE_TASKS/GO_OLT_CRUD/GO_ONT_WEB_SETTINGS/
		// GO_CPE_SECRETS bawaan mati yang menentukan; backend
		// tidak membaca flag. Kunci enkripsi dibaca handler
		// per jalur dari env proses (DEVICE_SECRET jalur A,
		// fallback ROUTER_SECRET_KEY mentah jalur B).
		apiOptions.Batch20 = store.NewBatch20Store(pool,
			cfg.DeviceSecret)
		// Batch 21 CRUD routers + source-ip + bootstrap 7
		// endpoint: 3 flag Next GO_ROUTER_SOURCE_IP/
		// GO_ROUTERS_CRUD/GO_ROUTER_BOOTSTRAP bawaan mati
		// yang menentukan; backend tidak membaca flag.
		// Kunci jalur A DEVICE_SECRET dibaca handler dari
		// env proses; preflight in-process.
		apiOptions.Batch21 = store.NewBatch21Store(pool,
			cfg.DeviceSecret)
		// Batch 22 anomalies inti 9 endpoint: 5 flag Next
		// GO_ANOMALIES_READ/GO_DIAGNOSTICS_COMPARE/
		// GO_ANOMALIES_DETECT/GO_CUSTOMER_INCIDENTS/
		// GO_ANOMALIES_WRITE bawaan mati yang menentukan;
		// backend tidak membaca flag. Compare memakai
		// Diagnostics existing di bawah.
		apiOptions.Batch22 = store.NewBatch22Store(pool)
		// Batch 23 alerts + tickets 9 endpoint: 4 flag Next
		// GO_ALERTS_READ/GO_ALERTS_TICKET/GO_ALERTS_HANDLE/
		// GO_ALERTS_NOTIFY bawaan mati yang menentukan;
		// backend tidak membaca flag. WHATSAPP_API_KEY env
		// proses sama legacy app (kosong = simulasi kirim).
		apiOptions.Batch23 = store.NewBatch23Store(pool)
		// Batch 24 billing baca 9 GET: 6 flag Next
		// GO_BILLING_READ/GO_BILLING_RUNSNET_READ/
		// GO_BILLING_INVOICE_WA/GO_BILLING_RUNSNET_SETTINGS/
		// GO_BILLING_MISMATCH_READ/GO_BILLING_RUNSNET_LIVE
		// bawaan mati yang menentukan; backend tidak membaca
		// flag. Config RunsNet DB/env sama Batch 7 tanpa
		// fallback tertanam; overview/history memakai
		// Reader+scheduler existing via attachBillingAPI.
		batch24Store := store.NewBatch24Store(pool,
			cfg.DeviceSecret, store.RunsnetEnvConfig{
				URL:      os.Getenv("RUNSNET_URL"),
				Username: os.Getenv("RUNSNET_USERNAME"),
				Password: os.Getenv("RUNSNET_PASSWORD"),
				Target:   os.Getenv("RUNSNET_TARGET"),
			})
		apiOptions.Batch24 = batch24Store
		// Batch 25 billing mutasi 11 endpoint: 6 flag Next
		// GO_BILLING_MISMATCH_WRITE/GO_BILLING_SYNC/
		// GO_BILLING_RUNSNET_SETTINGS_WRITE/GO_BILLING_TEST/
		// GO_BILLING_RUNSNET_SETTINGS_TEST/
		// GO_BILLING_RUNSNET_SYNC bawaan mati yang
		// menentukan; backend tidak membaca flag. Store
		// membungkus Batch24Store yang SAMA (Map mismatch
		// bersama Q2); billing/sync memakai scheduler
		// existing via attachBillingAPI, billing/test
		// deviceprobe existing.
		batch25Store := store.NewBatch25Store(batch24Store)
		apiOptions.Batch25 = batch25Store
		// Batch 26 payment 6 endpoint: 5 flag Next
		// GO_PAYMENT_METHODS_READ/GO_PAYMENT_METHODS_WRITE/
		// GO_KASIR_CUSTOMERS_PUT/GO_KASIR_SYNC/
		// GO_BOT_PAYMENT_PROOF bawaan mati yang menentukan;
		// backend tidak membaca flag. Store membungkus
		// Batch25Store yang SAMA (pool/config/sesi RunsNet
		// identik); env Kasir/brand/verify proses backend
		// wajib sama app sebelum flag (Q6/Q7).
		apiOptions.Batch26 = store.NewBatch26Store(batch25Store)
		// Batch 27 shadow bot: store read-only+mock selalu
		// dibangun, rute internal hanya terdaftar bila
		// GO_BOT_SHADOW backend literal "1" (app flag sama
		// menyalakan tap Next; GO_BOT_DEDUPE app-saja).
		batch26Store := apiOptions.Batch26.(*store.Batch26Store)
		apiOptions.Batch27 = store.NewBatch27ShadowStore(batch26Store)
		apiOptions.Batch27ShadowEnabled = os.Getenv("GO_BOT_SHADOW") == "1"
		// Batch 28 bot baca/admin 14 GET: 6 flag Next
		// GO_BOT_READ_BILLING/ADMIN/QUEUE/REMINDER/
		// SETTINGS + GO_BOT_INVOICE_IMAGE bawaan mati
		// app-saja yang menentukan; backend tidak
		// membaca flag. Store membungkus Batch26Store
		// yang SAMA; BETTER_AUTH_SECRET/BOT_BRAND/
		// INVOICE_PUBLIC_URL backend wajib sama app
		// sebelum flag image/billing (Q2/Q7).
		apiOptions.Batch28 = store.NewBatch28Store(batch26Store)
		// Batch 29 bot mutasi non-inbound 11 endpoint:
		// 6 flag Next GO_BOT_WRITE_SESSIONS/PHONES/
		// SETTINGS/QUERY/NOTICES/OUTBOX bawaan mati
		// app-saja yang menentukan; backend tidak
		// membaca flag. Store membungkus Batch28Store
		// yang SAMA; BETTER_AUTH_SECRET/BOT_BRAND/
		// INVOICE_PUBLIC_URL backend wajib sama app
		// sebelum flag notices/receipts (Q8).
		apiOptions.Batch29 = store.NewBatch29Store(
			apiOptions.Batch28.(*store.Batch28Store))
		// Batch 30 WhatsApp + v1/wa 12 endpoint: 6 flag
		// Next GO_WHATSAPP_READ/RECIPIENTS, GO_V1_WA_
		// READ/SEND, GO_WHATSAPP_SEND/RETRY bawaan mati
		// app-saja yang menentukan; backend tidak
		// membaca flag. Store membungkus Batch29Store
		// yang SAMA; WHATSAPP_API_KEY/BETTER_AUTH_
		// SECRET/URL/INVOICE_PUBLIC_URL/BOT_BRAND/
		// RUNSNET_* backend wajib sama app sebelum
		// flag kirim/v1 (Q5/Q6, kosong = simulasi).
		apiOptions.Batch30 = store.NewBatch30Store(
			apiOptions.Batch29.(*store.Batch29Store))
		// Batch 31 bot inbound cutover 1 endpoint:
		// flag Next GO_BOT_INBOUND bawaan mati app-saja
		// yang menentukan, backend tidak membaca flag.
		// Store membungkus Batch30Store yang SAMA; env
		// GenieACS/Kasir/BOT_BRAND/BOT_PACKAGE_INFO/
		// BETTER_AUTH_SECRET/RUNSNET_* backend wajib
		// sama app sebelum flag (Q9).
		apiOptions.Batch31 = store.NewBatch31Store(
			apiOptions.Batch30.(*store.Batch30Store))
		// Batch 32 onboarding 10 endpoint: 3 flag Next
		// GO_ONBOARDING_READ/WRITE/MIKROTIK bawaan mati
		// app-saja yang menentukan, backend tidak
		// membaca flag. Tips memakai registry tutorial
		// Batch 2 yang sama; env mode-live/integrasi/
		// mikrotik backend wajib sama efektif app
		// sebelum flag (Q9), secret tidak disalin.
		apiOptions.Batch32 = store.NewBatch32Store(pool,
			httpapi.TutorialRegistry())
		// Batch 33 settings/api-keys/realtime-ticket 9
		// endpoint: 5 flag Next GO_SETTINGS_READ/
		// GO_REALTIME_TICKET/GO_API_KEYS_READ/
		// GO_SETTINGS_WRITE/GO_API_KEYS_WRITE bawaan
		// mati app-saja yang menentukan (api-keys write
		// terakhir), backend tidak membaca flag. Tiket
		// memakai Tokens yang sama dengan hub/verifier
		// (nil = 503 persis legacy); BACKEND_URL/
		// BETTER_AUTH_URL backend wajib sama efektif
		// app sebelum flag (Q6), secret tidak disalin.
		apiOptions.Batch33 = store.NewBatch33Store(pool)
		apiOptions.Batch33Tokens = realtimeTokens
		// Batch 34 migrations 7 endpoint: 6 flag Next
		// GO_MIGRATIONS_STATUS/READ/VERSION_READ/
		// VERIFY/VERSION_APPLY/RUN bawaan mati app-saja
		// yang menentukan (run terakhir), backend tidak
		// membaca flag. Katalog SQL embed salinan
		// byte-identik drizzle/ (image backend tanpa
		// folder drizzle); DRIZZLE_MIGRATIONS_DIR
		// non-kosong menimpa dengan folder disk persis
		// legacy. APP_VERSION/NEXT_PUBLIC_APP_VERSION/
		// DRIZZLE_MIGRATIONS_DIR backend whitelist
		// kosong, nilai efektif wajib sama app sebelum
		// flag (Q8), secret tidak disalin. Kepemilikan
		// migrasi + backup sebelum run pertama lewat Go
		// = keputusan K/Q blocker flag RUN.
		apiOptions.Batch34 = store.NewBatch34Store(pool,
			os.Getenv("DRIZZLE_MIGRATIONS_DIR"))
		// Batch 35 transfer + sheets-agent 5
		// endpoint: 3 flag Next GO_TRANSFER_READ/
		// GO_TRANSFER_RUN/GO_SHEETS_AGENT bawaan
		// mati app-saja yang menentukan (sheets
		// tanpa auth terakhir), backend tidak
		// membaca flag. Env transfer/sheets
		// backend whitelist kosong, nilai efektif
		// wajib sama app sebelum flag (Q6),
		// secret tidak disalin/log.
		apiOptions.Batch35 = store.NewBatch35Store(pool, nil)
		// Batch 36 deploy baca + OPTIONS 18 endpoint:
		// 5 flag GO_DEPLOY_* app-saja (access-info
		// terakhir Q4), backend tidak membaca flag;
		// env deploy/monitor/SSH whitelist kosong,
		// nilai efektif sama app sebelum flag.
		batch36Store := store.NewBatch36Store(pool, nil)
		apiOptions.Batch36 = batch36Store
		// Batch 37 deploy mutasi/SSH/execute/rollback
		// 15 endpoint: 9 flag GO_DEPLOY_* app-saja
		// (execute terakhir), backend tidak membaca
		// flag; store sama Batch36, env deploy/SSH
		// whitelist kosong nilai efektif sama app.
		apiOptions.Batch37 = batch36Store
		if store.StartTrafficVlansCollector(ctx, petaReadStore,
			os.Getenv("GO_TRAFFIC_VLANS"), logger) {
			logger.Info("collector traffic-vlans Go aktif (GO_TRAFFIC_VLANS=1); collector Next harus mati")
		}
		if guard, err := httpapi.NewGuard(httpapi.GuardConfig{
			Store:     store.NewGuardStore(pool),
			Audit:     audit.NewPGRecorder(pool),
			JWTSecret: cfg.JWTSecret,
			AppOrigin: cfg.AppOrigin,
			Logger:    logger,
		}); err != nil {
			logger.Warn("fondasi guard mutasi Go dimatikan: konfigurasi tidak valid",
				"errorClass", fmt.Sprintf("%T", err))
		} else {
			apiOptions.Guard = guard
			logger.Info("guard mutasi Go siap; rute Batch 2 notes/tutorial + Batch 3 thresholds/feature-markers + Batch 4 devices/alignment + Batch 5 infrastructure + Batch 6 customers-read + Batch 7 customers-write + Batch 8 map-read/peta-read + billing-wa + Batch 9 map-drawing-write/peta-layers-write + Batch 10 map-location-write/peta-location-write + Batch 11 map-infrastructure-write/peta-devices-write + Batch 12 map-cables-routes-write/peta-routes-write + Batch 13 export-reports/v1-audit/v1-data/config-status + Batch 14 traffic-vlans + Batch 15 diagnostics + Batch 16 network-read + Batch 17 olt-actions + Batch 18 router-cpe-actions + Batch 20 crud-olt-onu-cpe-ont-secrets + Batch 21 crud-routers-source-ip-bootstrap + Batch 22 anomalies-inti + Batch 23 alerts-tickets + Batch 24 billing-baca + Batch 25 billing-mutasi + Batch 26 payment terdaftar, flag Next GO_NOTES/GO_TUTORIAL/GO_THRESHOLDS/GO_FEATURE_MARKERS/GO_DEVICES/GO_ALIGNMENT/GO_INFRASTRUCTURE/GO_CUSTOMERS_READ/GO_CUSTOMERS_WRITE/GO_MAP_READ/GO_PETA_READ/GO_BILLING_WA/GO_MAP_DRAWING_WRITE/GO_PETA_LAYERS_WRITE/GO_MAP_LOCATION_WRITE/GO_PETA_LOCATION_WRITE/GO_MAP_INFRASTRUCTURE_WRITE/GO_PETA_DEVICES_WRITE/GO_MAP_CABLES_ROUTES_WRITE/GO_PETA_ROUTES_WRITE/GO_EXPORT_REPORTS/GO_V1_AUDIT/GO_V1_DATA/GO_CONFIG_STATUS/GO_TRAFFIC_VLANS/GO_DIAGNOSTICS_READ/GO_DIAGNOSTICS_RUN/GO_DIAGNOSTICS_ATTACH/GO_DIAGNOSTICS_POLICY/GO_ONUS_READ/GO_OLTS_DB_READ/GO_ROUTERS_READ/GO_ONT_WEB_SETTINGS_READ/GO_CPE_READ/GO_ROUTERS_LIVE_READ/GO_OLTS_LIVE_READ/GO_CPE_DETAIL_READ/GO_OLT_SYNC_NAMES_READ/GO_OLT_PROBE/GO_OLT_PROBE_ADHOC/GO_ONU_DESCRIPTION/GO_TR069_PROVISION/GO_OLT_SYNC_NAMES_WRITE/GO_ONU_REBOOT/GO_ONU_UNBIND/GO_CPE_TEST/GO_ROUTER_DISCOVER/GO_ROUTER_TEST/GO_ROUTER_PING/GO_CPE_WIFI/GO_CPE_REBOOT/GO_ONU_MAP/GO_OLT_MATCH_CHANGES/GO_CPE_TASKS/GO_OLT_CRUD/GO_ONT_WEB_SETTINGS/GO_CPE_SECRETS/GO_ROUTER_SOURCE_IP/GO_ROUTERS_CRUD/GO_ROUTER_BOOTSTRAP/GO_ANOMALIES_READ/GO_DIAGNOSTICS_COMPARE/GO_ANOMALIES_DETECT/GO_CUSTOMER_INCIDENTS/GO_ANOMALIES_WRITE/GO_ALERTS_READ/GO_ALERTS_TICKET/GO_ALERTS_HANDLE/GO_ALERTS_NOTIFY/GO_BILLING_READ/GO_BILLING_RUNSNET_READ/GO_BILLING_INVOICE_WA/GO_BILLING_RUNSNET_SETTINGS/GO_BILLING_MISMATCH_READ/GO_BILLING_RUNSNET_LIVE/GO_BILLING_MISMATCH_WRITE/GO_BILLING_SYNC/GO_BILLING_RUNSNET_SETTINGS_WRITE/GO_BILLING_TEST/GO_BILLING_RUNSNET_SETTINGS_TEST/GO_BILLING_RUNSNET_SYNC/GO_PAYMENT_METHODS_READ/GO_PAYMENT_METHODS_WRITE/GO_KASIR_CUSTOMERS_PUT/GO_KASIR_SYNC/GO_BOT_PAYMENT_PROOF yang menentukan")
		}
		// Diagnosa pelanggan 100% Go: worker, trigger otomatis, dan API. Next.js
		// hanya menampilkan hasil dari tabel diagnostic_runs/diagnostic_findings.
		if apiOptions.Routers != nil {
			diagnosticStore := diagnostics.NewStore(pool)
			diagnosticRunner := diagnostics.NewRunner(diagnosticStore, apiOptions.Routers, logger)
			diagnosticService := diagnostics.NewService(diagnosticStore, diagnosticRunner, logger)
			diagnosticService.Start(ctx)
			diagnosticService.StartAutoTrigger(ctx, 15*time.Second)
			apiOptions.Diagnostics = diagnosticService
			logger.Info("diagnosa pelanggan Go aktif", "worker", true, "auto_trigger", true)
		}
		billingDB = pool
		billingRead = pool
		thresholdDB = pool
		alertDB = pool
	}

	// Endpoint internal Fase 1 (proxy tipis Next di belakang flag
	// FASE1_GO_* bawaan mati). Tanpa pool, service tetap dibuat dengan
	// repository kosong agar semantik error per endpoint yang memutuskan;
	// tanpa REALTIME_TOKEN_SECRET rutenya tidak terdaftar sama sekali.
	apiOptions.Fase1 = fase1.NewService(pool, apiOptions.Routers, cfg.DashboardMode, logger)

	if apiOptions.Data != nil {
		go telemetrySvc.Run(ctx)
		apiOptions.Telemetry = telemetrySvc
	}

	// Sinkron billing per jam memakai pool yang sama. Penjadwalnya dihentikan dan
	// ditunggu SEBELUM pool ditutup (defer berjalan terbalik): sinkron yang sedang
	// berjalan perlu menulis catatan gagalnya ke database lebih dulu.
	billingCtx, stopBilling := context.WithCancel(ctx)
	var billingScheduler *billing.Scheduler
	// Perubahan status Lunas/Isolir hasil sinkron masuk ke Manager (dan lewat hub ke
	// dashboard) hanya sesudah database ter-commit.
	waitBilling, err := startBillingWithSink(billingCtx, logger, billingCfg, billingDB,
		billingStatusSink(manager, logger),
		func(s *billing.Scheduler) { billingScheduler = s })
	if err != nil {
		stopBilling()
		return err
	}
	attachBillingAPI(&apiOptions, billingRead, billingScheduler)
	defer func() {
		stopBilling()
		waitBilling()
	}()

	// Rule engine: gangguan baru dikirim saat mulai dan saat selesai, tidak tiap
	// detik. Aturan lain (traffic, CPU, sinyal optik, port) ditambahkan di sini.
	// Ambang dibaca dari alert_thresholds sekali saat start (ubah ambang =
	// restart backend). Tanpa database atau saat gagal dibaca: bawaan PRD.
	thresholds := engine.DefaultThresholdConfig()
	if thresholdDB != nil {
		loaded, err := engine.LoadThresholdsFromDB(ctx, thresholdDB)
		if err != nil {
			logger.Warn("ambang alert dari database gagal dibaca, memakai bawaan", "error", err)
		} else {
			thresholds = loaded
		}
	}
	// Event dikirim ke dashboard lebih dulu (WebSocket), baru disimpan ke tabel
	// alerts yang dibaca halaman Alert dan Deteksi Anomali. Tanpa database,
	// alert hanya hidup di WebSocket.
	var alertWriter *engine.AlertWriter
	if alertDB != nil {
		alertWriter = engine.NewAlertWriter(alertDB, logger)
		// Durasi aturan terpanjang 3 menit (CPU); 6 menit cukup bagi kondisi yang
		// masih berlangsung untuk terdeteksi ulang sebelum yang basi ditutup.
		alertWriter.StartStaleCleanup(ctx, time.Now(), 6*time.Minute)
	}
	alerts, err := engine.New(engine.Options{
		Logger: logger,
		Source: manager,
		Rules:  engine.MakeRules(thresholds),
		Sink: func(events []engine.Event) {
			// Sinyal optik lemah hanya disimpan (tampil di Deteksi Anomali);
			// tidak didorong ke dashboard sebagai alert/notif.
			live := make([]engine.Event, 0, len(events))
			for _, e := range events {
				if e.Kind != "optical" {
					live = append(live, e)
				}
			}
			publishEvents(wire.NewEvents(live))
			if alertWriter != nil {
				saveCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				alertWriter.Record(saveCtx, events)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("siapkan rule engine: %w", err)
	}
	go alerts.Run(ctx)

	if cfg.PPPWebhookToken == "" {
		logger.Info("webhook PPP dimatikan: isi PPP_WEBHOOK_TOKEN untuk mengaktifkan /hooks/ppp")
	} else {
		webhook, err := collector.NewWebhookHandler(collector.WebhookOptions{
			Token: cfg.PPPWebhookToken, Presence: manager, Notify: notify, Logger: logger,
		})
		if err != nil {
			return fmt.Errorf("siapkan webhook PPP: %w", err)
		}
		apiOptions.PPPWebhook = webhook
	}
	if cfg.SyslogAddr != "" {
		syslog, err := collector.ListenSyslog(cfg.SyslogAddr, manager, notify, logger)
		if err != nil {
			return err
		}
		syslog.SetSources(cfg.SyslogSources)
		if pool != nil {
			// Muat host OLT aktif agar SyslogListener mengenali paket alarm dari OLT.
			if oltRows, err := pool.Query(ctx, `SELECT id::text, host FROM olts WHERE status = 'aktif'`); err == nil {
				oltMap := make(map[netip.Addr]string)
				for oltRows.Next() {
					var id, host string
					if err := oltRows.Scan(&id, &host); err == nil {
						if addr, ok := collector.RouterAddr(host); ok {
							oltMap[addr] = id
						}
					}
				}
				oltRows.Close()
				if len(oltMap) > 0 {
					syslog.SetOLTSources(oltMap)
					logger.Info("sumber syslog OLT dimuat", "jumlah", len(oltMap))
				}
			}
		}

		syslog.SetOLTAlarm(func(alarm collector.OLTAlarmEvent) {
			// Update status olt_onus seketika di awal (zero-delay) agar status LOS langsung terbaca
			if pool != nil && alarm.OLTID != "" && alarm.PonPort != "" && alarm.OnuID != "" {
				ponStr := alarm.PonPort
				if parts := strings.Split(ponStr, "/"); len(parts) > 1 {
					ponStr = parts[len(parts)-1]
				}
				pIdx, errP := strconv.Atoi(ponStr)
				oIdx, errO := strconv.Atoi(alarm.OnuID)
				if errP == nil && errO == nil {
					targetStatus := ""
					var updateSQL string
					if alarm.Type == "fiber_cut" || alarm.Type == "los" {
						if alarm.Status == "active" {
							targetStatus = "los"
							updateSQL = `UPDATE olt_onus SET status = $1, captured_at = now() WHERE olt_id = $2::uuid AND pon_index = $3 AND onu_index = $4`
						} else if alarm.Status == "resolved" {
							targetStatus = "online"
							updateSQL = `UPDATE olt_onus SET status = $1, captured_at = now() WHERE olt_id = $2::uuid AND pon_index = $3 AND onu_index = $4 AND status = 'los'`
						}
					}
					if targetStatus != "" && updateSQL != "" {
						updateCtx, updateCancel := context.WithTimeout(ctx, 3*time.Second)
						if _, err := pool.Exec(updateCtx, updateSQL, targetStatus, alarm.OLTID, pIdx, oIdx); err != nil {
							logger.Warn("gagal update status olt_onus seketika dari alarm OLT", "error", err, "olt", alarm.OLTIP, "pon", pIdx, "onu", oIdx)
						}
						updateCancel()
					}
				}
			}

			if alertWriter != nil {
				saveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				err := alertWriter.SaveOLTAlarm(saveCtx, engine.OLTAlarmEvent{
					OLTID:    alarm.OLTID,
					OLTIP:    alarm.OLTIP,
					Type:     alarm.Type,
					Severity: alarm.Severity,
					Status:   alarm.Status,
					PonPort:  alarm.PonPort,
					OnuID:    alarm.OnuID,
					RawMsg:   alarm.RawMsg,
				})
				cancel()
				if err != nil {
					logger.Warn("gagal menyimpan alarm OLT ke alerts", "error", err, "olt", alarm.OLTIP, "type", alarm.Type)
				}
			}

			// Simpan berhasil (atau alertWriter nil): publikasikan ke WebSocket hub.
			alertType := "optical"
			if alarm.Type == "power_outage" || alarm.Type == "onu_offline" {
				alertType = "offline"
			}
			now := time.Now()
			wireEvt := wire.Event{
				ID:        fmt.Sprintf("olt-%s-%s-%s", alarm.OLTIP, alarm.PonPort, alarm.OnuID),
				Kind:      alertType,
				Severity:  alarm.Severity,
				Active:    alarm.Status == "active",
				Time:      now.Unix(),
				StartedAt: now.Unix(),
				Detail: map[string]any{
					"source":     "syslog_olt",
					"olt_ip":     alarm.OLTIP,
					"olt_id":     alarm.OLTID,
					"pon":        alarm.PonPort,
					"onu":        alarm.OnuID,
					"alarm_type": alarm.Type,
				},
			}
			if alertType != "optical" {
				publishEvents([]wire.Event{wireEvt})
			}
		})
		if syslogDB != nil {
			// Semua baris dari router dikenal disimpan untuk diagnosa pelanggan
			// (buffer memori router hanya belasan menit).
			syslogWriter := collector.NewSyslogWriter(syslogDB, cfg.SyslogRetention, logger)
			go syslogWriter.Run(ctx)
			syslog.SetStore(syslogWriter.Add)
		}
		logger.Info("syslog UDP mendengarkan", "addr", syslog.Addr().String(), "peta_sumber", len(cfg.SyslogSources), "simpan", syslogDB != nil)
		go func() {
			if err := syslog.Serve(ctx); err != nil {
				logger.Error("listener syslog berhenti", "error", err)
			}
		}()
	}

	// aggregatorDone ditutup saat agregator NetFlow selesai menyimpan sisa
	// bucket pada shutdown; main menunggunya agar bucket terakhir tidak
	// hilang saat deploy/restart (pool belum ditutup saat itu).
	var aggregatorDone chan struct{}

	// NetFlow terisolasi: antrian terbatas + goroutine sendiri. Gagal bind atau
	// berhenti tidak menjatuhkan monitoring utama.
	if cfg.NetflowEnabled {
		// Dengan database: agregat per pelanggan per 5 menit ke netflow_samples
		// (diagnosa pelanggan). Tanpa database: hanya dihitung.
		var sink netflow.FlowSink
		var aggregator *netflow.Aggregator
		if syslogDB != nil && sessions != nil {
			aggregator = netflow.NewAggregator(sessions, syslogDB, cfg.NetflowRetention, logger)
			sink = aggregator
		} else {
			var received atomic.Uint64
			sink = netflow.FlowSinkFunc(func(_ context.Context, recs []netflow.Record) error {
				received.Add(uint64(len(recs)))
				return nil
			})
		}
		buffered := netflow.NewBufferedSink(sink, netflow.DefaultBufferSize, logger)
		netflowServer, err := netflow.NewServer(cfg.NetflowAddr, buffered, logger)
		if err != nil {
			logger.Error("kolektor NetFlow tidak bisa dibuka, dilewati", "addr", cfg.NetflowAddr, "error", err)
		} else {
			apiOptions.Netflow = netflowServer
			// Router terdaftar (Host), NETFLOW_SOURCE_MAP, atau sumber privat
			// (NAT Docker/WireGuard) bila tepat satu router terdaftar.
			netflowServer.SetResolver(netflowResolver(cfg.NetflowSources, manager.Routers))
			if aggregator != nil {
				aggregatorDone = make(chan struct{})
				go func() {
					defer close(aggregatorDone)
					aggregator.Run(ctx)
				}()
			}
			go buffered.Run(ctx)
			go func() {
				logger.Info("kolektor NetFlow aktif", "addr", netflowServer.Addr().String(), "simpan", aggregator != nil, "peta_sumber", len(cfg.NetflowSources))
				if err := netflowServer.ListenAndServe(ctx); err != nil && !errors.Is(err, context.Canceled) {
					logger.Error("kolektor NetFlow berhenti", "err", err)
				}
			}()
		}
	}

	srv := newHTTPServer(cfg.HTTPAddr, httpapi.NewHandler(apiOptions), logger)

	// Bind lebih dulu supaya alamat yang salah atau terpakai langsung gagal.
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("buka alamat %s: %w", cfg.HTTPAddr, err)
	}

	logger.Info("subsistem aktif",
		"collector", cfg.DatabaseURL != "" || cfg.PPPWebhookToken != "" || cfg.SyslogAddr != "" || cfg.NetflowEnabled,
		"rule_engine", true,
		"websocket_hub", cfg.RealtimeSecret != "")
	logger.Info("backend mendengarkan", "addr", listener.Addr().String(), "version", version)
	err = serve(ctx, srv, listener, shutdownGrace)
	if aggregatorDone != nil {
		// Beri agregator kesempatan menyimpan bucket berjalan sebelum
		// pool ditutup (defer) dan proses keluar.
		select {
		case <-aggregatorDone:
		case <-time.After(25 * time.Second):
			logger.Warn("agregator NetFlow belum selesai menyimpan bucket saat berhenti")
		}
	}
	return err
}

// netflowResolver memetakan alamat sumber UDP NetFlow ke ID router.
// Urutan: NETFLOW_SOURCE_MAP persis, Host router persis, lalu fallback
// sumber privat (RFC1918/CGNAT 100.64.0.0/10/loopback/link-local, mis.
// gateway NAT Docker atau peer WireGuard yang alamatnya tidak sama Host
// terdaftar) HANYA bila tepat satu router terdaftar sehingga tidak ambigu.
// IP publik tak dikenal tetap ditolak (unknownSources).
func netflowResolver(sources map[netip.Addr]string, routers func() []state.Router) func(netip.Addr) (string, bool) {
	return func(addr netip.Addr) (string, bool) {
		addr = addr.Unmap()
		if id, ok := sources[addr]; ok {
			return id, true
		}
		list := routers()
		for _, r := range list {
			if a, ok := collector.RouterAddr(r.Host); ok && a.Unmap() == addr {
				return r.ID, true
			}
		}
		if len(list) == 1 && isPrivateNetflowSource(addr) {
			return list[0].ID, true
		}
		return "", false
	}
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isPrivateNetflowSource(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || cgnatPrefix.Contains(addr)
}

// archiveMaxConns cukup untuk query histori bersamaan (httpapi membatasinya
// empat) ditambah penulis arsip dan pembersihnya.
const archiveMaxConns = 8

// openArchivePool menyiapkan pool tanpa langsung terhubung ke database. Error
// sengaja tidak memuat URL-nya karena membawa kata sandi.
func openArchivePool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("DATABASE_URL tidak bisa dibaca sebagai alamat PostgreSQL")
	}
	poolConfig.MaxConns = archiveMaxConns
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("siapkan koneksi arsip: %w", err)
	}
	return pool, nil
}

// newHTTPServer memasang batas baca server Go. ReadTimeout membatasi
// pembacaan permintaan utuh (header+body) jalur langsung: body slow-drip
// tidak menahan koneksi tanpa batas. Semua body backend ber-cap kecil
// (terbesar tutorial 256 KiB) dan proxy Next mengirim body ter-buffer
// utuh, jadi 30 detik longgar. Tanpa WriteTimeout: handler diagnostik/
// perangkat boleh lama dan ReadTimeout tidak memotong pemrosesan/respons.
// WebSocket hub memasang deadline baca/tulisnya sendiri sesudah upgrade.
func newHTTPServer(addr string, handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}

// serve menjalankan srv sampai ctx dibatalkan, lalu memberi permintaan yang
// sedang berjalan waktu `grace` untuk selesai sebelum server ditutup.
func serve(ctx context.Context, srv *http.Server, listener net.Listener, grace time.Duration) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// latencyEnvTargets: target latensi dashboard dari env. GenieACS dari
// GENIEACS_NBI_URL yang sudah ada; Server NOC/Backup/WA Gateway/Upstream
// hanya bila env targetnya diisi (URL atau host:port), selain itu tidak
// diukur dan dashboard menampilkan — jujur, bukan angka karangan.
func latencyEnvTargets() []telemetry.Target {
	var out []telemetry.Target
	for _, e := range []struct{ name, env string }{
		{"GenieACS", "GENIEACS_NBI_URL"},
		{"Server NOC", "DASHBOARD_LATENCY_SERVER_NOC"},
		{"Server Backup", "DASHBOARD_LATENCY_SERVER_BACKUP"},
		{"WA Gateway", "DASHBOARD_LATENCY_WA_GATEWAY"},
		{"Upstream", "DASHBOARD_LATENCY_UPSTREAM"},
		{"Perangkat ONU", "DASHBOARD_LATENCY_ONU"},
	} {
		if addr, ok := latencyAddr(os.Getenv(e.env)); ok {
			out = append(out, telemetry.Target{Name: e.name, Addr: addr})
		}
	}
	return out
}

func latencyAddr(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		port := u.Port()
		if port == "" {
			port = "80"
			if u.Scheme == "https" {
				port = "443"
			}
		}
		return net.JoinHostPort(u.Hostname(), port), true
	}
	if _, _, err := net.SplitHostPort(raw); err == nil {
		return raw, true
	}
	return net.JoinHostPort(raw, "443"), true
}
