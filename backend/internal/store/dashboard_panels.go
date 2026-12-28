package store

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DashboardPanels: agregat panel dashboard rev1325 dari tabel nyata ORI.
// Tanpa PII: tidak ada nomor, isi pesan, atau nama pelanggan di hasil ini.
// Hari dihitung WIB (Asia/Jakarta). Sumber per bagian:
//   - BotPelanggan: bot_sessions.history (r=u pelanggan, b=bot, a=admin).
//   - BotOperator: whatsapp_logs (alert WA ke operator) + whatsapp_recipients
//     aktif. Perintah operator Hermes/gateway VPS tidak ada di database ini,
//     jadi kolom perintah tetap null (frontend menampilkan —).
//   - Whatsapp: wa_outbox (jalur Kasir/gateway) + bot_invoice_notices
//     (tagihan/bukti) + whatsapp_logs (alert operator), label jalur terpisah
//     agar tidak dobel hitung dalam satu angka.
//   - Aktivitas: bucket 12 jam wa_outbox.sent_at + whatsapp_logs.sent_at
//     (terkirim) dan alerts.detected_at (alert).
// Telegram operator tidak punya tabel/log di ORI: tidak diisi di sini.

type PanelBucket struct {
	At       int64 `json:"at"` // detik epoch awal bucket (jam WIB)
	Masuk    int   `json:"masuk"`
	Dibalas  int   `json:"dibalas"`
	Terkirim int   `json:"terkirim"`
	Alert    int   `json:"alert"`
}

type BotPelangganPanel struct {
	MasukHariIni        int      `json:"masukHariIni"`
	DibalasHariIni      int      `json:"dibalasHariIni"`
	DibalasAdminHariIni int      `json:"dibalasAdminHariIni"`
	MenungguBalasan     int      `json:"menungguBalasan"`
	ChatAktif15Menit    int      `json:"chatAktif15Menit"`
	RataResponsDetik    *float64 `json:"rataResponsDetik"`
	BalasanTerakhirAt   *int64   `json:"balasanTerakhirAt"`
	// GangguanHariIni: alert jaringan hari ini (tabel alerts nyata).
	GangguanHariIni *int          `json:"gangguanHariIni"`
	Buckets24Jam    []PanelBucket `json:"buckets24Jam"`
	// Buckets24Menit: 24 bucket 1 menit terakhir dari bot_sessions yang
	// sama, untuk Grafik Chat per Menit (sama demo, bukan wave palsu).
	Buckets24Menit []PanelBucket `json:"buckets24Menit"`
}

type BotOperatorPanel struct {
	// Perintah masuk/dijawab: sumbernya Hermes/gateway di VPS, belum
	// terhubung ke backend ORI ini. Null = tampil —, bukan nol.
	PerintahMasukHariIni   *int     `json:"perintahMasukHariIni"`
	SudahDijawabHariIni    *int     `json:"sudahDijawabHariIni"`
	RataResponsDetik       *float64 `json:"rataResponsDetik"`
	AlertDiteruskanHariIni int      `json:"alertDiteruskanHariIni"`
	AlertGagalHariIni      int      `json:"alertGagalHariIni"`
	AlertAntre             int      `json:"alertAntre"`
	OperatorAktif          int      `json:"operatorAktif"`
	AlertTerakhirAt        *int64   `json:"alertTerakhirAt"`
	// SumberTerhubung: log perintah Hermes/gateway sudah masuk ingest.
	SumberTerhubung bool          `json:"sumberTerhubung"`
	Buckets12Jam    []PanelBucket `json:"buckets12Jam"`
}

