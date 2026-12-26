package store

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Struk WA Batch 26: caption persis receipt-text.ts,
// wa_receipts upsert persis receiptMessageForWa, QR
// verifikasi HMAC persis invoice-verify.ts. Gambar PNG
// render Go stdlib (image/png) 900x1120 layout/warna/
// isi setara invoice-image.tsx varian lunas + QR ECC M
// encoder sendiri (qr_batch26.go). Deviasi visual Q4
// tercatat jujur: font bitmap 5x7 diskalakan (bukan
// Geist), logo repo diganti teks brand, cap/watermark
// LUNAS tidak miring, byte PNG beda next/og. Gagal
// render = caption saja + skip adminNotice persis
// legacy; upsert wa_receipts/caption gagal = error
// naik (500 sesudah verified persis legacy Q5).

var monthsID26 = []string{"Januari", "Februari", "Maret",
	"April", "Mei", "Juni", "Juli", "Agustus",
	"September", "Oktober", "November", "Desember"}

var isoDateRe26 = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

func dayStr26(v *string) (string, bool) {
	if v == nil || !isoDateRe26.MatchString(*v) {
		return "", false
	}
	return (*v)[:10], true
}

// dateLabel26 persis dateLabel lib/bot/invoice.
func dateLabel26(v *string) string {
	d, ok := dayStr26(v)
	if !ok {
		if v == nil {
			return "-"
		}
		return *v
	}
	day, _ := strconv.Atoi(d[8:10])
	month, _ := strconv.Atoi(d[5:7])
	if month < 1 || month > 12 {
		// JS MONTHS[12] undefined tercetak apa adanya.
		return fmt.Sprintf("%d undefined %s", day, d[0:4])
	}
	return fmt.Sprintf("%d %s %s", day, monthsID26[month-1],
		d[0:4])
}

func monthLabel26(v *string) string {
	d, ok := dayStr26(v)
	if !ok {
		if v == nil {
			return "-"
		}
		return *v
	}
	month, _ := strconv.Atoi(d[5:7])
	if month < 1 || month > 12 {
		return "undefined " + d[0:4]
	}
	return monthsID26[month-1] + " " + d[0:4]
}

// wibDateStr26 persis wibDate: tanggal WIB ISO.
func wibDateStr26(t time.Time) string {
	return t.Add(7 * time.Hour).UTC().Format("2006-01-02")
}

// wibDateTime26 persis wibDateTime receipt-text:
// "03 Desember 2026 pukul 18.42 WIB".
func wibDateTime26(t time.Time) string {
	wib := t.Add(7 * time.Hour).UTC()
	return fmt.Sprintf("%02d %s %d pukul %02d.%02d WIB",
		wib.Day(), monthsID26[int(wib.Month())-1],
		wib.Year(), wib.Hour(), wib.Minute())
}

// rupiahKasir26 persis rupiahKasir: Rp + spasi + floor.
func rupiahKasir26(n int64) string {
	return "Rp " + groupID26(n)
}

type receiptInput26 struct {
	kind        string
	code        string
	custName    string
	custID      string
	packageName *string
	amount      int64
	paidAt      time.Time
	method      string
	cashier     string
}

// receiptCaption26 persis receiptCaption transfer.
func receiptCaption26(r receiptInput26, packageName *string,
	brand string) string {
	compName := brand
	if compName == "" {
		compName = "PT Net Synergy Inovate"
	}
	pkg := "Internet"
	if packageName != nil && *packageName != "" {
		pkg = *packageName
	}
	return "✅ *PEMBAYARAN OTOMATIS DIVERIFIKASI*\n" +
		"*" + strings.ToUpper(compName) + "*\n" +
		"-----------------------------------\n\n" +
		"Halo Bapak/Ibu *" + r.custName + "*,\n" +
		"Terima kasih atas pembayaran Anda! 🙏\n\n" +
		"Bukti transfer pembayaran internet Anda telah " +
		"kami terima dan *otomatis diverifikasi LUNAS* " +
		"oleh sistem kami:\n\n" +
		"📋 *RINCIAN PEMBAYARAN:*\n" +
		"• *No. Invoice:* `" + r.code + "`\n" +
		"• *Waktu Verifikasi:* " + wibDateTime26(r.paidAt) + "\n" +
		"• *Paket Layanan:* *" + pkg + "*\n" +
		"• *Total Tagihan:* *" + rupiahKasir26(r.amount) + "*\n" +
		"• *Metode:* Transfer WhatsApp (Verifikasi Otomatis)\n" +
		"• *Status Transaksi:* ✅ *LUNAS*\n" +
		"• *Status Layanan:* 🟢 *AKTIF NORMAL*\n\n" +
		"-----------------------------------\n" +
		"Layanan internet Anda tetap aktif dan tidak akan " +
		"mengalami isolir. Terima kasih telah mempercayai " +
		"layanan *" + compName + "*! 🙏"
}

