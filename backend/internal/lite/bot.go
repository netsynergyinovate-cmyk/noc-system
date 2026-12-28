package lite

// Endpoint bot/outbox Lite mode uji/shadow (tutup celah Tahap 2 #3).
//
// Bentuk respons mengikuti kontrak existing /api/bot/* (batch28)
// supaya bot operator/pelanggan/payment bisa diarahkan ke Lite saat
// cutover tanpa ubah parser. Di Lite semuanya READ-ONLY: pool fisik
// read-only, GET membaca antrean/status/klaim, POST /api/bot/outbox
// hanya validasi kering anti-dobel (ref sudah ada?) dan menjawab
// shadow — nol kiriman ke operator/pelanggan, nol tulis. Jalur tulis
// produksi (inbound/payment-proof/antre bukti) tetap gateway VPS +
// backend existing; Lite membuktikan datanya terbaca + anti-dobelnya.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (h *handler) pg() (*PGQuerier, bool) {
	pg, ok := h.opts.Querier.(*PGQuerier)
	return pg, ok && pg != nil
}

func botCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 5*time.Second)
}

// GET /api/bot/outbox — pending maks 5, bentuk Outbox28 existing.
// Media tidak ikut di shadow (hemat + nol kiriman); text ikut.
func (h *handler) botOutbox(w http.ResponseWriter, r *http.Request) {
	pg, ok := h.pg()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	rows, err := pg.Pool.Query(ctx, `
		SELECT id::text, phone, text, media_mime, file_name,
		       (media_base64 IS NOT NULL AND media_base64 <> '')
		FROM wa_outbox WHERE status = 'pending'
		ORDER BY created_at ASC LIMIT 5`)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	defer rows.Close()
	type item struct {
		ID          string  `json:"id"`
		Phone       string  `json:"phone"`
		Text        *string `json:"text"`
		MediaBase64 *string `json:"mediaBase64"`
		MediaMime   *string `json:"mediaMime"`
		FileName    *string `json:"fileName"`
		HasMedia    bool    `json:"hasMedia"`
	}
	out := []item{}
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.Phone, &it.Text, &it.MediaMime, &it.FileName, &it.HasMedia); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
			return
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "lite-shadow", "items": out, "count": len(out),
		"operatorLabel": OperatorLabelBackup,
	})
}

// GET /api/bot/outbox/stats — bentuk OutboxStats28 existing.
func (h *handler) botOutboxStats(w http.ResponseWriter, r *http.Request) {
	pg, ok := h.pg()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	var sent, failed, pending, pendingTotal int64
	err := pg.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status='sent' AND created_at >= now() - interval '24 hours'),
		       count(*) FILTER (WHERE status='failed' AND created_at >= now() - interval '24 hours'),
		       count(*) FILTER (WHERE status='pending' AND created_at >= now() - interval '24 hours'),
		       count(*) FILTER (WHERE status='pending')
		FROM wa_outbox`).Scan(&sent, &failed, &pending, &pendingTotal)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	rows, err := pg.Pool.Query(ctx, `
		SELECT id::text, phone, ref, error, created_at
		FROM wa_outbox WHERE status = 'failed'
		ORDER BY created_at DESC LIMIT 5`)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	defer rows.Close()
	type failedItem struct {
		ID        string    `json:"id"`
		Phone     string    `json:"phone"`
		Ref       *string   `json:"ref"`
		Error     *string   `json:"error"`
		CreatedAt time.Time `json:"createdAt"`
	}
	failedList := []failedItem{}
	for rows.Next() {
		var f failedItem
		if err := rows.Scan(&f.ID, &f.Phone, &f.Ref, &f.Error, &f.CreatedAt); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
			return
		}
		failedList = append(failedList, f)
	}
	// Klaim bukti sekali: hitungan + duplikat kunci anti-dobel.
	var claimsVerified, claimsReview, dupRef, dupReceipt, dupNotice int64
	_ = pg.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status='verified'),
		       count(*) FILTER (WHERE status='review')
		FROM bot_payment_claims`).Scan(&claimsVerified, &claimsReview)
	_ = pg.Pool.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT ref FROM wa_outbox WHERE ref IS NOT NULL AND ref <> ''
			GROUP BY ref HAVING count(*) > 1) d`).Scan(&dupRef)
	_ = pg.Pool.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT code FROM wa_receipts WHERE code IS NOT NULL AND code <> ''
			GROUP BY code HAVING count(*) > 1) d`).Scan(&dupReceipt)
	_ = pg.Pool.QueryRow(ctx, `
		SELECT count(*) FROM (
			SELECT invoice_code, kind, phone FROM bot_invoice_notices
			GROUP BY invoice_code, kind, phone HAVING count(*) > 1) d`).Scan(&dupNotice)
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":         "lite-shadow",
		"last24h":      map[string]int64{"sent": sent, "failed": failed, "pending": pending},
		"pendingTotal": pendingTotal,
		"failed":       failedList,
		"paymentClaims": map[string]int64{
			"verified": claimsVerified, "review": claimsReview,
		},
		"antiDobelDuplikat": map[string]int64{
			"outboxRef": dupRef, "receiptCode": dupReceipt, "invoiceNotice": dupNotice,
		},
		"operatorLabel": OperatorLabelBackup,
	})
}

