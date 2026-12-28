package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"mandalhisab/internal/registration"
)

func paymentError(err error) error {
	var e *registration.Error
	if errors.As(err, &e) {
		return &problem{e.Status, e.Code, e.Message}
	}
	return err
}

func (a *api) registerPayments(mux *http.ServeMux) {
	s := registration.Service{Pool: a.pool, Config: a.registration}
	limited := func(h handler) http.HandlerFunc {
		return a.endpoint(func(r *http.Request, uid string) (any, error) {
			if _, ok := a.paymentLimit.reserve(uid, 20); !ok {
				return nil, rateLimit
			}
			out, err := h(r, uid)
			return out, paymentError(err)
		}, true)
	}
	mux.Handle("POST /api/v2/payments/create-order", limited(func(r *http.Request, uid string) (any, error) {
		var b struct{ MandalID string }
		if decode(r, &b) != nil || !shortID(b.MandalID) {
			return nil, invalid
		}
		return s.CreateOrder(r.Context(), uid, b.MandalID)
	}))
	mux.Handle("POST /api/v2/payments/verify", limited(func(r *http.Request, uid string) (any, error) {
		var b registration.Checkout
		if decode(r, &b) != nil || !shortID(b.RazorpayOrderID) || !shortID(b.RazorpayPaymentID) || !shortID(b.RazorpaySignature) {
			return nil, invalid
		}
		return s.Verify(r.Context(), uid, b)
	}))
	mux.Handle("POST /api/v2/payments/apple/verify", limited(func(r *http.Request, uid string) (any, error) {
		var b struct{ TransactionID, MandalID string }
		if decode(r, &b) != nil || !registration.ValidTransactionID(b.TransactionID) || !shortID(b.MandalID) {
			return nil, invalid
		}
		return s.VerifyApple(r.Context(), uid, b.MandalID, b.TransactionID)
	}))
	// Apple cannot sign in, and retries anything other than a 200.
	mux.HandleFunc("POST /api/v2/payments/apple/webhook", func(w http.ResponseWriter, r *http.Request) {
		if !a.webhookLimit.allowHost(r.RemoteAddr, 120) {
			writeProblem(w, rateLimit, nil)
			return
		}
		var b struct{ SignedPayload string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&b) == nil {
			if err := s.AppleNotification(r.Context(), b.SignedPayload); err != nil {
				a.fail(w, r, paymentError(err))
				return
			}
		}
		writeData(w, struct{}{})
	})
	mux.Handle("GET /api/v2/config/app", a.endpoint(func(*http.Request, string) (any, error) {
		c := a.registration
		apple := map[string]any{"enabled": c.Apple != nil}
		if c.Apple != nil {
			apple["productId"] = c.Apple.ProductID
		}
		return map[string]any{
			"razorpay": map[string]any{"enabled": c.Razorpay.KeySecret != "", "registrationAmountPaise": c.AmountPaise, "currency": c.Currency},
			"appleIap": apple,
		}, nil
	}, false))
}

func shortID(s string) bool { return s != "" && len(s) <= 128 }
