package botengine

import (
	_ "embed"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

//go:embed corpus_batch27.json
var corpusJSON []byte

type corpusCase struct {
	Name  string `json:"name"`
	Input struct {
		Phone     string  `json:"phone"`
		Text      string  `json:"text"`
		Name      *string `json:"name"`
		FromOwner bool    `json:"fromOwner"`
	} `json:"input"`
	Sender  Sender  `json:"sender"`
	Session Session `json:"session"`
	Now     string  `json:"now"`
	Config  Config  `json:"config"`
	Deps    struct {
		Facts        *CustomerFacts `json:"facts"`
		FindCustomer *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"findCustomer"`
		Pending  *string      `json:"pending"`
		Phones   []PhoneEntry `json:"phones"`
		AddPhone *struct {
			OK           bool    `json:"ok"`
			Role         string  `json:"role"`
			PrimaryPhone *string `json:"primaryPhone"`
			Reason       string  `json:"reason"`
		} `json:"addPhone"`
		RemovePhone string          `json:"removePhone"`
		ChangeWifi  string          `json:"changeWifi"`
		Reboot      string          `json:"reboot"`
		Ont         json.RawMessage `json:"ont"`
		Usage       *UsageInfo      `json:"usage"`
		ProofName   *struct {
			Text        string  `json:"text"`
			AdminNotice *string `json:"adminNotice"`
			Done        bool    `json:"done"`
		} `json:"proofName"`
	} `json:"deps"`
	Expected Result   `json:"expected"`
	Effects  []string `json:"effects"`
}

// Korpus shadow legacy-vs-Go: expected dihasilkan runBot legacy atas
// fixture sintetis yang sama (gen_corpus.mjs). Selisih wajib nol.
func TestBatch27CorpusShadow(t *testing.T) {
	var cases []corpusCase
	if err := json.Unmarshal(corpusJSON, &cases); err != nil {
		t.Fatalf("korpus rusak: %v", err)
	}
	if len(cases) < 90 {
		t.Fatalf("korpus terlalu sedikit: %d", len(cases))
	}
	for _, c := range cases {
		now, err := time.Parse(time.RFC3339Nano, c.Now)
		if err != nil {
			t.Fatalf("%s now: %v", c.Name, err)
		}
		var ont *OntInfo
		var ontText string
		if len(c.Deps.Ont) > 0 && string(c.Deps.Ont) != "null" {
			if c.Deps.Ont[0] == '"' {
				_ = json.Unmarshal(c.Deps.Ont, &ontText)
			} else {
				ont = &OntInfo{}
				if err := json.Unmarshal(c.Deps.Ont, ont); err != nil {
					t.Fatalf("%s ont: %v", c.Name, err)
				}
			}
		}
		deps := &RecordingDeps{
			Cfg:              c.Config,
			FactsFn:          func(string) (*CustomerFacts, error) { return c.Deps.Facts, nil },
			PendingRequestFn: func(string) (*string, error) { return c.Deps.Pending, nil },
			ListPhonesFn:     func(string) ([]PhoneEntry, error) { return c.Deps.Phones, nil },
			OntFn: func(_ string, fresh bool) (*OntInfo, string, error) {
				if ont == nil {
					return nil, ontText, nil
				}
				o := *ont
				o.Fresh = fresh
				return &o, "", nil
			},
			UsageFn:           func(string, bool) (*UsageInfo, error) { return c.Deps.Usage, nil },
			RemovePhoneResult: c.Deps.RemovePhone,
			ChangeWifiResult:  c.Deps.ChangeWifi,
			RebootResult:      c.Deps.Reboot,
		}
		if c.Deps.FindCustomer != nil {
			fc := c.Deps.FindCustomer
			deps.FindCustomerFn = func(string) (string, string, bool, error) { return fc.ID, fc.Name, true, nil }
		}
		if c.Deps.AddPhone != nil {
			deps.AddPhoneResult = &PhoneChange{OK: c.Deps.AddPhone.OK, Role: c.Deps.AddPhone.Role,
				PrimaryPhone: c.Deps.AddPhone.PrimaryPhone, Reason: c.Deps.AddPhone.Reason}
		}
		if c.Deps.ProofName != nil {
			deps.ProofNameResult = &ProofResult{Text: c.Deps.ProofName.Text,
				AdminNotice: c.Deps.ProofName.AdminNotice, Done: c.Deps.ProofName.Done}
		}
		got, err := RunBot(Input{
			Phone: c.Input.Phone, Text: c.Input.Text, Name: c.Input.Name,
			FromOwner: c.Input.FromOwner, Sender: c.Sender, Session: c.Session, Now: now,
		}, deps)
		if err != nil {
			t.Errorf("%s: error %v", c.Name, err)
			continue
		}
		if diff := Compare(c.Expected, got); len(diff) > 0 {
			t.Errorf("%s: selisih %v\n legacy action=%s text=%q\n go     action=%s text=%q",
				c.Name, diff, c.Expected.Action, strVal(c.Expected.Text), got.Action, strVal(got.Text))
		}
		wantEffects := c.Effects
		if wantEffects == nil {
			wantEffects = []string{}
		}
		gotEffects := deps.Effects
		if gotEffects == nil {
			gotEffects = []string{}
		}
		// RecordingDeps.Ont/Usage memaksa fresh/live=false; jenis panggilan sama.
		if !reflect.DeepEqual(wantEffects, gotEffects) {
			t.Errorf("%s: effects legacy %v go %v", c.Name, wantEffects, gotEffects)
		}
	}
	t.Logf("korpus %d kasus", len(cases))
}

func strVal(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestBatch27EngineUnits(t *testing.T) {
	if DetectIntent("cek tagihan") != "bill" || DetectIntent("asdfgh") != "" {
		t.Fatal("detectIntent")
	}
	if NormalizePhone("081234567890") != "6281234567890" || NormalizePhone("abc") != "" {
		t.Fatal("normalizePhone")
	}
	if rupiah(150000) != "Rp150.000" || gb(3.2e9) != "3,2 GB" || mbps(12.3e6) != "12,3 Mbps" {
		t.Fatalf("format %s %s %s", rupiah(150000), gb(3.2e9), mbps(12.3e6))
	}
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	if Greeting(now) != "Selamat pagi" || SeedOf("6282222222222", now) == 0 {
		t.Fatal("greeting/seed")
	}
}

// Regresi gerbang korpus: pembulatan JS half-expand + trim/\s unicode.
func TestBatch27JSRoundingTrim(t *testing.T) {
	if toFixed1(-20.25) != "-20.3" || toFixed1(-20.15) != "-20.1" || toFixed1(2.1) != "2.1" {
		t.Fatalf("toFixed1 %s %s", toFixed1(-20.25), toFixed1(-20.15))
	}
	if fmtID(1.25, 1) != "1,3" || gb(1.25e9) != "1,3 GB" || mbps(12.25e6) != "12,3 Mbps" {
		t.Fatalf("fmtID %s %s %s", fmtID(1.25, 1), gb(1.25e9), mbps(12.25e6))
	}
	if NormalizePhone("0812\u00a034567890") != "6281234567890" {
		t.Fatal("normalizePhone NBSP")
	}
	if jsTrim("\ufeffhalo\ufeff") != "halo" || jsTrim("\u0085halo") != "\u0085halo" {
		t.Fatal("jsTrim FEFF/NEL")
	}
	if WibTime("bukan-tanggal") != "NaN.NaN WIB, NaN/NaN" {
		t.Fatal("wibTime invalid")
	}
}