// GET /api/bot/receipts — bukti lunas terakhir (nama, bukan ID).
func (h *handler) botReceipts(w http.ResponseWriter, r *http.Request) {
	pg, ok := h.pg()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	rows, err := pg.Pool.Query(ctx, `
		SELECT cust_name, amount, paid_at FROM wa_receipts
		WHERE `+notTombstoneName("cust_name")+`
		ORDER BY paid_at DESC LIMIT 20`, pg.tombstoneNamesParam())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		var rec Receipt
		if err := rows.Scan(&rec.Name, &rec.Amount, &rec.PaidAt); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
			return
		}
		out = append(out, rec)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "lite-shadow", "items": out, "count": len(out),
		"operatorLabel": OperatorLabelBackup,
	})
}

// GET /api/bot/invoices/notices — yang sudah terkirim (kunci
// anti-dobel invoice|kind|phone), bukan rencana kirim baru.
func (h *handler) botNotices(w http.ResponseWriter, r *http.Request) {
	pg, ok := h.pg()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	var total, paid, reminder int64
	var lastSent *time.Time
	err := pg.Pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE kind='paid'),
		       count(*) FILTER (WHERE kind='reminder'), max(sent_at)
		FROM bot_invoice_notices`).Scan(&total, &paid, &reminder, &lastSent)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "lite-shadow", "sentTotal": total,
		"paid": paid, "reminder": reminder, "lastSentAt": lastSent,
		"operatorLabel": OperatorLabelBackup,
		"note":          "shadow read-only: rencana kirim baru tetap jalur existing, Lite hanya membuktikan kunci anti-dobel terbaca",
	})
}

// GET /api/bot/phones?code=<cust_id> — bentuk Phones28 existing.
func (h *handler) botPhones(w http.ResponseWriter, r *http.Request) {
	pg, ok := h.pg()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" || len(code) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "code_wajib"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	rows, err := pg.Pool.Query(ctx, `
		SELECT c.name, bp.phone, bp.role
		FROM customers c
		JOIN bot_phones bp ON bp.customer_id = c.id
		WHERE split_part(c.pppoe_username, '@', 1) = $1
		  AND `+tombstoneCustomer, code)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	defer rows.Close()
	type phone struct {
		Phone string `json:"phone"`
		Role  string `json:"role"`
	}
	name := ""
	phones := []phone{}
	for rows.Next() {
		var p phone
		if err := rows.Scan(&name, &p.Phone, &p.Role); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
			return
		}
		phones = append(phones, p)
	}
	if name == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "tidak_ditemukan"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "lite-shadow", "name": name, "phones": phones,
		"operatorLabel": OperatorLabelBackup,
	})
}

// GET /api/bot/search?q=nama — lookup pelanggan bentuk ringkas bot.
func (h *handler) botSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(NormalizeName(q))) < 3 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q_min_3_huruf"})
		return
	}
	cq, ok := h.opts.Querier.(CustomerQuerier)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	all, err := cq.Customers(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	match, cand := MatchCustomers(all, q)
	if cand == nil {
		cand = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "lite-shadow", "found": match != nil,
		"ambiguous": len(cand) > 1, "candidates": cand, "customer": match,
		"operatorLabel": OperatorLabelBackup,
	})
}

// POST /api/bot/outbox — shadow: validasi kering anti-dobel saja.
// Body {phone, ref}: menjawab ref sudah ada di antrean/terkirim atau
// belum; TIDAK mengantre, TIDAK mengirim, TIDAK menulis.
func (h *handler) botOutboxShadow(w http.ResponseWriter, r *http.Request) {
	pg, ok := h.pg()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_tersedia"})
		return
	}
	var body struct {
		Phone string `json:"phone"`
		Ref   string `json:"ref"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.Ref) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ref_wajib"})
		return
	}
	ctx, cancel := botCtx(r)
	defer cancel()
	var existing int64
	var status *string
	err := pg.Pool.QueryRow(ctx, `
		SELECT count(*), max(status) FROM wa_outbox WHERE ref = $1`,
		strings.TrimSpace(body.Ref)).Scan(&existing, &status)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "data_tidak_terbaca"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode": "lite-shadow", "queued": false, "sent": false,
		"ref": strings.TrimSpace(body.Ref), "existing": existing,
		"existingStatus": status, "duplicate": existing > 0,
		"operatorLabel": OperatorLabelBackup,
		"note":          "shadow read-only: antre/kirim bukti tetap gateway VPS + backend existing",
	})
}
