package httpapi_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/importer"
	"mandalhisab/internal/registration"
)

type gateway struct {
	sync.Mutex
	orders   int
	attempts map[string]string // order -> payment status
	apple    map[string]map[string]any
	fetched  int
	down     bool
	realDown bool // only Apple's real store
	key      *ecdsa.PrivateKey
	t        *testing.T
}

func jws(v any) string {
	raw, _ := json.Marshal(v)
	return "e30." + base64.RawURLEncoding.EncodeToString(raw) + ".c2ln"
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.Lock()
	defer g.Unlock()
	if g.down {
		w.WriteHeader(500)
		return
	}
	path, test := strings.CutPrefix(r.URL.Path, "/test") // Apple's test store
	if id, ok := strings.CutPrefix(path, "/inApps/v1/transactions/"); ok {
		if g.realDown && !test {
			w.WriteHeader(500)
			return
		}
		g.fetched++
		token := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		sig, _ := base64.RawURLEncoding.DecodeString(token[2])
		sum := sha256.Sum256([]byte(token[0] + "." + token[1]))
		if len(sig) != 64 || !ecdsa.Verify(&g.key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			g.t.Error("invalid Apple API token")
		}
		if g.apple[id] == nil || test == (g.apple[id]["environment"] == "Production") {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"signedTransactionInfo": jws(g.apple[id])})
		return
	}
	if user, pass, _ := r.BasicAuth(); user != "rzp_test" || pass != "secret" {
		g.t.Error("missing gateway credentials")
	}
	if r.Method == "POST" {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		if len(b["receipt"].(string)) > 40 {
			g.t.Error("receipt too long")
		}
		g.orders++
		b["id"] = fmt.Sprintf("order_%d", g.orders)
		json.NewEncoder(w).Encode(b)
		return
	}
	order := strings.Split(r.URL.Path, "/")[3]
	items := []map[string]string{}
	if g.attempts[order] == "unknown" {
		w.WriteHeader(400)
		return
	}
	if s := g.attempts[order]; s != "" {
		items = append(items, map[string]string{"id": "pay_" + order, "status": s})
	}
	json.NewEncoder(w).Encode(map[string]any{"items": items})
}

func paid(t *testing.T) (*gateway, client, func() string) { return paidWith(t, "") }

// paidWith also imports Laravel registration payments.
func paidWith(t *testing.T, payments string) (*gateway, client, func() string) {
	p := database(t)
	if _, err := importer.Load(t.Context(), p, strings.NewReader(withPayments(t, payments)), nil); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	g := &gateway{t: t, key: key, attempts: map[string]string{}, apple: map[string]map[string]any{}}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	h := httpapi.NewWith(p, httpapi.Options{Registration: registration.Config{
		Razorpay: registration.Razorpay{KeyID: "rzp_test", KeySecret: "secret", URL: srv.URL}, AmountPaise: 10100, Currency: "INR", RenewalDays: 30,
		Apple: &registration.Apple{BundleID: "app", IssuerID: "issuer", KeyID: "key", ProductID: "yearly", Key: key, URL: srv.URL, SandboxURL: srv.URL + "/test"},
	}})
	through := func() string {
		var years string
		if err := p.QueryRow(t.Context(), "SELECT CASE WHEN paid_through=(current_date+interval '1 year')::date THEN 'one' WHEN paid_through=(current_date+interval '1 year'+interval '1 year')::date THEN 'two' ELSE paid_through::text END FROM mandals WHERE id='mnd_two'").Scan(&years); err != nil {
			t.Fatal(err)
		}
		return years
	}
	return g, client{t, h, ""}.login("admin"), through
}

func checkout(order string) string {
	h := hmac.New(sha256.New, []byte("secret"))
	h.Write([]byte(order + "|pay_" + order))
	return fmt.Sprintf(`{"razorpayOrderId":%q,"razorpayPaymentId":%q,"razorpaySignature":%q}`, order, "pay_"+order, hex.EncodeToString(h.Sum(nil)))
}

const second = `{"mandalId":"mnd_two"}`

