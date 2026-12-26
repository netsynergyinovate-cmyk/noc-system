// Inti murni proxy mutasi Batch 2 (notes/admin/tutorial Next -> Go
// Jalur A): tanpa server-only/env supaya bisa diuji langsung
// `node --test`. Berbeda dari proxy Fase 1: kredensial asli diteruskan
// dan guard Go yang memutuskan auth; status sah Go (401/403/404/422/...)
// diteruskan apa adanya, 502 hanya gagal backend/konfigurasi.

import { extractSearch } from "./fase1-proxy-core.ts";

export type GoGroup =
  | "notes"
  | "tutorial"
  | "thresholds"
  | "feature-markers"
  | "devices"
  | "alignment"
  | "infrastructure"
  | "customers-read"
  | "customers-write"
  | "map-drawing-write"
  | "peta-layers-write"
  | "map-read"
  | "peta-read"
  | "map-location-write"
  | "peta-location-write"
  | "map-infrastructure-write"
  | "peta-devices-write"
  | "map-cables-routes-write"
  | "peta-routes-write"
  | "export-reports"
  | "v1-audit"
  | "v1-data"
  | "config-status"
  | "traffic-vlans"
  | "diagnostics-read"
  | "diagnostics-run"
  | "diagnostics-attach"
  | "diagnostics-policy"
  | "onus-read"
  | "olts-db-read"
  | "routers-read"
  | "ont-web-settings-read"
  | "cpe-read"
  | "routers-live-read"
  | "olts-live-read"
  | "cpe-detail-read"
  | "olt-sync-names-read"
  | "olt-probe"
  | "olt-probe-adhoc"
  | "onu-description"
  | "tr069-provision"
  | "olt-sync-names-write"
  | "onu-reboot"
  | "onu-unbind"
  | "cpe-test"
  | "router-discover"
  | "router-test"
  | "router-ping"
  | "cpe-wifi"
  | "cpe-reboot"
  | "onu-map"
  | "olt-match-changes"
  | "cpe-tasks"
  | "olt-crud"
  | "ont-web-settings"
  | "cpe-secrets"
  | "router-source-ip"
  | "routers-crud"
  | "router-bootstrap"
  | "anomalies-read"
  | "diagnostics-compare"
  | "anomalies-detect"
  | "customer-incidents"
  | "anomalies-write"
  | "alerts-read"
  | "alerts-ticket"
  | "alerts-handle"
  | "alerts-notify"
  | "billing-read"
  | "billing-runsnet-read"
  | "billing-invoice-wa"
  | "billing-runsnet-settings"
  | "billing-mismatch-read"
  | "billing-runsnet-live"
  | "billing-mismatch-write"
  | "billing-sync"
  | "billing-runsnet-settings-write"
  | "billing-test"
  | "billing-runsnet-settings-test"
  | "billing-runsnet-sync"
  | "payment-methods-read"
  | "payment-methods-write"
  | "kasir-customers-put"
  | "kasir-sync"
  | "bot-payment-proof"
  | "bot-read-billing"
  | "bot-read-admin"
  | "bot-read-queue"
  | "bot-read-reminder"
  | "bot-read-settings"
  | "bot-invoice-image"
  | "bot-write-sessions"
  | "bot-write-phones"
  | "bot-write-settings"
  | "bot-write-query"
  | "bot-write-notices"
  | "bot-write-outbox"
  | "whatsapp-read"
  | "whatsapp-recipients"
  | "v1-wa-read"
  | "v1-wa-send"
  | "whatsapp-send"
  | "whatsapp-retry"
  | "bot-inbound"
  | "onboarding-read"
  | "onboarding-write"
  | "onboarding-mikrotik"
  | "settings-read"
  | "realtime-ticket"
  | "api-keys-read"
  | "settings-write"
  | "api-keys-write"
  | "migrations-status"
  | "migrations-read"
  | "migrations-version-read"
  | "migrations-verify"
  | "migrations-version-apply"
  | "migrations-run"
  | "transfer-read"
  | "transfer-run"
  | "sheets-agent"
  | "deploy-read-public"
  | "deploy-read-session"
  | "deploy-read-manage"
  | "deploy-monitor"
  | "deploy-access-info"
  | "deploy-write-session"
  | "deploy-markers-write"
  | "deploy-config-write"
  | "deploy-history-write"
  | "deploy-ssh-credentials-write"
  | "deploy-ssh-probe"
  | "deploy-ssh-exec"
  | "deploy-rollback"
  | "deploy-execute"
  | "health"
  | "billing-wa";