// botBrand26 persis botBrand: bot_settings brand ??
// env BOT_BRAND (trim).
func (s *Batch26Store) botBrand26(ctx context.Context) (string, error) {
	var brand string
	err := s.base.base.pool.QueryRow(ctx,
		`SELECT value FROM bot_settings WHERE key='brand'`).
		Scan(&brand)
	if errors.Is(err, pgx.ErrNoRows) {
		return strings.TrimSpace(s.env26("BOT_BRAND")), nil
	}
	if err != nil {
		return "", err
	}
	return brand, nil
}

// invoiceToken26 persis invoiceToken: kode + "." +
// HMAC-SHA256 base64url 16 char pertama.
func invoiceToken26(code, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("invoice-verify:" + code))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if len(sig) > 16 {
		sig = sig[:16]
	}
	return code + "." + sig
}

func (s *Batch26Store) invoiceVerifyURL26(code string) string {
	base := s.envBot26("INVOICE_PUBLIC_URL")
	if base == "" {
		base = s.envBot26("BETTER_AUTH_URL")
	}
	base = trailingSlash26.ReplaceAllString(base, "")
	return base + "/verifikasi/" + invoiceToken26(code,
		s.envBot26("BETTER_AUTH_SECRET"))
}

type receiptInvoice26 struct {
	invoiceCode    string
	custID         string
	custName       string
	periode        *string
	periodEnd      *string
	activeDate     *string
	dueDate        *string
	amount         int64
	remaining      int64
	serviceProfile *string
	payDate        *string
	payMethod      *string
}

