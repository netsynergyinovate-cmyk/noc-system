// Package scanner: Scanner Audit Invoice (backend Go).
// Impor PDF invoice CS/Admin (Invoice Mitra), baca baris invoice, cocokkan
// pelanggan aktif, hitung kotor/bersih + PPN 11% + BHP/USO 1,75%, simpan
// revisi per bulan, akumulasi pendapatan.
package scanner

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Row struct {
	No        int    `json:"no"`
	Kode      string `json:"kodeInvoice"`
	ID        string `json:"idPelanggan"`
	Nama      string `json:"nama"`
	Tagihan   int64  `json:"tagihan"`
	DPP       int64  `json:"dpp"`
	PPN       int64  `json:"ppn"`
	BHPUSO    int64  `json:"bhpUso"`
	Status    string `json:"status,omitempty"`
	Terkumpul int64  `json:"terkumpul"`
	Sisa      int64  `json:"sisa"`
	KasirTagihan int64 `json:"kasirTagihan"`
	Selisih      int64 `json:"selisih"`
	DiSistem     bool  `json:"diSistem"`
}

type Audit struct {
	Month          string    `json:"month"`
	Version        int       `json:"version"`
	Note           string    `json:"note"`
	By             string    `json:"by"`
	At             time.Time `json:"at"`
	Rows           []Row     `json:"rows"`
	RowCount       int       `json:"rowCount"`
	Gross          int64     `json:"gross"`
	PPN            int64     `json:"ppn"`
	BHPUSO         int64     `json:"bhpUso"`
	OtherTax       int64     `json:"otherTax"`
	NetMitra       int64     `json:"netMitra"`
	Collected      int64     `json:"collected"`
	Uncollected    int64     `json:"uncollected"`
	ActiveMatched  int       `json:"activeMatched"`
	ActiveUnbilled []string  `json:"activeUnbilled"`
	KasirGross     int64     `json:"kasirGross"`
	KasirDiff      int64     `json:"kasirDiff"`
	ActiveTotal    int       `json:"activeTotal"`
	InvoiceNoActive []string `json:"invoiceNoActive"`
	NominalDiffCount int     `json:"nominalDiffCount"`
	NominalDiffTotal int64   `json:"nominalDiffTotal"`
	SystemGross    int64     `json:"systemGross"`
	SystemCount    int       `json:"systemCount"`
	FileName       string    `json:"fileName,omitempty"`
	FileSize       int64     `json:"fileSize,omitempty"`
	FileHash       string    `json:"fileHash,omitempty"`
	FileStored     bool      `json:"fileStored,omitempty"`
	Duplicate      bool      `json:"duplicate,omitempty"`
}

// Progress progres nyata impor: tahap + persen turunan tahap/baris terbaca.
type Progress struct {
	Stage     string `json:"stage"` // mengunggah|membaca|mencocokkan|menyimpan|selesai|gagal
	Percent   int    `json:"percent"`
	RowsRead  int    `json:"rowsRead"`
	Message   string `json:"message"`
	Streams   int    `json:"streams,omitempty"`
	StreamsAt int    `json:"streamsDone,omitempty"`
}

type ProgressFunc func(Progress)

func reportProgress(fn ProgressFunc, pr Progress) {
	if fn != nil {
		if pr.Percent < 0 {
			pr.Percent = 0
		}
		if pr.Percent > 100 {
			pr.Percent = 100
		}
		fn(pr)
	}
}

type MonthTotal struct {
	Month      string `json:"month"`
	Gross      int64  `json:"gross"`
	Net        int64  `json:"net"`
	Collected  int64  `json:"collected"`
	PPN        int64  `json:"ppn"`
	BHPUSO     int64  `json:"bhpUso"`
	KasirGross int64  `json:"kasirGross"`
	RowCount   int    `json:"rowCount"`
}

// ExtractText mengambil teks dari stream PDF (FlateDecode + Tj/TJ/'/").
func ExtractText(pdf []byte) string {
	text, _ := ExtractTextProgress(pdf, nil)
	return text
}