// Nama flag env per grup (di Next; pengecualian Batch 14
// traffic-vlans juga dibaca backend untuk kepemilikan collector).
export const GO_GROUPS: Record<GoGroup, string> = {
  notes: "GO_NOTES",
  tutorial: "GO_TUTORIAL",
  thresholds: "GO_THRESHOLDS",
  "feature-markers": "GO_FEATURE_MARKERS",
  devices: "GO_DEVICES",
  alignment: "GO_ALIGNMENT",
  infrastructure: "GO_INFRASTRUCTURE",
  "customers-read": "GO_CUSTOMERS_READ",
  "customers-write": "GO_CUSTOMERS_WRITE",
  "map-drawing-write": "GO_MAP_DRAWING_WRITE",
  "peta-layers-write": "GO_PETA_LAYERS_WRITE",
  "map-location-write": "GO_MAP_LOCATION_WRITE",
  "peta-location-write": "GO_PETA_LOCATION_WRITE",
  "map-infrastructure-write": "GO_MAP_INFRASTRUCTURE_WRITE",
  "peta-devices-write": "GO_PETA_DEVICES_WRITE",
  "map-cables-routes-write": "GO_MAP_CABLES_ROUTES_WRITE",
  "peta-routes-write": "GO_PETA_ROUTES_WRITE",
  "export-reports": "GO_EXPORT_REPORTS",
  "v1-audit": "GO_V1_AUDIT",
  "v1-data": "GO_V1_DATA",
  "config-status": "GO_CONFIG_STATUS",
  // Batch 14: flag juga dibaca backend (pemilik collector).
  "traffic-vlans": "GO_TRAFFIC_VLANS",
  // Batch 15 diagnostics pecah 4 grup app-saja (Go tidak
  // membaca flag; mesin existing sama di kedua keadaan).
  "diagnostics-read": "GO_DIAGNOSTICS_READ",
  "diagnostics-run": "GO_DIAGNOSTICS_RUN",
  "diagnostics-attach": "GO_DIAGNOSTICS_ATTACH",
  "diagnostics-policy": "GO_DIAGNOSTICS_POLICY",
  // Batch 16 jaringan baca 24 GET pecah 8 grup app-saja,
  // urutan nyala ini (sisa 207->183); cpe-read Q1 payload
  // sandi Wi-Fi pending + cpe-detail-read Q2 GET-menulis
  // refresh ditahan penegasan, detail terakhir.
  "onus-read": "GO_ONUS_READ",
  "olts-db-read": "GO_OLTS_DB_READ",
  "routers-read": "GO_ROUTERS_READ",
  "ont-web-settings-read": "GO_ONT_WEB_SETTINGS_READ",
  "cpe-read": "GO_CPE_READ",
  "routers-live-read": "GO_ROUTERS_LIVE_READ",
  "olts-live-read": "GO_OLTS_LIVE_READ",
  "cpe-detail-read": "GO_CPE_DETAIL_READ",
  // Batch 17 aksi OLT/ONU/ONT 11 endpoint pecah 8 grup
  // app-saja, urutan nyala ini (sisa 183->172); reboot/
  // unbind destruktif terakhir, unbind paling akhir.
  "olt-sync-names-read": "GO_OLT_SYNC_NAMES_READ",
  "olt-probe": "GO_OLT_PROBE",
  "olt-probe-adhoc": "GO_OLT_PROBE_ADHOC",
  "onu-description": "GO_ONU_DESCRIPTION",
  "tr069-provision": "GO_TR069_PROVISION",
  "olt-sync-names-write": "GO_OLT_SYNC_NAMES_WRITE",
  "onu-reboot": "GO_ONU_REBOOT",
  "onu-unbind": "GO_ONU_UNBIND",
  // Batch 18 aksi/probe routers + CPE 7 POST pecah 6 grup
  // app-saja, urutan nyala ini (sisa 172->165); ping
  // sesi-saja Q1 ditahan, reboot destruktif terakhir.
  "cpe-test": "GO_CPE_TEST",
  "router-discover": "GO_ROUTER_DISCOVER",
  "router-test": "GO_ROUTER_TEST",
  "router-ping": "GO_ROUTER_PING",
  "cpe-wifi": "GO_CPE_WIFI",
  "cpe-reboot": "GO_CPE_REBOOT",
  // Batch 20 CRUD OLT/ONU/CPE/ONT + secrets 11 endpoint
  // pecah 6 grup app-saja, urutan nyala ini (sisa
  // 165->154); secrets plaintext terakhir Q3, CRUD/ont
  // sesudah Q1/Q2 kunci tuntas.
  "onu-map": "GO_ONU_MAP",
  "olt-match-changes": "GO_OLT_MATCH_CHANGES",
  "cpe-tasks": "GO_CPE_TASKS",
  "olt-crud": "GO_OLT_CRUD",
  "ont-web-settings": "GO_ONT_WEB_SETTINGS",
  "cpe-secrets": "GO_CPE_SECRETS",
  // Batch 21 CRUD routers + source-ip + bootstrap 7
  // endpoint pecah 3 grup app-saja, urutan nyala ini
  // (sisa 154->147); bootstrap apply menulis konfigurasi
  // perangkat terakhir, tidak dipecah dari inspect/prepare.
  "router-source-ip": "GO_ROUTER_SOURCE_IP",
  "routers-crud": "GO_ROUTERS_CRUD",
  "router-bootstrap": "GO_ROUTER_BOOTSTRAP",
  // Batch 22 anomalies inti 9 endpoint pecah 5 grup
  // app-saja, urutan nyala ini (sisa 147->138);
  // compare pisah customer-incidents (ringan vs agregat
  // 400 hari PII), write penulis alerts terakhir.
  "anomalies-read": "GO_ANOMALIES_READ",
  "diagnostics-compare": "GO_DIAGNOSTICS_COMPARE",
  "anomalies-detect": "GO_ANOMALIES_DETECT",
  "customer-incidents": "GO_CUSTOMER_INCIDENTS",
  "anomalies-write": "GO_ANOMALIES_WRITE",
  // Batch 23 alerts + tickets 9 endpoint pecah 4 grup
  // app-saja, urutan nyala ini (sisa 138->129); notify/
  // resend WA sesi-saja+threshold terakhir.
  "alerts-read": "GO_ALERTS_READ",
  "alerts-ticket": "GO_ALERTS_TICKET",
  "alerts-handle": "GO_ALERTS_HANDLE",
  "alerts-notify": "GO_ALERTS_NOTIFY",
  // Batch 24 billing baca 9 GET pecah 6 grup app-saja,
  // urutan nyala ini (sisa 129->120); runsnet tab DB
  // saja (customer-live tetap legacy sampai flag live
  // terakhir), mismatch Map belum bersama Q2 ditahan.
  "billing-read": "GO_BILLING_READ",
  "billing-runsnet-read": "GO_BILLING_RUNSNET_READ",
  "billing-invoice-wa": "GO_BILLING_INVOICE_WA",
  "billing-runsnet-settings": "GO_BILLING_RUNSNET_SETTINGS",
  "billing-mismatch-read": "GO_BILLING_MISMATCH_READ",
  "billing-runsnet-live": "GO_BILLING_RUNSNET_LIVE",
  // Batch 25 billing mutasi 11 endpoint 6 flag urutan
  // nyala risiko naik (sisa 120->109): mismatch-write
  // wajib berpasangan mismatch-read (Map bersama Q2),
  // sync mesin existing, settings-write tulis secret,
  // test SSRF pagar deviceprobe, settings-test login
  // bersama, runsnet-sync stream NDJSON terakhir.
  "billing-mismatch-write": "GO_BILLING_MISMATCH_WRITE",
  "billing-sync": "GO_BILLING_SYNC",
  "billing-runsnet-settings-write": "GO_BILLING_RUNSNET_SETTINGS_WRITE",
  "billing-test": "GO_BILLING_TEST",
  "billing-runsnet-settings-test": "GO_BILLING_RUNSNET_SETTINGS_TEST",
  "billing-runsnet-sync": "GO_BILLING_RUNSNET_SYNC",
  // Batch 26 payment 6 endpoint 5 flag urutan nyala
  // risiko naik (sisa 109->103): baca metode bayar
  // pisah tulis rekening tujuan, kasir-customers-put
  // kontrak eksternal, kasir-sync trigger ulang klaim
  // verified, bot-payment-proof pencipta klaim+trigger
  // Kasir+antre WA terakhir (Q1 audit nol/Q4 struk/Q5
  // idempotensi/Q6 env blocker flag grupnya).
  "payment-methods-read": "GO_PAYMENT_METHODS_READ",
  "payment-methods-write": "GO_PAYMENT_METHODS_WRITE",
  "kasir-customers-put": "GO_KASIR_CUSTOMERS_PUT",
  "kasir-sync": "GO_KASIR_SYNC",
  "bot-payment-proof": "GO_BOT_PAYMENT_PROOF",
  // Batch 28 bot baca/admin 14 GET pecah 6 grup
  // app-saja, urutan nyala ini (sisa 103->89):
  // billing receipts/report, admin chats/search/
  // recipients/phones/candidates/sessions, queue
  // outbox/stats/notices pemicu kirim, reminder,
  // settings brand/jam, invoice-image PNG+QR terakhir.
  "bot-read-billing": "GO_BOT_READ_BILLING",
  "bot-read-admin": "GO_BOT_READ_ADMIN",
  "bot-read-queue": "GO_BOT_READ_QUEUE",
  "bot-read-reminder": "GO_BOT_READ_REMINDER",
  "bot-read-settings": "GO_BOT_READ_SETTINGS",
  "bot-invoice-image": "GO_BOT_INVOICE_IMAGE",
  // Batch 29 bot mutasi non-inbound 11 endpoint pecah
  // 6 grup app-saja, urutan nyala ini (sisa 89->78):
  // sessions pause/resume, phones hubung/putus,
  // settings brand/jam, query audit/history/inbox,
  // notices penanda+receipts kirim ulang struk,
  // outbox tandai hasil+retry WA dobel terakhir.
  "bot-write-sessions": "GO_BOT_WRITE_SESSIONS",
  "bot-write-phones": "GO_BOT_WRITE_PHONES",
  "bot-write-settings": "GO_BOT_WRITE_SETTINGS",
  "bot-write-query": "GO_BOT_WRITE_QUERY",
  "bot-write-notices": "GO_BOT_WRITE_NOTICES",
  "bot-write-outbox": "GO_BOT_WRITE_OUTBOX",
  // Batch 30 WhatsApp + v1/wa 12 endpoint pecah 6
  // grup app-saja, urutan nyala ini (sisa 78->66):
  // read logs/recipients GET, recipients tulis,
  // v1-wa baca inbox/media/status, v1-wa kirim
  // antre Kasir, whatsapp kirim send+logs POST satu
  // grup wajib, retry WA dobel terakhir.
  "whatsapp-read": "GO_WHATSAPP_READ",
  "whatsapp-recipients": "GO_WHATSAPP_RECIPIENTS",
  "v1-wa-read": "GO_V1_WA_READ",
  "v1-wa-send": "GO_V1_WA_SEND",
  "whatsapp-send": "GO_WHATSAPP_SEND",
  "whatsapp-retry": "GO_WHATSAPP_RETRY",
  // Batch 31 bot inbound cutover 1 endpoint grup
  // app-saja, paling akhir sesudah shadow + dedupe
  // (sisa 66->65); dedupe messageId ditegakkan Go.
  "bot-inbound": "GO_BOT_INBOUND",
  // Batch 32 onboarding 10 endpoint pecah 3 grup
  // app-saja, urutan nyala ini (sisa 65->55): read
  // badge/gate/steps/tips GET, write gate POST +
  // integrations GET/POST (overview+override memori
  // satu era), mikrotik status + 2 probe SSRF
  // berkredensial terakhir.
  "onboarding-read": "GO_ONBOARDING_READ",
  "onboarding-write": "GO_ONBOARDING_WRITE",
  "onboarding-mikrotik": "GO_ONBOARDING_MIKROTIK",
  // Batch 33 settings/api-keys/ticket 9 endpoint pecah
  // 5 grup app-saja, urutan nyala ini (sisa 55->46):
  // settings baca mode/role/overview, tiket realtime
  // 60 detik, daftar api-keys, ubah peran+hapus user,
  // buat/cabut api-keys tampil-sekali terakhir.
  "settings-read": "GO_SETTINGS_READ",
  "realtime-ticket": "GO_REALTIME_TICKET",
  "api-keys-read": "GO_API_KEYS_READ",
  "settings-write": "GO_SETTINGS_WRITE",
  "api-keys-write": "GO_API_KEYS_WRITE",
  // Batch 34 migrations 7 endpoint pecah 6 grup
  // app-saja rekonsiliasi pola 5 vs explorer 4,
  // paling aman per kelas risiko, urutan nyala ini
  // (sisa 46->39): status GET baca murni, list+
  // history GET-menulis pelacak kegagalan, version
  // GET-menulis, verify runner dua kali, version
  // apply runner+retry+catat, run+retry+timescale
  // terakhir sesudah keputusan K kepemilikan+backup.
  "migrations-status": "GO_MIGRATIONS_STATUS",
  "migrations-read": "GO_MIGRATIONS_READ",
  "migrations-version-read": "GO_MIGRATIONS_VERSION_READ",
  "migrations-verify": "GO_MIGRATIONS_VERIFY",
  "migrations-version-apply": "GO_MIGRATIONS_VERSION_APPLY",
  "migrations-run": "GO_MIGRATIONS_RUN",
  // Batch 35 transfer + sheets-agent 5 endpoint
  // pecah 3 grup app-saja, urutan nyala ini (sisa
  // 39->34): transfer GET x2 baca config, transfer
  // POST x2 simulasi kosong persis (Q1), sheets-
  // agent POST tanpa auth terakhir (Q2 blocker).
  "transfer-read": "GO_TRANSFER_READ",
  "transfer-run": "GO_TRANSFER_RUN",
  "sheets-agent": "GO_SHEETS_AGENT",
  // Batch 36 deploy baca + OPTIONS 18 endpoint
  // pecah 5 grup app-saja usulan explorer (deviasi
  // pola 4 grup), urutan nyala ini (sisa 34->16):
  // public tanpa auth (env/health/install.sh),
  // session sesi apa pun (backups/preflight/
  // rollback/status mock+DDL), manage gerbang
  // env+loopback+system:manage, monitor token+
  // CORS, access-info SSH+token plaintext
  // terakhir (Q4 blocker).
  "deploy-read-public": "GO_DEPLOY_READ_PUBLIC",
  "deploy-read-session": "GO_DEPLOY_READ_SESSION",
  "deploy-read-manage": "GO_DEPLOY_READ_MANAGE",
  "deploy-monitor": "GO_DEPLOY_MONITOR",
  "deploy-access-info": "GO_DEPLOY_ACCESS_INFO",
  // Batch 37 deploy mutasi/SSH/execute/rollback 15
  // endpoint pecah 9 grup app-saja usulan explorer
  // (deviasi pola 8 grup: dry-run SSH+secret bukan
  // backup, device-access write-guard, execute
  // paling destruktif terakhir sesudah rollback),
  // urutan nyala ini (sisa 16->1): write-session
  // mock/DDL, markers-write monitor/SSRF, config-
  // write probe+write-guard, history-write cancel
  // semu+hapus log, ssh-credentials-write enkripsi,
  // ssh-probe auth host bebas+dry-run, ssh-exec
  // perintah bebas, rollback swap+restart, execute
  // build+migrasi+sinkron+swap terakhir (Q1/Q5).
  "deploy-write-session": "GO_DEPLOY_WRITE_SESSION",
  "deploy-markers-write": "GO_DEPLOY_MARKERS_WRITE",
  "deploy-config-write": "GO_DEPLOY_CONFIG_WRITE",
  "deploy-history-write": "GO_DEPLOY_HISTORY_WRITE",
  "deploy-ssh-credentials-write": "GO_DEPLOY_SSH_CREDENTIALS_WRITE",
  "deploy-ssh-probe": "GO_DEPLOY_SSH_PROBE",
  "deploy-ssh-exec": "GO_DEPLOY_SSH_EXEC",
  "deploy-rollback": "GO_DEPLOY_ROLLBACK",
  "deploy-execute": "GO_DEPLOY_EXECUTE",
  // Batch 38 endpoint terakhir: nyala paling akhir
  // sesudah deploy-execute + semua flag stabil (Q1).
  health: "GO_HEALTH",
  "map-read": "GO_MAP_READ",
  "peta-read": "GO_PETA_READ",
  "billing-wa": "GO_BILLING_WA",
};

