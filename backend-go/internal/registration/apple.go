package registration

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"time"
)

type Apple struct {
	BundleID, IssuerID, KeyID, ProductID string
	Key                                  *ecdsa.PrivateKey
	URL, SandboxURL                      string // test overrides
}

// ParseAppleKey reads the .p8 file from App Store Connect.
func ParseAppleKey(raw []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("Apple key is not a PEM file")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("Apple key must be a P-256 private key")
	}
	return key, nil
}

type transaction struct {
	TransactionID         string
	OriginalTransactionID string
	ProductID             string
	BundleID              string
	Environment           string
	PurchaseDate          int64
	ExpiresDate           int64
	RevocationDate        int64
	Price                 int64 // thousandths of the currency unit
	Currency              string
}

// decodeJWS reads a payload without checking its signature. Use it only for
// data fetched from Apple over TLS, or to find an ID that is then fetched.
func decodeJWS(jws string, out any) bool {
	parts := strings.Split(jws, ".")
	if len(parts) != 3 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	return err == nil && json.Unmarshal(raw, out) == nil
}

func (a *Apple) token(now time.Time) (string, error) {
	head, err := json.Marshal(map[string]string{"alg": "ES256", "kid": a.KeyID, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss": a.IssuerID, "iat": now.Unix(), "exp": now.Add(20 * time.Minute).Unix(),
		"aud": "appstoreconnect-v1", "bid": a.BundleID,
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	text := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(text))
	r, s, err := ecdsa.Sign(rand.Reader, a.Key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return text + "." + enc.EncodeToString(sig), nil
}

// fetch asks the real store first. TestFlight and Apple's reviewers buy in the
// test store, which is asked only when the real one does not know the purchase.
func (a *Apple) fetch(ctx context.Context, id string) (transaction, error) {
	t, err := a.fetchFrom(ctx, cmp.Or(a.URL, "https://api.storekit.itunes.apple.com"), "Production", id)
	if errors.Is(err, errRefused) {
		t, err = a.fetchFrom(ctx, cmp.Or(a.SandboxURL, "https://api.storekit-sandbox.itunes.apple.com"), "Sandbox", id)
	}
	return t, err
}

func (a *Apple) fetchFrom(ctx context.Context, base, environment, id string) (transaction, error) {
	var t transaction
	token, err := a.token(time.Now())
	if err != nil {
		return t, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/inApps/v1/transactions/"+id, nil)
	if err != nil {
		return t, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	var out struct{ SignedTransactionInfo string }
	if err = getJSON(req, &out); err != nil {
		return t, err
	}
	if !decodeJWS(out.SignedTransactionInfo, &t) {
		return t, errors.New("unreadable Apple transaction")
	}
	if t.Environment != environment {
		return t, errors.New("Apple transaction of another store")
	}
	return t, nil
}

func (a *Apple) valid(t transaction, id string) bool {
	return t.TransactionID == id && t.OriginalTransactionID != "" && t.ProductID == a.ProductID &&
		t.BundleID == a.BundleID && t.ExpiresDate > 0 && t.Price >= 0
}