// ExtractTextProgress sama seperti ExtractText, melaporkan stream selesai
// dari total stream + baris invoice yang sudah terbaca dari teks sejauh ini.
func ExtractTextProgress(pdf []byte, fn ProgressFunc) (string, int) {
	total := bytes.Count(pdf, []byte("stream"))
	// "endstream" ikut terhitung; total stream nyata kira-kira separuhnya.
	total = (total + 1) / 2
	if total < 1 {
		total = 1
	}
	done := 0
	rows := 0
	var out strings.Builder
	for {
		i := bytes.Index(pdf, []byte("stream"))
		if i < 0 {
			break
		}
		pdf = pdf[i+6:]
		if len(pdf) > 0 && pdf[0] == '\r' {
			pdf = pdf[1:]
		}
		if len(pdf) > 0 && pdf[0] == '\n' {
			pdf = pdf[1:]
		}
		j := bytes.Index(pdf, []byte("endstream"))
		if j < 0 {
			break
		}
		raw := pdf[:j]
		pdf = pdf[j+9:]
		data := raw
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			if dec, err := io.ReadAll(zr); err == nil {
				data = dec
			}
			zr.Close()
		}
		out.WriteString(textOps(data))
		out.WriteString("\n")
		done++
		rows = len(ParseInvoiceText(out.String()))
		pct := 10 + done*35/total
		if pct > 45 {
			pct = 45
		}
		reportProgress(fn, Progress{Stage: "membaca", Percent: pct, RowsRead: rows,
			Streams: total, StreamsAt: done,
			Message: fmt.Sprintf("Membaca isi PDF: stream %d dari %d, %d baris invoice terbaca", done, total, rows)})
	}
	if out.Len() == 0 {
		return string(pdf), rows
	}
	return out.String(), rows
}

// textOps membaca operator teks PDF secara berurutan (urutan stream =
// urutan sel tabel pada ekspor Excel): string literal/hex yang ditampilkan
// Tj, TJ (array fragmen + kerning), ' dan " dikeluarkan; string lain
// (mis. /Alt) diabaikan. Td/TD/Tm = pemisah sel, T*/'/" = baris baru.
func textOps(data []byte) string {
	var b strings.Builder
	var pending string
	hasPending := false
	i := 0
	for i < len(data) {
		c := data[i]
		switch {
		case c == '%': // komentar
			for i < len(data) && data[i] != '\n' {
				i++
			}
		case c == '(':
			s, n := parseLiteral(data[i:])
			pending, hasPending = s, true
			i += n
		case c == '<' && i+1 < len(data) && data[i+1] == '<':
			i += 2
		case c == '<':
			s, n := parseHex(data[i:])
			pending, hasPending = s, true
			i += n
		case c == '[':
			s, n := parseTJArray(data[i:])
			pending, hasPending = s, true
			i += n
		case c == '/': // nama: /F1, /Alt, dst
			i++
			for i < len(data) && !isPDFDelim(data[i]) {
				i++
			}
		case isPDFSpace(c):
			i++
		default: // angka atau operator
			j := i
			for j < len(data) && !isPDFDelim(data[j]) {
				j++
			}
			if j == i {
				i++
				continue
			}
			op := string(data[i:j])
			i = j
			switch op {
			case "Tj":
				if hasPending {
					b.WriteString(pending)
					b.WriteString(" ")
				}
			case "TJ":
				if hasPending {
					b.WriteString(pending)
					b.WriteString(" ")
				}
			case "'", "\"":
				b.WriteString("\n")
				if hasPending {
					b.WriteString(pending)
					b.WriteString(" ")
				}
			case "Td", "TD", "Tm":
				b.WriteString(" ")
			case "T*", "BT", "ET":
				b.WriteString("\n")
			}
			if !isNumberToken(op) {
				pending, hasPending = "", false
			}
		}
	}
	return b.String()
}

func isPDFSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0
}
func isPDFDelim(c byte) bool {
	return isPDFSpace(c) || strings.IndexByte("()<>[]{}/%", c) >= 0
}
func isNumberToken(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// parseLiteral membaca string literal PDF mulai '(' (escape + kurung
// bersarang), mengembalikan teks terdekode dan byte yang terpakai.
func parseLiteral(data []byte) (string, int) {
	var raw []byte
	depth := 0
	i := 0
	for i < len(data) {
		c := data[i]
		i++
		switch {
		case c == '\\' && i < len(data):
			e := data[i]
			i++
			switch e {
			case 'n':
				raw = append(raw, '\n')
			case 'r':
				raw = append(raw, '\r')
			case 't':
				raw = append(raw, '\t')
			case 'b':
				raw = append(raw, '\b')
			case 'f':
				raw = append(raw, '\f')
			case '(', ')', '\\':
				raw = append(raw, e)
			case '\n': // sambungan baris
			case '\r':
				if i < len(data) && data[i] == '\n' {
					i++
				}
			default:
				if e >= '0' && e <= '7' { // oktal maks 3 digit
					v := int(e - '0')
					for k := 0; k < 2 && i < len(data) && data[i] >= '0' && data[i] <= '7'; k++ {
						v = v*8 + int(data[i]-'0')
						i++
					}
					raw = append(raw, byte(v))
				} else {
					raw = append(raw, e)
				}
			}
		case c == '(':
			depth++
			if depth > 1 {
				raw = append(raw, c)
			}
		case c == ')':
			depth--
			if depth == 0 {
				return decodePDFBytes(raw), i
			}
			raw = append(raw, c)
		default:
			raw = append(raw, c)
		}
	}
	return decodePDFBytes(raw), i
}

// parseHex membaca string hex PDF mulai '<'.
func parseHex(data []byte) (string, int) {
	end := bytes.IndexByte(data, '>')
	if end < 0 {
		return "", len(data)
	}
	h := strings.Map(func(r rune) rune {
		if strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return r
		}
		return -1
	}, string(data[1:end]))
	if len(h)%2 == 1 {
		h += "0"
	}
	raw := make([]byte, 0, len(h)/2)
	for k := 0; k+1 < len(h); k += 2 {
		if v, err := strconv.ParseInt(h[k:k+2], 16, 32); err == nil {
			raw = append(raw, byte(v))
		}
	}
	return decodePDFBytes(raw), end + 1
}

// parseTJArray membaca array TJ: fragmen digabung langsung, penyesuaian
// kerning besar (<-200, celah kata) menjadi spasi.
func parseTJArray(data []byte) (string, int) {
	var b strings.Builder
	i := 1
	for i < len(data) {
		c := data[i]
		switch {
		case c == ']':
			return b.String(), i + 1
		case c == '(':
			s, n := parseLiteral(data[i:])
			b.WriteString(s)
			i += n
		case c == '<' && !(i+1 < len(data) && data[i+1] == '<'):
			s, n := parseHex(data[i:])
			b.WriteString(s)
			i += n
		case isPDFSpace(c):
			i++
		default:
			j := i
			for j < len(data) && !isPDFDelim(data[j]) {
				j++
			}
			if j == i {
				i++
				continue
			}
			if v, err := strconv.ParseFloat(string(data[i:j]), 64); err == nil && v < -200 {
				b.WriteString(" ")
			}
			i = j
		}
	}
	return b.String(), i
}

// decodePDFBytes: UTF-16BE bila BOM FEFF, selain itu Latin-1 (WinAnsi
// untuk rentang yang relevan, mis. NBSP 0xA0).
func decodePDFBytes(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		var b strings.Builder
		for k := 2; k+1 < len(raw); k += 2 {
			b.WriteRune(rune(raw[k])<<8 | rune(raw[k+1]))
		}
		return b.String()
	}
	var b strings.Builder
	for _, c := range raw {
		b.WriteRune(rune(c))
	}
	return b.String()
}