// Cap body per grup, ditegakkan di proxy sebelum buffering (proxy jalan
// sebelum guard) dan di Go. Lewat cap = 413 perbedaan tercatat.
export const GO_BODY_CAPS: Record<GoGroup, number> = {
  notes: 128 * 1024,
  tutorial: 256 * 1024,
  thresholds: 16 * 1024,
  "feature-markers": 512 * 1024,
  devices: 256 * 1024,
  alignment: 16 * 1024,
  infrastructure: 256 * 1024,
  // GET tanpa body (body dibuang proxy): cap nominal pelengkap peta.
  "customers-read": 16 * 1024,
  // Mutasi customers body kecil semua (koordinat/durasi/pullFresh).
  "customers-write": 16 * 1024,
  // Batch 9 shapes/batch tanpa batas legacy; cap 1 MiB tercatat
  // (Q2), DELETE body dibuang proxy kedua grup.
  "map-drawing-write": 1024 * 1024,
  "peta-layers-write": 1024 * 1024,
  // Batch 10 body koordinat/port/hierarchy kecil; cap 16 KiB
  // tercatat (Q3).
  "map-location-write": 16 * 1024,
  "peta-location-write": 16 * 1024,
  // Batch 11 map details record tanpa batas legacy; cap 256 KiB
  // pola infrastructure. Peta geometry maks 2000 tuple; cap
  // 256 KiB tercatat.
  "map-infrastructure-write": 256 * 1024,
  "peta-devices-write": 256 * 1024,
  // Batch 12 map polyline/waypoints tanpa batas legacy; cap
  // 1 MiB pola drawing tercatat. Peta geometry maks 2000
  // tuple; cap 256 KiB tercatat (berlaku juga undo).
  "map-cables-routes-write": 1024 * 1024,
  "peta-routes-write": 256 * 1024,
  // Batch 13 body POST export kecil (dataset/format/range);
  // grup GET cap nominal pelengkap peta.
  "export-reports": 16 * 1024,
  "v1-audit": 16 * 1024,
  "v1-data": 16 * 1024,
  "config-status": 16 * 1024,
  // Batch 14 GET tanpa body: cap nominal pelengkap peta.
  "traffic-vlans": 16 * 1024,
  // Batch 15 body sah <1 KiB; cap 16 KiB pola thresholds.
  "diagnostics-read": 16 * 1024,
  "diagnostics-run": 16 * 1024,
  "diagnostics-attach": 16 * 1024,
  "diagnostics-policy": 16 * 1024,
  // Batch 16 GET tanpa body (body dibuang proxy; handler Go
  // cap 16 KiB 413 tercatat): cap nominal pelengkap peta.
  "onus-read": 16 * 1024,
  "olts-db-read": 16 * 1024,
  "routers-read": 16 * 1024,
  "ont-web-settings-read": 16 * 1024,
  "cpe-read": 16 * 1024,
  "routers-live-read": 16 * 1024,
  "olts-live-read": 16 * 1024,
  "cpe-detail-read": 16 * 1024,
  // Batch 17 cap 16 KiB; sync-names-write 64 KiB (onuIds
  // 512 UUID sah ~20 KiB). Body tanpa-body-sah legacy
  // ditolak 413 tercatat Q8.
  "olt-sync-names-read": 16 * 1024,
  "olt-probe": 16 * 1024,
  "olt-probe-adhoc": 16 * 1024,
  "onu-description": 16 * 1024,
  "tr069-provision": 16 * 1024,
  "olt-sync-names-write": 64 * 1024,
  "onu-reboot": 16 * 1024,
  "onu-unbind": 16 * 1024,
  // Batch 18 cap 16 KiB semua grup; body tanpa-body-sah
  // legacy (test/reboot) ditolak 413 tercatat Q8.
  "cpe-test": 16 * 1024,
  "router-discover": 16 * 1024,
  "router-test": 16 * 1024,
  "router-ping": 16 * 1024,
  "cpe-wifi": 16 * 1024,
  "cpe-reboot": 16 * 1024,
  // Batch 20 cap 16 KiB; cpe-tasks 64 KiB (parameters/
  // parameterValues legacy tanpa batas, cap tercatat).
  "onu-map": 16 * 1024,
  "olt-match-changes": 16 * 1024,
  "cpe-tasks": 64 * 1024,
  "olt-crud": 16 * 1024,
  "ont-web-settings": 16 * 1024,
  "cpe-secrets": 16 * 1024,
  // Batch 21 cap 16 KiB semua grup; DELETE routers body
  // dibuang proxy persis legacy (tidak opt-in).
  "router-source-ip": 16 * 1024,
  "routers-crud": 16 * 1024,
  "router-bootstrap": 16 * 1024,
  // Batch 22 cap 16 KiB create+PATCH+PUT (detail bebas
  // legacy tak berbatas tercatat); grup GET/detect cap
  // nominal, body detect POST dibuang proxy (di bawah).
  "anomalies-read": 16 * 1024,
  "diagnostics-compare": 16 * 1024,
  "anomalies-detect": 16 * 1024,
  "customer-incidents": 16 * 1024,
  "anomalies-write": 16 * 1024,
  // Batch 23 cap 16 KiB create+ticket (legacy tanpa cap
  // tercatat); read GET cap nominal, handle/notify body
  // tidak dibaca legacy = dibuang proxy (di bawah +
  // opsi per-endpoint handle).
  "alerts-read": 16 * 1024,
  "alerts-ticket": 16 * 1024,
  "alerts-handle": 16 * 1024,
  "alerts-notify": 16 * 1024,
  // Batch 24 GET tanpa body (body dibuang proxy): cap
  // nominal pelengkap peta.
  "billing-read": 16 * 1024,
  "billing-runsnet-read": 16 * 1024,
  "billing-invoice-wa": 16 * 1024,
  "billing-runsnet-settings": 16 * 1024,
  "billing-mismatch-read": 16 * 1024,
  "billing-runsnet-live": 16 * 1024,
  // Batch 25 grup berbody cap 16 KiB; grup tanpa-body
  // (sync/settings-test/runsnet-sync) body dibuang
  // proxy discard, cap nominal pelengkap peta.
  "billing-mismatch-write": 16 * 1024,
  "billing-sync": 16 * 1024,
  "billing-runsnet-settings-write": 16 * 1024,
  "billing-test": 16 * 1024,
  "billing-runsnet-settings-test": 16 * 1024,
  "billing-runsnet-sync": 16 * 1024,
  // Batch 26 cap 16 KiB grup kecil (GET/DELETE body
  // dibuang proxy, cap nominal); kasir-customers-put
  // 1 MiB (500 baris sah +-550 KiB, 16 KiB mematahkan
  // kontrak Kasir).
  "payment-methods-read": 16 * 1024,
  "payment-methods-write": 16 * 1024,
  "kasir-customers-put": 1024 * 1024,
  "kasir-sync": 16 * 1024,
  "bot-payment-proof": 16 * 1024,
  // Batch 28 GET tanpa body (body dibuang proxy): cap
  // nominal pelengkap peta; respons PNG/CSV/outbox
  // media tidak dipotong proxy.
  "bot-read-billing": 16 * 1024,
  "bot-read-admin": 16 * 1024,
  "bot-read-queue": 16 * 1024,
  "bot-read-reminder": 16 * 1024,
  "bot-read-settings": 16 * 1024,
  "bot-invoice-image": 16 * 1024,
  // Batch 29 cap 16 KiB grup kecil (DELETE phones +
  // retry body dibuang proxy, cap nominal); query
  // 8 MiB: inbox media base64 sah +-6,99 juta char +
  // teks 4000, audit detail tak terbatas legacy lewat
  // cap = 413 tercatat Q7 (payload sah inbox utuh).
  "bot-write-sessions": 16 * 1024,
  "bot-write-phones": 16 * 1024,
  "bot-write-settings": 16 * 1024,
  "bot-write-query": 8 * 1024 * 1024,
  // Gerbang drill Q7: notices 32 KiB — caption sah
  // 2000 code point astral ter-escape JSON +-24 KiB
  // (legacy nol cap), receipts segrup ikut 32 KiB.
  "bot-write-notices": 32 * 1024,
  "bot-write-outbox": 16 * 1024,
  // Batch 30 cap deviasi tercatat Q7 (legacy nol
  // cap): baca/v1-read GET body dibuang proxy cap
  // nominal, recipients 16 KiB (target padding tak
  // terbatas lewat cap = 413), send 32 KiB (message
  // 2000 code point astral ter-escape +-24 KiB),
  // v1-send 8 MiB (media base64 sah 6.990.507 char
  // + text astral), retry body dibuang cap nominal.
  "whatsapp-read": 16 * 1024,
  "whatsapp-recipients": 16 * 1024,
  "v1-wa-read": 16 * 1024,
  "v1-wa-send": 8 * 1024 * 1024,
  "whatsapp-send": 32 * 1024,
  "whatsapp-retry": 16 * 1024,
  // Batch 31 cap 64 KiB pola shadow (payload sah
  // terbesar text 4000 + name 100 + messageId 255
  // ter-escape penuh +-26 KiB; legacy nol cap Q8).
  "bot-inbound": 64 * 1024,
  // Batch 32 cap 16 KiB 4 POST (payload sah host/nama/
  // username/sandi/id/status/path uji; legacy nol cap
  // Q8); grup read GET body dibuang proxy cap nominal.
  "onboarding-read": 16 * 1024,
  "onboarding-write": 16 * 1024,
  "onboarding-mikrotik": 16 * 1024,
  // Batch 33 cap 16 KiB POST berbody settings-tulis +
  // api-keys buat (legacy nol cap Q8); GET body dibuang
  // proxy cap nominal, tiket discard-body tanpa cap
  // persis legacy (di bawah).
  "settings-read": 16 * 1024,
  "realtime-ticket": 16 * 1024,
  "api-keys-read": 16 * 1024,
  "settings-write": 16 * 1024,
  "api-keys-write": 16 * 1024,
  // Batch 34 cap 16 KiB run POST dua boolean (legacy
  // nol cap Q8); GET body dibuang proxy cap nominal,
  // verify/version-apply discard-body tanpa cap
  // persis legacy (di bawah).
  "migrations-status": 16 * 1024,
  "migrations-read": 16 * 1024,
  "migrations-version-read": 16 * 1024,
  "migrations-verify": 16 * 1024,
  "migrations-version-apply": 16 * 1024,
  "migrations-run": 16 * 1024,
  // Batch 35 cap deviasi tercatat Q8 (legacy nol
  // cap): transfer POST 16 KiB (daftar 7 tabel),
  // sheets prompt 64 KiB; GET body dibuang proxy
  // cap nominal.
  "transfer-read": 16 * 1024,
  "transfer-run": 16 * 1024,
  "sheets-agent": 64 * 1024,
  // Batch 36 GET/OPTIONS body dibuang proxy
  // persis legacy; cap nominal 16 KiB per grup.
  "deploy-read-public": 16 * 1024,
  "deploy-read-session": 16 * 1024,
  "deploy-read-manage": 16 * 1024,
  "deploy-monitor": 16 * 1024,
  "deploy-access-info": 16 * 1024,
  // Batch 37 cap deviasi tercatat Q11 (legacy nol
  // cap): session/markers/config/history/ssh-exec
  // 64 KiB, credentials+probe 256 KiB (kunci privat
  // + kredensial body ssh/test), rollback/execute
  // 16 KiB (execute+dry-run body dibuang proxy
  // per-endpoint persis legacy, dibaca-buang
  // ber-cap discardBodyCap P2-3 Galang).
  "deploy-write-session": 64 * 1024,
  "deploy-markers-write": 64 * 1024,
  "deploy-config-write": 64 * 1024,
  "deploy-history-write": 64 * 1024,
  "deploy-ssh-credentials-write": 256 * 1024,
  "deploy-ssh-probe": 256 * 1024,
  "deploy-ssh-exec": 64 * 1024,
  "deploy-rollback": 16 * 1024,
  "deploy-execute": 16 * 1024,
  // Batch 38 GET tanpa body: cap nominal 16 KiB.
  health: 16 * 1024,
  // Batch 8 GET tanpa body (body dibuang proxy): cap nominal.
  "map-read": 16 * 1024,
  "peta-read": 16 * 1024,
  // GET tanpa body (body dibuang proxy): cap nominal.
  "billing-wa": 16 * 1024,
};

