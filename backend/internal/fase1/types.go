// Package fase1 adalah port Go endpoint baca-saja Fase 1 migrasi backend
// NOC (setup/status, audit, audit/export, netflow, network/latency,
// dashboard/metrics, traffic/trend). Bentuk respons, semantik mock/demo, dan
// keanehan parser query meniru implementasi Next.js lama persis; route Next
// lama menjadi proxy tipis bertiket internal "fase1:proxy" di belakang flag
// FASE1_GO_* (bawaan mati). Lihat fase-1-rencana-planner.md.
package fase1

import (
	"context"
	"encoding/json"
	"net/url"
	"time"
)

// RouterReader membaca path /rest/... router terdaftar lewat gateway yang
// sama dengan yang dipakai Next.js (routerproxy.Source memenuhinya).
type RouterReader interface {
	Read(ctx context.Context, routerID, restPath string, query url.Values) ([]byte, error)
}

// Repository adalah semua query database Fase 1. Implementasi aslinya
// PGStore; tes memakai fake.
type Repository interface {
	ConnectedDevices(ctx context.Context) (routers, olts int, err error)
	AuditRows(ctx context.Context, q AuditRowsQuery) ([]AuditRow, error)
	NetflowFlows(ctx context.Context, q NetflowFlowsQuery) ([]NetflowRow, error)
	NetflowHistoryRows(ctx context.Context, q NetflowHistoryQuery) ([]NetflowHistoryRow, error)
	NetflowAny(ctx context.Context) (bool, error)
	NetflowStatus(ctx context.Context, freshSince time.Time) (total int, last *time.Time, activeRouters int, err error)
	MetricsAggregates(ctx context.Context, now time.Time) (MetricsAggregates, error)
	RoutersForCPU(ctx context.Context) ([]RouterRef, error)
	TrafficHistory(ctx context.Context, q TrafficHistoryQuery) ([]HistoryPoint, error)
	TrafficRouters(ctx context.Context, routerID string) ([]RouterRef, error)
	PersistTrafficSample(ctx context.Context, routerID string, insertAt, lastSeenAt time.Time, rxMbps, txMbps float64) error
}

// --- setup/status ---

type ConnectedDevices struct {
	Routers int `json:"routers"`
	Olts    int `json:"olts"`
}

type SetupData struct {
	IsDemo            bool             `json:"isDemo"`
	Connected         ConnectedDevices `json:"connected"`
	HasDevices        bool             `json:"hasDevices"`
	CanEnterDashboard bool             `json:"canEnterDashboard"`
	RedirectURL       string           `json:"redirectUrl"`
}

// --- audit ---

type AuditListQuery struct {
	Limit     int
	BeforeSec *float64 // detik epoch (parser manual legacy)
	Action    string
	UserID    string
	Q         string
}

type AuditExportQuery struct {
	Limit  int
	Before *time.Time
	Action string
	UserID string
	Q      string
}

type AuditRowsQuery struct {
	Limit  int
	Before *time.Time
	Action string
	UserID string
	Q      string
}

// AuditRow adalah satu baris audit_log LEFT JOIN "user".
type AuditRow struct {
	ID         string
	UserID     *string
	Action     string
	Target     string
	Detail     json.RawMessage
	CreatedAt  time.Time
	ActorName  *string
	ActorEmail *string
}

type AuditActor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AuditEntry struct {
	ID      string          `json:"id"`
	At      int64           `json:"at"`
	Actor   AuditActor      `json:"actor"`
	Action  string          `json:"action"`
	Target  string          `json:"target"`
	Summary string          `json:"summary"`
	Changes json.RawMessage `json:"changes"`
}

// --- netflow ---

type NetflowQuery struct {
	Range    string
	RouterID string
	Protocol string
	App      string
	Q        string
	Limit    int
}

type NetflowFlowsQuery struct {
	Since    time.Time
	RouterID string
	Protocol string // kosong = tanpa filter (termasuk "ALL")
	Q        string // sudah di-trim
	Limit    int
}

type NetflowRow struct {
	ID         string
	RouterID   *string
	RouterName *string
	SrcIP      string
	SrcPort    int
	DstIP      string
	DstPort    int
	Protocol   string
	Bytes      int64
	Packets    int64
	CapturedAt time.Time
}

type NetflowRecord struct {
	ID          string `json:"id"`
	RouterID    string `json:"routerId"`
	RouterName  string `json:"routerName"`
	SrcIP       string `json:"srcIp"`
	SrcPort     int    `json:"srcPort"`
	DstIP       string `json:"dstIp"`
	DstPort     int    `json:"dstPort"`
	Protocol    string `json:"protocol"`
	App         string `json:"app"`
	Bytes       int64  `json:"bytes"`
	Packets     int64  `json:"packets"`
	StartedAt   int64  `json:"startedAt"`
	DurationSec int64  `json:"durationSec"`
	EndedAt     int64  `json:"endedAt"`
}

type TopFlowsResult struct {
	Flows        []NetflowRecord `json:"flows"`
	TotalBytes   int64           `json:"totalBytes"`
	TotalPackets int64           `json:"totalPackets"`
}

type NetflowHistoryQuery struct {
	FromSec  int64
	NowSec   int64
	StepSec  int64
	RouterID string
	Protocol string
}

type NetflowHistoryRow struct {
	Bucket   int64
	Protocol string
	DstPort  int
	Bytes    float64
	Packets  float64
}

