package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 2 pilot: notes 5 + admin/notes 2, Jalur A path sama. Guard Batch 1
// penentu auth; mutasi diaudit gagal-aman (perbedaan disetujui: legacy
// tanpa audit). Nama aksi mengikuti pola existing repo (kebab
// <resource>-<verb>, mis. router-added, api-key-created), bukan
// <resource>.<verb> Fase 0 — rencana Batch 2 §0.1.

const notesBodyCap = 128 << 10

// NotesStore adalah kebutuhan data handler notes; *store.NotesStore
// memenuhinya. Limit pada List* sudah termasuk +1 untuk hasMore.
type NotesStore interface {
	ListNotes(ctx context.Context, userID string, limit, offset int) ([]store.Note, error)
	ListAnyNotes(ctx context.Context, limit, offset int) ([]store.AdminNote, error)
	GetNote(ctx context.Context, userID, id string) (*store.Note, error)
	CreateNote(ctx context.Context, userID, title, content string) (*store.Note, error)
	UpdateNote(ctx context.Context, userID, id string, title, content *string, now time.Time) (*store.Note, error)
	DeleteNote(ctx context.Context, userID, id string) (bool, error)
	DeleteAnyNote(ctx context.Context, id string) (bool, error)
}

type notesAPI struct {
	store  NotesStore
	logger *slog.Logger
	now    func() time.Time
}

func registerNotes(mux *http.ServeMux, opts Options) {
	api := &notesAPI{store: opts.Notes, logger: batch2Logger(opts), now: batch2Now(opts)}
	guard := opts.Guard
	mux.Handle("GET /api/notes", guard.RequireSession()(http.HandlerFunc(api.list)))
	mux.Handle("POST /api/notes", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "notes-created"})(http.HandlerFunc(api.create))))
	mux.Handle("GET /api/notes/{id}", guard.RequireSession()(http.HandlerFunc(api.get)))
	mux.Handle("PATCH /api/notes/{id}", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "notes-updated"})(http.HandlerFunc(api.update))))
	mux.Handle("DELETE /api/notes/{id}", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "notes-deleted"})(http.HandlerFunc(api.remove))))
	mux.Handle("GET /api/admin/notes",
		guard.RequirePermission([]auth.Permission{auth.PermNotesReadAny})(http.HandlerFunc(api.listAny)))
	mux.Handle("DELETE /api/admin/notes/{id}",
		guard.RequirePermission([]auth.Permission{auth.PermNotesDeleteAny})(
			guard.WithAudit(AuditOptions{Action: "admin-notes-deleted"})(http.HandlerFunc(api.removeAny))))
	// Method di luar daftar: pola tanpa method menangkapnya agar mux
	// menjawab 405 + Allow, bukan jatuh ke catch-all "/" 404. Di
	// permukaan publik Next yang menjawab method tak terdaftar.
	mux.Handle("/api/notes", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/notes/{id}", methodNotAllowed("GET, HEAD, PATCH, DELETE"))
	mux.Handle("/api/admin/notes", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/admin/notes/{id}", methodNotAllowed("DELETE"))
}

// methodNotAllowed menjawab 405 bersarang + Allow untuk method di luar
// daftar rute Jalur A (langsung ke Go; publik lewat Next).
func methodNotAllowed(allow string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		w.Header().Set("Cache-Control", "private, no-store")
		writeFase1Error(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED",
			"Method tidak diizinkan untuk endpoint ini.")
	})
}

func batch2Logger(opts Options) *slog.Logger {
	if opts.Logger != nil {
		return opts.Logger
	}
	return slog.Default()
}

func batch2Now(opts Options) func() time.Time {
	if opts.Now != nil {
		return opts.Now
	}
	return time.Now
}

// batch2Context memberi timeout handler 10 detik (query guard 5 detik
// sendiri; proxy Next 12 detik).
func batch2Context(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 10*time.Second)
}

func (api *notesAPI) internalError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("notes handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Terjadi kesalahan. Silakan coba lagi.")
}