// Fail-closed: hanya "1" menyalakan; nilai lain/typo = jalur legacy.
export function goFlagEnabled(value: string | undefined): boolean {
  return value === "1";
}

// Batas waktu membaca body permintaan di proxy (sebelum guard/auth):
// slow-drip tanpa kredensial tidak boleh menahan koneksi+memori Next
// tanpa batas. Tetap 12 detik untuk SEMUA grup, termasuk alignment:
// timeout fetch 30 detik di bawah hanya untuk menunggu Go, bukan
// untuk membaca body dari klien yang belum terauth.
export const GO_BODY_READ_TIMEOUT_MS = 12_000;

// Timeout fetch proxy->Go per grup (Q7 Batch 4): alignment
// insert-select bisa lewat 12 detik, legacy tanpa timeout; grup
// lain tetap 12 detik. Baca body klien tidak ikut peta ini.
// Batch 7 customers-write 180 detik (Q3): capture torch maks
// durasi+15 dan scrape RunsNet pullFresh lambat; lewat batas 502
// proxy dan tulisan parsial mungkin sudah terjadi (tercatat).
export const GO_PROXY_TIMEOUTS_MS: Record<GoGroup, number> = {
  notes: 12_000,
  tutorial: 12_000,
  thresholds: 12_000,
  "feature-markers": 12_000,
  devices: 12_000,
  alignment: 30_000,
  infrastructure: 12_000,
  "customers-read": 12_000,
  "customers-write": 180_000,
  // Batch 9 loop batch/reorder + transaksi undo: proxy 30 detik,
  // handler Go ctx 25 detik (Q3; timeout tengah = commit parsial
  // drawing tercatat, peta rollback utuh).
  "map-drawing-write": 30_000,
  "peta-layers-write": 30_000,
  // Batch 10 peta getMapData full-scan per mutasi: proxy 30
  // detik, handler Go ctx 25 detik (Q3/Q7).
  "map-location-write": 30_000,
  "peta-location-write": 30_000,
  // Batch 11 map pola infrastructure 12 detik; peta
  // getMapData full-scan + snap OSRM: proxy 30 detik, handler
  // Go ctx 25 detik.
  "map-infrastructure-write": 12_000,
  "peta-devices-write": 30_000,
  // Batch 12 map pola infrastructure 12 detik; peta
  // getMapData full-scan + snap OSRM: proxy 30 detik, handler
  // Go ctx 25 detik.
  "map-cables-routes-write": 12_000,
  "peta-routes-write": 30_000,
  // Batch 13 export full-scan proxy 30 detik/handler Go ctx
  // 25 detik pola map-read; v1-audit/v1-data/config-status
  // 12 detik pola infrastructure.
  "export-reports": 30_000,
  "v1-audit": 12_000,
  "v1-data": 12_000,
  "config-status": 12_000,
  // Batch 14 handler menunggu MikroTik + tulis DB: proxy 30
  // detik/handler Go ctx 25 detik pola map-read.
  "traffic-vlans": 30_000,
  // Batch 15 handler hanya DB + enqueue (run asinkron):
  // proxy 12 detik/handler Go ctx 10 detik pola infrastructure.
  "diagnostics-read": 12_000,
  "diagnostics-run": 12_000,
  "diagnostics-attach": 12_000,
  "diagnostics-policy": 12_000,
  // Batch 16 grup DB/config proxy 12 detik/handler Go ctx
  // 10 detik; grup hidup (MikroTik/HSGQ/GenieACS/refresh)
  // proxy 30 detik/ctx 25 detik pola map-read (Q5: legacy
  // tanpa batas aplikasi, onu-changes/resources bisa lama).
  "onus-read": 12_000,
  "olts-db-read": 12_000,
  "routers-read": 12_000,
  "ont-web-settings-read": 12_000,
  "cpe-read": 30_000,
  "routers-live-read": 30_000,
  "olts-live-read": 30_000,
  "cpe-detail-read": 30_000,
  // Batch 17: sync-read DB 12 dtk; probe/description/
  // reboot/unbind 30 dtk (legacy 25); tr069-provision
  // 60 dtk (ont-web legacy 50); sync-names-write 180 dtk
  // vs formula legacy 25+3/item tanpa batas (Q2 blocker).
  "olt-sync-names-read": 12_000,
  "olt-probe": 30_000,
  "olt-probe-adhoc": 30_000,
  "onu-description": 30_000,
  "tr069-provision": 60_000,
  "olt-sync-names-write": 180_000,
  "onu-reboot": 30_000,
  "onu-unbind": 30_000,
  // Batch 18: cpe-test 65 dtk (config env maks 60),
  // discover 15, router-test 12 (preflight 5), ping 15
  // (legacy abort 8/Go 10), wifi 60 (bawaan +-51; env
  // timeout besar Q7), reboot 30 (bawaan +-13).
  "cpe-test": 65_000,
  "router-discover": 15_000,
  "router-test": 12_000,
  "router-ping": 15_000,
  "cpe-wifi": 60_000,
  "cpe-reboot": 30_000,
  // Batch 20: onu-map/ont 30 dtk, match-changes 60
  // (sesi semua router), cpe-tasks 90 (wifi +-51;
  // mentah legacy tanpa batas Q7), olt-crud 20 (uji
  // telnet 10/HTTP 8), cpe-secrets 65 (NBI maks 60).
  "onu-map": 30_000,
  "olt-match-changes": 60_000,
  "cpe-tasks": 90_000,
  "olt-crud": 20_000,
  "ont-web-settings": 30_000,
  "cpe-secrets": 65_000,
  // Batch 21: source-ip 12 dtk (UDP 1,5 + DNS), crud 30
  // (preflight Go 5 + transaksi force), bootstrap 90
  // (sesi API 8 + verify REST 5 + tebakan sourceIp;
  // timeout tengah apply hasil perangkat tak diketahui,
  // inspect dulu jangan kirim ulang buta).
  "router-source-ip": 12_000,
  "routers-crud": 30_000,
  "router-bootstrap": 90_000,
  // Batch 22: read/detect/compare/write proxy 15 dtk
  // (handler Go ctx 12); customer-incidents agregat 400
  // hari proxy 30 dtk (ctx 25) pola map-read.
  "anomalies-read": 15_000,
  "diagnostics-compare": 15_000,
  "anomalies-detect": 15_000,
  "customer-incidents": 30_000,
  "anomalies-write": 15_000,
  // Batch 23: read/ticket proxy 15 dtk (handler Go ctx
  // 12); handle/notify 30 dtk (ctx 27, menunggu kirim WA
  // existing; timeout = hasil kirim tak diketahui, baca
  // log WA dulu jangan kirim ulang buta).
  "alerts-read": 15_000,
  "alerts-ticket": 15_000,
  "alerts-handle": 30_000,
  "alerts-notify": 30_000,
  // Batch 24 baca proxy 15 dtk (handler Go ctx 12);
  // runsnet-live 780 dtk (ctx 770) menampung login
  // rfetch legacy teoretis 2x3x120 dtk + jeda + detail
  // 2x10 dtk; timeout = hasil login tak diketahui,
  // jangan panggil ulang buta (sesi bersama bisa putus).
  "billing-read": 15_000,
  "billing-runsnet-read": 15_000,
  "billing-invoice-wa": 15_000,
  "billing-runsnet-settings": 15_000,
  "billing-mismatch-read": 15_000,
  "billing-runsnet-live": 780_000,
  // Batch 25: mismatch/settings-write/test proxy 15 dtk
  // (ctx Go 12, probe internal 8); billing-sync 670 dtk
  // (legacy 11 menit, syncer 10 menit); settings-test
  // 1100 dtk (3x rfetch 120 dtk teoretis); runsnet-sync
  // stream 1800 dtk. Timeout = hasil mutasi tak
  // diketahui, baca status/riwayat dulu, jangan ulang
  // buta (502 tanpa fallback/retry).
  "billing-mismatch-write": 15_000,
  "billing-sync": 670_000,
  "billing-runsnet-settings-write": 15_000,
  "billing-test": 15_000,
  "billing-runsnet-settings-test": 1_100_000,
  "billing-runsnet-sync": 1_800_000,
  // Batch 26: methods proxy 15 dtk (ctx Go 12),
  // kasir-put 30 (ctx 25, transaksi 500 upsert),
  // bot-payment-proof 90 (trigger Kasir 45 + render
  // struk + DB; timeout sesudah verified hasil tak
  // diketahui, replay imageHash aman), kasir-sync 960
  // (20 klaim x 45 dtk teoretis + DB). 502 tanpa
  // fallback/retry: uang tidak bergerak dua kali.
  "payment-methods-read": 15_000,
  "payment-methods-write": 15_000,
  "kasir-customers-put": 30_000,
  "kasir-sync": 960_000,
  "bot-payment-proof": 90_000,
  // Batch 28: baca proxy 15 dtk (ctx Go 12), image
  // 60 dtk (ctx 55, render+QR). 502 tanpa fallback/
  // retry: pending notices/outbox tidak dobel versi.
  "bot-read-billing": 15_000,
  "bot-read-admin": 15_000,
  "bot-read-queue": 15_000,
  "bot-read-reminder": 15_000,
  "bot-read-settings": 15_000,
  "bot-invoice-image": 60_000,
  // Batch 29 mutasi proxy 15 dtk (ctx Go 12). 502
  // eksplisit tanpa fallback/retry: hasil tak
  // diketahui sesudah commit, rekonsiliasi GET
  // Batch 28 dulu jangan POST ulang buta (Q2).
  "bot-write-sessions": 15_000,
  "bot-write-phones": 15_000,
  "bot-write-settings": 15_000,
  "bot-write-query": 15_000,
  "bot-write-notices": 15_000,
  "bot-write-outbox": 15_000,
  // Batch 30: baca/recipients/v1-read proxy 15 dtk
  // (ctx Go 12), v1-send 90 (ctx 85, refresh RunsNet
  // + render PNG), send/retry 180 (ctx 175, gateway
  // 10 dtk/pesan berurutan; broadcast >17 penerima
  // lambat tetap bisa 502 di tengah tercatat Q2/Q7).
  // 502 eksplisit tanpa fallback/retry: WA/antre
  // dobel lebih buruk daripada gagal jelas.
  "whatsapp-read": 15_000,
  "whatsapp-recipients": 15_000,
  "v1-wa-read": 15_000,
  "v1-wa-send": 90_000,
  "whatsapp-send": 180_000,
  "whatsapp-retry": 180_000,
  // Batch 31 inbound proxy 180 dtk (ctx Go 175):
  // wifi GenieACS 2x(20+15)+resolve, ont refresh
  // 15+detail, settle Kasir 45+struk; legacy nol
  // timeout Q8. 502 tanpa fallback/retry.
  "bot-inbound": 180_000,
  // Batch 32 proxy read/write 30 dtk (ctx Go 25),
  // mikrotik 12 dtk pola router-test (preflight Go
  // 5 dtk, ctx handler 10); 502 tanpa fallback/retry
  // agar probe/override tidak dobel (Q5).
  "onboarding-read": 30_000,
  "onboarding-write": 30_000,
  "onboarding-mikrotik": 12_000,
  // Batch 33 proxy 30 dtk semua grup (ctx Go 25, DB
  // lokal saja); 502 tanpa fallback/retry agar kunci
  // tampil-sekali/hapus user/tiket tidak dobel (Q5).
  "settings-read": 30_000,
  "realtime-ticket": 30_000,
  "api-keys-read": 30_000,
  "settings-write": 30_000,
  "api-keys-write": 30_000,
  // Batch 34 proxy status/read/version-read 30 dtk
  // (ctx Go 25), verify 120 dtk (runner dua kali),
  // version-apply/run 300 dtk (migrasi+retry+lock-
  // wait; legacy nol timeout Q8). 502 tanpa
  // fallback/retry: timeout sesudah DDL commit =
  // hasil tak diketahui, rekonsiliasi GET dulu (Q5).
  "migrations-status": 30_000,
  "migrations-read": 30_000,
  "migrations-version-read": 30_000,
  "migrations-verify": 120_000,
  "migrations-version-apply": 300_000,
  "migrations-run": 300_000,
  // Batch 35 proxy transfer-read 30 dtk, transfer-
  // run 300 dtk (baca 7 tabel + koneksi target),
  // sheets-agent 300 dtk SSE (legacy maxDuration
  // 120, Q5). 502 tanpa fallback/retry: timeout
  // sesudah log/audit/tulisan sheet = hasil tak
  // diketahui, rekonsiliasi dulu jangan POST ulang.
  "transfer-read": 30_000,
  "transfer-run": 300_000,
  "sheets-agent": 300_000,
  // Batch 36 proxy 30 dtk semua grup (cek health
  // dobel, probe+SSH access-info, remote 6/8 dtk,
  // exec server-status, rekonsiliasi history).
  // 502 tanpa fallback/retry: timeout sesudah
  // rekonsiliasi/DDL/SSH = hasil tak diketahui,
  // baca ulang jangan anggap gagal total.
  "deploy-read-public": 30_000,
  "deploy-read-session": 30_000,
  "deploy-read-manage": 30_000,
  "deploy-monitor": 30_000,
  "deploy-access-info": 30_000,
  // Batch 37 timeout proxy usulan explorer Q11:
  // grup cepat 30 dtk, ssh-probe 180 (dry-run 6-7
  // exec), ssh-exec 150 (timeoutMs maks 120),
  // rollback 240 (3 exec), execute 30 (202 cepat,
  // background di luar HTTP). 502 tanpa fallback/
  // retry: timeout sesudah efek = hasil tak
  // diketahui, rekonsiliasi baca dulu jangan ulang.
  "deploy-write-session": 30_000,
  "deploy-markers-write": 30_000,
  "deploy-config-write": 30_000,
  "deploy-history-write": 30_000,
  "deploy-ssh-credentials-write": 30_000,
  "deploy-ssh-probe": 180_000,
  "deploy-ssh-exec": 150_000,
  "deploy-rollback": 240_000,
  "deploy-execute": 30_000,
  // Batch 38 probe: 2 detik agar 502 cepat, di
  // bawah --max-time 5 deploy-runner (Q2).
  health: 2_000,
  // Batch 8 payload full-scan besar + GenieACS/MikroTik/seed VLAN:
  // proxy 30 detik, handler Go ctx 25 detik (Q tercatat).
  "map-read": 30_000,
  "peta-read": 30_000,
  "billing-wa": 12_000,
};

