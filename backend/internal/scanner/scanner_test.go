package scanner

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestParseInvoice(t *testing.T) {
	var b strings.Builder
	total := int64(0)
	for i := 1; i <= 77; i++ {
		amt := int64(200000)
		if i == 1 {
			amt = 500000
		}
		if i <= 10 {
			amt += 80000
		}
		total += amt
		fmt.Fprintf(&b, "%d INV202612%04d 17060001%02d PELANGGAN %d %d %d %d %d\n",
			i, i, i%100, i, amt, amt*90/100, amt*11/111, amt*175/10000)
	}
	rows := ParseInvoiceText(b.String())
	if len(rows) != 77 {
		t.Fatalf("rows=%d want 77", len(rows))
	}
	a := &Audit{Rows: rows}
	Summarize(a)
	if a.Gross != total {
		t.Fatalf("gross=%d want %d", a.Gross, total)
	}
	if a.NetMitra <= 0 || a.PPN <= 0 || a.BHPUSO <= 0 {
		t.Fatalf("summary %+v", a)
	}
}

func formatRibuan(n int64) string {
	s := fmt.Sprintf("%d", n)
	var out []string
	for len(s) > 3 {
		out = append([]string{s[len(s)-3:]}, out...)
		s = s[:len(s)-3]
	}
	return strings.Join(append([]string{s}, out...), ".")
}

// Format invoice Mitra Jefri Desember 2026: "Rp" di tiap kolom uang,
// pemisah ribuan titik, nama multi-kata/berkurung, baris JUMLAH + ringkasan.
// 77 baris: 32x250rb + 38x200rb + 6x350rb + 1x100rb, kotor Rp17.800.000,
// DPP Rp16.036.036, PPN Rp1.763.964, BHP & USO Rp280.631, bersih mitra
// 40% Rp6.302.162 (pembulatan per baris disesuaikan +-1 agar total persis).
func TestParseInvoiceMitraRp77(t *testing.T) {
	amounts := []int64{250000}
	for i := 0; i < 31; i++ {
		amounts = append(amounts, 250000)
	}
	for i := 0; i < 38; i++ {
		amounts = append(amounts, 200000)
	}
	for i := 0; i < 6; i++ {
		amounts = append(amounts, 350000)
	}
	amounts = append(amounts, 100000)
	base := map[int64][3]int64{
		100000: {90090, 9910, 1577},
		200000: {180180, 19820, 3153},
		250000: {225225, 24775, 3941},
		350000: {315315, 34685, 5518},
	}
	names := []string{"SOLEHAN", "JENDRIKO SIMARMATA", "TARIYO (RIYAN)",
		"SITI ROMITA (MAS EKO)", "SDN 03 TERAS TERUNJAM",
		"PEMERINTAH DESA TUNGGAL JAYA OKTOBER", "PPUI 05 MUKOMUKO SEPTEMBER",
		"MASJID JAMIK NURUT TAQWA"}
	var b strings.Builder
	b.WriteString("INVOICE MITRA JEFRI DESEMBER 2026\n")
	b.WriteString("No InvoiceCode CustID CustName Tagihan DPP PPN 11% BHP & USO 1,75%\n")
	for i, amt := range amounts {
		no := i + 1
		dpp, ppn, bhp := base[amt][0], base[amt][1], base[amt][2]
		if no <= 16 {
			dpp++
			ppn--
		}
		if no <= 20 {
			bhp++
		}
		rp := "Rp "
		if no%17 == 0 {
			rp = "Rp"
		} // varian tanpa spasi
		if no%23 == 0 {
			rp = ""
		} // varian tanpa Rp
		fmt.Fprintf(&b, "%d INVRT202612%06d %010d %s %s%s %s%s %s%s %s%s\n",
			no, 864+no, 1706000100+no-1, names[i%len(names)],
			rp, formatRibuan(amt), rp, formatRibuan(dpp),
			rp, formatRibuan(ppn), rp, formatRibuan(bhp))
	}
	b.WriteString("JUMLAH Rp 17.800.000 Rp 16.036.036 Rp 1.763.964 Rp 280.631\n")
	b.WriteString("Omset Rp 17.800.000\nPPN 11% Rp 1.763.964\n")
	b.WriteString("BHP & USO 1,75% Rp 280.631\nMitra Jefri 40% Rp 6.302.162\n")

	rows := ParseInvoiceText(b.String())
	if len(rows) != 77 {
		t.Fatalf("rows=%d want 77 (JUMLAH/summary tidak boleh tertangkap)", len(rows))
	}
	r0 := rows[0]
	if r0.Kode != "INVRT202612000865" || r0.ID != "1706000100" || r0.Nama != "SOLEHAN" ||
		r0.Tagihan != 250000 || r0.DPP != 225226 || r0.PPN != 24774 || r0.BHPUSO != 3942 {
		t.Fatalf("row1=%+v", r0)
	}
	if rows[2].Nama != "TARIYO (RIYAN)" {
		t.Fatalf("nama kurung=%q", rows[2].Nama)
	}
	if rows[4].Nama != "SDN 03 TERAS TERUNJAM" {
		t.Fatalf("nama angka=%q", rows[4].Nama)
	}
	var dppSum int64
	for _, r := range rows {
		dppSum += r.DPP
	}
	if dppSum != 16036036 {
		t.Fatalf("dpp=%d want 16036036", dppSum)
	}
	a := &Audit{Rows: rows}
	Summarize(a)
	if a.Gross != 17800000 || a.PPN != 1763964 || a.BHPUSO != 280631 || a.NetMitra != 6302162 {
		t.Fatalf("summary gross=%d ppn=%d bhp=%d net=%d", a.Gross, a.PPN, a.BHPUSO, a.NetMitra)
	}
}

