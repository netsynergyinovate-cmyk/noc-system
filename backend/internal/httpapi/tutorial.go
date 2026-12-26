package httpapi

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"noc-isp/backend/internal/store"
)

// Batch 2 pilot: tutorial 2 endpoint, Jalur A path sama. DB-otoritatif
// tanpa cache in-memory (perbedaan tercatat); registry 16 tips di-embed
// untuk fallback DB mati/kosong persis legacy. Error DB ditelan persis
// legacy. POST tanpa permission khusus (paritas; lubang tercatat).

const tutorialBodyCap = 256 << 10

// auditPagePathMaxRunes membatasi pagePath di detail audit: pagePath
// sendiri tak berbatas (hingga cap body) dan audit adalah permukaan
// baru, jadi detailnya dipotong agar baris audit tidak ikut membengkak
// per POST. Data tersimpan dan echo respons tetap utuh (paritas).
const auditPagePathMaxRunes = 256

func auditPagePath(pagePath string) string {
	if runes := []rune(pagePath); len(runes) > auditPagePathMaxRunes {
		return string(runes[:auditPagePathMaxRunes])
	}
	return pagePath
}

//go:embed tutorial_registry.json
var tutorialRegistryJSON []byte

var tutorialRegistry []store.Tip
var tutorialRegistryByPath map[string]store.Tip

func init() {
	if err := json.Unmarshal(tutorialRegistryJSON, &tutorialRegistry); err != nil {
		panic(fmt.Sprintf("httpapi: tutorial_registry.json rusak: %v", err))
	}
	tutorialRegistryByPath = make(map[string]store.Tip, len(tutorialRegistry))
	for _, tip := range tutorialRegistry {
		tutorialRegistryByPath[tip.PagePath] = tip
	}
}

// TutorialRegistry mengembalikan salinan registry embed (urutan
// deklarasi) untuk seed store.
func TutorialRegistry() []store.Tip {
	out := make([]store.Tip, len(tutorialRegistry))
	copy(out, tutorialRegistry)
	return out
}

// TutorialStore adalah kebutuhan data handler tutorial;
// *store.TutorialStore memenuhinya.
type TutorialStore interface {
	GetTip(ctx context.Context, pagePath string) (*store.Tip, error)
	ListTips(ctx context.Context) ([]store.Tip, error)
	SaveTip(ctx context.Context, tip store.Tip) error
}

type tutorialAPI struct {
	store  TutorialStore
	logger *slog.Logger
}

func registerTutorial(mux *http.ServeMux, opts Options) {
	api := &tutorialAPI{store: opts.Tutorial, logger: batch2Logger(opts)}
	guard := opts.Guard
	mux.Handle("GET /api/tutorial/content",
		guard.RequireSession()(http.HandlerFunc(api.get)))
	mux.Handle("POST /api/tutorial/content", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "tutorial-updated"})(http.HandlerFunc(api.save))))
	mux.Handle("/api/tutorial/content", methodNotAllowed("GET, HEAD, POST"))
}

type tipJSON struct {
	PagePath        string          `json:"pagePath"`
	PageTitle       string          `json:"pageTitle"`
	Summary         string          `json:"summary"`
	Metrics         json.RawMessage `json:"metrics"`
	Troubleshooting json.RawMessage `json:"troubleshooting"`
}

func toTipJSON(tip store.Tip) tipJSON {
	metrics := tip.Metrics
	if len(metrics) == 0 {
		metrics = json.RawMessage("[]")
	}
	troubleshooting := tip.Troubleshooting
	if len(troubleshooting) == 0 {
		troubleshooting = json.RawMessage("[]")
	}
	return tipJSON{tip.PagePath, tip.PageTitle, tip.Summary, metrics, troubleshooting}
}

// writeFlatError menulis error datar tutorial {error:"..."} persis legacy.
func writeFlatError(w http.ResponseWriter, status int, message string) {
	writeFase1JSON(w, status, struct {
		Error string `json:"error"`
	}{message})
}

func (api *tutorialAPI) logDBError(err error) {
	// Error DB tutorial ditelan persis legacy; hanya kelas error di log.
	api.logger.Error("tutorial DB gagal (ditelan)", "errorClass", fmt.Sprintf("%T", err))
}

// objectPrototypeMembers: anggota fungsi Object.prototype
// yang terlookup dari registry/inMemory legacy.
var objectPrototypeMembers = map[string]bool{
	"constructor": true, "__defineGetter__": true,
	"__defineSetter__": true, "hasOwnProperty": true,
	"__lookupGetter__": true, "__lookupSetter__": true,
	"isPrototypeOf": true, "propertyIsEnumerable": true,
	"toString": true, "valueOf": true, "toLocaleString": true,
}

