package lite

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
)

// OperatorLabelBackup adalah label sumber format operator untuk data yang
// dibaca dari Postgres BACKUP. Data Lite selalu dari BACKUP sinkron, jadi
// labelnya tidak pernah mengklaim ORI walau ORI sedang sehat.
const OperatorLabelBackup = "🏷️ NOC — BACKUP SERVER"

// CustomerDetail adalah satu pelanggan hasil lookup per nama. Nomor
// telepon hanya ekor 4 digit; PPPoE username tidak dikirim (nama, bukan
// ID/kredensial).
type CustomerDetail struct {
	Name          string          `json:"name"`
	Online        bool            `json:"online"`
	Status        string          `json:"status"` // online | offline
	PPPoEActive   bool            `json:"pppoeActive"`
	PPPoESince    *time.Time      `json:"pppoeSince,omitempty"`
	IPAddress     string          `json:"ipAddress,omitempty"`
	Package       string          `json:"package,omitempty"`
	Address       string          `json:"address,omitempty"`
	ODP           string          `json:"odp,omitempty"`
	Pon           *int            `json:"pon,omitempty"`
	Onu           *int            `json:"onu,omitempty"`
	RxDbm         *float64        `json:"rxDbm,omitempty"`
	TxDbm         *float64        `json:"txDbm,omitempty"`
	OnuStatus     string          `json:"onuStatus,omitempty"`
	OnuCapturedAt *time.Time      `json:"onuCapturedAt,omitempty"`
	Isolir        bool            `json:"isolir"`
	IsolirRouter  bool            `json:"isolirRouter"`
	BillingStatus string          `json:"billingStatus"`
	Unpaid        []UnpaidInvoice `json:"unpaid"`
	UnpaidTotal   float64         `json:"unpaidTotal"`
	LastPayment   *Receipt        `json:"lastPayment,omitempty"`
	PhoneTail     string          `json:"phoneTail,omitempty"`
	UpdatedAt     *time.Time      `json:"updatedAt,omitempty"`
	// PPPoEUsername internal saja (kunci pemetaan GenieACS), tidak
	// pernah dikirim ke halaman/API umum.
	PPPoEUsername string `json:"-"`
}

// CustomerQuerier dibaca handler lookup; implementasi produksi PGQuerier.
// Daftar yang dikembalikan sudah bebas tombstone/Terminate.
type CustomerQuerier interface {
	Customers(ctx context.Context) ([]CustomerDetail, error)
}

// TombstoneLister memberi nama tombstone/Terminate ternormalisasi supaya
// pencarian nama persis mereka = tidak ditemukan tanpa kandidat orang
// lain yang kebetulan mirip potongannya.
type TombstoneLister interface {
	TombstoneNameList(ctx context.Context) ([]string, error)
}

// CustomerResponse adalah respons GET /api/lite/customer?q=<nama>.
// Ambigu = kandidat nama lengkap saja, handler tidak menebak orangnya.
type CustomerResponse struct {
	Mode          string          `json:"mode"`
	Found         bool            `json:"found"`
	Ambiguous     bool            `json:"ambiguous"`
	Candidates    []string        `json:"candidates"`
	Customer      *CustomerDetail `json:"customer"`
	OperatorLabel string          `json:"operatorLabel"`
	DataSource    string          `json:"dataSource"`
	GeneratedAt   time.Time       `json:"generatedAt"`
}