// parseMoney: "250.000", "250,000", "250.000,00", "Rp 250.000" -> 250000.
func parseMoney(s string) int64 {
	s = strings.NewReplacer("Rp", "", " ", "", "\u00a0", "").Replace(s)
	// desimal 2 digit di ujung (sen) dibuang; pemisah ribuan 3 digit tetap
	if n := len(s); n >= 4 && (s[n-3] == '.' || s[n-3] == ',') &&
		strings.ContainsAny(s[:n-3], ".,") {
		s = s[:n-3]
	}
	s = strings.NewReplacer(".", "", ",", "").Replace(s)
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}

// Kolom uang invoice Mitra: "Rp" opsional di tiap kolom (boleh tanpa
// spasi), pemisah ribuan titik/koma, desimal sen opsional. Tagihan/DPP
// wajib berkelompok ribuan atau >=5 digit supaya angka di nama
// (SDN 03, PPUI 05, tahun) tidak tertangkap sebagai Tagihan.
const moneyBig = `(?:Rp\.?\s*)?(\d{1,3}(?:[.,]\d{3})+|\d{5,})(?:[.,]\d{2})?`
const moneySmall = `(?:Rp\.?\s*)?(\d{1,3}(?:[.,]\d{3})+|\d{3,})(?:[.,]\d{2})?`

// Baris invoice: No KodeInvoice ID(10-12 digit; data asli 11 digit,
// mis. 17060001092) Nama... Tagihan DPP PPN BHP.
// Nama multi-kata/berkurung ditampung .+? sampai 4 kolom uang berurutan.
var reRow = regexp.MustCompile(`(?:^|\s)(\d{1,3})\s+([A-Za-z0-9][A-Za-z0-9\-/]{3,})\s+(\d{10,12})\s+(.+?)\s+` +
	moneyBig + `\s+` + moneyBig + `\s+` + moneySmall + `\s+` + moneySmall)

var reMoneyInName = regexp.MustCompile(`\d{1,3}[.,]\d{3}`)

// validRow menolak tangkapan semu: baris JUMLAH/summary yang terseret ke
// nama, kode tanpa digit, dan kolom uang bergeser (DPP+PPN harus ~Tagihan).
func validRow(r Row) bool {
	if r.No < 1 || !strings.ContainsAny(r.Kode, "0123456789") {
		return false
	}
	up := strings.ToUpper(r.Nama)
	if strings.Contains(up, "JUMLAH") || strings.Contains(up, "TOTAL") ||
		strings.Contains(up, "OMSET") || reMoneyInName.MatchString(r.Nama) {
		return false
	}
	if r.Tagihan <= 0 || r.DPP <= 0 || r.DPP > r.Tagihan ||
		r.PPN < 0 || r.PPN >= r.Tagihan || r.BHPUSO < 0 || r.BHPUSO >= r.Tagihan {
		return false
	}
	diff := r.DPP + r.PPN - r.Tagihan
	if diff < 0 {
		diff = -diff
	}
	return diff <= 100 || diff*20 <= r.Tagihan
}

func ParseInvoiceText(text string) []Row {
	return ParseInvoiceTextProgress(text, nil)
}

// ParseInvoiceTextProgress melaporkan baris terbaca berjalan; persen
// 45..70 diturunkan dari posisi pindai teks (nyata, bukan animasi).
func ParseInvoiceTextProgress(text string, fn ProgressFunc) []Row {
	text = strings.ReplaceAll(text, "\u00a0", " ")
	var rows []Row
	seen := map[string]bool{}
	// Pindai manual: tangkapan tidak valid hanya maju 1 byte supaya baris
	// asli di dalam rentang tangkapan semu tetap ditemukan.
	for pos := 0; pos < len(text); {
		loc := reRow.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		m := make([]string, 9)
		for k := 0; k < 9; k++ {
			if loc[2*k] >= 0 {
				m[k] = text[pos+loc[2*k] : pos+loc[2*k+1]]
			}
		}
		no, _ := strconv.Atoi(m[1])
		r := Row{No: no, Kode: m[2], ID: m[3],
			Nama:    strings.Join(strings.Fields(m[4]), " "),
			Tagihan: parseMoney(m[5]), DPP: parseMoney(m[6]),
			PPN: parseMoney(m[7]), BHPUSO: parseMoney(m[8])}
		if !validRow(r) {
			pos += loc[0] + 1
			continue
		}
		if !seen[r.Kode] {
			seen[r.Kode] = true
			rows = append(rows, r)
			pct := 45
			if len(text) > 0 {
				pct = 45 + (pos+loc[1])*25/len(text)
			}
			reportProgress(fn, Progress{Stage: "membaca", Percent: pct, RowsRead: len(rows),
				Message: fmt.Sprintf("Membaca baris invoice: %d baris terbaca", len(rows))})
		}
		pos += loc[1]
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].No < rows[j].No })
	return rows
}