func actorOr500(w http.ResponseWriter, r *http.Request) (auth.Actor, bool) {
	actor, ok := ActorFromContext(r.Context())
	if !ok {
		writeGuardInternalError(w)
		return auth.Actor{}, false
	}
	return actor, true
}

type noteJSON struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func toNoteJSON(n store.Note) noteJSON {
	return noteJSON{
		ID:        n.ID,
		Title:     n.Title,
		Content:   n.Content,
		CreatedAt: fase1.FormatISOms(n.CreatedAt),
		UpdatedAt: fase1.FormatISOms(n.UpdatedAt),
	}
}

type adminNoteJSON struct {
	noteJSON
	OwnerName  *string `json:"ownerName"`
	OwnerEmail *string `json:"ownerEmail"`
}

type listMetaJSON struct {
	Limit   int  `json:"limit"`
	Offset  int  `json:"offset"`
	HasMore bool `json:"hasMore"`
}

// parseNotesListQuery meniru listNotesSchema atas
// Object.fromEntries(searchParams): duplikat terakhir menang termasuk
// nilai kosong, strict kunci asing.
func parseNotesListQuery(raw string) (limit, offset int, details []validationDetail) {
	limit, offset = 20, 0
	values := map[string]string{}
	var order []string
	for _, p := range parseRawQuery(raw) {
		if _, seen := values[p.key]; !seen {
			order = append(order, p.key)
		}
		values[p.key] = p.value
	}
	if v, ok := values["limit"]; ok {
		parsed, d := coerceIntField("limit", v, 1, 100)
		details = append(details, d...)
		if len(d) == 0 {
			limit = parsed
		}
	}
	if v, ok := values["offset"]; ok {
		parsed, d := coerceIntField("offset", v, 0, 1_000_000)
		details = append(details, d...)
		if len(d) == 0 {
			offset = parsed
		}
	}
	var unknown []string
	for _, key := range jsObjectKeyOrder(order) {
		if key != "limit" && key != "offset" {
			unknown = append(unknown, strconv.Quote(key))
		}
	}
	if len(unknown) > 0 {
		details = append(details, validationDetail{"",
			"Parameter tidak dikenal: " + strings.Join(unknown, ", ") + "."})
	}
	return limit, offset, details
}

func (api *notesAPI) list(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	limit, offset, details := parseNotesListQuery(r.URL.RawQuery)
	if len(details) > 0 {
		writeFase1Validation(w, details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	rows, err := api.store.ListNotes(ctx, actor.UserID, limit+1, offset)
	if err != nil {
		api.internalError(w, "/api/notes", err)
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	data := make([]noteJSON, 0, len(rows))
	for _, row := range rows {
		data = append(data, toNoteJSON(row))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []noteJSON   `json:"data"`
		Meta listMetaJSON `json:"meta"`
	}{data, listMetaJSON{limit, offset, hasMore}})
}

func (api *notesAPI) listAny(w http.ResponseWriter, r *http.Request) {
	limit, offset, details := parseNotesListQuery(r.URL.RawQuery)
	if len(details) > 0 {
		writeFase1Validation(w, details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	rows, err := api.store.ListAnyNotes(ctx, limit+1, offset)
	if err != nil {
		api.internalError(w, "/api/admin/notes", err)
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	data := make([]adminNoteJSON, 0, len(rows))
	for _, row := range rows {
		data = append(data, adminNoteJSON{toNoteJSON(row.Note), row.OwnerName, row.OwnerEmail})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []adminNoteJSON `json:"data"`
		Meta listMetaJSON    `json:"meta"`
	}{data, listMetaJSON{limit, offset, hasMore}})
}

// noteIDParam memvalidasi id path (422 sebelum body dibaca) dan
// mengembalikan bentuk kanonik huruf kecil.
func noteIDParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !fase1.ValidZodUUID(id) {
		writeFase1Validation(w, []validationDetail{{"", "Format id harus UUID."}})
		return "", false
	}
	return strings.ToLower(id), true
}

func writeNoteNotFound(w http.ResponseWriter) {
	writeFase1Error(w, http.StatusNotFound, "NOT_FOUND", "Catatan tidak ditemukan.")
}

func (api *notesAPI) get(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	id, ok := noteIDParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	note, err := api.store.GetNote(ctx, actor.UserID, id)
	if err != nil {
		api.internalError(w, "/api/notes/{id}", err)
		return
	}
	if note == nil {
		writeNoteNotFound(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data noteJSON `json:"data"`
	}{toNoteJSON(*note)})
}

// parseOrderedJSONObject mem-parse body JSON sambil mempertahankan
// urutan kunci (kemunculan pertama) dan nilai terakhir untuk duplikat,
// persis objek JS. ok=false berarti JSON tidak valid (termasuk trailing
// data); isObject=false berarti JSON sah tetapi bukan objek.
func parseOrderedJSONObject(body []byte) (values map[string]json.RawMessage, order []string, isObject, ok bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, nil, false, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	var whole json.RawMessage
	if err := dec.Decode(&whole); err != nil {
		return nil, nil, false, false
	}
	// Trailing data sesudah nilai pertama = JSON tidak valid.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, nil, false, false
	}
	if trimmed[0] != '{' {
		return nil, nil, false, true
	}
	dec = json.NewDecoder(bytes.NewReader(body))
	if _, err := dec.Token(); err != nil { // '{'
		return nil, nil, false, false
	}
	values = map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, false, false
		}
		key, isString := tok.(string)
		if !isString {
			return nil, nil, false, false
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, nil, false, false
		}
		if _, seen := values[key]; !seen {
			order = append(order, key)
		}
		values[key] = raw
	}
	return values, order, true, true
}