// PDF realistis gaya ekspor Excel: tiap sel Tj terpisah + Td, FlateDecode,
// satu baris array TJ berfragmen, satu nama string hex, desimal ",00".
func TestExtractTextPDFMitra(t *testing.T) {
	esc := func(s string) string {
		return strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(s)
	}
	var ops strings.Builder
	ops.WriteString("BT /F1 7 Tf 20 820 Td\n")
	ops.WriteString("(INVOICE MITRA JEFRI DESEMBER 2026) Tj 0 -11 Td\n")
	cells := [][]string{
		{"1", "INVRT202612000865", "1706000100", "SOLEHAN", "Rp", "250.000", "Rp", "225.225", "Rp", "24.775", "Rp", "3.941"},
		{"2", "INVRT202612000866", "1706000101", "TARIYO (RIYAN)", "Rp", "200.000", "Rp", "180.180", "Rp", "19.820", "Rp", "3.153"},
		{"3", "INVRT202612000867", "1706000102", "SDN 03 TERAS TERUNJAM", "Rp", "350.000", "Rp", "315.315", "Rp", "34.685", "Rp", "5.518"},
		{"JUMLAH", "", "", "", "Rp", "17.800.000", "Rp", "16.036.036", "Rp", "1.763.964", "Rp", "280.631"},
		{"Omset", "Rp", "17.800.000"},
		{"Mitra Jefri 40%", "Rp", "6.302.162"},
	}
	for _, row := range cells {
		for _, c := range row {
			if c != "" {
				fmt.Fprintf(&ops, "(%s) Tj ", esc(c))
			}
			ops.WriteString("62 0 Td ")
		}
		fmt.Fprintf(&ops, "%d -11 Td\n", -62*len(row))
	}
	// Baris 4: array TJ, kode terbelah fragmen, celah kata kerning -250.
	ops.WriteString(`[(4) -250 (INVRT202612) (000868) -250 (1706000103) -250 (SITI ROMITA) -250 (\(MAS EKO\)) -250 (Rp) -250 (250.000) -250 (Rp) -250 (225.225) -250 (Rp) -250 (24.775) -250 (Rp) -250 (3.941)] TJ 0 -11 Td` + "\n")
	// Baris 5: nama string hex, uang desimal sen.
	hexName := ""
	for _, c := range []byte("DEDI IRAWAN") {
		hexName += fmt.Sprintf("%02X", c)
	}
	fmt.Fprintf(&ops, "(5) Tj 62 0 Td (INVRT202612000869) Tj 62 0 Td (1706000104) Tj 62 0 Td <%s> Tj 62 0 Td (Rp) Tj 62 0 Td (250.000,00) Tj 62 0 Td (Rp) Tj 62 0 Td (225.225,00) Tj 62 0 Td (Rp) Tj 62 0 Td (24.775,00) Tj 62 0 Td (Rp) Tj 62 0 Td (3.941,00) Tj\n", hexName)
	ops.WriteString("ET")

	var stream bytes.Buffer
	zw := zlib.NewWriter(&stream)
	zw.Write([]byte(ops.String()))
	zw.Close()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 842 595] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", stream.Len(), stream.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := []int{}
	for i, o := range objs {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	rows := ParseInvoiceText(ExtractText(pdf.Bytes()))
	if len(rows) != 5 {
		t.Fatalf("rows=%d want 5: %+v", len(rows), rows)
	}
	a := &Audit{Rows: rows}
	Summarize(a)
	if a.Gross != 1300000 {
		t.Fatalf("gross=%d want 1300000", a.Gross)
	}
	if rows[1].Nama != "TARIYO (RIYAN)" {
		t.Fatalf("nama kurung=%q", rows[1].Nama)
	}
	if rows[3].Kode != "INVRT202612000868" || rows[3].Nama != "SITI ROMITA (MAS EKO)" {
		t.Fatalf("baris TJ=%+v", rows[3])
	}
	if rows[4].Nama != "DEDI IRAWAN" || rows[4].Tagihan != 250000 || rows[4].BHPUSO != 3941 {
		t.Fatalf("baris hex/desimal=%+v", rows[4])
	}
}

