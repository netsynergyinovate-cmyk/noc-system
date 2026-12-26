package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 26 payment 6 endpoint Jalur A (flag/Q lengkap
// di store payment_batch26.go): guard #1 sesi-saja
// readsOnly, #2-#4 billing:manage, #5-#6 cpe:manage
// sebelum baca body/validasi/efek; api-key read boleh
// #1, ditolak mutasi 5/5 guard fondasi. Cap proxy+Go:
// 16 KiB grup kecil, 1 MiB kasir-customers-put (500
// baris sah), deviasi 413 tercatat legacy tanpa cap.
// Timeout proxy: methods 15 dtk (ctx Go 12),
// kasir-put 30 (ctx 25), bot-payment-proof 90 (ctx
// mesin lepas putus-klien 85: trigger Kasir 45 +
// render struk + DB), kasir-sync 960 (ctx lepas
// putus-klien 950: 20 klaim x 45 dtk teoretis).
// Timeout proxy sesudah verified = hasil tak diketahui,
// replay imageHash membalas status tanpa trigger ulang;
// jangan kirim ulang buta. Audit nol 6/6 persis legacy
// (Q1). Validasi strict details persis zod legacy
// termasuk tepi Q9: accountNumber null 422,
// pppoeUsername "@x" -> "" tersimpan, paidAt tanggal
// mustahil perilaku Date JS, sync-kasir JSON rusak 500
// + kunci asing diabaikan. Error DB generik, log hanya
// templat path + kelas error.

const (
	batch26BodyCap  = 16 * 1024
	batch26KasirCap = 1024 * 1024
)

type Batch26Store interface {
	ListPaymentMethods26(ctx context.Context) ([]store.PaymentMethod26, error)
	CreatePaymentMethod26(ctx context.Context, in store.PaymentMethodInput26) (store.PaymentMethod26, error)
	DeletePaymentMethod26(ctx context.Context, id string) (bool, error)
	UpsertKasirCustomers26(ctx context.Context, in []store.KasirCustomer26) (store.KasirUpsertResult26, error)
	HandlePaymentProof26(ctx context.Context, in store.ProofInput26, userID string) (store.ProofReply26, error)
	SyncVerifiedClaims26(ctx context.Context, claimID *string) ([]store.SyncKasirItem26, error)
}

type batch26API struct {
	store  Batch26Store
	guard  *Guard
	logger *slog.Logger
}

func registerBatch26(mux *http.ServeMux, opts Options) {
	api := &batch26API{store: opts.Batch26,
		guard: opts.Guard, logger: batch2Logger(opts)}
	guard := opts.Guard
	billing := guard.RequirePermission(
		[]auth.Permission{auth.PermBillingManage})
	cpe := guard.RequirePermission(
		[]auth.Permission{auth.PermCPEManage})
	mux.Handle("GET /api/payment-methods",
		guard.RequireSession(ReadsOnly())(
			http.HandlerFunc(api.listMethods)))
	mux.Handle("POST /api/payment-methods",
		billing(http.HandlerFunc(api.createMethod)))
	mux.Handle("DELETE /api/payment-methods/{id}",
		billing(http.HandlerFunc(api.deleteMethod)))
	mux.Handle("PUT /api/v1/kasir/customers",
		billing(http.HandlerFunc(api.kasirCustomers)))
	mux.Handle("POST /api/bot/payment-proof",
		cpe(http.HandlerFunc(api.paymentProof)))
	mux.Handle("POST /api/bot/payment-proof/sync-kasir",
		cpe(http.HandlerFunc(api.syncKasir)))
	// Stub 405 method lain persis permukaan Next.
	mux.Handle("/api/payment-methods",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/payment-methods/{id}",
		methodNotAllowed("DELETE"))
	mux.Handle("/api/v1/kasir/customers",
		methodNotAllowed("PUT"))
	mux.Handle("/api/bot/payment-proof",
		methodNotAllowed("POST"))
	mux.Handle("/api/bot/payment-proof/sync-kasir",
		methodNotAllowed("POST"))
}

func (api *batch26API) internal50026(w http.ResponseWriter,
	template string, err error) {
	api.logger.Error("batch26 handler gagal", "path",
		template, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// --- validasi details zod ---

func issue26(issues *[]fieldIssue25, field, msg string) {
	*issues = append(*issues, fieldIssue25{field, msg})
}

func unknownIssue26(obj *store.Obj, prefix string,
	known map[string]bool, issues *[]fieldIssue25) {
	if unknown := unknownKeys25(obj, known); len(unknown) > 0 {
		issue26(issues, prefix, unrecognizedMsg25(unknown))
	}
}

// strField26 z.string() trim opsional min/max code
// point; mengembalikan nilai + hadir.
func strField26(obj *store.Obj, field, prefix string,
	trim bool, minLen, maxLen int, required bool,
	issues *[]fieldIssue25) (*string, bool) {
	path := prefix + field
	raw, present := obj.Get(field)
	if !present {
		if required {
			issue26(issues, path, "Invalid input: expected "+
				"string, received undefined")
		}
		return nil, false
	}
	s, isStr := raw.(string)
	if !isStr {
		issue26(issues, path,
			zodInvalidType("string", raw, true))
		return nil, true
	}
	if trim {
		s = fase1.JSTrim(s)
	}
	if minLen >= 0 && fase1.JSStringLength(s) < minLen {
		issue26(issues, path, fmt.Sprintf("Too small: "+
			"expected string to have >=%d characters",
			minLen))
	}
	if maxLen >= 0 && fase1.JSStringLength(s) > maxLen {
		issue26(issues, path, fmt.Sprintf("Too big: "+
			"expected string to have <=%d characters",
			maxLen))
	}
	return &s, true
}

// optStr26 optional trim transform kosong/absen -> null
// (null eksplisit ditolak: bukan nullish).
func optStr26(obj *store.Obj, field, prefix string,
	maxLen int, issues *[]fieldIssue25) *string {
	v, present := strField26(obj, field, prefix, true,
		-1, maxLen, false, issues)
	if !present || v == nil || *v == "" {
		return nil
	}
	return v
}

// nullishStr26 nullish trim transform kosong/null/
// absen -> null.
func nullishStr26(obj *store.Obj, field, prefix string,
	maxLen int, issues *[]fieldIssue25) *string {
	raw, present := obj.Get(field)
	if !present || raw == nil {
		return nil
	}
	v, _ := strField26(obj, field, prefix, true, -1,
		maxLen, false, issues)
	if v == nil || *v == "" {
		return nil
	}
	return v
}

// numField26 z.number() min/max nullish; int=true
// z.number().int() (pesan expected int). Mengembalikan
// nilai + sah-ada.
func numField26(obj *store.Obj, field, prefix string,
	isInt bool, minV, maxV float64, hasMin, hasMax bool,
	issues *[]fieldIssue25) (*float64, bool) {
	path := prefix + field
	raw, present := obj.Get(field)
	if !present || raw == nil {
		return nil, false
	}
	n, isNum := raw.(float64)
	if !isNum || math.IsNaN(n) || math.IsInf(n, 0) {
		expected := "number"
		issue26(issues, path,
			zodInvalidType(expected, raw, true))
		return nil, true
	}
	if isInt && n != math.Trunc(n) {
		issue26(issues, path,
			"Invalid input: expected int, received number")
		return nil, true
	}
	if hasMin && n < minV {
		issue26(issues, path, fmt.Sprintf("Too small: "+
			"expected number to be >=%s",
			jsNum26(minV)))
	}
	if hasMax && n > maxV {
		issue26(issues, path, fmt.Sprintf("Too big: "+
			"expected number to be <=%s",
			jsNum26(maxV)))
	}
	return &n, true
}

func jsNum26(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}

var uuidRe26 = regexp.MustCompile(
	`(?i)^([0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// readObj26 readJson + objek: 415/413/400 dari
// readBatch3Body, bukan objek = details zod.
func (api *batch26API) readObj26(w http.ResponseWriter,
	r *http.Request, capBytes int64) (*store.Obj, bool) {
	values, order, isObject, kind, ok := readBatch3Body(
		w, r, capBytes, api.logger, "batch26")
	if !ok {
		return nil, false
	}
	if !isObject {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid input: expected object, received " +
				kind}})
		return nil, false
	}
	return rawMapToObj25(values, order), true
}

// --- #1-#3 payment-methods ---

func (api *batch26API) listMethods(w http.ResponseWriter,
	r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(),
		12*time.Second)
	defer cancel()
	data, err := api.store.ListPaymentMethods26(ctx)
	if err != nil {
		api.internal50026(w, "/api/payment-methods", err)
		return
	}
	if data == nil {
		data = []store.PaymentMethod26{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []store.PaymentMethod26 `json:"data"`
	}{data})
}

func (api *batch26API) createMethod(w http.ResponseWriter,
	r *http.Request) {
	obj, ok := api.readObj26(w, r, batch26BodyCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	var kind string
	if raw, present := obj.Get("kind"); !present {
		// Zod enum absen pesan invalid_value sama.
		issue26(&issues, "kind",
			"Invalid option: expected one of \"bank\"|\"tunai\"")
	} else if s, isStr := raw.(string); !isStr ||
		(s != "bank" && s != "tunai") {
		issue26(&issues, "kind",
			"Invalid option: expected one of \"bank\"|\"tunai\"")
	} else {
		kind = s
	}
	name, _ := strField26(obj, "name", "", true, 1, 40,
		true, &issues)
	accountNumber := optStr26(obj, "accountNumber", "", 40,
		&issues)
	accountName := optStr26(obj, "accountName", "", 60,
		&issues)
	unknownIssue26(obj, "", map[string]bool{
		"kind": true, "name": true,
		"accountNumber": true, "accountName": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		12*time.Second)
	defer cancel()
	row, err := api.store.CreatePaymentMethod26(ctx,
		store.PaymentMethodInput26{Kind: kind, Name: *name,
			AccountNumber: accountNumber,
			AccountName:   accountName})
	if err != nil {
		api.internal50026(w, "/api/payment-methods", err)
		return
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		Data store.PaymentMethod26 `json:"data"`
	}{row})
}

func (api *batch26API) deleteMethod(w http.ResponseWriter,
	r *http.Request) {
	id, err := url.PathUnescape(r.PathValue("id"))
	if err != nil {
		// Persen rusak (mis. id "%zz" dari proxy):
		// legacy zod uuid menolak 422, bukan 500.
		id = r.PathValue("id")
	}
	if !uuidRe26.MatchString(id) {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid UUID"}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		12*time.Second)
	defer cancel()
	deleted, err := api.store.DeletePaymentMethod26(ctx, id)
	if err != nil {
		api.internal50026(w,
			"/api/payment-methods/{id}", err)
		return
	}
	if !deleted {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Metode pembayaran tidak ditemukan.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusNoContent)
}

// --- #4 kasir customers ---

func (api *batch26API) kasirCustomers(w http.ResponseWriter,
	r *http.Request) {
	obj, ok := api.readObj26(w, r, batch26KasirCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	var customers []store.KasirCustomer26
	rawCustomers, present := obj.Get("customers")
	arr, isArr := rawCustomers.([]any)
	if !present || !isArr {
		issue26(&issues, "customers",
			zodInvalidType("array", rawCustomers, present))
	} else {
		for i, el := range arr {
			prefix := fmt.Sprintf("customers.%d.", i)
			rowObj, isObj := el.(*store.Obj)
			if !isObj {
				issue26(&issues,
					fmt.Sprintf("customers.%d", i),
					zodInvalidType("object", el, true))
				continue
			}
			kasirID, _ := strField26(rowObj, "kasirId",
				prefix, true, 1, 100, true, &issues)
			name, _ := strField26(rowObj, "name", prefix,
				true, 1, 160, true, &issues)
			row := store.KasirCustomer26{}
			if kasirID != nil {
				row.KasirID = *kasirID
			}
			if name != nil {
				row.Name = *name
			}
			row.Phone = nullishStr26(rowObj, "phone",
				prefix, 30, &issues)
			row.Address = nullishStr26(rowObj, "address",
				prefix, 500, &issues)
			row.PackageName = nullishStr26(rowObj,
				"packageName", prefix, 100, &issues)
			if price, has := numField26(rowObj, "price",
				prefix, true, 0, 0, true, false,
				&issues); has && price != nil {
				v := int64(*price)
				row.Price = &v
			}
			pppoe := nullishStr26(rowObj, "pppoeUsername",
				prefix, 100, &issues)
			if pppoe != nil {
				// Transform kedua persis legacy:
				// "@x" -> "" tersimpan, bukan null.
				cut := strings.Split(*pppoe, "@")[0]
				row.PppoeUsername = &cut
			}
			row.Latitude, _ = numField26(rowObj, "latitude",
				prefix, false, -90, 90, true, true,
				&issues)
			row.Longitude, _ = numField26(rowObj,
				"longitude", prefix, false, -180, 180,
				true, true, &issues)
			row.KasirStatus = nullishStr26(rowObj,
				"kasirStatus", prefix, 30, &issues)
			if raw, present := rowObj.Get("overwrite"); present {
				if b, isBool := raw.(bool); isBool {
					row.Overwrite = b
				} else {
					issue26(&issues, prefix+"overwrite",
						zodInvalidType("boolean", raw, true))
				}
			}
			unknownIssue26(rowObj,
				fmt.Sprintf("customers.%d", i),
				map[string]bool{
					"kasirId": true, "name": true,
					"phone": true, "address": true,
					"packageName": true, "price": true,
					"pppoeUsername": true,
					"latitude":      true, "longitude": true,
					"kasirStatus": true,
					"overwrite":   true}, &issues)
			customers = append(customers, row)
		}
		if len(arr) > 500 {
			issue26(&issues, "customers",
				"Too big: expected array to have <=500 items")
		}
	}
	unknownIssue26(obj, "", map[string]bool{
		"customers": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		25*time.Second)
	defer cancel()
	data, err := api.store.UpsertKasirCustomers26(ctx,
		customers)
	if err != nil {
		api.internal50026(w, "/api/v1/kasir/customers", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data store.KasirUpsertResult26 `json:"data"`
	}{data})
}

// --- #5 payment-proof ---

var (
	phoneRe26     = regexp.MustCompile(`^\d{8,15}$`)
	imageHashRe26 = regexp.MustCompile(`^[a-f0-9]{64}$`)
	paidAtValRe26 = regexp.MustCompile(
		`^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?$`)
)

func (api *batch26API) paymentProof(w http.ResponseWriter,
	r *http.Request) {
	obj, ok := api.readObj26(w, r, batch26BodyCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	phone, _ := strField26(obj, "phone", "", false, -1, -1,
		true, &issues)
	if phone != nil && !phoneRe26.MatchString(*phone) {
		issue26(&issues, "phone", "Nomor tidak valid")
	}
	name, _ := strField26(obj, "name", "", false, -1, 100,
		false, &issues)
	imageHash, _ := strField26(obj, "imageHash", "", false,
		-1, -1, true, &issues)
	if imageHash != nil &&
		!imageHashRe26.MatchString(*imageHash) {
		issue26(&issues, "imageHash",
			"Sidik gambar harus sha256 hex")
	}
	read := store.ReceiptRead26{}
	rawRead, readPresent := obj.Get("read")
	readObj, readIsObj := rawRead.(*store.Obj)
	if !readPresent || !readIsObj {
		issue26(&issues, "read",
			zodInvalidType("object", rawRead, readPresent))
	} else {
		if raw, present := readObj.Get("success"); !present {
			issue26(&issues, "read.success",
				"Invalid input: expected boolean, "+
					"received undefined")
		} else if b, isBool := raw.(bool); isBool {
			read.Success = b
		} else {
			issue26(&issues, "read.success",
				zodInvalidType("boolean", raw, true))
		}
		// amount int 0..100jt nullable wajib hadir.
		if raw, present := readObj.Get("amount"); !present {
			issue26(&issues, "read.amount",
				"Invalid input: expected number, "+
					"received undefined")
		} else if raw != nil {
			if n, has := numField26(readObj, "amount",
				"read.", true, 0, 100_000_000, true,
				true, &issues); has && n != nil {
				v := int64(*n)
				read.Amount = &v
			}
		}
		short := func(field string, maxLen int) string {
			raw, present := readObj.Get(field)
			if !present {
				return ""
			}
			v, _ := strField26(readObj, field, "read.",
				true, -1, maxLen, false, &issues)
			if v == nil {
				_ = raw
				return ""
			}
			return *v
		}
		read.RecipientName = short("recipientName", 80)
		read.RecipientAccount = short("recipientAccount", 40)
		read.SenderName = short("senderName", 80)
		read.Bank = short("bank", 40)
		read.Reference = short("reference", 80)
		if raw, present := readObj.Get("paidAt"); !present {
			issue26(&issues, "read.paidAt",
				"Invalid input: expected string, "+
					"received undefined")
		} else if raw != nil {
			v, _ := strField26(readObj, "paidAt", "read.",
				false, -1, -1, false, &issues)
			if v != nil {
				if !paidAtValRe26.MatchString(*v) {
					issue26(&issues, "read.paidAt",
						`Invalid string: must match `+
							`pattern /^\d{4}-\d{2}-\d{2}`+
							`(T\d{2}:\d{2})?$/`)
				} else {
					read.PaidAt = v
				}
			}
		}
		unknownIssue26(readObj, "read", map[string]bool{
			"success": true, "amount": true,
			"recipientName":    true,
			"recipientAccount": true,
			"senderName":       true, "bank": true,
			"reference": true, "paidAt": true}, &issues)
	}
	unknownIssue26(obj, "", map[string]bool{
		"phone": true, "name": true, "imageHash": true,
		"read": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	// Mesin lepas putus-klien: settle yang sudah mulai
	// (verified/trigger) tidak dibatalkan proxy timeout.
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(r.Context()),
		85*time.Second)
	defer cancel()
	reply, err := api.store.HandlePaymentProof26(ctx,
		store.ProofInput26{Phone: *phone, Name: name,
			ImageHash: *imageHash, Read: read},
		actor.UserID)
	if err != nil {
		api.internal50026(w, "/api/bot/payment-proof", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, reply)
}

// --- #6 sync-kasir ---

func (api *batch26API) syncKasir(w http.ResponseWriter,
	r *http.Request) {
	// Body manual tanpa cek content-type persis legacy:
	// kosong {}, JSON rusak 500 (bukan 400), kunci asing
	// diabaikan (tanpa strict).
	body, tooLarge, err := readCappedBody(r, batch26BodyCap)
	if err != nil {
		api.internal50026(w,
			"/api/bot/payment-proof/sync-kasir", err)
		return
	}
	if tooLarge {
		writeFase1Error(w,
			http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE",
			"Body permintaan terlalu besar.")
		return
	}
	var claimID *string
	if len(body) > 0 {
		parsed, perr := store.ParseJSJSON(body)
		if perr != nil {
			api.internal50026(w,
				"/api/bot/payment-proof/sync-kasir", perr)
			return
		}
		obj, isObj := parsed.(*store.Obj)
		if !isObj {
			writeDetails25(w, []fieldIssue25{{"",
				zodInvalidType("object", parsed, true)}})
			return
		}
		if raw, present := obj.Get("claimId"); present {
			s, isStr := raw.(string)
			if !isStr {
				writeDetails25(w, []fieldIssue25{
					{"claimId", zodInvalidType(
						"string", raw, true)}})
				return
			}
			if !uuidRe26.MatchString(s) {
				writeDetails25(w, []fieldIssue25{
					{"claimId", "Invalid UUID"}})
				return
			}
			claimID = &s
		}
	}
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(r.Context()),
		950*time.Second)
	defer cancel()
	data, err := api.store.SyncVerifiedClaims26(ctx, claimID)
	if err != nil {
		api.internal50026(w,
			"/api/bot/payment-proof/sync-kasir", err)
		return
	}
	if data == nil {
		data = []store.SyncKasirItem26{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK    bool                    `json:"ok"`
		Count int                     `json:"count"`
		Data  []store.SyncKasirItem26 `json:"data"`
	}{true, len(data), data})
}
