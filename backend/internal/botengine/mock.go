package botengine

import (
	"crypto/sha256"
	"encoding/hex"
)

// RecordingDeps: deps shadow/korpus. Baca diteruskan ke fungsi yang diisi
// (store read-only / fixture); efek hanya dicatat jenisnya di Effects dan
// dibalas canned deterministik — nol tulis DB, nol GenieACS, nol WA/LLM.
type RecordingDeps struct {
	Cfg Config

	FactsFn          func(customerID string) (*CustomerFacts, error)
	FindCustomerFn   func(code string) (string, string, bool, error)
	PendingRequestFn func(phone string) (*string, error)
	ListPhonesFn     func(customerID string) ([]PhoneEntry, error)
	OntFn            func(customerID string, fresh bool) (*OntInfo, string, error)
	UsageFn          func(customerID string, live bool) (*UsageInfo, error)

	// Hasil canned efek (korpus mengisi persis legacy; shadow bawaan sukses generik).
	AddPhoneResult    *PhoneChange
	RemovePhoneResult string
	ChangeWifiResult  string
	RebootResult      string
	ProofNameResult   *ProofResult

	Effects []string
}

func (d *RecordingDeps) record(kind string) { d.Effects = append(d.Effects, kind) }

func (d *RecordingDeps) Facts(id string) (*CustomerFacts, error) {
	d.record("facts")
	if d.FactsFn != nil {
		return d.FactsFn(id)
	}
	return nil, nil
}
func (d *RecordingDeps) FindCustomer(code string) (string, string, bool, error) {
	d.record("findCustomer")
	if d.FindCustomerFn != nil {
		return d.FindCustomerFn(code)
	}
	return "", "", false, nil
}
func (d *RecordingDeps) PendingRequest(phone string) (*string, error) {
	d.record("pendingRequest")
	if d.PendingRequestFn != nil {
		return d.PendingRequestFn(phone)
	}
	return nil, nil
}
func (d *RecordingDeps) ListPhones(id string) ([]PhoneEntry, error) {
	d.record("listPhones")
	if d.ListPhonesFn != nil {
		return d.ListPhonesFn(id)
	}
	return nil, nil
}
func (d *RecordingDeps) Ont(id string, fresh bool) (*OntInfo, string, error) {
	d.record("ont")
	if d.OntFn != nil {
		// Fixture korpus boleh fresh; store shadow tidak mengisi OntFn
		// sehingga shadow hidup tidak pernah refresh modem (efek keluar).
		return d.OntFn(id, fresh)
	}
	return nil, "data modem tidak dibaca shadow", nil
}
func (d *RecordingDeps) Usage(id string, live bool) (*UsageInfo, error) {
	d.record("usage")
	if d.UsageFn != nil {
		return d.UsageFn(id, live)
	}
	return &UsageInfo{}, nil
}
func (d *RecordingDeps) ClearRequest(phone string) error { d.record("clearRequest"); return nil }
func (d *RecordingDeps) AddPhone(customerID, phone string) (PhoneChange, error) {
	d.record("addPhone")
	if d.AddPhoneResult != nil {
		return *d.AddPhoneResult, nil
	}
	return PhoneChange{OK: true, Role: "member"}, nil
}
func (d *RecordingDeps) RemovePhone(customerID, phone string) (string, error) {
	d.record("removePhone")
	if d.RemovePhoneResult != "" {
		return d.RemovePhoneResult, nil
	}
	return "ok", nil
}
func (d *RecordingDeps) ChangeWifi(customerID string, ssid *string, password string) (string, error) {
	d.record("changeWifi")
	if d.ChangeWifiResult != "" {
		return d.ChangeWifiResult, nil
	}
	return "Selesai! ✅ Sandi WiFi sudah diganti. Perangkat Anda akan terputus, sambungkan ulang dengan sandi baru.", nil
}
func (d *RecordingDeps) Reboot(customerID string) (string, error) {
	d.record("reboot")
	if d.RebootResult != "" {
		return d.RebootResult, nil
	}
	return "Perintah restart terkirim. 🔄 Modem menyala ulang 1-3 menit; tunggu lampu indikator stabil lalu coba lagi.", nil
}
func (d *RecordingDeps) ProofName(phone, text, claimID string, tries int) (ProofResult, error) {
	d.record("proofName")
	if d.ProofNameResult != nil {
		return *d.ProofNameResult, nil
	}
	return ProofResult{Text: "🙏 Terima kasih, Kak. Bukti transfernya sedang kami cek ya.", Done: false}, nil
}
func (d *RecordingDeps) Hash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
func (d *RecordingDeps) Config() Config { return d.Cfg }
