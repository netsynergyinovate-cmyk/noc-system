package store

// Batch 35 sheets-agent 1 endpoint POST SSE:
// paritas legacy TANPA auth sama sekali (Q2
// blocker flag GO_SHEETS_AGENT — jangan tambah
// guard diam-diam; siapa pun yang menjangkau
// aplikasi bisa memicu Gemini + tool tulis
// Sheets/Drive scope penuh). Maks 6 putaran
// model gemini-2.5-pro, 6 tool, galat tool
// dikembalikan ke model, audit/DB/lock nol,
// idempotensi nol. Klien REST manual (tanpa
// dependensi Google baru): Gemini generateContent
// + OAuth2 service account JWT RS256. Batas total
// agent + tiap panggilan HTTP eksternal 120 dtk
// setara maxDuration legacy (review M2/security
// A2: tanpa batas = goroutine/koneksi menggantung
// tanpa akhir); redirect ditolak agar header
// x-goog-api-key/Authorization + body tidak pernah
// diteruskan ke host lain. Basis URL
// bisa di-mock seam tes lokal saja; produksi
// endpoint asli. Secret env tidak disalin/log;
// pesan galat eksternal mentah ke event SSE
// persis legacy (Q9), tidak masuk log Go.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

type Trace35 struct {
	Timestamp string
	StepType  string
	ToolName  string
	Title     string
	Detail    string
}

const defaultSpreadsheetID35 = "1OVtrQUBpxr_TWdjEQ_91v5mkjTROC8MU497rT10tMG4"

// sheetsAgentTimeout35 = batas total satu run
// sheets-agent, setara maxDuration = 120 route
// legacy. Handler memasang batas yang sama di
// atas WithoutCancel (klien putus tidak
// membatalkan tulisan yang sudah jalan, Q5,
// tetapi run tidak hidup tanpa batas); store
// memasangnya lagi agar pemanggil lain pun
// terikat, dan klien HTTP eksternal memakai
// timeout yang sama per panggilan.
const sheetsAgentTimeout35 = 120 * time.Second

func (s *Batch35Store) sheetsDeadline35() time.Duration {
	if s.sheetsTimeout35 > 0 {
		return s.sheetsTimeout35
	}
	return sheetsAgentTimeout35
}

func (s *Batch35Store) geminiBase35() string {
	if s.GeminiBase35 != "" {
		return strings.TrimRight(s.GeminiBase35, "/")
	}
	return "https://generativelanguage.googleapis.com"
}

func (s *Batch35Store) googleBase35() string {
	if s.GoogleBase35 != "" {
		return strings.TrimRight(s.GoogleBase35, "/")
	}
	return "https://www.googleapis.com"
}