// Grup yang body POST-nya dibuang proxy persis legacy
// (Batch 22 detect: handler legacy tidak membaca body,
// query saja; cap tidak didaftarkan untuk body itu).
export const GO_BODY_DISCARD_GROUPS: ReadonlySet<GoGroup> = new Set([
  "anomalies-detect",
  // Batch 23 notify+resend: body tidak dibaca legacy.
  // Handle satu grup dengan create berbody memakai opsi
  // discardBody per-endpoint proxyGo.
  "alerts-notify",
  // Batch 25 tanpa-body persis legacy: billing/sync,
  // runsnet settings/test, runsnet/sync (stream).
  // DELETE mismatch body memang dibuang proxy bawaan
  // (grup mismatch-write tidak masuk DELETE body).
  "billing-sync",
  "billing-runsnet-settings-test",
  "billing-runsnet-sync",
  // Batch 30 retry: body tidak dibaca legacy.
  "whatsapp-retry",
  // Batch 33 tiket: body tidak dibaca legacy sama
  // sekali (content-type/body apa pun sukses selama
  // guard lolos), dibuang tanpa cap persis legacy.
  "realtime-ticket",
  // Batch 34 verify + version POST: body tidak
  // dibaca legacy sama sekali, dibuang tanpa cap
  // persis legacy (run berbody cap 16 KiB di atas).
  "migrations-verify",
  "migrations-version-apply",
]);