type FlowHistoryPoint struct {
	At            int64   `json:"at"`
	BytesPerSec   float64 `json:"bytesPerSec"`
	PacketsPerSec float64 `json:"packetsPerSec"`
	TopApp        string  `json:"topApp,omitempty"`
}

type FlowHistory struct {
	Range  string             `json:"range"`
	Points []FlowHistoryPoint `json:"points"`
}

type NetflowStatusData struct {
	IsDemo             bool    `json:"isDemo"`
	TotalSamples       int     `json:"totalSamples"`
	LastCapturedAt     *string `json:"lastCapturedAt"`
	IsActive           bool    `json:"isActive"`
	ActiveRoutersCount int     `json:"activeRoutersCount"`
}

// --- network/latency ---

type LatencyItem struct {
	Name      string   `json:"name"`
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	LatencyMs *float64 `json:"latencyMs"`
	Status    string   `json:"status"`
	CheckedAt string   `json:"checkedAt"`
}

type LatencyData struct {
	AvgLatencyMs *float64      `json:"avgLatencyMs"`
	OnlineCount  int           `json:"onlineCount"`
	TotalCount   int           `json:"totalCount"`
	Items        []LatencyItem `json:"items"`
	MeasuredAt   string        `json:"measuredAt"`
}

// --- dashboard/metrics ---

type TrafficRate struct {
	RxMbps float64
	TxMbps float64
}

type MetricsAggregates struct {
	CustTotal      int
	CustOnline     int
	CustWeak       int
	CustCritical   int
	CustPaid       int
	CustIsolated   int
	RoutersTotal   int
	RoutersActive  int
	AlertsActive   int
	AlertsCritical int
	AlertsWarning  int
	Traffic        []TrafficRate
}

// DashboardKpiMetrics urutan field mengikuti interface TS legacy.
type DashboardKpiMetrics struct {
	OnlineCount           int     `json:"onlineCount"`
	OfflineCount          int     `json:"offlineCount"`
	TotalCustomers        int     `json:"totalCustomers"`
	PercentOnline         int     `json:"percentOnline"`
	WeakSignalCount       int     `json:"weakSignalCount"`
	CriticalSignalCount   int     `json:"criticalSignalCount"`
	ActiveRouterCount     int     `json:"activeRouterCount"`
	TotalRouters          int     `json:"totalRouters"`
	RouterCPUAverage      float64 `json:"routerCpuAverage"`
	TotalBandwidthInMbps  float64 `json:"totalBandwidthInMbps"`
	TotalBandwidthOutMbps float64 `json:"totalBandwidthOutMbps"`
	ActiveAlertsCount     int     `json:"activeAlertsCount"`
	CriticalAlertsCount   int     `json:"criticalAlertsCount"`
	WarningAlertsCount    int     `json:"warningAlertsCount"`
	BillingPaidCount      int     `json:"billingPaidCount"`
	BillingIsolatedCount  int     `json:"billingIsolatedCount"`
	SourceStatus          string  `json:"sourceStatus"`
	GeneratedAt           string  `json:"generatedAt"`
}

// --- traffic/trend ---

type TrafficQuery struct {
	Range    string
	RouterID string
	NowSec   *int64
}

type TrafficHistoryQuery struct {
	FromSec  int64
	ToSec    int64 // eksklusif
	StepSec  int64
	RouterID string
}

type HistoryPoint struct {
	At     int64
	RxMbps float64
	TxMbps float64
}

type RouterRef struct {
	ID     string
	Name   string
	Status string
}

type TrafficTrendPoint struct {
	Timestamp    int64   `json:"timestamp"`
	TimeLabel    string  `json:"timeLabel"`
	DownloadMbps float64 `json:"downloadMbps"`
	UploadMbps   float64 `json:"uploadMbps"`
	TotalMbps    float64 `json:"totalMbps"`
	PeakMbps     float64 `json:"peakMbps"`
}

type TrafficInterfaceSample struct {
	ID             string   `json:"id"`
	RouterID       string   `json:"routerId"`
	RouterName     string   `json:"routerName"`
	InterfaceName  string   `json:"interfaceName"`
	Role           string   `json:"role"`
	RxMbps         float64  `json:"rxMbps"`
	TxMbps         float64  `json:"txMbps"`
	RxErrorsPerMin int      `json:"rxErrorsPerMin"`
	TxErrorsPerMin int      `json:"txErrorsPerMin"`
	Status         string   `json:"status"`
	SpeedLimitMbps *float64 `json:"speedLimitMbps,omitempty"`
}

type TrafficOverview struct {
	CurrentDownloadMbps   float64 `json:"currentDownloadMbps"`
	CurrentUploadMbps     float64 `json:"currentUploadMbps"`
	PeakMbps              float64 `json:"peakMbps"`
	AvgMbps               float64 `json:"avgMbps"`
	TotalVolumeGb         float64 `json:"totalVolumeGb"`
	ActiveInterfacesCount int     `json:"activeInterfacesCount"`
	Range                 string  `json:"range"`
	SourceStatus          string  `json:"sourceStatus"`
	LastSampledAt         string  `json:"lastSampledAt"`
}

type TrafficData struct {
	Overview     TrafficOverview          `json:"overview"`
	Series       []TrafficTrendPoint      `json:"series"`
	Interfaces   []TrafficInterfaceSample `json:"interfaces"`
	SourceStatus string                   `json:"sourceStatus"`
}