// loadReceiptInvoice26 persis loadInvoices satu kode
// (tanpa phones): join runsnet_customers cust_id
// persis, pembayaran terbaru, billingCycle.
func (s *Batch26Store) loadReceiptInvoice26(
	ctx context.Context,
	code string) (*receiptInvoice26, error) {
	var inv receiptInvoice26
	var amountF, remainingF float64
	var periode, dueDate, serviceProfile, activeDate *string
	err := s.base.base.pool.QueryRow(ctx, `SELECT
		i.invoice_code, i.cust_id, i.cust_name, i.periode,
		i.due_date, i.amount::float8,
		i.remaining_amount::float8, c.service_profile,
		c.active_date
		FROM runsnet_invoices i
		LEFT JOIN runsnet_customers c ON c.cust_id=i.cust_id
		WHERE i.invoice_code=$1`, code).Scan(
		&inv.invoiceCode, &inv.custID, &inv.custName,
		&periode, &dueDate, &amountF, &remainingF,
		&serviceProfile, &activeDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	inv.amount = int64(amountF)
	inv.remaining = int64(remainingF)
	inv.serviceProfile = serviceProfile
	inv.activeDate = activeDate
	inv.periode = periode
	inv.dueDate = dueDate
	if due, start, ok := billingCycle24(activeDate,
		periode); ok {
		inv.periode = &start
		inv.dueDate = &due
		if dueTime, perr := time.Parse("2006-01-02",
			due); perr == nil {
			end := dueTime.AddDate(0, 0, -1).
				Format("2006-01-02")
			inv.periodEnd = &end
		}
	}
	var payDate, payMethod *string
	err = s.base.base.pool.QueryRow(ctx, `SELECT
		pay_date, method FROM runsnet_payments
		WHERE invoice_code=$1
		ORDER BY pay_date DESC LIMIT 1`, code).Scan(
		&payDate, &payMethod)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	_ = payDate
	_ = payMethod
	return &inv, nil
}

// runsnetInvoiceForReceipt26 persis legacy: tertua
// belum lunas per periode, selain itu terbaru.
func (s *Batch26Store) runsnetInvoiceForReceipt26(
	ctx context.Context,
	custID string) (*receiptInvoice26, error) {
	pool := s.base.base.pool
	var code string
	err := pool.QueryRow(ctx, `SELECT invoice_code FROM
		runsnet_invoices WHERE lower(cust_id)=lower($1)
		AND status<>'paid' ORDER BY periode ASC LIMIT 1`,
		custID).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		err = pool.QueryRow(ctx, `SELECT invoice_code FROM
			runsnet_invoices WHERE lower(cust_id)=lower($1)
			ORDER BY periode DESC LIMIT 1`,
			custID).Scan(&code)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.loadReceiptInvoice26(ctx, code)
}

type receiptMessage26 struct {
	caption string
	code    string
	base64  string
	skip    string
}

// receiptMessage26 persis receiptMessageForWa.
func (s *Batch26Store) receiptMessage26(ctx context.Context,
	r receiptInput26, phone,
	userID string) (receiptMessage26, error) {
	var rn *receiptInvoice26
	if r.custID != "" {
		var err error
		rn, err = s.runsnetInvoiceForReceipt26(ctx, r.custID)
		if err != nil {
			return receiptMessage26{}, err
		}
	}
	packageName := r.packageName
	if rn != nil && rn.serviceProfile != nil &&
		*rn.serviceProfile != "" {
		packageName = rn.serviceProfile
	}
	if packageName != nil && *packageName == "" {
		packageName = nil
	}
	brand, err := s.botBrand26(ctx)
	if err != nil {
		return receiptMessage26{}, err
	}
	caption := receiptCaption26(r, packageName, brand)
	var custIDPtr, methodPtr, cashierPtr *string
	if r.custID != "" {
		custIDPtr = &r.custID
	}
	if r.method != "" {
		methodPtr = &r.method
	}
	if r.cashier != "" {
		cashierPtr = &r.cashier
	}
	var periode, periodEnd, dueDate *string
	if rn != nil {
		periode, periodEnd, dueDate = rn.periode,
			rn.periodEnd, rn.dueDate
	}
	var savedID string
	err = s.base.base.pool.QueryRow(ctx, `INSERT INTO
		wa_receipts (code, kind, phone, cust_id,
		cust_name, package_name, amount, paid_at, method,
		cashier, periode, period_end, due_date, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,
		$13,$14)
		ON CONFLICT (code) DO UPDATE SET
		kind=EXCLUDED.kind, phone=EXCLUDED.phone,
		cust_id=EXCLUDED.cust_id,
		cust_name=EXCLUDED.cust_name,
		package_name=EXCLUDED.package_name,
		amount=EXCLUDED.amount, paid_at=EXCLUDED.paid_at,
		method=EXCLUDED.method,
		cashier=EXCLUDED.cashier,
		periode=EXCLUDED.periode,
		period_end=EXCLUDED.period_end,
		due_date=EXCLUDED.due_date,
		created_by=EXCLUDED.created_by
		RETURNING id::text`,
		r.code, r.kind, phone, custIDPtr, r.custName,
		packageName, r.amount, r.paidAt, methodPtr,
		cashierPtr, periode, periodEnd, dueDate,
		userID).Scan(&savedID)
	if err != nil {
		return receiptMessage26{}, err
	}
	// Render di dalam try legacy: branding ulang +
	// gambar gagal = skip, caption tetap.
	pngBytes, rerr := func() ([]byte, error) {
		brand2, err := s.botBrand26(ctx)
		if err != nil {
			return nil, err
		}
		methods, err := s.ListPaymentMethods26(ctx)
		if err != nil {
			return nil, err
		}
		custID := r.custID
		if custID == "" {
			custID = "-"
		}
		payDate := wibDateStr26(r.paidAt)
		inv := receiptInvoice26{
			invoiceCode: r.code, custID: custID,
			custName: r.custName, amount: r.amount,
			remaining: 0, serviceProfile: packageName,
			payDate: &payDate, payMethod: methodPtr,
		}
		if rn != nil {
			inv.periode = rn.periode
			inv.periodEnd = rn.periodEnd
			inv.activeDate = rn.activeDate
			inv.dueDate = rn.dueDate
		}
		in := receiptRenderInput26{
			inv: inv, brand: brand2, methods: methods,
			verifyURL: s.invoiceVerifyURL26("kr-" + savedID),
		}
		if s.ReceiptRender != nil {
			return s.ReceiptRender(in)
		}
		return renderReceiptPNG26(in)
	}()
	if rerr != nil {
		s.logger26().Error("gambar struk gagal dibuat",
			"errorClass", fmt.Sprintf("%T", rerr))
		return receiptMessage26{caption: caption,
			skip: "gambar gagal dibuat: " + rerr.Error()}, nil
	}
	return receiptMessage26{caption: caption, code: r.code,
		base64: base64.StdEncoding.EncodeToString(pngBytes)}, nil
}

type receiptRenderInput26 struct {
	inv       receiptInvoice26
	brand     string
	methods   []PaymentMethod26
	verifyURL string
}

// --- render PNG stdlib ---

var (
	colNavy26   = color.RGBA{0x0d, 0x1b, 0x4c, 0xff}
	colBlue26   = color.RGBA{0x25, 0x63, 0xeb, 0xff}
	colOrange26 = color.RGBA{0xf5, 0x9e, 0x0b, 0xff}
	colInk26    = color.RGBA{0x0f, 0x17, 0x2a, 0xff}
	colMuted26  = color.RGBA{0x64, 0x74, 0x8b, 0xff}
	colLine26   = color.RGBA{0xe2, 0xe8, 0xf0, 0xff}
	colGreen26  = color.RGBA{0x15, 0x80, 0x3d, 0xff}
	colTint26   = color.RGBA{0xec, 0xfd, 0xf3, 0xff}
	colTotal26  = color.RGBA{0xd1, 0xfa, 0xe5, 0xff}
	colWhite26  = color.RGBA{0xff, 0xff, 0xff, 0xff}
	colHeadBg26 = color.RGBA{0xf1, 0xf5, 0xf9, 0xff}
)

type canvas26 struct{ img *image.RGBA }

func (c *canvas26) fillRect(x, y, w, h int, col color.RGBA) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			if image.Pt(xx, yy).In(c.img.Bounds()) {
				c.img.SetRGBA(xx, yy, col)
			}
		}
	}
}