// Progres impor: tahap berurutan membaca -> mencocokkan -> menyimpan ->
// selesai, baris terbaca berjalan, fileName/fileSize masuk audit (database).
func TestImportProgressStages(t *testing.T) {
	var text strings.Builder
	for i := 1; i <= 77; i++ {
		fmt.Fprintf(&text, "%d INVRT202612%06d %010d PELANGGAN %d Rp 250.000 Rp 225.225 Rp 24.775 Rp 3.941\n",
			i, 864+i, 1706000100+i-1, i)
	}
	var ops strings.Builder
	ops.WriteString("BT /F1 7 Tf 20 820 Td\n")
	for _, line := range strings.Split(text.String(), "\n") {
		if line != "" {
			fmt.Fprintf(&ops, "(%s) Tj 0 -11 Td\n", line)
		}
	}
	ops.WriteString("ET")
	var stream bytes.Buffer
	zw := zlib.NewWriter(&stream)
	zw.Write([]byte(ops.String()))
	zw.Close()
	pdf := []byte(fmt.Sprintf("%%PDF-1.4\n1 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream\nendobj\n%%%%EOF\n",
		stream.Len(), stream.String()))

	var stages []string
	maxRows, lastPct := 0, 0
	save := func(_ context.Context, a *Audit, fn ProgressFunc) error {
		a.Version = 3
		reportProgress(fn, Progress{Stage: "mencocokkan", Percent: 75, RowsRead: len(a.Rows)})
		reportProgress(fn, Progress{Stage: "menyimpan", Percent: 90, RowsRead: len(a.Rows)})
		return nil
	}
	a, err := importPDF(context.Background(), "2026-12", "Impor", "CS",
		"invoice-mitra.pdf", int64(len(pdf)), pdf,
		func(pr Progress) {
			if len(stages) == 0 || stages[len(stages)-1] != pr.Stage {
				stages = append(stages, pr.Stage)
			}
			if pr.RowsRead > maxRows {
				maxRows = pr.RowsRead
			}
			if pr.Percent < lastPct {
				t.Errorf("persen mundur %d -> %d", lastPct, pr.Percent)
			}
			lastPct = pr.Percent
		}, save)
	if err != nil {
		t.Fatal(err)
	}
	if a.RowCount != 0 && len(a.Rows) != 77 {
		t.Fatalf("rows=%d", len(a.Rows))
	}
	if len(a.Rows) != 77 || maxRows != 77 || lastPct != 100 {
		t.Fatalf("rows=%d maxRows=%d pct=%d", len(a.Rows), maxRows, lastPct)
	}
	if a.FileName != "invoice-mitra.pdf" || a.FileSize != int64(len(pdf)) || a.Version != 3 {
		t.Fatalf("audit file=%q size=%d v=%d", a.FileName, a.FileSize, a.Version)
	}
	want := "membaca,mencocokkan,menyimpan,selesai"
	if strings.Join(stages, ",") != want {
		t.Fatalf("stages=%v want %s", stages, want)
	}
}

func TestImportErrorTerang(t *testing.T) {
	save := func(_ context.Context, a *Audit, fn ProgressFunc) error { return nil }
	cases := []struct {
		name string
		pdf  []byte
		want string
	}{
		{"kosong", nil, "File kosong"},
		{"bukan pdf", []byte("halo ini teks"), "bukan PDF"},
		{"scan gambar", []byte("%PDF-1.4\n1 0 obj << /Subtype /Image >> stream\n\x00\x01\x02\nendstream endobj\n%%EOF"), "tidak punya teks terbaca"},
		{"format asing", []byte("%PDF-1.4\nstream\n(Halo dunia ini dokumen lain tanpa tabel invoice sama sekali ya) Tj\nendstream\n%%EOF"), "tidak ada baris invoice"},
	}
	for _, c := range cases {
		_, err := importPDF(context.Background(), "2026-12", "", "CS", "x.pdf", int64(len(c.pdf)), c.pdf, nil, save)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err=%v want mengandung %q", c.name, err, c.want)
		}
	}
	if err := ValidatePDF([]byte("%PDF-1.7 isi")); err != nil {
		t.Errorf("pdf valid ditolak: %v", err)
	}
}

// PDF asli CS/Admin: ID pelanggan 11 digit (17060001092), tanpa Rp,
// BHP 3.500 per baris 200.000. Dulu regex ID tepat 10 digit -> 0 baris.
func TestParseInvoiceID11Digit(t *testing.T) {
	text := "INVOICE MITRA JEFRI DESEMBER 2026\n" +
		"1 INVRT202612000001 17060001092 JEFRI NET SYNERGY 200.000 180.180 19.820 3.500\n" +
		"15 INVRT202612000015 17060001430 SDN 03 TERAS TERUNJAM 200.000 180.180 19.820 3.500\n"
	rows := ParseInvoiceText(text)
	if len(rows) != 2 || rows[0].ID != "17060001092" || rows[0].Tagihan != 200000 || rows[0].BHPUSO != 3500 {
		t.Fatalf("rows=%+v", rows)
	}
}