// Grup yang DELETE-nya membaca body (Batch 5 infrastructure:
// DELETE koleksi {id}). Grup lain body DELETE tetap dibuang
// persis perilaku lama; opt-in per grup, jangan digeneralisasi.
export const GO_DELETE_BODY_GROUPS: ReadonlySet<GoGroup> = new Set([
  "infrastructure",
  // Batch 11 DELETE koleksi map membaca {id} sama.
  "map-infrastructure-write",
]);

// Content-Length terdeklarasi > cap: tolak dini 413 tanpa membaca body.
// Nilai absen/bukan angka utuh = false; cap streaming readBodyCapped
// tetap penjaga untuk chunked/deklarasi berbohong.
export function contentLengthExceedsCap(
  value: string | null,
  cap: number,
): boolean {
  if (!value || !/^\d+$/.test(value.trim())) return false;
  return Number(value) > cap;
}

// Baca body stream dengan batas cap+1 agar body raksasa tanpa auth
// tidak menumpuk di memori Next, dan batas waktu keseluruhan agar
// slow-drip dibatalkan. null = melewati cap; timeout = throw (proxy
// memetakannya ke 502 kelas body, sama seperti gagal baca lain).
export async function readBodyCapped(
  body: ReadableStream<Uint8Array> | null,
  cap: number,
  timeoutMs: number = GO_BODY_READ_TIMEOUT_MS,
): Promise<Uint8Array<ArrayBuffer> | null> {
  if (!body) return new Uint8Array(0);
  const reader = body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    reader.cancel().catch(() => {});
  }, timeoutMs);
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (timedOut) throw new Error("body read timeout");
      if (done) break;
      total += value.byteLength;
      if (total > cap) {
        await reader.cancel().catch(() => {});
        return null;
      }
      chunks.push(value);
    }
  } finally {
    clearTimeout(timer);
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    out.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return out;
}

