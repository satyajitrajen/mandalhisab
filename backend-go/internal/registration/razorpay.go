package registration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Razorpay struct {
	KeyID, KeySecret string
	URL              string // test override
}

var client = &http.Client{
	Timeout: 6 * time.Second,
	// Never forward gateway credentials to another address.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// errUnknown means the gateway account has no such record, for example an order
// made with test keys or under an earlier account.
var errRefused = errors.New("payment gateway refused the request")
var errUnknown = errors.New("payment gateway does not know this record")

// getJSON sends a prepared request. Errors contain no credentials or bodies.
func getJSON(req *http.Request, out any) error {
	res, err := client.Do(req)
	if err != nil {
		return errors.New("payment gateway unreachable")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusNotFound {
		return errRefused
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("payment gateway returned %d", res.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out) != nil {
		return errors.New("unreadable payment gateway response")
	}
	return nil
}

func (g Razorpay) call(ctx context.Context, method, path string, body, out any) error {
	base := g.URL
	if base == "" {
		base = "https://api.razorpay.com"
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, payload)
	if err != nil {
		return err
	}
	req.SetBasicAuth(g.KeyID, g.KeySecret)
	req.Header.Set("Content-Type", "application/json")
	return getJSON(req, out)
}

func (g Razorpay) createOrder(ctx context.Context, paise int64, currency, receipt string) (string, error) {
	var out struct {
		ID       string
		Amount   int64
		Currency string
	}
	err := g.call(ctx, http.MethodPost, "/v1/orders", map[string]any{
		"amount": paise, "currency": currency, "receipt": receipt, "payment_capture": 1,
	}, &out)
	if err == nil && (out.ID == "" || out.Amount != paise || out.Currency != currency) {
		err = errors.New("payment gateway returned a different order")
	}
	return out.ID, err
}

// attempts summarizes what happened to an order the app never confirmed.
func (g Razorpay) attempts(ctx context.Context, order string) (captured string, pending, refunded bool, err error) {
	var out struct {
		Items []struct{ ID, Status string }
	}
	if err = g.call(ctx, http.MethodGet, "/v1/orders/"+url.PathEscape(order)+"/payments", nil, &out); err != nil {
		if errors.Is(err, errRefused) {
			err = errUnknown
		}
		return
	}
	for _, p := range out.Items {
		switch p.Status {
		case "captured":
			captured = p.ID
		case "authorized":
			pending = true
		case "refunded":
			refunded = true
		}
	}
	return
}

func (g Razorpay) signed(order, payment, signature string) bool {
	got, err := hex.DecodeString(signature)
	if err != nil || g.KeySecret == "" {
		return false
	}
	h := hmac.New(sha256.New, []byte(g.KeySecret))
	h.Write([]byte(order + "|" + payment))
	return hmac.Equal(h.Sum(nil), got)
}
