package httpapi

// Batch 27 shadow bot: POST /internal/bot/shadow (bukan /api, 0 endpoint
// publik, sisa 103/370). Terdaftar hanya bila backend GO_BOT_SHADOW
// literal "1" + store + guard terisi; flag mati = rute absen 404.
// Guard cpe:manage persis inbound sebelum baca body. Handler nol tulis,
// nol kirim: hasil hanya {same, diffFields, effects} + log hash teredaksi.
// Payload ketat (P1-2): Content-Type JSON, DisallowUnknownFields, enum
// legacy.action/state/role, batas panjang/jumlah semua field snapshot —
// log tidak pernah memuat string bebas dari pemanggil.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/botengine"
	"noc-isp/backend/internal/store"
)

const batch27ShadowCap = 64 * 1024

type Batch27ShadowStore interface {
	RunShadow27(ctx context.Context, in store.ShadowInput27) (store.ShadowOutcome27, error)
}

type batch27API struct {
	store  Batch27ShadowStore
	logger *slog.Logger
}

func registerBatch27(mux *http.ServeMux, opts Options) {
	api := &batch27API{store: opts.Batch27, logger: batch2Logger(opts)}
	cpe := opts.Guard.RequirePermission([]auth.Permission{auth.PermCPEManage})
	mux.Handle("POST /internal/bot/shadow", cpe(http.HandlerFunc(api.shadow)))
	mux.Handle("/internal/bot/shadow", methodNotAllowed("POST"))
}

var (
	phoneRe27 = regexp.MustCompile(`^\d{8,15}$`)
	uuidRe27  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

var botStates27 = map[string]bool{
	"idle": true, "greeted": true, "bind_id": true, "bind_wait": true,
	"wifi_ssid": true, "wifi_pass": true, "wifi_confirm": true,
	"proof_name": true, "reboot_confirm": true, "reg_name": true,
	"reg_addr": true, "reg_pkg": true, "wifi_choice": true,
	"reloc_addr": true, "pkg_change": true,
}

// Kunci session.data yang benar-benar ditulis engine.ts.
var botDataKeys27 = map[string]bool{
	"customerId": true, "ssid": true, "passHash": true, "claimId": true,
	"tries": true, "name": true, "addr": true, "code": true,
}

func runes27(s string, max int) bool { return utf8.RuneCountInString(s) <= max }

func validTime27(t time.Time) bool {
	return !t.IsZero() && t.Year() >= 2020 && t.Year() <= 2100
}

func validSession27(s botengine.Session) bool {
	if !botStates27[s.State] || !validTime27(s.UpdatedAt) ||
		s.PinFailed < 0 || s.PinFailed > 100 || len(s.Data) > len(botDataKeys27) ||
		len(s.History) > botengine.HistoryMax {
		return false
	}
	for k, v := range s.Data {
		if !botDataKeys27[k] || !runes27(v, 512) {
			return false
		}
	}
	for _, turn := range s.History {
		if (turn.R != "u" && turn.R != "b" && turn.R != "a") ||
			!runes27(turn.T, 500) || !runes27(turn.At, 64) {
			return false
		}
		if _, err := time.Parse(time.RFC3339Nano, turn.At); err != nil {
			return false
		}
	}
	for _, t := range []*time.Time{s.PinLockedUntil, s.PausedUntil} {
		if t != nil && !validTime27(*t) {
			return false
		}
	}
	return true
}

func validShadowInput27(in store.ShadowInput27) bool {
	if !phoneRe27.MatchString(in.Input.Phone) || !runes27(in.Input.Text, 4000) ||
		!validTime27(in.Now) {
		return false
	}
	if in.Input.Name != nil && !runes27(*in.Input.Name, 100) {
		return false
	}
	switch in.Sender.Kind {
	case "guest":
		if in.Sender.CustomerID != "" || in.Sender.Role != "" {
			return false
		}
	case "customer":
		if !uuidRe27.MatchString(in.Sender.CustomerID) ||
			(in.Sender.Role != "primary" && in.Sender.Role != "member") {
			return false
		}
	default:
		return false
	}
	if !runes27(in.Config.Brand, 100) || !runes27(in.Config.PaymentInfo, 8000) ||
		!runes27(in.Config.PackageInfo, 8000) {
		return false
	}
	if !validSession27(in.Session) || !validSession27(in.Legacy.Session) {
		return false
	}
	// legacy.action enum tertutup: nilai ini masuk log, tidak boleh bebas.
	if in.Legacy.Action != "reply" && in.Legacy.Action != "mute" && in.Legacy.Action != "llm" {
		return false
	}
	for _, p := range []*string{in.Legacy.Text, in.Legacy.Fallback, in.Legacy.AdminNotice} {
		if p != nil && !runes27(*p, 60000) {
			return false
		}
	}
	if len(in.Legacy.Notify) > 4 {
		return false
	}
	for _, n := range in.Legacy.Notify {
		if !phoneRe27.MatchString(n.Phone) || !runes27(n.Text, 4000) {
			return false
		}
	}
	if in.PreReads != nil {
		if len(in.PreReads.Phones) > 4 || len(in.PreReads.Pending) > 4 {
			return false
		}
		seenPhones := map[string]bool{}
		for _, g := range in.PreReads.Phones {
			if !uuidRe27.MatchString(g.CustomerID) || seenPhones[g.CustomerID] ||
				len(g.Phones) > 10 {
				return false
			}
			seenPhones[g.CustomerID] = true
			for _, p := range g.Phones {
				if !phoneRe27.MatchString(p.Phone) ||
					(p.Role != "primary" && p.Role != "member") {
					return false
				}
			}
		}
		seenPending := map[string]bool{}
		for _, p := range in.PreReads.Pending {
			if !phoneRe27.MatchString(p.Phone) || seenPending[p.Phone] {
				return false
			}
			seenPending[p.Phone] = true
			if p.CustomerID != nil && !uuidRe27.MatchString(*p.CustomerID) {
				return false
			}
		}
	}
	return true
}

func (api *batch27API) shadow(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, batch27ShadowCap+1))
	if err != nil || len(body) > batch27ShadowCap {
		writeFase1Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Payload too large.")
		return
	}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var in store.ShadowInput27
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	decodeErr := dec.Decode(&in)
	if decodeErr == nil && dec.More() {
		decodeErr = fmt.Errorf("trailing data")
	}
	if (ct != "application/json" && !strings.HasPrefix(ct, "application/json;")) ||
		decodeErr != nil || !validShadowInput27(in) {
		writeFase1Error(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Validation failed.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, err := api.store.RunShadow27(ctx, in)
	phoneHash := sha256.Sum256([]byte(in.Input.Phone))
	if err != nil {
		api.logger.Warn("batch27 shadow gagal", "phoneHash", hex.EncodeToString(phoneHash[:])[:12],
			"errorClass", fmt.Sprintf("%T", err))
		writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Something went wrong. Try again.")
		return
	}
	class := "sama"
	if !out.Same {
		class = "selisih"
	}
	// legacyAction sudah enum reply/mute/llm tervalidasi; diffFields/effects
	// nama field/jenis efek dari kode sendiri. Nol string bebas pemanggil.
	api.logger.Info("batch27 shadow", "class", class,
		"phoneHash", hex.EncodeToString(phoneHash[:])[:12],
		"legacyAction", in.Legacy.Action, "diffFields", out.DiffFields, "effects", out.Effects)
	diff := out.DiffFields
	if diff == nil {
		diff = []string{}
	}
	effects := out.Effects
	if effects == nil {
		effects = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "same": out.Same, "diffFields": diff, "effects": effects,
	})
}