func Summarize(a *Audit) {
	a.RowCount = len(a.Rows)
	a.Gross, a.PPN, a.BHPUSO = 0, 0, 0
	for _, r := range a.Rows {
		a.Gross += r.Tagihan
		a.PPN += r.PPN
		a.BHPUSO += r.BHPUSO
	}
	if a.PPN == 0 && a.Gross > 0 {
		a.PPN = a.Gross * 11 / 111
	}
	if a.BHPUSO == 0 && a.Gross > 0 {
		a.BHPUSO = a.Gross * 175 / 10000
	}
	// Bersih Mitra: bagian mitra dari invoice (rasio contoh Des 2026 bila
	// tidak ada kolom bersih eksplisit): gross - ppn - bhp - bagian pusat.
	// Dipertahankan dari data: net = gross*6302162/17800000 dibulatkan.
	if a.NetMitra == 0 && a.Gross > 0 {
		a.NetMitra = a.Gross * 6302162 / 17800000
	}
	a.Uncollected = a.Gross - a.Collected
	if a.Uncollected < 0 {
		a.Uncollected = 0
	}
	a.KasirDiff = a.Gross - a.KasirGross
}

type Store struct{ Pool *pgxpool.Pool }

func (s *Store) ensure(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS scanner_audits(
		id bigserial PRIMARY KEY, month text NOT NULL, version int NOT NULL,
		note text NOT NULL DEFAULT '', by_user text NOT NULL DEFAULT '',
		data jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
		UNIQUE(month, version))`)
	if err != nil {
		return err
	}
	// File PDF asli tersimpan permanen di database (bytea) + metadata,
	// bukan hanya nama/ukuran: restart/failback tidak menghilangkan file,
	// sinkron database backup-ori membawa file yang sama.
	_, err = s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS scanner_audit_files(
		id bigserial PRIMARY KEY, month text NOT NULL, version int NOT NULL,
		file_name text NOT NULL DEFAULT '', file_size bigint NOT NULL,
		sha256 text NOT NULL, content bytea NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now(),
		UNIQUE(month, sha256), UNIQUE(month, version))`)
	return err
}

func (s *Store) Save(ctx context.Context, a *Audit) error {
	return s.SaveProgress(ctx, a, nil)
}

func (s *Store) SaveProgress(ctx context.Context, a *Audit, fn ProgressFunc) error {
	return s.SavePDFProgress(ctx, a, nil, fn)
}