// readCappedBody membaca body sampai cap+1; tooLarge bila melewati cap.
// Content-Length terdeklarasi > cap ditolak dini tanpa membaca body;
// deklarasi absen/berbohong (chunked) tetap dijaga cap streaming di bawah.
func readCappedBody(r *http.Request, capBytes int64) (body []byte, tooLarge bool, err error) {
	if r.ContentLength > capBytes {
		return nil, true, nil
	}
	if r.Body == nil {
		return nil, false, nil
	}
	body, err = io.ReadAll(io.LimitReader(r.Body, capBytes+1))
	if err != nil {
		return nil, false, err
	}
	return body, int64(len(body)) > capBytes, nil
}

// readNotesBody menegakkan urutan legacy: Content-Type (415) -> cap
// (413, perbedaan tercatat) -> JSON (400). Mengembalikan false bila
// respons error sudah ditulis.
func (api *notesAPI) readNotesBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, []string, bool, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE",
			"Kirim body application/json.")
		return nil, nil, false, false
	}
	body, tooLarge, err := readCappedBody(r, notesBodyCap)
	if err != nil {
		api.internalError(w, r.URL.Path, err)
		return nil, nil, false, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
			"Body permintaan terlalu besar.")
		return nil, nil, false, false
	}
	values, order, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		writeFase1Error(w, http.StatusBadRequest, "INVALID_JSON", "Kirim JSON yang valid.")
		return nil, nil, false, false
	}
	return values, order, isObject, true
}

func jsonString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

type noteInput struct {
	title   *string
	content *string
	fields  []string // field hadir, urutan title, content (untuk audit)
}