func TestRazorpayRegistration(t *testing.T) {
	g, admin, through := paid(t)
	admin.login("collector").post("payments/create-order", second, 403)
	admin.login("treasurer").post("payments/create-order", `{"mandalId":"mnd_one"}`, 403)
	admin.post("payments/create-order", `{"mandalId":"mnd_two","amountPaise":1}`, 422)
	if o := admin.post("payments/create-order", `{"mandalId":"mnd_one"}`, 200); o["alreadyPaid"] != true || o["orderId"] != nil {
		t.Error(o)
	}
	o := admin.post("payments/create-order", second, 200)
	if o["orderId"] != "order_1" || o["amountPaise"] != 10100.0 || o["alreadyPaid"] != false {
		t.Fatal(o)
	}
	if again := admin.post("payments/create-order", second, 200); again["orderId"] != "order_1" {
		t.Error("order was not reused")
	}
	admin.post("payments/verify", strings.Replace(checkout("order_1"), "pay_order_1", "pay_other", 1), 400)
	admin.post("payments/verify", checkout("order_9"), 404)
	admin.login("collector").post("payments/verify", checkout("order_1"), 403)
	if through() != "2020-01-01" {
		t.Fatal("access granted without payment")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { admin.post("payments/verify", checkout("order_1"), 200) })
	}
	wg.Wait()
	if through() != "one" {
		t.Error("repeated verification changed the term", through())
	}
	admin.call("GET", "mandals/mnd_two/festivals", "", 200)
	_ = g
}

func TestRazorpayLostConfirmation(t *testing.T) {
	g, admin, through := paid(t)
	admin.post("payments/create-order", second, 200)
	g.attempts["order_1"] = "authorized"
	admin.post("payments/create-order", second, 409)
	g.down = true
	admin.post("payments/create-order", second, 502)
	g.down = false
	g.attempts["order_1"] = "refunded"
	if o := admin.post("payments/create-order", second, 200); o["orderId"] != "order_2" {
		t.Error("refunded order offered again", o)
	}
	admin.post("payments/verify", checkout("order_1"), 400)
	// The app closed after paying: the next attempt finds the money.
	g.attempts["order_2"] = "captured"
	if o := admin.post("payments/create-order", second, 200); o["alreadyPaid"] != true || o["active"] != true {
		t.Error(o)
	}
	admin.post("payments/verify", checkout("order_2"), 200)
	if through() != "one" || g.orders != 2 {
		t.Error(through(), g.orders)
	}
}

func TestAppleRegistration(t *testing.T) {
	g, admin, through := paid(t)
	expires := time.Now().AddDate(1, 0, 0)
	tx := func(id string, change map[string]any) {
		v := map[string]any{"transactionId": id, "originalTransactionId": "100", "productId": "yearly", "bundleId": "app", "environment": "Sandbox",
			"purchaseDate": time.Now().UnixMilli(), "expiresDate": expires.UnixMilli(), "price": 99000, "currency": "INR"}
		for k, c := range change {
			v[k] = c
		}
		g.apple[id] = v
	}
	verify := func(id, mandal string, want int) {
		t.Helper()
		admin.post("payments/apple/verify", fmt.Sprintf(`{"transactionId":%q,"mandalId":%q}`, id, mandal), want)
	}
	notify := func(id, original string) {
		t.Helper()
		inner := jws(map[string]any{"transactionId": id, "originalTransactionId": original})
		body := fmt.Sprintf(`{"signedPayload":%q,"extra":1}`, jws(map[string]any{"data": map[string]any{"signedTransactionInfo": inner}}))
		client{t, admin.h, ""}.post("payments/apple/webhook", body, 200)
	}
	for i, bad := range []map[string]any{{"productId": "x"}, {"bundleId": "x"}, {"revocationDate": 1}, {"expiresDate": 1}, {"transactionId": "9"}} {
		id := fmt.Sprint(10 + i)
		tx(id, bad)
		verify(id, "mnd_two", 400)
	}
	verify("../x", "mnd_two", 422)
	tx("20", map[string]any{"environment": "Xcode"})
	verify("20", "mnd_two", 502)
	verify("404", "mnd_two", 502)
	tx("100", nil)
	fetched := g.fetched
	notify("100", "100")
	client{t, admin.h, ""}.post("payments/apple/webhook", "junk", 200)
	if g.fetched != fetched || through() != "2020-01-01" {
		t.Error("unverified subscription was processed")
	}
	g.realDown = true // never let a test purchase through because of trouble
	verify("100", "mnd_two", 502)
	g.realDown = false
	verify("100", "mnd_two", 200)
	verify("100", "mnd_two", 200)
	if through() != "one" {
		t.Error(through())
	}
	verify("100", "mnd_one", 409)
	tx("101", nil)
	verify("101", "mnd_one", 409)

	expires = time.Now().AddDate(1, 0, 0).AddDate(1, 0, 0)
	tx("102", map[string]any{"environment": "Production"}) // a customer's own renewal
	notify("102", "100")
	if through() != "two" {
		t.Error("renewal not applied", through())
	}
	tx("102", map[string]any{"revocationDate": time.Now().UnixMilli()})
	notify("102", "100")
	tx("102", nil)
	notify("102", "100")
	if through() != "two" {
		t.Error("refund changed granted access")
	}
	g.down = true
	inner := jws(map[string]any{"transactionId": "102", "originalTransactionId": "100"})
	client{t, admin.h, ""}.post("payments/apple/webhook", fmt.Sprintf(`{"signedPayload":%q}`, jws(map[string]any{"data": map[string]any{"signedTransactionInfo": inner}})), 503)
}