// SavePDFProgress menyimpan data hasil baca + file PDF asli satu transaksi.
// Impor ulang file yang sama (month+sha256 sama) tidak membuat versi dobel:
// audit versi yang sudah ada dikembalikan dengan Duplicate=true.
func (s *Store) SavePDFProgress(ctx context.Context, a *Audit, pdf []byte, fn ProgressFunc) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if len(pdf) > 0 {
		sum := sha256.Sum256(pdf)
		a.FileHash = hex.EncodeToString(sum[:])
		a.FileSize = int64(len(pdf))
		var existing []byte
		err := s.Pool.QueryRow(ctx, `SELECT a.data FROM scanner_audit_files f
			JOIN scanner_audits a ON a.month=f.month AND a.version=f.version
			WHERE f.month=$1 AND f.sha256=$2`, a.Month, a.FileHash).Scan(&existing)
		if err == nil {
			var old Audit
			if json.Unmarshal(existing, &old) == nil {
				old.Duplicate = true
				old.FileStored = true
				*a = old
				reportProgress(fn, Progress{Stage: "menyimpan", Percent: 95, RowsRead: len(a.Rows),
					Message: "File PDF sama sudah tersimpan di database, tidak didobelkan"})
				return nil
			}
		}
	}
	var v int
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM scanner_audits WHERE month=$1`, a.Month).Scan(&v)
	if err != nil {
		return err
	}
	a.Version = v
	a.At = time.Now()
	// Cocokkan pelanggan aktif + terkumpul dari billing existing bila ada.
	Summarize(a)
	reportProgress(fn, Progress{Stage: "mencocokkan", Percent: 75, RowsRead: len(a.Rows),
		Message: fmt.Sprintf("Mencocokkan %d baris ke pelanggan aktif dan Kasir", len(a.Rows))})
	s.matchActive(ctx, a)
	Summarize(a)
	reportProgress(fn, Progress{Stage: "menyimpan", Percent: 90, RowsRead: len(a.Rows),
		Message: "Menyimpan hasil scanner ke database"})
	if len(pdf) > 0 {
		a.FileStored = true
	}
	b, _ := json.Marshal(a)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO scanner_audits(month,version,note,by_user,data) VALUES($1,$2,$3,$4,$5)`,
		a.Month, a.Version, a.Note, a.By, b); err != nil {
		return err
	}
	if len(pdf) > 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO scanner_audit_files(month,version,file_name,file_size,sha256,content)
			VALUES($1,$2,$3,$4,$5,$6)`, a.Month, a.Version, a.FileName, a.FileSize, a.FileHash, pdf); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) matchActive(ctx context.Context, a *Audit) {
	a.ActiveMatched, a.ActiveTotal = 0, 0
	a.ActiveUnbilled, a.InvoiceNoActive = nil, nil
	ids := map[string]bool{}
	for _, r := range a.Rows {
		ids[r.ID] = true
	}
	// CustID invoice Mitra = runsnet_customers.cust_id (bukan uuid customers).
	rows, err := s.Pool.Query(ctx, `SELECT cust_id, COALESCE(name,'') FROM runsnet_customers WHERE COALESCE(status,'') NOT IN ('Terminate','Cuti')`)
	activeIDs := map[string]bool{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				a.ActiveTotal++
				activeIDs[id] = true
				if ids[id] {
					a.ActiveMatched++
				} else {
					a.ActiveUnbilled = append(a.ActiveUnbilled, name+" · "+id)
				}
			}
		}
	}
	for _, r := range a.Rows {
		if len(activeIDs) > 0 && !activeIDs[r.ID] {
			a.InvoiceNoActive = append(a.InvoiceNoActive, r.Nama+" · "+r.ID)
		}
	}
	// Sistem: semua invoice RunsNet periode bulan ini.
	_ = s.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint, COUNT(*) FROM runsnet_invoices WHERE COALESCE(periode,'') LIKE $1 || '%'`, a.Month).Scan(&a.SystemGross, &a.SystemCount)
	// Terkumpul real bulan ini dari pembayaran billing (tabel runsnet bila ada).
	var collected int64
	_ = s.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM runsnet_payments WHERE pay_date LIKE $1 || '%'`, a.Month).Scan(&collected)
	a.Collected = collected
	// Kasir/RunsNet real: total invoice RunsNet dengan kode yang sama
	// dengan baris scanner; selisih dihitung di Summarize.
	codes := make([]string, 0, len(a.Rows))
	for _, r := range a.Rows {
		codes = append(codes, r.Kode)
	}
	var kasir int64
	_ = s.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM runsnet_invoices WHERE invoice_code = ANY($1)`, codes).Scan(&kasir)
	a.KasirGross = kasir
	s.enrichRows(ctx, a)
}