// httpDo35Impl: satu permintaan HTTP, nol retry
// (tulisan sheet dobel), timeout per panggilan
// setara batas total agent, redirect DITOLAK:
// respons 3xx diteruskan apa adanya ke pemanggil
// (jadi galat status di lapis atas) dan tidak
// pernah diikuti, jadi x-goog-api-key/
// Authorization/body (prompt, assertion JWT)
// tidak bisa bocor ke host tujuan redirect.
// Basis URL tetap Google/Gemini, nol redirect sah
// yang dibutuhkan. Body respons dibaca utuh;
// galat jaringan/timeout = pesan mentah kelas
// fetch (URL ber-secret tidak disertakan).
func (s *Batch35Store) doHTTP35(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
	if s.httpDo35 != nil {
		return s.httpDo35(ctx, method, rawURL, headers, body)
	}
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return 0, nil, errors.New("fetch failed")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{
		Timeout: s.sheetsDeadline35(),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, errors.New("fetch failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return resp.StatusCode, nil, errors.New("fetch failed")
	}
	return resp.StatusCode, data, nil
}

// googleError35 meniru pesan galat googleapis:
// error.message dari body JSON bila ada, selain
// itu status teks.
func googleError35(status int, body []byte) error {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.Error.Message != "" {
		return errors.New(parsed.Error.Message)
	}
	return fmt.Errorf("Request failed with status code %d", status)
}

func (s *Batch35Store) googleToken35(ctx context.Context) (string, error) {
	env := s.env
	if env == nil {
		env = os.Getenv
	}
	email := jsTrim35(env("GOOGLE_CLIENT_EMAIL"))
	rawKey := jsTrim35(env("GOOGLE_PRIVATE_KEY"))
	if email == "" || rawKey == "" || strings.Contains(rawKey, "...") {
		return "", errors.New("Kredensial Google Service Account (GOOGLE_CLIENT_EMAIL & GOOGLE_PRIVATE_KEY) belum diatur di .env.local. Masukkan email dan private key JSON Service Account yang sah.")
	}
	// Mock lokal: basis non-Google + kunci fixture
	// non-PEM memakai token fixture agar tes nol
	// eksternal asli; produksi PEM wajib sah.
	keyPEM := strings.ReplaceAll(rawKey, `\n`, "\n")
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		if s.GoogleBase35 != "" {
			return "fixture-token", nil
		}
		return "", errors.New("error:1E08010C:DECODER routines::unsupported")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		// PKCS1 fallback.
		if k, err1 := x509.ParsePKCS1PrivateKey(block.Bytes); err1 == nil {
			parsed = k
		} else {
			return "", err
		}
	}
	rsaKey, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return "", errors.New("private key bukan RSA")
	}
	now := s.now().Unix()
	header := base64.RawURLEncoding.EncodeToString(
		[]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		"iss":   email,
		"scope": "https://www.googleapis.com/auth/spreadsheets https://www.googleapis.com/auth/drive",
		"aud":   "https://oauth2.googleapis.com/token",
		"iat":   now,
		"exp":   now + 3600,
	})
	signing := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	assertion := signing + "." + base64.RawURLEncoding.EncodeToString(sig)
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	tokenURL := "https://oauth2.googleapis.com/token"
	if s.GoogleBase35 != "" {
		tokenURL = s.googleBase35() + "/token"
	}
	status, body, err := s.doHTTP35(ctx, http.MethodPost, tokenURL,
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		[]byte(form.Encode()))
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", googleError35(status, body)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(body, &tok) != nil || tok.AccessToken == "" {
		return "", errors.New("token Google tidak diterima")
	}
	return tok.AccessToken, nil
}

func (s *Batch35Store) googleJSON35(ctx context.Context, method, path string, query url.Values, payload any) (any, error) {
	token, err := s.googleToken35(ctx)
	if err != nil {
		return nil, err
	}
	rawURL := s.googleBase35() + path
	if len(query) > 0 {
		rawURL += "?" + query.Encode()
	}
	var body []byte
	headers := map[string]string{"Authorization": "Bearer " + token}
	if payload != nil {
		body, _ = json.Marshal(payload)
		headers["Content-Type"] = "application/json"
	}
	status, data, err := s.doHTTP35(ctx, method, rawURL, headers, body)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, googleError35(status, data)
	}
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return normalizeJSON35(v), nil
}

func objGet35(v any, key string) any {
	switch t := v.(type) {
	case *Obj:
		got, _ := t.Get(key)
		return got
	case map[string]any:
		return t[key]
	default:
		return nil
	}
}

