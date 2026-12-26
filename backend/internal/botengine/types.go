// Package botengine adalah port murni src/lib/bot/engine.ts (Batch 27
// shadow): keputusan reply/mute/llm tanpa I/O sendiri, semua lewat Deps.
// Shadow memakai deps baca read-only + recording mock efek: nol kirim WA,
// nol tulis sesi, nol LLM. Cakupan port: seluruh decide/runBot engine.ts
// (semua intent + state), format bill/outage/ont/devices/usage, llmPrompt,
// fallbackReply. Di luar port: ont.ts/invoice.ts (hasilnya masuk lewat
// Deps.Ont / Config.PaymentInfo dari payload), settle proofName (mock).
package botengine

import "time"

const (
	SessionTimeoutMs = 15 * 60_000
	RequestTimeoutMs = 24 * 60 * 60_000
	PauseMs          = 60 * 60_000
	OwnerPauseMs     = 5 * 60_000
	IDLockMs         = 30 * 60_000
	MaxIDFails       = 3
	MaxPhones        = 3
	LongMessageWords = 15
	HistoryMax       = 12
	HistoryTTLMs     = 15 * 60_000
	historyTextMax   = 500
	// Konstanta classifier optik legacy (onu-trouble-classifier.ts).
	OpticalCriticalDbm = -27.0
	OpticalWarningDbm  = -25.0
)

type Sender struct {
	Kind       string `json:"kind"` // guest | customer
	CustomerID string `json:"customerId,omitempty"`
	Role       string `json:"role,omitempty"` // primary | member
}

type Turn struct {
	R  string `json:"r"`
	T  string `json:"t"`
	At string `json:"at"`
}

type Session struct {
	History        []Turn            `json:"history,omitempty"`
	State          string            `json:"state"`
	Data           map[string]string `json:"data"`
	PinFailed      int               `json:"pinFailed"`
	PinLockedUntil *time.Time        `json:"pinLockedUntil"`
	PausedUntil    *time.Time        `json:"pausedUntil"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

func IdleSession(now time.Time) Session {
	return Session{State: "idle", Data: map[string]string{}, UpdatedAt: now}
}

type Invoice struct {
	Periode   *string `json:"periode"`
	DueDate   *string `json:"dueDate"`
	Remaining float64 `json:"remaining"`
}

type LastProof struct {
	At     time.Time `json:"at"`
	Amount *float64  `json:"amount"`
	Note   string    `json:"note"`
}

type OntHost struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	Wifi bool   `json:"wifi"`
}

type OntWlan struct {
	SSID    string `json:"ssid"`
	Clients int    `json:"clients"`
	Enabled bool   `json:"enabled"`
}

type OntInfo struct {
	Model         string    `json:"model"`
	Firmware      string    `json:"firmware"`
	Serial        string    `json:"serial"`
	UptimeSeconds *float64  `json:"uptimeSeconds"`
	LastInform    *string   `json:"lastInform"`
	Fresh         bool      `json:"fresh"`
	WanStatus     string    `json:"wanStatus"`
	WanIP         string    `json:"wanIp"`
	RxDbm         *float64  `json:"rxDbm"`
	TxDbm         *float64  `json:"txDbm"`
	TemperatureC  *float64  `json:"temperatureC"`
	CPUPercent    *float64  `json:"cpuPercent"`
	Wlans         []OntWlan `json:"wlans"`
	LanUp         int       `json:"-"`
	LanTotal      int       `json:"-"`
	Lan           struct {
		Up    int `json:"up"`
		Total int `json:"total"`
	} `json:"lan"`
	Hosts []OntHost `json:"hosts"`
}

type ByteUse struct {
	Download float64 `json:"download"`
	Upload   float64 `json:"upload"`
}

type UsageInfo struct {
	Today     ByteUse  `json:"today"`
	Last7d    ByteUse  `json:"last7d"`
	ThisMonth ByteUse  `json:"thisMonth"`
	Since     *float64 `json:"since"`
	Live      *struct {
		DownloadBps    float64 `json:"downloadBps"`
		UploadBps      float64 `json:"uploadBps"`
		MaxDownloadBps float64 `json:"maxDownloadBps"`
		MaxUploadBps   float64 `json:"maxUploadBps"`
	} `json:"live"`
	LiveError bool `json:"liveError"`
}

type CustomerFacts struct {
	Name       string     `json:"name"`
	Code       string     `json:"code"`
	IsOnline   bool       `json:"isOnline"`
	OpticalDbm *float64   `json:"opticalDbm"`
	Isolir     bool       `json:"isolir"`
	UpdatedAt  *time.Time `json:"updatedAt"`
	Unpaid     []Invoice  `json:"unpaid"`
	LastProof  *LastProof `json:"lastProof,omitempty"`
	// Ont: OntInfo bila terbaca, OntText bila string alasan legacy.
	Ont     *OntInfo   `json:"ont,omitempty"`
	OntText string     `json:"-"`
	OntSet  bool       `json:"-"`
	Usage   *UsageInfo `json:"usage,omitempty"`
}

type PhoneChange struct {
	OK           bool
	Role         string
	PrimaryPhone *string
	Reason       string // full | taken
}

type ProofResult struct {
	Text        string
	AdminNotice *string
	Done        bool
}

type Config struct {
	Brand       string `json:"brand"`
	PaymentInfo string `json:"paymentInfo"`
	PackageInfo string `json:"packageInfo"`
}

// Deps cermin BotDeps legacy. Baca: Facts/FindCustomer/PendingRequest/
// ListPhones/Ont/Usage. Efek: ClearRequest/AddPhone/RemovePhone/
// ChangeWifi/Reboot/ProofName — shadow wajib recording mock.
type Deps interface {
	Facts(customerID string) (*CustomerFacts, error)
	FindCustomer(code string) (id, name string, found bool, err error)
	PendingRequest(phone string) (*string, error)
	ClearRequest(phone string) error
	AddPhone(customerID, phone string) (PhoneChange, error)
	ListPhones(customerID string) ([]PhoneEntry, error)
	RemovePhone(customerID, phone string) (string, error)
	ChangeWifi(customerID string, ssid *string, password string) (string, error)
	Reboot(customerID string) (string, error)
	Ont(customerID string, fresh bool) (*OntInfo, string, error)
	Usage(customerID string, live bool) (*UsageInfo, error)
	ProofName(phone, text, claimID string, tries int) (ProofResult, error)
	Hash(value string) string
	Config() Config
}

type PhoneEntry struct {
	Phone string `json:"phone"`
	Role  string `json:"role"`
}

type Input struct {
	Phone     string
	Text      string
	Name      *string
	FromOwner bool
	Sender    Sender
	Session   Session
	Now       time.Time
}

type Notify struct {
	Phone string `json:"phone"`
	Text  string `json:"text"`
}

type Result struct {
	Action      string   `json:"action"`
	Text        *string  `json:"text,omitempty"`
	Fallback    *string  `json:"fallback,omitempty"`
	AdminNotice *string  `json:"adminNotice,omitempty"`
	Notify      []Notify `json:"notify,omitempty"`
	Session     Session  `json:"session"`
}

func strPtr(s string) *string { return &s }