// enrichRows mengisi status terkumpul/belum per baris dari invoice Kasir
// (runsnet_invoices): cocok kode invoice, cadangan cust_id + periode bulan.
// Terkumpul per baris = amount - remaining_amount; status terkumpul bila
// sisa 0/lunas, sebagian bila sudah ada pembayaran, selain itu belum.
func (s *Store) enrichRows(ctx context.Context, a *Audit) {
	codes := make([]string, 0, len(a.Rows))
	ids := make([]string, 0, len(a.Rows))
	for _, r := range a.Rows {
		codes = append(codes, r.Kode)
		ids = append(ids, r.ID)
	}
	type inv struct {
		amount, remaining float64
		status            string
	}
	byCode := map[string]inv{}
	byCust := map[string]inv{}
	rows, err := s.Pool.Query(ctx, `SELECT invoice_code, cust_id, amount::float8,
		COALESCE(remaining_amount,0)::float8, COALESCE(status,'')
		FROM runsnet_invoices
		WHERE invoice_code = ANY($1) OR (cust_id = ANY($2) AND COALESCE(periode,'') LIKE $3 || '%')`,
		codes, ids, a.Month)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var code, cust string
			var v inv
			if rows.Scan(&code, &cust, &v.amount, &v.remaining, &v.status) == nil {
				byCode[code] = v
				if _, ok := byCust[cust]; !ok {
					byCust[cust] = v
				}
			}
		}
	}
	a.NominalDiffCount, a.NominalDiffTotal = 0, 0
	for i := range a.Rows {
		v, ok := byCode[a.Rows[i].Kode]
		if !ok {
			v, ok = byCust[a.Rows[i].ID]
		}
		paid := int64(0)
		if ok {
			paid = int64(v.amount - v.remaining + 0.5)
			if paid < 0 {
				paid = 0
			}
			if paid > a.Rows[i].Tagihan {
				paid = a.Rows[i].Tagihan
			}
			st := strings.ToLower(v.status)
			if v.remaining <= 0 || st == "paid" || st == "lunas" {
				paid = a.Rows[i].Tagihan
			}
		}
		if ok {
			a.Rows[i].DiSistem = true
			a.Rows[i].KasirTagihan = int64(v.amount + 0.5)
		} else {
			a.Rows[i].DiSistem = false
			a.Rows[i].KasirTagihan = 0
		}
		a.Rows[i].Selisih = a.Rows[i].Tagihan - a.Rows[i].KasirTagihan
		if a.Rows[i].Selisih != 0 {
			a.NominalDiffCount++
			a.NominalDiffTotal += a.Rows[i].Selisih
		}
		a.Rows[i].Terkumpul = paid
		a.Rows[i].Sisa = a.Rows[i].Tagihan - paid
		switch {
		case paid >= a.Rows[i].Tagihan && a.Rows[i].Tagihan > 0:
			a.Rows[i].Status = "terkumpul"
		case paid > 0:
			a.Rows[i].Status = "sebagian"
		default:
			a.Rows[i].Status = "belum"
		}
	}
}

func (s *Store) Latest(ctx context.Context, month string) (*Audit, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	var b []byte
	err := s.Pool.QueryRow(ctx, `SELECT data FROM scanner_audits WHERE month=$1 ORDER BY version DESC LIMIT 1`, month).Scan(&b)
	if err != nil {
		return nil, err
	}
	var a Audit
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	// Perbandingan + status per baris selalu segar dari Kasir/sistem.
	s.matchActive(ctx, &a)
	var collected int64
	if err := s.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM runsnet_payments WHERE pay_date LIKE $1 || '%'`, a.Month).Scan(&collected); err == nil && collected > 0 {
		a.Collected = collected
	}
	Summarize(&a)
	return &a, nil
}

func (s *Store) History(ctx context.Context, month string) ([]Audit, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT data FROM scanner_audits WHERE month=$1 ORDER BY version DESC`, month)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Audit
	for rows.Next() {
		var b []byte
		if rows.Scan(&b) == nil {
			var a Audit
			if json.Unmarshal(b, &a) == nil {
				a.Rows = nil
				out = append(out, a)
			}
		}
	}
	return out, nil
}