func (c *canvas26) fillRounded(x, y, w, h, radius int,
	col color.RGBA) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			dx := 0
			if xx < x+radius {
				dx = x + radius - xx
			} else if xx >= x+w-radius {
				dx = xx - (x + w - radius - 1)
			}
			dy := 0
			if yy < y+radius {
				dy = y + radius - yy
			} else if yy >= y+h-radius {
				dy = yy - (y + h - radius - 1)
			}
			if dx*dx+dy*dy <= radius*radius &&
				image.Pt(xx, yy).In(c.img.Bounds()) {
				c.img.SetRGBA(xx, yy, col)
			}
		}
	}
}

func (c *canvas26) strokeRounded(x, y, w, h, radius,
	thickness int, col color.RGBA) {
	c.fillRounded(x, y, w, h, radius, col)
	inner := colWhite26
	c.fillRounded(x+thickness, y+thickness,
		w-2*thickness, h-2*thickness,
		maxInt26(radius-thickness, 0), inner)
}

// textWidth26 lebar teks bitmap: sel 0,62em per rune.
func textWidth26(text string, size float64,
	letterSpacing float64) float64 {
	n := float64(len([]rune(text)))
	if n == 0 {
		return 0
	}
	return n*size*0.62 + (n-1)*letterSpacing
}