func (api *tutorialAPI) get(w http.ResponseWriter, r *http.Request) {
	page, _ := firstValue(parseRawQuery(r.URL.RawQuery), "page")
	ctx, cancel := batch2Context(r)
	defer cancel()
	if page != "" {
		// Lookup inMemory legacy mewarisi Object.prototype
		// dan mendahului DB: "__proto__" = objek kosong,
		// anggota fungsi lain terbuang JSON.stringify,
		// baris DB se-nama tertutup (korpus Batch 32).
		if page == "__proto__" {
			writeFase1JSON(w, http.StatusOK, struct {
				Data any `json:"data"`
			}{store.NewObj()})
			return
		}
		if objectPrototypeMembers[page] {
			writeFase1JSON(w, http.StatusOK, store.NewObj())
			return
		}
		tip, err := api.store.GetTip(ctx, page)
		if err != nil {
			api.logDBError(err)
		} else if tip != nil {
			writeFase1JSON(w, http.StatusOK, struct {
				Data tipJSON `json:"data"`
			}{toTipJSON(*tip)})
			return
		}
		if registryTip, found := tutorialRegistryByPath[page]; found {
			writeFase1JSON(w, http.StatusOK, struct {
				Data tipJSON `json:"data"`
			}{toTipJSON(registryTip)})
			return
		}
		writeFlatError(w, http.StatusNotFound,
			"Tips untuk halaman \""+page+"\" tidak ditemukan")
		return
	}
	// Semua: registry urutan deklarasi, DB menimpa nilai, kunci DB baru
	// menempel di belakang (baris DB urut id dari store).
	rows, err := api.store.ListTips(ctx)
	if err != nil {
		api.logDBError(err)
		rows = nil
	}
	values := make(map[string]store.Tip, len(tutorialRegistry)+len(rows))
	keys := make([]string, 0, len(tutorialRegistry)+len(rows))
	for _, tip := range tutorialRegistry {
		keys = append(keys, tip.PagePath)
		values[tip.PagePath] = tip
	}
	for _, row := range rows {
		// Baris "__proto__" legacy menempel sebagai
		// prototipe objek hasil, bukan kunci terhitung.
		if row.PagePath == "__proto__" {
			continue
		}
		if _, seen := values[row.PagePath]; !seen {
			keys = append(keys, row.PagePath)
		}
		values[row.PagePath] = row
	}
	var buf bytes.Buffer
	buf.WriteString(`{"data":{`)
	for i, key := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		keyJSON, _ := json.Marshal(key)
		tipBytes, err := marshalNoEscapeHTML(toTipJSON(values[key]))
		if err != nil {
			writeGuardInternalError(w)
			return
		}
		buf.Write(keyJSON)
		buf.WriteByte(':')
		buf.Write(tipBytes)
	}
	fmt.Fprintf(&buf, `},"total":%d}`, len(keys))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func marshalNoEscapeHTML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (api *tutorialAPI) save(w http.ResponseWriter, r *http.Request) {
	body, tooLarge, err := readCappedBody(r, tutorialBodyCap)
	if err != nil {
		api.logger.Error("tutorial baca body gagal", "errorClass", fmt.Sprintf("%T", err))
		writeGuardInternalError(w)
		return
	}
	if tooLarge {
		writeFlatError(w, http.StatusRequestEntityTooLarge, "Payload terlalu besar")
		return
	}
	values, _, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		writeFlatError(w, http.StatusBadRequest, "Payload JSON tidak valid")
		return
	}
	// Pengetatan tercatat: tiga field wajib string non-kosong; body
	// bukan objek (termasuk null) 422 datar yang sama.
	required := func(key string) (string, bool) {
		if !isObject {
			return "", false
		}
		raw, present := values[key]
		if !present {
			return "", false
		}
		s, isString := jsonString(raw)
		return s, isString && s != ""
	}
	pagePath, okPath := required("pagePath")
	pageTitle, okTitle := required("pageTitle")
	summary, okSummary := required("summary")
	if !okPath || !okTitle || !okSummary {
		writeFlatError(w, http.StatusUnprocessableEntity,
			"pagePath, pageTitle, dan summary wajib diisi")
		return
	}
	rawOrEmpty := func(key string) json.RawMessage {
		raw, present := values[key]
		if !present || string(raw) == "null" {
			return json.RawMessage("[]")
		}
		return raw
	}
	tip := store.Tip{
		PagePath:        pagePath,
		PageTitle:       pageTitle,
		Summary:         summary,
		Metrics:         rawOrEmpty("metrics"),
		Troubleshooting: rawOrEmpty("troubleshooting"),
	}
	AnnotateAudit(r.Context(), "/api/tutorial/content",
		map[string]any{"pagePath": auditPagePath(pagePath)})
	ctx, cancel := batch2Context(r)
	defer cancel()
	if err := api.store.SaveTip(ctx, tip); err != nil {
		api.logDBError(err) // tetap 201 echo, persis legacy
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		Data    tipJSON `json:"data"`
		Message string  `json:"message"`
	}{toTipJSON(tip),
		"Tips halaman \"" + pagePath + "\" berhasil disimpan ke database."})
}