func TestPaymentsDisabled(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}.login("admin")
	c.post("payments/create-order", second, 503)
	c.post("payments/apple/verify", `{"transactionId":"1","mandalId":"mnd_two"}`, 503)
	c.call("GET", "config/app", "", 200)
}

func withPayments(t *testing.T, payments string) string {
	raw, err := os.ReadFile("../../testdata/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(string(raw), `"registration_payments": []`, `"registration_payments": [`+payments+`]`, 1)
}

// laravelPayment is one exported row for mnd_two, with changes applied.
func laravelPayment(id string, change map[string]any) string {
	v := map[string]any{"id": id, "mandal_id": "mnd_two", "user_id": "usr_admin", "gateway": "razorpay", "razorpay_order_id": id, "razorpay_payment_id": "",
		"apple_transaction_id": "", "apple_original_transaction_id": "", "amount_paise": 10100, "currency": "INR", "status": "CREATED",
		"paid_at": nil, "period_start": nil, "period_end": nil, "created_at": "2019-01-01T00:00:00+00:00", "deleted_at": nil}
	for k, c := range change {
		v[k] = c
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

func laravelApple(id, original string, change map[string]any) string {
	v := map[string]any{"gateway": "apple", "razorpay_order_id": "", "apple_transaction_id": id, "apple_original_transaction_id": original,
		"status": "PAID", "paid_at": "2019-01-01T00:00:00+00:00", "period_start": "2019-01-01", "period_end": "2020-01-01"}
	for k, c := range change {
		v[k] = c
	}
	return laravelPayment("pay_"+id, v)
}

func TestImportedRazorpay(t *testing.T) {
	g, admin, through := paidWith(t, strings.Join([]string{
		// A one-time fee from before yearly registration has no period.
		laravelPayment("old", map[string]any{"status": "PAID", "razorpay_payment_id": "pay_old", "paid_at": "2019-01-01T00:00:00+00:00"}),
		laravelPayment("testkey", nil),
		laravelPayment("failed", map[string]any{"status": "FAILED"}),
		laravelPayment("abandoned", nil),
	}, ","))
	if through() != "2020-01-01" {
		t.Fatal("import changed the paid-through date")
	}
	g.attempts["testkey"] = "unknown"
	// Old orders are checked, but a new payment always gets a new order.
	for range 2 {
		if o := admin.post("payments/create-order", second, 200); o["orderId"] != "order_1" {
			t.Fatal(o)
		}
	}
	// Repeating an old payment adds nothing.
	admin.post("payments/verify", checkout("old"), 200)
	if through() != "2020-01-01" {
		t.Error("old payment counted twice")
	}
	// Laravel marked this order failed although the payer was charged.
	g.attempts["failed"] = "captured"
	if o := admin.post("payments/create-order", second, 200); o["alreadyPaid"] != true {
		t.Error(o)
	}
	if through() != "one" || g.orders != 1 {
		t.Error(through(), g.orders)
	}
}

func TestUnknownOrderIsReplaced(t *testing.T) {
	g, admin, _ := paid(t)
	admin.post("payments/create-order", second, 200)
	g.attempts["order_1"] = "unknown" // for example, after changing Razorpay accounts
	if o := admin.post("payments/create-order", second, 200); o["orderId"] != "order_2" {
		t.Error(o)
	}
}

func TestImportedAppleRenewal(t *testing.T) {
	g, admin, through := paidWith(t, laravelApple("100", "100", nil)+","+laravelApple("101", "100", map[string]any{"status": "REFUNDED"}))
	renew := func(id string) {
		g.apple[id] = map[string]any{"transactionId": id, "originalTransactionId": "100", "productId": "yearly", "bundleId": "app", "environment": "Sandbox",
			"purchaseDate": time.Now().UnixMilli(), "expiresDate": time.Now().AddDate(1, 0, 0).UnixMilli(), "price": 99000, "currency": "INR"}
		inner := jws(map[string]any{"transactionId": id, "originalTransactionId": "100"})
		client{t, admin.h, ""}.post("payments/apple/webhook", fmt.Sprintf(`{"signedPayload":%q}`, jws(map[string]any{"data": map[string]any{"signedTransactionInfo": inner}})), 200)
	}
	renew("101")
	if through() != "2020-01-01" {
		t.Error("refunded transaction granted access")
	}
	// The user never opens the app; Apple's renewal alone must be enough.
	renew("102")
	if through() != "one" {
		t.Error("renewal ignored after import", through())
	}
	admin.post("payments/apple/verify", `{"transactionId":"102","mandalId":"mnd_one"}`, 409)
}

func TestPaymentImportRules(t *testing.T) {
	p := database(t)
	for name, rows := range map[string]string{
		"unknown mandal":        laravelPayment("a", map[string]any{"mandal_id": "gone"}),
		"unknown user":          laravelPayment("a", map[string]any{"user_id": "gone"}),
		"unknown status":        laravelPayment("a", map[string]any{"status": "OTHER"}),
		"unknown gateway":       laravelPayment("a", map[string]any{"gateway": "other"}),
		"no amount":             laravelPayment("a", map[string]any{"amount_paise": nil}),
		"paid without date":     laravelPayment("a", map[string]any{"status": "PAID"}),
		"relative period":       laravelPayment("a", map[string]any{"period_end": "tomorrow"}),
		"repeated payment":      laravelPayment("a", map[string]any{"razorpay_payment_id": "x"}) + "," + laravelPayment("b", map[string]any{"razorpay_payment_id": "x"}),
		"apple without period":  laravelApple("1", "1", map[string]any{"period_end": nil}),
		"apple unconfirmed":     laravelApple("1", "1", map[string]any{"status": "CREATED"}),
		"apple without ID":      laravelApple("1", "", nil),
		"shared by two mandals": laravelApple("1", "1", nil) + "," + laravelApple("2", "1", map[string]any{"mandal_id": "mnd_one"}),
	} {
		if _, err := importer.Load(t.Context(), p, strings.NewReader(withPayments(t, rows)), nil); err == nil || !strings.Contains(err.Error(), "registration_payments row") {
			t.Errorf("%s: %v", name, err)
		}
	}
	missing := strings.Replace(withPayments(t, ""), `"registration_payments": []`, `"registration_payments": null`, 1)
	if _, err := importer.Load(t.Context(), p, strings.NewReader(missing), nil); err == nil {
		t.Error("snapshot without payments accepted")
	}
	report, err := importer.Load(t.Context(), p, strings.NewReader(withPayments(t, strings.Join([]string{
		laravelApple("2", "1", map[string]any{"user_id": "usr_c", "created_at": "2020-01-01T00:00:00+00:00"}),
		laravelApple("1", "1", nil),
		laravelPayment("open", nil),
		laravelPayment("removed", map[string]any{"deleted_at": "2020-01-01T00:00:00+00:00"}),
	}, ","))), nil)
	if err != nil || report.Payments != 3 || report.UnconfirmedPayments != 1 || report.DeletedPayments != 1 {
		t.Fatal(report, err)
	}
	var owner string
	if err = p.QueryRow(t.Context(), "SELECT account_id FROM apple_subscriptions").Scan(&owner); err != nil || owner != "usr_c" {
		t.Error("newest payer not kept", owner, err)
	}
}
