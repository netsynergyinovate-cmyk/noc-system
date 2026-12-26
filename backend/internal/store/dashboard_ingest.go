package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Ingest dashboard 27 Des 2026: jalur real VPS (Hermes/gateway WA/
// Telegram operator) -> ORI lewat WireGuard + app proxy, token
// DASHBOARD_INGEST_TOKEN. Tanpa PII: tidak ada nomor/isi pesan;
// operator_id = id samaran dari pengirim, phone_hash = hash nomor.
// Tabel dibuat IF NOT EXISTS (pola scanner/netflow existing).

type TelegramPanel struct {
	TerkirimHariIni      *int     `json:"terkirimHariIni"`
	Antre                *int     `json:"antre"`
	GagalHariIni         *int     `json:"gagalHariIni"`
	AlertTerkirimHariIni *int     `json:"alertTerkirimHariIni"`
	PaymentTertahan      *int     `json:"paymentTertahan"`
	OperatorMenerima     *int     `json:"operatorMenerima"`
	SudahDibacaHariIni   *int     `json:"sudahDibacaHariIni"`
	AlertTerakhirAt      *int64   `json:"alertTerakhirAt"`
	RataKirimDetik       *float64 `json:"rataKirimDetik"`
	Terhubung            bool     `json:"terhubung"`
	SumberTerakhirAt     *int64   `json:"sumberTerakhirAt"`
}

type IngestEvent struct {
	Kind         string     `json:"kind"` // operator_command|telegram|wa_read|heartbeat
	ID           string     `json:"id"`
	Source       string     `json:"source"`
	OperatorID   string     `json:"operatorId"`
	Command      string     `json:"command"`
	TelegramKind string     `json:"telegramKind"` // alert|payment|info
	Status       string     `json:"status"`
	PhoneHash    string     `json:"phoneHash"`
	RttMs        *int       `json:"rttMs"`
	At           *time.Time `json:"at"`
	AnsweredAt   *time.Time `json:"answeredAt"`
	SentAt       *time.Time `json:"sentAt"`
	ReadAt       *time.Time `json:"readAt"`
	DurationMs   *int       `json:"durationMs"`
}

var ingestDDL = []string{
	`CREATE TABLE IF NOT EXISTS operator_commands (
		id text PRIMARY KEY, source text NOT NULL DEFAULT 'hermes',
		operator_id text NOT NULL DEFAULT '', command text NOT NULL DEFAULT '',
		received_at timestamptz NOT NULL DEFAULT now(),
		answered_at timestamptz, status text NOT NULL DEFAULT 'received')`,
	`CREATE INDEX IF NOT EXISTS operator_commands_received_idx
		ON operator_commands (received_at DESC)`,
	`CREATE TABLE IF NOT EXISTS telegram_logs (
		id text PRIMARY KEY, kind text NOT NULL DEFAULT 'info',
		status text NOT NULL DEFAULT 'sent',
		operator_id text NOT NULL DEFAULT '',
		created_at timestamptz NOT NULL DEFAULT now(),
		sent_at timestamptz, read_at timestamptz, duration_ms integer)`,
	`CREATE INDEX IF NOT EXISTS telegram_logs_created_idx
		ON telegram_logs (created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS wa_read_receipts (
		id text PRIMARY KEY, phone_hash text NOT NULL DEFAULT '',
		read_at timestamptz NOT NULL DEFAULT now(), message_at timestamptz)`,
	`CREATE INDEX IF NOT EXISTS wa_read_receipts_read_idx
		ON wa_read_receipts (read_at DESC)`,
	`CREATE TABLE IF NOT EXISTS gateway_heartbeats (
		source text PRIMARY KEY, seen_at timestamptz NOT NULL DEFAULT now(),
		rtt_ms integer, status text NOT NULL DEFAULT 'online')`,
}

func (s *DashboardPanelsStore) ensureIngestTables(ctx context.Context) error {
	// Purge sampel seed lama sekali per proses: pola seed persis
	// rx=round(ul*1e9), tx=round(dl*1e9), cap waktu kelipatan 300
	// detik. Sampel nyata tidak cocok pola ini (counter kumulatif
	// atau 0 dari telemetry). Arsip sesudahnya murni nyata.
	s.purgeOnce.Do(func() {
		_, _ = s.pool.Exec(ctx, `
			DELETE FROM vlan_traffic_samples
			WHERE rx_bytes > 0
			  AND rx_bytes = round(upload_mbps * 1000000000)::bigint
			  AND tx_bytes = round(download_mbps * 1000000000)::bigint
			  AND mod(extract(epoch FROM sampled_at)::bigint, 300) = 0`)
	})
	for _, ddl := range ingestDDL {
		if _, err := s.pool.Exec(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

// IngestDashboard menyimpan batch event dari VPS. Idempoten per id.
func (s *DashboardPanelsStore) IngestDashboard(ctx context.Context, events []IngestEvent) (int, error) {
	if len(events) == 0 || len(events) > 200 {
		return 0, fmt.Errorf("jumlah event tidak valid")
	}
	for _, e := range events {
		switch e.Kind {
		case "operator_command", "telegram", "wa_read":
			if e.ID == "" {
				return 0, fmt.Errorf("%s tanpa id", e.Kind)
			}
		case "heartbeat":
		default:
			return 0, fmt.Errorf("kind ingest tidak dikenal: %s", e.Kind)
		}
	}
	if err := s.ensureIngestTables(ctx); err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	n := 0
	for _, e := range events {
		at := now
		if e.At != nil {
			at = *e.At
		}
		var err error
		switch e.Kind {
		case "operator_command":
			if e.ID == "" {
				return n, fmt.Errorf("operator_command tanpa id")
			}
			_, err = s.pool.Exec(ctx, `
				INSERT INTO operator_commands
					(id, source, operator_id, command, received_at, answered_at, status)
				VALUES ($1,$2,$3,$4,$5,$6,$7)
				ON CONFLICT (id) DO UPDATE SET
					answered_at = COALESCE(EXCLUDED.answered_at, operator_commands.answered_at),
					status = EXCLUDED.status`,
				e.ID, orDefault(e.Source, "hermes"), e.OperatorID,
				truncate(e.Command, 80), at, e.AnsweredAt,
				orDefault(e.Status, "received"))
		case "telegram":
			if e.ID == "" {
				return n, fmt.Errorf("telegram tanpa id")
			}
			_, err = s.pool.Exec(ctx, `
				INSERT INTO telegram_logs
					(id, kind, status, operator_id, created_at, sent_at, read_at, duration_ms)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
				ON CONFLICT (id) DO UPDATE SET
					status = EXCLUDED.status,
					sent_at = COALESCE(EXCLUDED.sent_at, telegram_logs.sent_at),
					read_at = COALESCE(EXCLUDED.read_at, telegram_logs.read_at),
					duration_ms = COALESCE(EXCLUDED.duration_ms, telegram_logs.duration_ms)`,
				e.ID, orDefault(e.TelegramKind, "info"),
				orDefault(e.Status, "sent"), e.OperatorID, at,
				e.SentAt, e.ReadAt, e.DurationMs)
		case "wa_read":
			if e.ID == "" {
				return n, fmt.Errorf("wa_read tanpa id")
			}
			readAt := at
			if e.ReadAt != nil {
				readAt = *e.ReadAt
			}
			_, err = s.pool.Exec(ctx, `
				INSERT INTO wa_read_receipts (id, phone_hash, read_at, message_at)
				VALUES ($1,$2,$3,$4) ON CONFLICT (id) DO NOTHING`,
				e.ID, e.PhoneHash, readAt, e.At)
		case "heartbeat":
			_, err = s.pool.Exec(ctx, `
				INSERT INTO gateway_heartbeats (source, seen_at, rtt_ms, status)
				VALUES ($1,$2,$3,$4)
				ON CONFLICT (source) DO UPDATE SET
					seen_at = EXCLUDED.seen_at, rtt_ms = EXCLUDED.rtt_ms,
					status = EXCLUDED.status`,
				orDefault(e.Source, "wa-gateway"), at, e.RttMs,
				orDefault(e.Status, "online"))
		default:
			return n, fmt.Errorf("kind ingest tidak dikenal: %s", e.Kind)
		}
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func orDefault(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func truncate(v string, max int) string {
	if len(v) > max {
		return v[:max]
	}
	return v
}

// fillIngestPanels mengisi perintah operator, Telegram, dibaca WA,
// dan heartbeat gateway dari tabel ingest. Tabel kosong = field
// tetap null (tampil — + alasan), bukan nol karangan. Error query
// dikembalikan sebagai error bagian, panel lain tetap jalan.
func (s *DashboardPanelsStore) fillIngestPanels(ctx context.Context, out *DashboardPanelsData, dayStart, now time.Time) error {
	if err := s.ensureIngestTables(ctx); err != nil {
		return err
	}
	// Perintah operator Hermes/gateway.
	var cmdTotal int64
	var cmdMasuk, cmdJawab int
	var cmdRata *float64
	err := s.pool.QueryRow(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE received_at >= $1),
			count(*) FILTER (WHERE answered_at >= $1),
			avg(extract(epoch FROM answered_at - received_at))
				FILTER (WHERE answered_at >= $1 AND answered_at >= received_at)
		FROM operator_commands`, dayStart).
		Scan(&cmdTotal, &cmdMasuk, &cmdJawab, &cmdRata)
	if err != nil {
		return err
	}
	if cmdTotal > 0 {
		out.BotOperator.PerintahMasukHariIni = &cmdMasuk
		out.BotOperator.SudahDijawabHariIni = &cmdJawab
		out.BotOperator.RataResponsDetik = cmdRata
		out.BotOperator.SumberTerhubung = true
	}
	// Telegram operator.
	var tgTotal int64
	tg := TelegramPanel{}
	var tgTerkirim, tgAntre, tgGagal, tgAlert, tgPayment, tgOperator, tgDibaca int
	var tgTerakhir, tgSumber *time.Time
	err = s.pool.QueryRow(ctx, `
		SELECT count(*),
			count(*) FILTER (WHERE status = 'sent' AND sent_at >= $1),
			count(*) FILTER (WHERE status = 'pending'),
			count(*) FILTER (WHERE status = 'failed' AND created_at >= $1),
			count(*) FILTER (WHERE kind = 'alert' AND status = 'sent' AND sent_at >= $1),
			count(*) FILTER (WHERE kind = 'payment' AND status = 'pending'),
			count(DISTINCT operator_id) FILTER (WHERE operator_id <> '' AND sent_at >= $1),
			count(*) FILTER (WHERE read_at >= $1),
			max(sent_at) FILTER (WHERE kind = 'alert'),
			max(created_at),
			avg(duration_ms) FILTER (WHERE sent_at >= $1 AND duration_ms IS NOT NULL) / 1000.0
		FROM telegram_logs`, dayStart).
		Scan(&tgTotal, &tgTerkirim, &tgAntre, &tgGagal, &tgAlert,
			&tgPayment, &tgOperator, &tgDibaca, &tgTerakhir, &tgSumber,
			&tg.RataKirimDetik)
	if err != nil {
		return err
	}
	if tgTotal > 0 {
		tg.TerkirimHariIni = &tgTerkirim
		tg.Antre = &tgAntre
		tg.GagalHariIni = &tgGagal
		tg.AlertTerkirimHariIni = &tgAlert
		tg.PaymentTertahan = &tgPayment
		tg.OperatorMenerima = &tgOperator
		tg.SudahDibacaHariIni = &tgDibaca
		tg.AlertTerakhirAt = epochPtr(tgTerakhir)
		tg.SumberTerakhirAt = epochPtr(tgSumber)
		tg.Terhubung = tgSumber != nil && now.Sub(*tgSumber) < 24*time.Hour
		out.Telegram = &tg
	}
	// Dibaca WA + heartbeat gateway.
	var readTotal int64
	var dibaca int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE read_at >= $1)
		FROM wa_read_receipts`, dayStart).Scan(&readTotal, &dibaca); err != nil {
		return err
	}
	if readTotal > 0 {
		out.Whatsapp.DibacaHariIni = &dibaca
	}
	var seenAt *time.Time
	var rtt *int
	err = s.pool.QueryRow(ctx, `
		SELECT seen_at, rtt_ms FROM gateway_heartbeats
		WHERE source = 'wa-gateway'`).Scan(&seenAt, &rtt)
	if err == nil && seenAt != nil {
		out.Whatsapp.GatewayTerakhirAt = epochPtr(seenAt)
		out.Whatsapp.GatewayRttMs = rtt
		out.Whatsapp.GatewayTerhubung = now.Sub(*seenAt) < 2*time.Minute
	}
	return nil
}