// Encode satu segmen path dari pengguna (id notes). Titik di-encode
// ganda (%252E): encodeURIComponent membiarkan titik, dan %2E tunggal
// pun masih dianggap dot-segment oleh parser URL/fetch sehingga
// id ".." menormalisasi path tujuan ke induknya. Dengan %252E segmen
// utuh sampai Go, id terbaca "%2E%2E" dan ditolak 422 UUID. Id sah
// (UUID) tidak ber-titik, jadi tidak terpengaruh.
export function encodeGoPathSegment(value: string): string {
  return encodeURIComponent(value).replaceAll(".", "%252E");
}

// Encode segmen id teks bebas (infrastructure: id bukan UUID, titik
// sah, mis. "titik.satu"). Titik tunggal %2E: segmen yang bukan
// dot-segment murni tidak dinormalisasi parser URL/fetch, dan Go
// PathValue men-decode-nya kembali jadi titik persis id legacy.
// Dobel-encode ala encodeGoPathSegment di sini justru merusak id:
// Go membaca "titik%2Esatu" dan baris asli tidak ketemu (blocker
// gerbang korpus Batch 5). Dot-segment murni "."/".." tetap
// dobel-encode persis helper lama: %2E tunggal akan dinormalisasi
// parser URL ke induknya (traversal), sedangkan %252E sampai Go
// sebagai "%2E"/"%2E%2E" tanpa mengubah path tujuan. Di permukaan
// publik Next pun menjawab 308 untuk %2E/%2E%2E sebelum route ini
// jalan, jadi id "."/".." memang tidak terjangkau handler legacy
// maupun proxy. Id literal "%2E" tidak bertabrakan dengan id
// ber-titik: "%" di-encode %25 oleh encodeURIComponent, jadi
// "%2E" -> "%252E" (Go membaca "%2E"), sedangkan "titik.satu" ->
// "titik%2Esatu" (Go membaca "titik.satu").
export function encodeGoTextPathSegment(value: string): string {
  if (value === "." || value === "..") return encodeGoPathSegment(value);
  return encodeURIComponent(value).replaceAll(".", "%2E");
}