func str35(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return JSNumberToString(t)
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// jsString35 = String(v) JS untuk argumen tool.
func jsString35(v any) string {
	if v == nil {
		return ""
	}
	return str35(v)
}

func (s *Batch35Store) searchSpreadsheets35(ctx context.Context, queryTitle string) (any, error) {
	q := "mimeType='application/vnd.google-apps.spreadsheet' and name contains '" +
		strings.ReplaceAll(queryTitle, "'", `\'`) + "' and trashed=false"
	res, err := s.googleJSON35(ctx, http.MethodGet, "/drive/v3/files",
		url.Values{"q": {q}, "fields": {"files(id, name, webViewLink, modifiedTime)"}, "pageSize": {"10"}}, nil)
	if err != nil {
		return nil, err
	}
	files := objGet35(res, "files")
	if files == nil {
		return []any{}, nil
	}
	return files, nil
}

func (s *Batch35Store) renameSpreadsheet35(ctx context.Context, id, title string) (any, error) {
	return s.googleJSON35(ctx, http.MethodPatch,
		"/drive/v3/files/"+url.PathEscape(id),
		url.Values{"fields": {"id, name, webViewLink"}},
		map[string]any{"name": title})
}

func (s *Batch35Store) readStructure35(ctx context.Context, id, sampleTab string, hasSample bool) (any, error) {
	meta, err := s.googleJSON35(ctx, http.MethodGet,
		"/v4/spreadsheets/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return nil, err
	}
	tabs := []any{}
	var firstTitle string
	if sheets, ok := objGet35(meta, "sheets").([]any); ok {
		for _, sh := range sheets {
			props := objGet35(sh, "properties")
			grid := objGet35(props, "gridProperties")
			tab := NewObj().
				SetOpt("sheetId", objGet35(props, "sheetId"), objGet35(props, "sheetId") != nil).
				SetOpt("title", objGet35(props, "title"), objGet35(props, "title") != nil).
				SetOpt("rowCount", objGet35(grid, "rowCount"), objGet35(grid, "rowCount") != nil).
				SetOpt("columnCount", objGet35(grid, "columnCount"), objGet35(grid, "columnCount") != nil)
			tabs = append(tabs, tab)
			if firstTitle == "" {
				firstTitle = str35(objGet35(props, "title"))
			}
		}
	}
	targetTab := sampleTab
	if !hasSample || targetTab == "" {
		targetTab = firstTitle
	}
	sampleData := []any{}
	if targetTab != "" {
		valuesRes, err := s.googleJSON35(ctx, http.MethodGet,
			"/v4/spreadsheets/"+url.PathEscape(id)+"/values/"+
				url.PathEscape("'"+targetTab+"'!A1:I35"), nil, nil)
		if err != nil {
			return nil, err
		}
		if vals, ok := objGet35(valuesRes, "values").([]any); ok {
			sampleData = vals
		}
	}
	props := objGet35(meta, "properties")
	out := NewObj().
		SetOpt("title", objGet35(props, "title"), objGet35(props, "title") != nil).
		SetOpt("spreadsheetUrl", objGet35(meta, "spreadsheetUrl"), objGet35(meta, "spreadsheetUrl") != nil).
		Set("tabs", tabs)
	if targetTab != "" {
		out.Set("sampleTab", targetTab)
	}
	out.Set("sampleData", sampleData)
	return out, nil
}

func (s *Batch35Store) updateChecklist35(ctx context.Context, id, sheetTitle, taskID string, completed bool) (any, error) {
	rangeQ := "'" + sheetTitle + "'!B2:I120"
	res, err := s.googleJSON35(ctx, http.MethodGet,
		"/v4/spreadsheets/"+url.PathEscape(id)+"/values/"+url.PathEscape(rangeQ),
		nil, nil)
	if err != nil {
		return nil, err
	}
	rows, _ := objGet35(res, "values").([]any)
	rowIndex := -1
	for i, rowAny := range rows {
		row, _ := rowAny.([]any)
		var first string
		if len(row) > 0 {
			first = str35(row[0])
		}
		if strings.ToLower(jsTrim35(first)) == strings.ToLower(jsTrim35(taskID)) {
			rowIndex = i
			break
		}
	}
	if rowIndex == -1 {
		return nil, fmt.Errorf("Task ID %q tidak ditemukan pada tab %q.", taskID, sheetTitle)
	}
	actualRow := rowIndex + 2
	updateRange := "'" + sheetTitle + "'!I" + strconv.Itoa(actualRow)
	if _, err := s.googleJSON35(ctx, http.MethodPut,
		"/v4/spreadsheets/"+url.PathEscape(id)+"/values/"+url.PathEscape(updateRange),
		url.Values{"valueInputOption": {"USER_ENTERED"}},
		map[string]any{"values": []any{[]any{completed}}}); err != nil {
		return nil, err
	}
	return NewObj().Set("success", true).Set("taskId", taskID).
		Set("sheetTitle", sheetTitle).Set("completed", completed).
		Set("updatedRow", float64(actualRow)), nil
}

// jsSlice35 = String.slice satuan UTF-16.
func jsSlice35(s string, n int) string {
	units := utf16.Encode([]rune(s))
	if n > len(units) {
		n = len(units)
	}
	return string(utf16.Decode(units[:n]))
}

func jsLen35(s string) int { return len(utf16.Encode([]rune(s))) }

func (s *Batch35Store) readLocalDoc35(section string, hasSection bool) (any, error) {
	dir := s.DocDir35
	if dir == "" {
		cwd, _ := os.Getwd()
		dir = cwd
	}
	docPath := filepath.Join(dir, "docs", "DOKUMENTASI-APLIKASI.md")
	data, err := os.ReadFile(docPath)
	if err != nil {
		return NewObj().Set("found", false).Set("message",
			"Berkas docs/DOKUMENTASI-APLIKASI.md tidak ditemukan di direktori kerja."), nil
	}
	fullText := string(data)
	if !hasSection || section == "" || strings.ToLower(section) == "all" {
		return NewObj().Set("found", true).
			Set("filePath", "docs/DOKUMENTASI-APLIKASI.md").
			Set("summarySnippet", jsSlice35(fullText, 3500)).
			Set("totalCharacters", float64(jsLen35(fullText))), nil
	}
	lines := strings.Split(fullText, "\n")
	var matched []string
	capture := false
	lowerSection := strings.ToLower(section)
	for _, line := range lines {
		lowerLine := strings.ToLower(line)
		if strings.Contains(lowerLine, lowerSection) {
			capture = true
		} else if capture && strings.HasPrefix(line, "## ") &&
			!strings.Contains(lowerLine, lowerSection) {
			break
		}
		if capture {
			matched = append(matched, line)
			if len(matched) > 80 {
				break
			}
		}
	}
	content := jsSlice35(fullText, 3000)
	if len(matched) > 0 {
		content = strings.Join(matched, "\n")
	}
	return NewObj().Set("found", true).Set("querySection", section).
		Set("content", content), nil
}

func (s *Batch35Store) upsertSheet35(ctx context.Context, id, sheetTitle string, tasks []any) (any, error) {
	meta, err := s.googleJSON35(ctx, http.MethodGet,
		"/v4/spreadsheets/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return nil, err
	}
	var sheetID any
	if sheets, ok := objGet35(meta, "sheets").([]any); ok {
		for _, sh := range sheets {
			props := objGet35(sh, "properties")
			if strings.ToLower(str35(objGet35(props, "title"))) ==
				strings.ToLower(sheetTitle) {
				sheetID = objGet35(props, "sheetId")
				break
			}
		}
	}
	if sheetID == nil {
		rowCount := len(tasks) + 25
		if rowCount < 100 {
			rowCount = 100
		}
		addRes, err := s.googleJSON35(ctx, http.MethodPost,
			"/v4/spreadsheets/"+url.PathEscape(id)+":batchUpdate", nil,
			map[string]any{"requests": []any{map[string]any{
				"addSheet": map[string]any{"properties": map[string]any{
					"title": sheetTitle,
					"gridProperties": map[string]any{
						"rowCount": rowCount, "columnCount": 9, "frozenRowCount": 1,
					},
				}},
			}}})
		if err != nil {
			return nil, err
		}
		sheetID = float64(0)
		if replies, ok := objGet35(addRes, "replies").([]any); ok && len(replies) > 0 {
			if v := objGet35(objGet35(objGet35(replies[0], "addSheet"), "properties"), "sheetId"); v != nil {
				sheetID = v
			}
		}
	}
	headers := []any{"No", "ID Task", "Modul / Kategori",
		"Fitur & Rincian Tugas Pengembangan", "Sumber Perangkat / Protokol",
		"Kondisi / Masalah yang Ditangani", "Solusi Teknis & Hasil Diagnostik",
		"Prioritas", "Selesai"}
	values := []any{headers}
	for _, taskAny := range tasks {
		values = append(values, []any{
			objGet35(taskAny, "no"), objGet35(taskAny, "taskId"),
			objGet35(taskAny, "moduleName"), objGet35(taskAny, "featureTitle"),
			objGet35(taskAny, "protocolSource"), objGet35(taskAny, "problemStatement"),
			objGet35(taskAny, "technicalSolution"), objGet35(taskAny, "priority"),
			objGet35(taskAny, "completed"),
		})
	}
	if _, err := s.googleJSON35(ctx, http.MethodPut,
		"/v4/spreadsheets/"+url.PathEscape(id)+"/values/"+
			url.PathEscape("'"+sheetTitle+"'!A1:I"+strconv.Itoa(len(values))),
		url.Values{"valueInputOption": {"USER_ENTERED"}},
		map[string]any{"values": values}); err != nil {
		return nil, err
	}
	totalRows := len(values)
	requests := []any{}
	for colIdx, pixelSize := range []int{50, 110, 200, 260, 210, 300, 340, 110, 85} {
		requests = append(requests, map[string]any{
			"updateDimensionProperties": map[string]any{
				"range": map[string]any{"sheetId": sheetID, "dimension": "COLUMNS",
					"startIndex": colIdx, "endIndex": colIdx + 1},
				"properties": map[string]any{"pixelSize": pixelSize},
				"fields":     "pixelSize",
			},
		})
	}
	border := func(r, g, b float64) map[string]any {
		return map[string]any{"style": "SOLID", "width": 1,
			"color": map[string]any{"red": r, "green": g, "blue": b}}
	}
	rng := func(sr, er, sc, ec int) map[string]any {
		return map[string]any{"sheetId": sheetID, "startRowIndex": sr,
			"endRowIndex": er, "startColumnIndex": sc, "endColumnIndex": ec}
	}
	requests = append(requests,
		map[string]any{"updateSheetProperties": map[string]any{
			"properties": map[string]any{"sheetId": sheetID,
				"gridProperties": map[string]any{"frozenRowCount": 1, "hideGridlines": false}},
			"fields": "gridProperties.frozenRowCount,gridProperties.hideGridlines"}},
		map[string]any{"repeatCell": map[string]any{
			"range": rng(0, 1, 0, 9),
			"cell": map[string]any{"userEnteredFormat": map[string]any{
				"backgroundColor":     map[string]any{"red": 0.118, "green": 0.161, "blue": 0.231},
				"horizontalAlignment": "CENTER", "verticalAlignment": "MIDDLE",
				"wrapStrategy": "WRAP",
				"textFormat": map[string]any{"bold": true, "fontSize": 10,
					"foregroundColor": map[string]any{"red": 1, "green": 1, "blue": 1}}}},
			"fields": "userEnteredFormat(backgroundColor,textFormat,horizontalAlignment,verticalAlignment,wrapStrategy)"}},
		map[string]any{"repeatCell": map[string]any{
			"range": rng(1, totalRows, 0, 9),
			"cell": map[string]any{"userEnteredFormat": map[string]any{
				"verticalAlignment": "TOP", "wrapStrategy": "WRAP",
				"textFormat": map[string]any{"fontSize": 10}}},
			"fields": "userEnteredFormat(verticalAlignment,wrapStrategy,textFormat)"}},
	)
	for _, colIdx := range []int{0, 1, 7, 8} {
		requests = append(requests, map[string]any{"repeatCell": map[string]any{
			"range": rng(1, totalRows, colIdx, colIdx+1),
			"cell": map[string]any{"userEnteredFormat": map[string]any{
				"horizontalAlignment": "CENTER", "verticalAlignment": "MIDDLE"}},
			"fields": "userEnteredFormat(horizontalAlignment,verticalAlignment)"}})
	}
	requests = append(requests,
		map[string]any{"setDataValidation": map[string]any{
			"range": rng(1, totalRows, 8, 9),
			"rule": map[string]any{"condition": map[string]any{"type": "BOOLEAN"},
				"showCustomUi": true, "strict": true}}},
		map[string]any{"updateBorders": map[string]any{
			"range":           rng(0, totalRows, 0, 9),
			"top":             border(0.796, 0.835, 0.882),
			"bottom":          border(0.796, 0.835, 0.882),
			"left":            border(0.796, 0.835, 0.882),
			"right":           border(0.796, 0.835, 0.882),
			"innerHorizontal": border(0.886, 0.91, 0.941),
			"innerVertical":   border(0.886, 0.91, 0.941)}},
	)
	if _, err := s.googleJSON35(ctx, http.MethodPost,
		"/v4/spreadsheets/"+url.PathEscape(id)+":batchUpdate", nil,
		map[string]any{"requests": requests}); err != nil {
		return nil, err
	}
	return NewObj().Set("success", true).Set("spreadsheetId", id).
		Set("sheetTitle", sheetTitle).Set("updatedRows", float64(len(tasks))).
		Set("url", "https://docs.google.com/spreadsheets/d/"+id+
			"/edit#gid="+str35(sheetID)), nil
}

func toolDeclarations35() []any {
	str := map[string]any{"type": "STRING"}
	obj := func(props map[string]any, required ...string) map[string]any {
		m := map[string]any{"type": "OBJECT", "properties": props}
		if len(required) > 0 {
			req := make([]any, len(required))
			for i, r := range required {
				req[i] = r
			}
			m["required"] = req
		}
		return m
	}
	return []any{
		map[string]any{"name": "search_drive_spreadsheets",
			"description": "Cari berkas Google Spreadsheet di Google Drive berdasarkan kata kunci judul.",
			"parameters":  obj(map[string]any{"queryTitle": str}, "queryTitle")},
		map[string]any{"name": "read_spreadsheet_structure",
			"description": "Baca daftar tab, jumlah baris/kolom, dan sampel baris dari Google Spreadsheet.",
			"parameters":  obj(map[string]any{"spreadsheetId": str, "sampleTab": str}, "spreadsheetId")},
		map[string]any{"name": "rename_spreadsheet",
			"description": "Ubah judul berkas Google Spreadsheet di Google Drive.",
			"parameters":  obj(map[string]any{"spreadsheetId": str, "newTitle": str}, "spreadsheetId", "newTitle")},
		map[string]any{"name": "read_local_documentation",
			"description": "Periksa dan baca berkas dokumentasi teknis lokal NOC (docs/DOKUMENTASI-APLIKASI.md) untuk mengekstrak modul riil (alert, OLT, mikrotik, netflow, billing, anomali).",
			"parameters": obj(map[string]any{"section": map[string]any{
				"type":        "STRING",
				"description": "Topik atau modul yang dicari, misal: 'alert', 'anomali', 'mikrotik', 'olt', atau 'all'"}})},
		map[string]any{"name": "update_checklist_status",
			"description": "Perbarui status checklist tugas tertentu (centang atau hapus centang) berdasarkan Task ID unik.",
			"parameters": obj(map[string]any{
				"spreadsheetId": str, "sheetTitle": str,
				"taskId": map[string]any{"type": "STRING",
					"description": "ID Task (contoh: TASK-ALT-001)"},
				"completed": map[string]any{"type": "BOOLEAN",
					"description": "True jika tugas selesai, false jika belum"},
			}, "spreadsheetId", "sheetTitle", "taskId", "completed")},
		map[string]any{"name": "upsert_formatted_task_sheet",
			"description": "Buat atau perbarui tab Google Sheet dengan tabel checklist rapi, frozen header biru tua, border, dan kotak centang (checkbox).",
			"parameters": obj(map[string]any{
				"spreadsheetId": str, "sheetTitle": str,
				"tasks": map[string]any{"type": "ARRAY", "items": obj(map[string]any{
					"no": map[string]any{"type": "INTEGER"}, "taskId": str,
					"moduleName": str, "featureTitle": str, "protocolSource": str,
					"problemStatement": str, "technicalSolution": str,
					"priority": map[string]any{"type": "STRING", "enum": []any{
						"P0 (Kritis)", "P1 (Tinggi)", "P2 (Sedang)", "P3 (Rendah)"}},
					"completed": map[string]any{"type": "BOOLEAN"},
				}, "no", "taskId", "moduleName", "featureTitle", "protocolSource",
					"problemStatement", "technicalSolution", "priority", "completed")},
			}, "spreadsheetId", "sheetTitle", "tasks")},
	}
}

// SheetsAgent35 meniru runNocSheetsAgentWithThinking.
// Seluruh run (maks 6 putaran model + tool)
// terikat deadline total setara maxDuration 120
// legacy: upstream menggantung berakhir sebagai
// event error fetch failed, bukan goroutine +
// ping SSE hidup tanpa batas (M2/A2). Tulisan
// tool yang sudah terlanjur jalan sebelum
// deadline tidak dibatalkan dari sisi Google
// (hasil-tak-diketahui Q5 tetap).
func (s *Batch35Store) SheetsAgent35(ctx context.Context, prompt string, emit func(Trace35)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, s.sheetsDeadline35())
	defer cancel()
	env := s.env
	if env == nil {
		env = os.Getenv
	}
	apiKey := jsTrim35(env("GEMINI_API_KEY"))
	if apiKey == "" || strings.Contains(apiKey, "MASUKKAN") {
		return "", errors.New("GEMINI_API_KEY belum dikonfigurasi di .env.local. Dapatkan API Key di https://aistudio.google.com/.")
	}
	send := func(stepType, title, detail, toolName string) {
		if emit != nil {
			emit(Trace35{Timestamp: isoNow35(s.now()), StepType: stepType,
				ToolName: toolName, Title: title, Detail: detail})
		}
	}
	send("thought", "Menganalisis instruksi operasional dan menyiapkan pembaruan Google Sheets.", "", "")
	defaultID := env("NOC_SPREADSHEET_ID")
	if defaultID == "" {
		defaultID = defaultSpreadsheetID35
	}
	contents := []any{map[string]any{"role": "user",
		"parts": []any{map[string]any{"text": prompt}}}}
	for turn := 0; turn < 6; turn++ {
		payload := map[string]any{
			"systemInstruction": map[string]any{"parts": []any{map[string]any{
				"text": "Anda adalah asisten otomatisasi NOC SYSTEM. Kelola dokumentasi dan checklist pada Spreadsheet ID default: " + defaultID + ". " +
					"Gunakan tool yang tersedia untuk memeriksa berkas lokal docs/DOKUMENTASI-APLIKASI.md, membaca isi Google Sheet, memperbarui checklist, atau menyusun tabel task terformat rapi."}}},
			"contents": contents,
			"generationConfig": map[string]any{
				"thinkingConfig": map[string]any{
					"includeThoughts": true, "thinkingBudget": 2048}},
			"tools": []any{map[string]any{
				"functionDeclarations": toolDeclarations35()}},
		}
		body, _ := json.Marshal(payload)
		rawURL := s.geminiBase35() +
			"/v1beta/models/gemini-2.5-pro:generateContent"
		status, data, err := s.doHTTP35(ctx, http.MethodPost, rawURL,
			map[string]string{"Content-Type": "application/json",
				"x-goog-api-key": apiKey}, body)
		if err != nil {
			return "", err
		}
		if status < 200 || status >= 300 {
			return "", googleError35(status, data)
		}
		var resp any
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		if err := dec.Decode(&resp); err != nil {
			return "", err
		}
		resp = normalizeJSON35(resp)
		var candidate any
		if cands, ok := objGet35(resp, "candidates").([]any); ok && len(cands) > 0 {
			candidate = cands[0]
		}
		content := objGet35(candidate, "content")
		parts, _ := objGet35(content, "parts").([]any)
		var functionCalls []struct {
			Name string
			Args any
		}
		var textParts []string
		for _, part := range parts {
			if thought, _ := objGet35(part, "thought").(bool); thought {
				if text := str35(objGet35(part, "text")); text != "" {
					send("thought", jsTrim35(text), "", "")
				}
				continue
			}
			if fc := objGet35(part, "functionCall"); fc != nil {
				functionCalls = append(functionCalls, struct {
					Name string
					Args any
				}{str35(objGet35(fc, "name")), objGet35(fc, "args")})
				continue
			}
			if text := str35(objGet35(part, "text")); text != "" {
				textParts = append(textParts, text)
			}
		}
		if content != nil {
			contents = append(contents, content)
		}
		if len(functionCalls) == 0 {
			send("status", "Finished thinking", "", "")
			answer := strings.Join(textParts, "")
			if answer == "" {
				answer = "Operasi selesai dengan sukses."
			}
			return answer, nil
		}
		var functionResponses []any
		for _, call := range functionCalls {
			args := call.Args
			var toolResult any
			var toolErr error
			argStr := func(key string) string {
				v := objGet35(args, key)
				if v == nil {
					return ""
				}
				return jsString35(v)
			}
			switch call.Name {
			case "search_drive_spreadsheets":
				query := argStr("queryTitle")
				send("drive_action", "Search Drive: \""+query+"\"", "", call.Name)
				toolResult, toolErr = s.searchSpreadsheets35(ctx, query)
			case "read_spreadsheet_structure":
				sID := argStr("spreadsheetId")
				if sID == "" {
					sID = defaultID
				}
				sampleTab := argStr("sampleTab")
				send("drive_action", "Read spreadsheet structure ("+sID+")", "", call.Name)
				toolResult, toolErr = s.readStructure35(ctx, sID, sampleTab, sampleTab != "")
			case "rename_spreadsheet":
				sID := argStr("spreadsheetId")
				if sID == "" {
					sID = defaultID
				}
				newTitle := argStr("newTitle")
				send("drive_action", "Rename spreadsheet: \""+newTitle+"\"", sID, call.Name)
				toolResult, toolErr = s.renameSpreadsheet35(ctx, sID, newTitle)
			case "read_local_documentation":
				section := argStr("section")
				label := section
				if label == "" {
					label = "all"
				}
				send("local_action", "Check local working directory files ("+label+")", "", call.Name)
				toolResult, toolErr = s.readLocalDoc35(section, section != "")
			case "update_checklist_status":
				sID := argStr("spreadsheetId")
				if sID == "" {
					sID = defaultID
				}
				sheetTitle := argStr("sheetTitle")
				taskID := argStr("taskId")
				completed, _ := objGet35(args, "completed").(bool)
				// Boolean(args.completed) JS: string
				// non-kosong/angka bukan nol = true.
				if v := objGet35(args, "completed"); v != nil {
					switch t := v.(type) {
					case bool:
						completed = t
					case string:
						completed = t != ""
					case float64:
						completed = t != 0
					default:
						completed = true
					}
				}
				statusLabel := "Belum"
				if completed {
					statusLabel = "Selesai"
				}
				send("sheets_action", "Update checklist: "+taskID+" -> "+statusLabel, sID, call.Name)
				toolResult, toolErr = s.updateChecklist35(ctx, sID, sheetTitle, taskID, completed)
			case "upsert_formatted_task_sheet":
				sID := argStr("spreadsheetId")
				if sID == "" {
					sID = defaultID
				}
				sheetTitle := argStr("sheetTitle")
				tasks, _ := objGet35(args, "tasks").([]any)
				if tasks == nil {
					tasks = []any{}
				}
				send("sheets_action",
					"Update sheet \""+sheetTitle+"\" ("+strconv.Itoa(len(tasks))+" tasks)",
					sID, call.Name)
				toolResult, toolErr = s.upsertSheet35(ctx, sID, sheetTitle, tasks)
			default:
				toolErr = fmt.Errorf("Tool %q tidak terdaftar.", call.Name)
			}
			if toolErr != nil {
				send("error", "Gagal mengeksekusi "+call.Name+": "+toolErr.Error(), "", call.Name)
				toolResult = NewObj().Set("error", toolErr.Error())
			}
			functionResponses = append(functionResponses, map[string]any{
				"functionResponse": map[string]any{
					"name":     call.Name,
					"response": map[string]any{"result": toolResult},
				},
			})
		}
		contents = append(contents, map[string]any{
			"role": "user", "parts": functionResponses})
	}
	return "Siklus iterasi selesai.", nil
}