// NormalizeName: huruf besar, non-alfanumerik jadi spasi, spasi diringkas.
func NormalizeName(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// MatchCustomers mencocokkan q ke daftar nama bertingkat:
//  1. nama persis sama (ternormalisasi) -> unik;
//  2. semua token q adalah substring nama -> kandidat tingkat ini;
//  3. typo ringan per token (jarak edit <=1, token panjang <=2) -> kandidat;
//  4. potongan bersama terpanjang >=4: hanya bila unik terpanjang.
//
// Hasil >1 dikembalikan sebagai kandidat (ambigu), tidak ditebak.
func MatchCustomers(all []CustomerDetail, q string) (match *CustomerDetail, candidates []string) {
	nq := NormalizeName(q)
	if nq == "" {
		return nil, nil
	}
	type row struct {
		c    *CustomerDetail
		norm string
	}
	rows := make([]row, 0, len(all))
	for i := range all {
		rows = append(rows, row{&all[i], NormalizeName(all[i].Name)})
	}
	for _, r := range rows {
		if r.norm == nq {
			return r.c, nil
		}
	}
	qTokens := strings.Fields(nq)
	collect := func(ok func(norm string) bool) []row {
		var out []row
		for _, r := range rows {
			if ok(r.norm) {
				out = append(out, r)
			}
		}
		return out
	}
	finish := func(found []row) (*CustomerDetail, []string, bool) {
		switch {
		case len(found) == 1:
			return found[0].c, nil, true
		case len(found) > 1:
			names := make([]string, 0, len(found))
			for _, r := range found {
				names = append(names, r.c.Name)
			}
			sort.Strings(names)
			if len(names) > 10 {
				names = names[:10]
			}
			return nil, names, true
		}
		return nil, nil, false
	}
	if m, cand, done := finish(collect(func(norm string) bool {
		for _, t := range qTokens {
			if !strings.Contains(norm, t) {
				return false
			}
		}
		return true
	})); done {
		return m, cand
	}
	if m, cand, done := finish(collect(func(norm string) bool {
		nameTokens := strings.Fields(norm)
		for _, t := range qTokens {
			ok := false
			for _, nt := range nameTokens {
				if strings.HasPrefix(nt, t) || strings.HasPrefix(t, nt) ||
					editDistance(t, nt) <= typoBudget(t) {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
		return true
	})); done {
		return m, cand
	}
	// Potongan unik terpanjang antara q (tanpa spasi) dan nama.
	compact := strings.ReplaceAll(nq, " ", "")
	best, bestLen, tie := -1, 0, false
	for i, r := range rows {
		l := longestCommonSubstring(compact, strings.ReplaceAll(r.norm, " ", ""))
		if l > bestLen {
			best, bestLen, tie = i, l, false
		} else if l == bestLen && l > 0 {
			tie = true
		}
	}
	if best >= 0 && bestLen >= 4 && !tie {
		return rows[best].c, nil
	}
	if best >= 0 && bestLen >= 4 && tie {
		var names []string
		for _, r := range rows {
			if longestCommonSubstring(compact, strings.ReplaceAll(r.norm, " ", "")) == bestLen {
				names = append(names, r.c.Name)
			}
		}
		sort.Strings(names)
		if len(names) > 10 {
			names = names[:10]
		}
		return nil, names
	}
	return nil, nil
}

func typoBudget(token string) int {
	switch {
	case len(token) >= 8:
		return 2
	case len(token) >= 4:
		return 1
	default:
		return 0
	}
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

func longestCommonSubstring(a, b string) int {
	best := 0
	prev := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
				if cur[j] > best {
					best = cur[j]
				}
			}
		}
		prev = cur
	}
	return best
}

// phoneTail hanya mengembalikan 4 digit terakhir nomor.
func phoneTail(phone string) string {
	digits := make([]byte, 0, len(phone))
	for i := 0; i < len(phone); i++ {
		if phone[i] >= '0' && phone[i] <= '9' {
			digits = append(digits, phone[i])
		}
	}
	if len(digits) < 4 {
		return ""
	}
	return string(digits[len(digits)-4:])
}

func (h *handler) customer(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(NormalizeName(q))) < 3 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q_min_3_huruf"})
		return
	}
	cq, ok := h.opts.Querier.(CustomerQuerier)
	if !ok || cq == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if tl, ok := h.opts.Querier.(TombstoneLister); ok {
		if names, err := tl.TombstoneNameList(ctx); err == nil {
			for _, name := range names {
				if name == NormalizeName(q) {
					writeJSON(w, http.StatusOK, CustomerResponse{
						Mode: "lite", Found: false, Candidates: []string{},
						OperatorLabel: OperatorLabelBackup,
						DataSource:    "Postgres BACKUP (sinkron)",
						GeneratedAt:   h.opts.Now(),
					})
					return
				}
			}
		}
	}
	all, err := cq.Customers(ctx)
	if err != nil {
		h.opts.Logger.Warn("Lite: lookup pelanggan tidak terbaca", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	match, candidates := MatchCustomers(all, q)
	resp := CustomerResponse{
		Mode:          "lite",
		Found:         match != nil,
		Ambiguous:     len(candidates) > 1,
		Candidates:    candidates,
		Customer:      match,
		OperatorLabel: OperatorLabelBackup,
		DataSource:    "Postgres BACKUP (sinkron)",
		GeneratedAt:   h.opts.Now(),
	}
	if resp.Candidates == nil {
		resp.Candidates = []string{}
	}
	writeJSON(w, http.StatusOK, resp)
}