// URL tujuan = alamat backend dari env + path konstanta/ter-encode dari
// route + query mentah. Query pengguna hanya menempel sebagai query
// string; tidak bisa mengubah host/path tujuan.
export function buildGoUrl(
  baseUrl: string,
  path: string,
  requestUrl: string,
): string {
  const base = baseUrl.replace(/\/+$/, "");
  return base + path + extractSearch(requestUrl);
}

// Header permintaan yang diteruskan ke Go: kredensial + konteks origin
// untuk guard Go. Sisanya (hop-by-hop, x-request-id klien, dll) dibuang.
export const GO_REQUEST_HEADERS: readonly string[] = [
  "authorization",
  "cookie",
  "origin",
  "sec-fetch-site",
  "content-type",
  "accept",
];

// Header respons Go yang diteruskan apa adanya. Set-Cookie dan
// hop-by-hop dibuang.
export const GO_RESPONSE_HEADERS: readonly string[] = [
  "content-type",
  "location",
  "cache-control",
  "x-request-id",
  "allow",
  "retry-after",
  "x-content-type-options",
  "content-disposition",
  // Batch 13 unduhan export: tanpa ini header hilang
  // diam-diam saat flag menyala.
  "x-row-count",
  "x-is-empty",
  // Batch 20 secrets: Pragma no-cache legacy diteruskan.
  "pragma",
  // Batch 25 stream NDJSON runsnet/sync.
  "x-accel-buffering",
  // Batch 36 OPTIONS/monitor CORS persis legacy;
  // grup lain tidak pernah mengesetnya di Go.
  "access-control-allow-origin",
  "access-control-allow-methods",
  "access-control-allow-headers",
];

function filterHeaders(
  headers: Iterable<readonly [string, string]>,
  allowedList: readonly string[],
): Record<string, string> {
  const allowed = new Set(allowedList);
  const out: Record<string, string> = {};
  for (const [name, value] of headers) {
    const lower = name.toLowerCase();
    if (allowed.has(lower)) out[lower] = value;
  }
  return out;
}

export function filterGoRequestHeaders(
  headers: Iterable<readonly [string, string]>,
): Record<string, string> {
  return filterHeaders(headers, GO_REQUEST_HEADERS);
}

export function filterGoResponseHeaders(
  headers: Iterable<readonly [string, string]>,
): Record<string, string> {
  return filterHeaders(headers, GO_RESPONSE_HEADERS);
}

// Satu baris log tingkat 502 proxy. Hanya grup + path konstanta +
// status/kelas kegagalan: tidak pernah query, kredensial, atau secret.
export function goProxyFailureLogLine(
  group: GoGroup,
  path: string,
  failure: number | string,
): string {
  const detail =
    typeof failure === "number" ? `status=${failure}` : `kelas=${failure}`;
  return `[go-proxy] 502 grup=${group} path=${path} ${detail}`;
}

export function goBackendUnreachableBody(): {
  error: { code: string; message: string };
} {
  return {
    error: {
      code: "BACKEND_UNREACHABLE",
      message: "Backend Go tidak dapat dihubungi.",
    },
  };
}

// Body 413 per grup sesuai bentuk error domainnya: tutorial
// datar {error}, drawing/map-location datar {ok:false,error}
// (Q2 Batch 9 / Q3 Batch 10),
// grup lain (termasuk infrastructure/peta) bersarang.
export function goPayloadTooLargeBody(
  group: GoGroup,
):
  | { error: { code: string; message: string } }
  | { error: string }
  | { ok: false; error: string } {
  if (group === "tutorial") return { error: "Payload terlalu besar" };
  // Batch 35 sheets-agent error datar persis legacy.
  if (group === "sheets-agent")
    return { error: "Body permintaan terlalu besar." };
  if (
    group === "map-drawing-write" ||
    group === "map-location-write" ||
    group === "map-cables-routes-write"
  )
    return { ok: false, error: "Body permintaan terlalu besar." };
  return {
    error: {
      code: "PAYLOAD_TOO_LARGE",
      message: "Body permintaan terlalu besar.",
    },
  };
}
