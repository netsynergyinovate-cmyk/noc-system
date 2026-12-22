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
	"noc-isp/backend/internal/customers"
	"noc-isp/backend/internal/diagnostics"
	"noc-isp/backend/internal/engine"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/httpapi"
	"noc-isp/backend/internal/hub"
	"noc-isp/backend/internal/netflow"
	"noc-isp/backend/internal/olt"
	"noc-isp/backend/internal/ontweb"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/scanner"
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
	// notify memberi tahu hub bila status pelanggan berubah; tanpa hub (WebSocket
	// mati) perubahan tetap tersimpan di state.
	notify := func(state.Change) {}
	// publishEvents mengirim gangguan yang mulai atau selesai ke dashboard.
	publishEvents := func([]wire.Event) {}
	// publishTelemetry mengirim resource router, OLT, latensi, optik, dan alert ke dashboard.
	publishTelemetry := func(wire.Telemetry) {}
	if cfg.RealtimeSecret == "" {
		logger.Warn("WebSocket dan REST /api/v1 dimatikan: isi REALTIME_TOKEN_SECRET untuk mengaktifkannya")
	} else {
		tokens, err := auth.NewTokens(cfg.RealtimeSecret)
		if err != nil {
			return fmt.Errorf("siapkan tiket login: %w", err)
		}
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
	telemetrySvc := telemetry.New(telemetry.Options{Source: manager, Logger: logger, Publish: publishTelemetry})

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
		apiOptions.NetflowQuery = netflow.NewReader(pool)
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
			logger.Info("guard mutasi Go siap; rute Batch 2 notes/tutorial + Batch 3 thresholds/feature-markers + Batch 4 devices/alignment + Batch 5 infrastructure + Batch 6 customers-read + Batch 7 customers-write + Batch 8 map-read/peta-read + billing-wa + Batch 9 map-drawing-write/peta-layers-write + Batch 10 map-location-write/peta-location-write + Batch 11 map-infrastructure-write/peta-devices-write + Batch 12 map-cables-routes-write/peta-routes-write + Batch 13 export-reports/v1-audit/v1-data/config-status + Batch 14 traffic-vlans + Batch 15 diagnostics + Batch 16 network-read + Batch 17 olt-actions terdaftar, flag Next GO_NOTES/GO_TUTORIAL/GO_THRESHOLDS/GO_FEATURE_MARKERS/GO_DEVICES/GO_ALIGNMENT/GO_INFRASTRUCTURE/GO_CUSTOMERS_READ/GO_CUSTOMERS_WRITE/GO_MAP_READ/GO_PETA_READ/GO_BILLING_WA/GO_MAP_DRAWING_WRITE/GO_PETA_LAYERS_WRITE/GO_MAP_LOCATION_WRITE/GO_PETA_LOCATION_WRITE/GO_MAP_INFRASTRUCTURE_WRITE/GO_PETA_DEVICES_WRITE/GO_MAP_CABLES_ROUTES_WRITE/GO_PETA_ROUTES_WRITE/GO_EXPORT_REPORTS/GO_V1_AUDIT/GO_V1_DATA/GO_CONFIG_STATUS/GO_TRAFFIC_VLANS/GO_DIAGNOSTICS_READ/GO_DIAGNOSTICS_RUN/GO_DIAGNOSTICS_ATTACH/GO_DIAGNOSTICS_POLICY/GO_ONUS_READ/GO_OLTS_DB_READ/GO_ROUTERS_READ/GO_ONT_WEB_SETTINGS_READ/GO_CPE_READ/GO_ROUTERS_LIVE_READ/GO_OLTS_LIVE_READ/GO_CPE_DETAIL_READ/GO_OLT_SYNC_NAMES_READ/GO_OLT_PROBE/GO_OLT_PROBE_ADHOC/GO_ONU_DESCRIPTION/GO_TR069_PROVISION/GO_OLT_SYNC_NAMES_WRITE/GO_ONU_REBOOT/GO_ONU_UNBIND yang menentukan")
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