type WhatsappPanel struct {
	OutboxTerkirimHariIni     int      `json:"outboxTerkirimHariIni"`
	OutboxAntre               int      `json:"outboxAntre"`
	OutboxGagalHariIni        int      `json:"outboxGagalHariIni"`
	TagihanTerkirimHariIni    int      `json:"tagihanTerkirimHariIni"`
	BuktiLunasHariIni         int      `json:"buktiLunasHariIni"`
	AlertOperatorHariIni      int      `json:"alertOperatorHariIni"`
	AlertOperatorGagalHariIni int      `json:"alertOperatorGagalHariIni"`
	AlertOperatorAntre        int      `json:"alertOperatorAntre"`
	KirimTerakhirAt           *int64   `json:"kirimTerakhirAt"`
	RataKirimDetik            *float64 `json:"rataKirimDetik"`
	// DibacaHariIni dari wa_read_receipts (ingest gateway); null =
	// belum ada sumber baca, tampil — bukan 0.
	DibacaHariIni     *int   `json:"dibacaHariIni"`
	GatewayTerhubung  bool   `json:"gatewayTerhubung"`
	GatewayTerakhirAt *int64 `json:"gatewayTerakhirAt"`
	GatewayRttMs      *int   `json:"gatewayRttMs"`
}

type AktivitasTerbaru struct {
	Jenis  string `json:"jenis"` // alert|tagihan|bukti|info
	Label  string `json:"label"`
	Status string `json:"status"`
	At     int64  `json:"at"`
}

type AktivitasPanel struct {
	Buckets12Jam       []PanelBucket      `json:"buckets12Jam"`
	AlertHariIni       int                `json:"alertHariIni"`
	AlertAktif         int                `json:"alertAktif"`
	AlertKritisHariIni int                `json:"alertKritisHariIni"`
	TagihanHariIni     int                `json:"tagihanHariIni"`
	InfoHariIni        int                `json:"infoHariIni"`
	GagalHariIni       int                `json:"gagalHariIni"`
	AntreSekarang      int                `json:"antreSekarang"`
	TerkirimHariIni    int                `json:"terkirimHariIni"`
	Terbaru            []AktivitasTerbaru `json:"terbaru"`
}

type DashboardPanelsData struct {
	BotPelanggan BotPelangganPanel `json:"botPelanggan"`
	BotOperator  BotOperatorPanel  `json:"botOperator"`
	Whatsapp     WhatsappPanel     `json:"whatsapp"`
	Aktivitas    AktivitasPanel    `json:"aktivitas"`
	// Telegram null sampai log Telegram operator pertama masuk ingest.
	Telegram *TelegramPanel `json:"telegram"`
	// SectionErrors: bagian yang gagal dibaca (panel lain tetap
	// dikirim); frontend menampilkan — + alasan per bagian.
	SectionErrors map[string]string `json:"sectionErrors,omitempty"`
}

type DashboardPanelsStore struct {
	pool      *pgxpool.Pool
	purgeOnce sync.Once
}

func NewDashboardPanelsStore(pool *pgxpool.Pool) *DashboardPanelsStore {
	return &DashboardPanelsStore{pool: pool}
}

var wib = time.FixedZone("WIB", 7*60*60)

// historyEvents: riwayat bot_sessions yang cap waktunya terbaca. Isi pesan
// (t) tidak pernah dipilih, hanya peran + waktu.
const historyEvents = `
	SELECT s.phone, e->>'r' AS role, (e->>'at')::timestamptz AS at
	FROM bot_sessions s, jsonb_array_elements(s.history) e
	WHERE e->>'at' ~ '^\d{4}-\d{2}-\d{2}T'`

