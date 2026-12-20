package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Antrean Kirim Billing: GET /api/billing/invoice-wa Jalur A, flag Next
// GO_BILLING_WA (bawaan mati literal "1"). Guard billing:manage persis
// legacy (berisi nomor HP pelanggan). Jawaban {data:{sent,pending,claims}}.

type BillingWAStore interface {
	InvoiceWA(ctx context.Context, now time.Time) (store.BillingWAData, error)
}

type billingWAAPI struct {
	store  BillingWAStore
	logger *slog.Logger
	now    func() time.Time
}

func registerBillingWA(mux *http.ServeMux, opts Options) {
	api := &billingWAAPI{store: opts.BillingWA, logger: batch2Logger(opts), now: batch2Now(opts)}
	mux.Handle("GET /api/billing/invoice-wa",
		opts.Guard.RequirePermission([]auth.Permission{auth.PermBillingManage})(
			http.HandlerFunc(api.get)))
	mux.Handle("/api/billing/invoice-wa", methodNotAllowed("GET, HEAD"))
}

func (api *billingWAAPI) get(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	data, err := api.store.InvoiceWA(ctx, api.now())
	if err != nil {
		api.logger.Error("billing-wa handler gagal", "path", "/api/billing/invoice-wa",
			"errorClass", fmt.Sprintf("%T", err))
		writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
			"Something went wrong. Try again.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data store.BillingWAData `json:"data"`
	}{data})
}