func truncateText26(text string, size, maxWidth float64) string {
	if textWidth26(text, size, 0) <= maxWidth {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 &&
		textWidth26(string(runes)+"…", size, 0) > maxWidth {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}

// drawText26 menggambar teks bitmap 5x7 diskalakan
// nearest-neighbor; bold = geser 1px.
func (c *canvas26) drawText(x, y int, text string,
	size float64, col color.RGBA, bold bool,
	letterSpacing float64) {
	cellW := size * 0.62
	cursor := float64(x)
	for _, r := range text {
		glyph := glyph26(r)
		for row := 0; row < 7; row++ {
			for colIdx := 0; colIdx < 5; colIdx++ {
				if glyph[row][colIdx] != '#' {
					continue
				}
				px := int(cursor + float64(colIdx)*
					cellW/6)
				py := y + int(float64(row)*size/7)
				pw := int(math.Ceil(cellW / 6))
				ph := int(math.Ceil(size / 7))
				c.fillRect(px, py, pw, ph, col)
				if bold {
					c.fillRect(px+1, py, pw, ph, col)
				}
			}
		}
		cursor += cellW + letterSpacing
	}
}

func (c *canvas26) drawTextRight(rightX, y int, text string,
	size float64, col color.RGBA, bold bool,
	letterSpacing float64) {
	w := textWidth26(text, size, letterSpacing)
	c.drawText(rightX-int(w), y, text, size, col, bold,
		letterSpacing)
}

func (c *canvas26) drawLabel(x, y int, text string) {
	c.drawText(x, y, text, 15, colMuted26, true, 1.5)
}

func (c *canvas26) drawPair(x, y, width int, label,
	value string, strong bool) {
	c.drawText(x, y, label, 18, colMuted26, false, 0)
	value = truncateText26(value, 18,
		float64(width)-textWidth26(label, 18, 0)-16)
	c.drawTextRight(x+width, y, value, 18, colInk26,
		strong, 0)
}

// renderReceiptPNG26 layout varian lunas
// invoice-image.tsx 900x1120.
func renderReceiptPNG26(in receiptRenderInput26) ([]byte, error) {
	inv := in.inv
	company := in.brand
	if company == "" {
		company = "Net Synergy Inovate"
	}
	qr, err := encodeQR26(in.verifyURL)
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, 900, 1120))
	c := &canvas26{img}
	c.fillRect(0, 0, 900, 1120, colTint26)
	// Watermark di bawah konten, tidak miring (deviasi
	// Q4; legacy opacity 0,14 di atas semua).
	wmW := textWidth26("LUNAS", 210, 12)
	c.drawText((900-int(wmW))/2, 500, "LUNAS", 210,
		blend26(colTint26, colGreen26, 0.14), true, 12)
	// Bar atas gradasi navy->blue 55%->orange persis legacy.
	for x := 0; x < 900; x++ {
		t := float64(x) / 900
		var col color.RGBA
		if t < 0.55 {
			col = blend26(colNavy26, colBlue26, t/0.55)
		} else {
			col = blend26(colBlue26, colOrange26,
				(t-0.55)/0.45)
		}
		c.fillRect(x, 0, 1, 10, col)
	}
	// Kepala: teks brand pengganti logo (deviasi Q4).
	brandLines := wrapText26(company, 30, 300, 2)
	for i, line := range brandLines {
		c.drawText(48, 52+i*36, line, 30, colNavy26, true, 0)
	}
	c.drawText(48, 52+len(brandLines)*36+6,
		"Internet Fiber", 17, colMuted26, false, 0)
	c.drawTextRight(852, 44, "BUKTI LUNAS", 46,
		colNavy26, true, 3)
	c.drawTextRight(852, 102, "No. "+inv.invoiceCode, 19,
		colMuted26, false, 0)
	pillW := int(textWidth26("LUNAS", 17, 1)) + 36
	c.fillRounded(852-pillW, 132, pillW, 34, 17, colGreen26)
	c.drawText(852-pillW+18, 140, "LUNAS", 17,
		colWhite26, true, 1)
	c.fillRect(48, 186, 804, 1, colLine26)
	// Penerima + rincian.
	c.drawLabel(48, 210, "DITAGIHKAN KEPADA")
	nameLines := wrapText26(inv.custName, 26, 412, 2)
	for i, line := range nameLines {
		c.drawText(48, 234+i*31, line, 26, colInk26, true, 0)
	}
	detailY := 234 + len(nameLines)*31 + 4
	c.drawText(48, detailY,
		truncateText26("ID Pelanggan: "+inv.custID, 19, 412),
		19, colMuted26, false, 0)
	if inv.serviceProfile != nil &&
		*inv.serviceProfile != "" {
		c.drawText(48, detailY+26,
			truncateText26("Paket: "+*inv.serviceProfile,
				19, 412), 19, colMuted26, false, 0)
	}
	c.drawLabel(492, 210, "RINCIAN TAGIHAN")
	pairY := 234
	if inv.activeDate != nil && *inv.activeDate != "" {
		c.drawPair(492, pairY, 360, "Aktif sejak",
			dateLabel26(inv.activeDate), false)
		pairY += 30
	}
	if inv.dueDate != nil && *inv.dueDate != "" {
		c.drawPair(492, pairY, 360, "Jatuh tempo",
			dateLabel26(inv.dueDate), true)
		pairY += 30
	}
	c.drawPair(492, pairY, 360, "Tanggal bayar",
		dateLabel26(inv.payDate), true)
	pairY += 30
	method := "-"
	if inv.payMethod != nil && *inv.payMethod != "" {
		method = *inv.payMethod
	}
	c.drawPair(492, pairY, 360, "Metode bayar", method, true)
	// Tabel item.
	tableY := 356
	c.fillRounded(48, tableY, 804, 118, 14, colWhite26)
	c.fillRounded(48, tableY, 804, 44, 14, colNavy26)
	c.fillRect(48, tableY+30, 804, 14, colNavy26)
	c.drawText(66, tableY+13, "DESKRIPSI", 16,
		colWhite26, true, 1)
	c.drawText(472, tableY+13, "PERIODE LAYANAN", 16,
		colWhite26, true, 1)
	c.drawTextRight(834, tableY+13, "JUMLAH", 16,
		colWhite26, true, 1)
	c.drawText(66, tableY+58, "Layanan Internet Fiber", 20,
		colInk26, true, 0)
	sub := "Langganan bulanan"
	if inv.serviceProfile != nil &&
		*inv.serviceProfile != "" {
		sub = *inv.serviceProfile
	}
	c.drawText(66, tableY+84, truncateText26(sub, 16, 380),
		16, colMuted26, false, 0)
	periodeText := monthLabel26(inv.periode)
	if inv.periodEnd != nil {
		periodeText = dateLabel26(inv.periode)
	}
	c.drawText(472, tableY+58,
		truncateText26(periodeText, 20, 240), 20,
		colInk26, false, 0)
	if inv.periodEnd != nil {
		c.drawText(472, tableY+84,
			truncateText26("s.d. "+dateLabel26(inv.periodEnd),
				16, 240), 16, colMuted26, false, 0)
	}
	c.drawTextRight(834, tableY+58,
		rupiah26(float64(inv.amount)), 20, colInk26, true, 0)
	// Total.
	totalY := tableY + 132
	c.drawText(440, totalY+8, "Subtotal", 19, colInk26,
		false, 0)
	c.drawTextRight(834, totalY+8,
		rupiah26(float64(inv.amount)), 19, colInk26,
		false, 0)
	already := inv.amount - inv.remaining
	if already < 0 {
		already = 0
	}
	nextY := totalY + 42
	if already > 0 {
		c.drawText(440, nextY+8, "Sudah dibayar", 19,
			colInk26, false, 0)
		c.drawTextRight(834, nextY+8,
			"- "+rupiah26(float64(already)), 19,
			colInk26, false, 0)
		nextY += 42
	}
	c.fillRounded(422, nextY, 430, 54, 10, colTotal26)
	c.drawText(440, nextY+14, "Total dibayar", 24,
		colGreen26, true, 0)
	c.drawTextRight(834, nextY+14,
		rupiah26(float64(inv.amount)), 24, colGreen26,
		true, 0)
	// Rincian pembayaran.
	boxY := nextY + 74
	c.fillRounded(48, boxY, 804, 176, 14, colWhite26)
	c.fillRect(48, boxY+14, 5, 148, colGreen26)
	c.drawLabel(68, boxY+16, "RINCIAN PEMBAYARAN")
	paidY := boxY + 44
	c.fillRounded(68, paidY, 764, 118, 10, colWhite26)
	c.fillRect(68, paidY, 764, 36, colHeadBg26)
	c.drawText(82, paidY+10, "TANGGAL BAYAR", 14,
		colMuted26, true, 1)
	c.drawText(312, paidY+10, "METODE PEMBAYARAN", 14,
		colMuted26, true, 1)
	c.drawTextRight(818, paidY+10, "DITERIMA", 14,
		colMuted26, true, 1)
	c.fillRect(68, paidY+36, 764, 1, colLine26)
	c.drawText(82, paidY+50,
		truncateText26(dateLabel26(inv.payDate), 18, 216),
		18, colInk26, false, 0)
	c.drawText(312, paidY+50, truncateText26(method, 18, 330),
		18, colInk26, true, 0)
	received := already
	if received == 0 {
		received = inv.amount
	}
	c.drawTextRight(818, paidY+50,
		rupiah26(float64(received)), 18, colGreen26, true, 0)
	c.fillRect(68, paidY+84, 764, 1, colLine26)
	c.drawText(82, paidY+92,
		"Terima kasih atas pembayaran Anda.", 15,
		colMuted26, false, 0)
	// Tanda tangan QR + cap.
	sigY := 896
	c.fillRounded(48, sigY, 390, 164, 14, colWhite26)
	qrSize := 132
	qrX, qrY := 64, sigY+16
	module := float64(qrSize) / float64(len(qr))
	for y, row := range qr {
		for x, dark := range row {
			if dark {
				c.fillRect(qrX+int(float64(x)*module),
					qrY+int(float64(y)*module),
					int(math.Ceil(module)),
					int(math.Ceil(module)), colNavy26)
			}
		}
	}
	c.drawLabel(214, sigY+24, "HORMAT KAMI")
	c.drawText(214, sigY+50, "Customer Service", 20,
		colInk26, true, 0)
	c.drawText(214, sigY+78,
		truncateText26(company, 17, 208), 17,
		colMuted26, false, 0)
	c.drawText(214, sigY+108, "Tanda tangan digital", 15,
		colBlue26, false, 0)
	c.drawText(214, sigY+130, "Pindai untuk verifikasi",
		15, colMuted26, false, 0)
	c.strokeRounded(462, sigY, 390, 164, 14, 2, colGreen26)
	c.drawLabel(478, sigY+16, "PELANGGAN")
	stampW := 190
	stampX := 462 + (390-stampW)/2
	c.strokeRounded(stampX, sigY+44, stampW, 76, 12, 4,
		colGreen26)
	lunasW := textWidth26("LUNAS", 34, 4)
	c.drawText(stampX+(stampW-int(lunasW))/2, sigY+54,
		"LUNAS", 34, colGreen26, true, 4)
	stampDate := strings.ToUpper(dateLabel26(inv.payDate))
	dateW := textWidth26(stampDate, 14, 0)
	c.drawText(stampX+(stampW-int(dateW))/2, sigY+96,
		stampDate, 14, colGreen26, true, 0)
	c.fillRect(478, sigY+132, 358, 1, colMuted26)
	name := truncateText26(inv.custName, 17, 358)
	nameW := textWidth26(name, 17, 0)
	c.drawText(462+(390-int(nameW))/2, sigY+140, name, 17,
		colInk26, false, 0)
	// Footer.
	c.fillRect(0, 1072, 900, 48, colNavy26)
	footer := "Dokumen ini sah dan ditandatangani " +
		"secara digital oleh " + company + "."
	c.drawText(48, 1088, truncateText26(footer, 15, 520),
		15, colWhite26, false, 0)
	c.drawTextRight(852, 1088,
		"Innovating Connections Everywhere", 15,
		colOrange26, false, 0)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func blend26(a, b color.RGBA, t float64) color.RGBA {
	mix := func(x, y uint8) uint8 {
		return uint8(float64(x) + (float64(y)-float64(x))*t)
	}
	return color.RGBA{mix(a.R, b.R), mix(a.G, b.G),
		mix(a.B, b.B), 0xff}
}

func wrapText26(text string, size, maxWidth float64,
	maxLines int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	current := words[0]
	for _, word := range words[1:] {
		if textWidth26(current+" "+word, size, 0) <= maxWidth {
			current += " " + word
		} else {
			lines = append(lines, current)
			current = word
			if len(lines) == maxLines {
				break
			}
		}
	}
	if len(lines) < maxLines {
		lines = append(lines, current)
	}
	for i, line := range lines {
		lines[i] = truncateText26(line, size, maxWidth)
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return lines
}