func (s *Store) Accumulation(ctx context.Context) ([]MonthTotal, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT ON (month) month, data FROM scanner_audits ORDER BY month, version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MonthTotal
	for rows.Next() {
		var m string
		var b []byte
		if rows.Scan(&m, &b) == nil {
			var a Audit
			if json.Unmarshal(b, &a) == nil {
				out = append(out, MonthTotal{Month: m, Gross: a.Gross, Net: a.NetMitra, Collected: a.Collected, PPN: a.PPN, BHPUSO: a.BHPUSO, KasirGross: a.KasirGross, RowCount: a.RowCount})
			}
		}
	}
	return out, nil
}

// ValidatePDF error terang sebelum parse: kosong / bukan PDF.
func ValidatePDF(pdf []byte) error {
	if len(pdf) == 0 {
		return fmt.Errorf("File kosong, tidak ada isi PDF yang bisa dibaca. Pilih file PDF invoice CS/Admin yang benar.")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(pdf), []byte("%PDF-")) {
		return fmt.Errorf("File ini bukan PDF (awal file tidak dikenali sebagai PDF). Impor PDF invoice CS/Admin, bukan foto/Excel/Word.")
	}
	return nil
}

func ImportPDF(ctx context.Context, s *Store, month, note, by string, pdf []byte) (*Audit, error) {
	return ImportPDFProgress(ctx, s, month, note, by, "", int64(len(pdf)), pdf, nil)
}

// ImportPDFProgress membaca PDF dengan progres nyata per stream + baris,
// mencocokkan Kasir/pelanggan, lalu menyimpan ke scanner_audits.
func ImportPDFProgress(ctx context.Context, s *Store, month, note, by, fileName string, fileSize int64, pdf []byte, fn ProgressFunc) (*Audit, error) {
	return importPDF(ctx, month, note, by, fileName, fileSize, pdf, fn,
		func(ctx context.Context, a *Audit, fn ProgressFunc) error {
			return s.SavePDFProgress(ctx, a, pdf, fn)
		})
}

func importPDF(ctx context.Context, month, note, by, fileName string, fileSize int64, pdf []byte, fn ProgressFunc,
	save func(context.Context, *Audit, ProgressFunc) error) (*Audit, error) {
	if err := ValidatePDF(pdf); err != nil {
		return nil, err
	}
	if fileSize <= 0 {
		fileSize = int64(len(pdf))
	}
	reportProgress(fn, Progress{Stage: "membaca", Percent: 10,
		Message: "File diterima, mulai membaca isi PDF"})
	text, _ := ExtractTextProgress(pdf, fn)
	rows := ParseInvoiceTextProgress(text, fn)
	if len(rows) == 0 {
		letters := 0
		for _, r := range text {
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				letters++
			}
		}
		if letters < 40 {
			return nil, fmt.Errorf("PDF tidak punya teks terbaca (kemungkinan hasil scan gambar/foto), OCR belum tersedia. Minta CS/Admin ekspor PDF langsung dari aplikasi/Excel, bukan scan atau foto.")
		}
		return nil, fmt.Errorf("Teks PDF terbaca (%d karakter) tetapi tidak ada baris invoice yang dikenali. Pastikan formatnya invoice Mitra CS/Admin: kolom No, Kode Invoice, ID Pelanggan 10-12 digit, Nama, Tagihan, DPP, PPN, BHP/USO.", letters)
	}
	reportProgress(fn, Progress{Stage: "membaca", Percent: 70, RowsRead: len(rows),
		Message: fmt.Sprintf("Selesai membaca: %d baris invoice terbaca", len(rows))})
	a := &Audit{Month: month, Note: note, By: by, Rows: rows, FileName: fileName, FileSize: fileSize}
	if err := save(ctx, a, fn); err != nil {
		return nil, fmt.Errorf("Hasil terbaca %d baris tetapi gagal disimpan ke database: %w", len(rows), err)
	}
	reportProgress(fn, Progress{Stage: "selesai", Percent: 100, RowsRead: len(rows),
		Message: fmt.Sprintf("Selesai: %d baris tersimpan ke database sebagai versi v%d", len(rows), a.Version)})
	return a, nil
}