func (s *DashboardPanelsStore) DashboardPanels(ctx context.Context, now time.Time) (DashboardPanelsData, error) {
	var out DashboardPanelsData
	nowWib := now.In(wib)
	dayStart := time.Date(nowWib.Year(), nowWib.Month(), nowWib.Day(), 0, 0, 0, 0, wib)
	hourStart := time.Date(nowWib.Year(), nowWib.Month(), nowWib.Day(), nowWib.Hour(), 0, 0, 0, wib)
	bucket12 := hourStart.Add(-11 * time.Hour)
	bucket24 := hourStart.Add(-23 * time.Hour)

	var balasanTerakhir, alertTerakhir, kirimTerakhir *time.Time
	out.SectionErrors = map[string]string{}
	okSections := 0
	// Query dipisah per bagian (27 Des 2026): satu bagian gagal
	// tidak lagi menjatuhkan seluruh panels tiap poll.
	errBot := s.pool.QueryRow(ctx, `
		WITH ev AS (`+historyEvents+`),
		last_msg AS (
			SELECT DISTINCT ON (phone) phone, role, at FROM ev
			WHERE at >= $1 ORDER BY phone, at DESC
		),
		pairs AS (
			SELECT role, at,
				lag(role) OVER (PARTITION BY phone ORDER BY at) AS prev_role,
				lag(at) OVER (PARTITION BY phone ORDER BY at) AS prev_at
			FROM ev WHERE at >= $1
		)
		SELECT
			(SELECT count(*) FROM ev WHERE at >= $1 AND role = 'u'),
			(SELECT count(*) FROM ev WHERE at >= $1 AND role = 'b'),
			(SELECT count(*) FROM ev WHERE at >= $1 AND role = 'a'),
			(SELECT count(*) FROM last_msg WHERE role = 'u'),
			(SELECT count(DISTINCT phone) FROM ev WHERE at >= $2::timestamptz - interval '15 minutes'),
			(SELECT avg(extract(epoch FROM at - prev_at)) FROM pairs
				WHERE role IN ('b','a') AND prev_role = 'u'
				  AND at - prev_at BETWEEN interval '0' AND interval '1 hour'),
			(SELECT max(at) FROM ev WHERE role IN ('b','a'))
	`, dayStart, now).Scan(
		&out.BotPelanggan.MasukHariIni, &out.BotPelanggan.DibalasHariIni,
		&out.BotPelanggan.DibalasAdminHariIni, &out.BotPelanggan.MenungguBalasan,
		&out.BotPelanggan.ChatAktif15Menit, &out.BotPelanggan.RataResponsDetik,
		&balasanTerakhir,
	)
	if errBot != nil {
		sectionError(&out, "botPelanggan", "riwayat bot pelanggan gagal dibaca", errBot)
	} else {
		okSections++
	}
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM whatsapp_logs WHERE status = 'sent' AND sent_at >= $1),
			(SELECT count(*) FROM whatsapp_logs WHERE status = 'failed' AND created_at >= $1),
			(SELECT count(*) FROM whatsapp_logs WHERE status = 'pending'),
			(SELECT count(*) FROM whatsapp_recipients WHERE is_active),
			(SELECT max(sent_at) FROM whatsapp_logs WHERE status = 'sent'),
			(SELECT count(*) FROM wa_outbox WHERE status = 'sent' AND sent_at >= $1),
			(SELECT count(*) FROM wa_outbox WHERE status = 'pending'),
			(SELECT count(*) FROM wa_outbox WHERE status = 'failed' AND created_at >= $1),
			(SELECT count(*) FROM bot_invoice_notices WHERE kind = 'reminder' AND sent_at >= $1),
			(SELECT count(*) FROM bot_invoice_notices WHERE kind = 'paid' AND sent_at >= $1),
			(SELECT greatest(
				(SELECT max(sent_at) FROM wa_outbox WHERE status = 'sent'),
				(SELECT max(sent_at) FROM whatsapp_logs WHERE status = 'sent'),
				(SELECT max(sent_at) FROM bot_invoice_notices))),
			(SELECT avg(extract(epoch FROM sent_at - created_at)) FROM wa_outbox
				WHERE status = 'sent' AND sent_at >= $1 AND sent_at >= created_at),
			(SELECT count(*) FROM alerts WHERE detected_at >= $1),
			(SELECT count(*) FROM alerts WHERE status = 'active'),
			(SELECT count(*) FROM alerts WHERE detected_at >= $1 AND severity = 'critical')
	`, dayStart).Scan(
		&out.BotOperator.AlertDiteruskanHariIni, &out.BotOperator.AlertGagalHariIni,
		&out.BotOperator.AlertAntre, &out.BotOperator.OperatorAktif, &alertTerakhir,
		&out.Whatsapp.OutboxTerkirimHariIni, &out.Whatsapp.OutboxAntre,
		&out.Whatsapp.OutboxGagalHariIni, &out.Whatsapp.TagihanTerkirimHariIni,
		&out.Whatsapp.BuktiLunasHariIni, &kirimTerakhir,
		&out.Whatsapp.RataKirimDetik,
		&out.Aktivitas.AlertHariIni, &out.Aktivitas.AlertAktif,
		&out.Aktivitas.AlertKritisHariIni,
	)
	if err != nil {
		sectionError(&out, "whatsapp", "log WhatsApp/alert gagal dibaca", err)
	} else {
		okSections++
		out.BotPelanggan.GangguanHariIni = &out.Aktivitas.AlertHariIni
	}
	if okSections == 0 {
		return out, errBot
	}
	out.BotPelanggan.BalasanTerakhirAt = epochPtr(balasanTerakhir)
	out.BotOperator.AlertTerakhirAt = epochPtr(alertTerakhir)
	out.Whatsapp.KirimTerakhirAt = epochPtr(kirimTerakhir)
	out.Whatsapp.AlertOperatorHariIni = out.BotOperator.AlertDiteruskanHariIni
	out.Whatsapp.AlertOperatorGagalHariIni = out.BotOperator.AlertGagalHariIni
	out.Whatsapp.AlertOperatorAntre = out.BotOperator.AlertAntre
	out.Aktivitas.TagihanHariIni = out.Whatsapp.TagihanTerkirimHariIni + out.Whatsapp.BuktiLunasHariIni
	out.Aktivitas.InfoHariIni = out.Whatsapp.OutboxTerkirimHariIni
	out.Aktivitas.GagalHariIni = out.Whatsapp.OutboxGagalHariIni + out.Whatsapp.AlertOperatorGagalHariIni
	out.Aktivitas.AntreSekarang = out.Whatsapp.OutboxAntre + out.Whatsapp.AlertOperatorAntre
	out.Aktivitas.TerkirimHariIni = out.Whatsapp.OutboxTerkirimHariIni + out.Whatsapp.AlertOperatorHariIni

	if out.BotPelanggan.Buckets24Jam, err = s.botBuckets(ctx, bucket24, 24, "1 hour"); err != nil {
		sectionError(&out, "botBuckets", "grafik chat gagal dibaca", err)
		out.BotPelanggan.Buckets24Jam = []PanelBucket{}
	}
	minuteStart := now.Truncate(time.Minute).Add(-23 * time.Minute)
	if out.BotPelanggan.Buckets24Menit, err = s.botBuckets(ctx, minuteStart, 24, "1 minute"); err != nil {
		sectionError(&out, "botBucketsMenit", "grafik chat per menit gagal dibaca", err)
		out.BotPelanggan.Buckets24Menit = []PanelBucket{}
	}
	if out.Aktivitas.Buckets12Jam, err = s.aktivitasBuckets(ctx, bucket12); err != nil {
		sectionError(&out, "aktivitasBuckets", "grafik aktivitas gagal dibaca", err)
		out.Aktivitas.Buckets12Jam = []PanelBucket{}
	}
	// Grafik batang BOT Operator memakai bucket alert yang sama (whatsapp_logs).
	out.BotOperator.Buckets12Jam = out.Aktivitas.Buckets12Jam
	if out.Aktivitas.Terbaru, err = s.terbaru(ctx); err != nil {
		sectionError(&out, "terbaru", "aktivitas terbaru gagal dibaca", err)
		out.Aktivitas.Terbaru = []AktivitasTerbaru{}
	}
	if err := s.fillIngestPanels(ctx, &out, dayStart, now); err != nil {
		sectionError(&out, "ingest", "log perintah/Telegram/dibaca gagal dibaca", err)
	}
	if len(out.SectionErrors) == 0 {
		out.SectionErrors = nil
	}
	return out, nil
}

// sectionError mencatat alasan jujur ke frontend dan error aslinya ke log
// backend; sebelumnya error ditelan sehingga "gagal dibaca" tidak bisa
// ditelusuri dari log.
func sectionError(out *DashboardPanelsData, key, msg string, err error) {
	out.SectionErrors[key] = msg
	slog.Warn("panel dashboard bagian gagal dibaca", "section", key, "error", err)
}

func epochPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}

func (s *DashboardPanelsStore) botBuckets(ctx context.Context, from time.Time, count int, step string) ([]PanelBucket, error) {
	rows, err := s.pool.Query(ctx, `
		WITH ev AS (`+historyEvents+`),
		jam AS (SELECT generate_series($1::timestamptz, $1::timestamptz + ($2 - 1) * $3::interval, $3::interval) AS at)
		SELECT jam.at,
			count(ev.at) FILTER (WHERE ev.role = 'u'),
			count(ev.at) FILTER (WHERE ev.role IN ('b','a'))
		FROM jam LEFT JOIN ev ON ev.at >= jam.at AND ev.at < jam.at + $3::interval
		GROUP BY jam.at ORDER BY jam.at`, from, count, step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PanelBucket{}
	for rows.Next() {
		var at time.Time
		var b PanelBucket
		if err := rows.Scan(&at, &b.Masuk, &b.Dibalas); err != nil {
			return nil, err
		}
		b.At = at.Unix()
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *DashboardPanelsStore) aktivitasBuckets(ctx context.Context, from time.Time) ([]PanelBucket, error) {
	rows, err := s.pool.Query(ctx, `
		WITH jam AS (SELECT generate_series($1::timestamptz, $1::timestamptz + interval '11 hours', interval '1 hour') AS at),
		kirim AS (
			SELECT sent_at AS at FROM wa_outbox WHERE status = 'sent' AND sent_at >= $1
			UNION ALL
			SELECT sent_at FROM whatsapp_logs WHERE status = 'sent' AND sent_at >= $1
		)
		SELECT jam.at,
			(SELECT count(*) FROM kirim WHERE at >= jam.at AND at < jam.at + interval '1 hour'),
			(SELECT count(*) FROM alerts WHERE detected_at >= jam.at AND detected_at < jam.at + interval '1 hour')
		FROM jam ORDER BY jam.at`, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PanelBucket{}
	for rows.Next() {
		var at time.Time
		var b PanelBucket
		if err := rows.Scan(&at, &b.Terkirim, &b.Alert); err != nil {
			return nil, err
		}
		b.At = at.Unix()
		out = append(out, b)
	}
	return out, rows.Err()
}

// terbaru: 4 kejadian terakhir tanpa nama/nomor/isi pesan. Label alert dari
// jenisnya saja; judul alert bisa memuat nama pelanggan jadi tidak diambil.
func (s *DashboardPanelsStore) terbaru(ctx context.Context) ([]AktivitasTerbaru, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT jenis, label, status, at FROM (
			SELECT 'alert' AS jenis,
				CASE type WHEN 'offline' THEN 'Pelanggan offline'
					WHEN 'optical' THEN 'Redaman lemah'
					WHEN 'queue' THEN 'Antrean trafik tinggi'
					WHEN 'cpu' THEN 'CPU router tinggi'
					WHEN 'port' THEN 'Port bermasalah'
					ELSE 'Alert jaringan' END AS label,
				status, detected_at AS at
			FROM alerts ORDER BY detected_at DESC LIMIT 4
		) a
		UNION ALL
		SELECT jenis, label, status, at FROM (
			SELECT CASE kind WHEN 'paid' THEN 'bukti' ELSE 'tagihan' END AS jenis,
				CASE kind WHEN 'paid' THEN 'Bukti lunas terkirim'
					ELSE 'Pengingat tagihan terkirim' END AS label,
				'sent' AS status, sent_at AS at
			FROM bot_invoice_notices ORDER BY sent_at DESC LIMIT 4
		) n
		UNION ALL
		SELECT jenis, label, status, at FROM (
			SELECT 'info' AS jenis, 'Notifikasi operator WhatsApp' AS label, status,
				coalesce(sent_at, created_at) AS at
			FROM whatsapp_logs ORDER BY created_at DESC LIMIT 4
		) w
		ORDER BY at DESC LIMIT 4`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AktivitasTerbaru{}
	for rows.Next() {
		var at time.Time
		var item AktivitasTerbaru
		if err := rows.Scan(&item.Jenis, &item.Label, &item.Status, &at); err != nil {
			return nil, err
		}
		item.At = at.Unix()
		out = append(out, item)
	}
	return out, rows.Err()
}
