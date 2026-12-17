package server

import (
	"errors"
	"io"
	"net/http"

	"gomall/app/payment/internal/biz"
)

// StripeWebhook uses the server-verified signature instead of a shopper JWT.
// This route must never parse or log an unverified body as payment data.
func StripeWebhook(uc *biz.PaymentUsecase) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		err = uc.HandleWebhook(r.Context(), body, r.Header.Get("Stripe-Signature"))
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, biz.ErrWebhookInvalid):
			w.WriteHeader(http.StatusBadRequest)
		case errors.Is(err, biz.ErrWebhookMismatch):
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}