// validateNoteBody meniru createNoteSchema/updateNoteSchema strict.
// Panjang title/content dihitung code point (fase1.JSStringLength),
// sama dengan zod 4 z.string().max(); karakter astral (emoji) = 1,
// bukan 2 UTF-16 code unit.
// Urutan detail: title, content, field asing, refine (update).
func validateNoteBody(values map[string]json.RawMessage, order []string, isObject, create bool) (noteInput, []validationDetail) {
	var input noteInput
	if !isObject {
		return input, []validationDetail{{"", "Body harus berupa objek JSON."}}
	}
	var details []validationDetail
	if raw, present := values["title"]; present {
		input.fields = append(input.fields, "title")
		if s, isString := jsonString(raw); !isString {
			details = append(details, validationDetail{"title", "title harus teks."})
		} else if trimmed := fase1.JSTrim(s); fase1.JSStringLength(trimmed) < 1 {
			details = append(details, validationDetail{"title", "title minimal 1 karakter."})
		} else if fase1.JSStringLength(trimmed) > 160 {
			details = append(details, validationDetail{"title", "title maksimal 160 karakter."})
		} else {
			input.title = &trimmed
		}
	} else if create {
		details = append(details, validationDetail{"title", "title wajib diisi."})
	}
	if raw, present := values["content"]; present {
		input.fields = append(input.fields, "content")
		if s, isString := jsonString(raw); !isString {
			details = append(details, validationDetail{"content", "content harus teks."})
		} else if fase1.JSStringLength(s) > 10_000 {
			details = append(details, validationDetail{"content", "content maksimal 10000 karakter."})
		} else {
			input.content = &s
		}
	}
	var unknown []string
	for _, key := range jsObjectKeyOrder(order) {
		if key != "title" && key != "content" {
			unknown = append(unknown, strconv.Quote(key))
		}
	}
	if len(unknown) > 0 {
		details = append(details, validationDetail{"",
			"Field tidak dikenal: " + strings.Join(unknown, ", ") + "."})
	}
	if !create && len(input.fields) == 0 {
		details = append(details, validationDetail{"",
			"Isi title atau content untuk diperbarui."})
	}
	return input, details
}

func (api *notesAPI) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, order, isObject, ok := api.readNotesBody(w, r)
	if !ok {
		return
	}
	input, details := validateNoteBody(values, order, isObject, true)
	if len(details) > 0 {
		writeFase1Validation(w, details)
		return
	}
	content := ""
	if input.content != nil {
		content = *input.content
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	note, err := api.store.CreateNote(ctx, actor.UserID, *input.title, content)
	if err != nil {
		api.internalError(w, "/api/notes", err)
		return
	}
	AnnotateAudit(r.Context(), "/api/notes/"+note.ID, nil)
	w.Header().Set("Location", "/api/notes/"+note.ID)
	writeFase1JSON(w, http.StatusCreated, struct {
		Data noteJSON `json:"data"`
	}{toNoteJSON(*note)})
}

func (api *notesAPI) update(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	id, ok := noteIDParam(w, r) // id sebelum body, persis legacy
	if !ok {
		return
	}
	values, order, isObject, ok := api.readNotesBody(w, r)
	if !ok {
		return
	}
	input, details := validateNoteBody(values, order, isObject, false)
	if len(details) > 0 {
		writeFase1Validation(w, details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	note, err := api.store.UpdateNote(ctx, actor.UserID, id, input.title, input.content, api.now())
	if err != nil {
		api.internalError(w, "/api/notes/{id}", err)
		return
	}
	if note == nil {
		writeNoteNotFound(w)
		return
	}
	fields := make([]any, len(input.fields))
	for i, f := range input.fields {
		fields[i] = f
	}
	AnnotateAudit(r.Context(), "/api/notes/"+id, map[string]any{"fields": fields})
	writeFase1JSON(w, http.StatusOK, struct {
		Data noteJSON `json:"data"`
	}{toNoteJSON(*note)})
}

func (api *notesAPI) remove(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	id, ok := noteIDParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	deleted, err := api.store.DeleteNote(ctx, actor.UserID, id)
	if err != nil {
		api.internalError(w, "/api/notes/{id}", err)
		return
	}
	if !deleted {
		writeNoteNotFound(w)
		return
	}
	AnnotateAudit(r.Context(), "/api/notes/"+id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (api *notesAPI) removeAny(w http.ResponseWriter, r *http.Request) {
	id, ok := noteIDParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	deleted, err := api.store.DeleteAnyNote(ctx, id)
	if err != nil {
		api.internalError(w, "/api/admin/notes/{id}", err)
		return
	}
	if !deleted {
		writeNoteNotFound(w)
		return
	}
	AnnotateAudit(r.Context(), "/api/admin/notes/"+id, nil)
	w.WriteHeader(http.StatusNoContent)
}
