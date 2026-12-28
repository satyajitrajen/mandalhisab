package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mandalhisab/db"
	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/importer"
	"mandalhisab/internal/postgres"
)

type client struct {
	t     *testing.T
	h     http.Handler
	token string
}

func (c client) call(method, path, body string, want int) map[string]any {
	c.t.Helper()
	r := httptest.NewRequest(method, "/api/v2/"+path, strings.NewReader(body))
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != want {
		c.t.Errorf("%s %s: got %d want %d", method, path, w.Code, want)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		c.t.Error(err)
	}
	if out["success"] != (want == 200) {
		c.t.Errorf("%s unexpected success value", path)
	}
	return out
}
func (c client) post(path, body string, want int) map[string]any {
	c.t.Helper()
	out := c.call("POST", path, body, want)
	if want != 200 {
		return nil
	}
	data, _ := out["data"].(map[string]any)
	return data
}
func (c client) login(name string) client {
	c.t.Helper()
	res := c.post("auth/login", fmt.Sprintf(`{"usernameOrPhone":%q,"password":"TestPass!234"}`, name), 200)
	var ok bool
	c.token, ok = res["accessToken"].(string)
	if !ok {
		c.t.Fatal("login failed")
	}
	return c
}
func database(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("MANDAL_TEST_URL")
	if url == "" {
		t.Skip("use scripts/test-postgres.sh")
	}
	t.Parallel() // every test has its own schema
	ctx := context.Background()
	parent, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_" + fmt.Sprintf("%x", identity.Token()[:10])
	if _, err = parent.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { parent.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); parent.Close() })
	cfg := parent.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for range 2 {
		if err = db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}
func seed(t *testing.T, p *pgxpool.Pool) []byte {
	raw, err := os.ReadFile("../../testdata/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		report, err := importer.Load(t.Context(), p, bytes.NewReader(raw), nil)
		if err != nil || report.Accounts != 3 || report.AlreadyApplied != (i == 1) {
			t.Fatal(report, err)
		}
	}
	return raw
}
func TestImportAtomicity(t *testing.T) {
	p := database(t)
	raw, err := os.ReadFile("../../testdata/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(raw), "mnd_one", "dangling", 1), strings.Replace(string(raw), `"treasurer"`, `"COLLECTOR"`, 1), strings.Replace(string(raw), "10000.50", "1.000", 1),
		strings.Replace(string(raw), "2099-12-31", "infinity", 1),
		strings.Replace(string(raw), "2026-09-14", "yesterday", 1),
		strings.Replace(string(raw), `"managed_login":false,`, "", 1),
		strings.Replace(string(raw), "2026-09-24", "2026-09-31", 1),
	} {
		if _, err = importer.Load(t.Context(), p, strings.NewReader(bad), nil); err == nil {
			t.Fatal("invalid snapshot accepted")
		}
		var n int
		if err = p.QueryRow(t.Context(), "select count(*) from accounts").Scan(&n); err != nil || n != 0 {
			t.Fatal("partial accounts", n, err)
		}
	}
	seed(t, p)
	if _, err = importer.Load(t.Context(), p, bytes.NewReader(append(raw, ' ')), nil); err == nil {
		t.Error("changed snapshot accepted")
	}
}
func TestIdentity(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	c.call("GET", "auth/me", "", 401)
	c.post("auth/login", `{"usernameOrPhone":"collector","password":"wrong"}`, 401)
	c.post("auth/login", `{"usernameOrPhone":"collector","password":"wrong","role":"ADMIN"}`, 422)
	for _, alias := range []string{"+919876543210", "COLLECTOR@EXAMPLE.TEST", "Collector"} {
		user := c.login(alias)
		user.call("GET", "mandals/mnd_two/festivals", "", 403)
		user.post("mandals/mnd_two/select", "", 403)
		user.call("GET", "mandals/mnd_one/festivals", "", 200)
	}
	admin := c.login("admin")
	if admin.post("mandals/mnd_two/select", "", 200)["registrationPaymentRequired"] != true {
		t.Error("missing payment gate")
	}
	admin.call("GET", "mandals/mnd_two/festivals", "", 402)
	if admin.post("mandals/mnd_one/select", "", 200)["registrationPaymentRequired"] != false {
		t.Error("wrong mandal")
	}
	res := c.post("auth/login", `{"usernameOrPhone":"collector","password":"TestPass!234"}`, 200)
	c.token = res["accessToken"].(string)
	body := fmt.Sprintf(`{"refreshToken":%q}`, res["refreshToken"])
	next := c.post("auth/token/refresh", body, 200)
	c.post("auth/token/refresh", body, 401)
	c.call("GET", "auth/me", "", 401)
	c.token = next["accessToken"].(string)
	c.post("auth/logout", "", 200)
	c.call("GET", "auth/me", "", 401)
	c.post("auth/token/refresh", fmt.Sprintf(`{"refreshToken":%q}`, next["refreshToken"]), 401)
}
func TestCashCycle(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	user, treasurer := c.login("collector"), c.login("treasurer")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := p.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const donation = `{"clientId":"pending-vargani-1","donorName":"Demo","paymentMode":"CASH","amountPaise":50000,"receiptType":"DIGITAL","area":"A"}`
	user.post("festivals/fest_one/donations", donation, 409)
	festival := treasurer.post("mandals/mnd_one/festivals", `{"name":"Test","year":"2027","startDate":"2027-09-01","endDate":"2027-09-12"}`, 200)
	base := "festivals/" + festival["id"].(string) + "/"
	var wg sync.WaitGroup
	ids := make([]any, 10)
	for i := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); ids[i] = user.post(base+"donations", donation, 200)["id"] }()
	}
	wg.Wait()
	for _, id := range ids {
		if id == nil || id != ids[0] {
			t.Fatal("inconsistent retry")
		}
	}
	user.post(base+"donations", strings.Replace(donation, "50000", "20000", 1), 409)
	user.call("GET", base+"funds", "", 403)
	check := func(collector, treasurerAmt float64, entries int) {
		t.Helper()
		data := treasurer.call("GET", base+"funds", "", 200)["data"].(map[string]any)
		if data["collectorCashPaise"] != collector || data["treasurerCashPaise"] != treasurerAmt {
			t.Errorf("balances %v", data)
		}
		var n int
		if err := p.QueryRow(t.Context(), "SELECT count(*) FROM ledger").Scan(&n); err != nil || n != entries {
			t.Errorf("ledger %d want %d %v", n, entries, err)
		}
	}
	check(50000, 0, 1)
	mine := func(held, waiting float64) {
		t.Helper()
		data := user.call("GET", base+"my-cash", "", 200)["data"].(map[string]any)
		if data["heldPaise"] != held || data["waitingPaise"] != waiting {
			t.Errorf("own cash %v", data)
		}
	}
	mine(50000, 0)
	in := `{"clientId":"h1","recipientId":"usr_t","amountPaise":50000}`
	h := user.post(base+"handovers", in, 200)
	user.post(base+"handovers", strings.Replace(in, "h1", "h2", 1), 409)
	check(50000, 0, 1)
	mine(0, 50000)
	treasurer.post(base+"donations/"+ids[0].(string)+"/cancel", `{"reason":"Wrong amount"}`, 409)
	path := base + "handovers/" + h["id"].(string) + "/decision"
	treasurer.post(path, `{"status":"ACCEPTED","pin":"4567"}`, 403)
	for range 2 {
		treasurer.post(path, `{"status":"ACCEPTED","pin":"1234"}`, 200)
	}
	check(0, 50000, 2)
	mine(0, 0)
	expense := `{"clientId":"e1","title":"Flowers","amountPaise":12000,"paymentMode":"CASH","status":"PENDING"}`
	user.post(base+"expenses", expense, 403)
	e := treasurer.post(base+"expenses", expense, 200)
	check(0, 50000, 2)
	for range 2 {
		treasurer.post(base+"expenses/"+e["id"].(string)+"/pay", "", 200)
	}
	check(0, 38000, 3)
	// A bill can be paid another way, on another day, than first expected.
	bill := treasurer.post(base+"expenses", `{"clientId":"e3","title":"Tent","amountPaise":38000,"paymentMode":"UPI","status":"PENDING"}`, 200)["id"].(string)
	pay := base + "expenses/" + bill + "/pay"
	treasurer.post(pay, `{"date":"2026-02-30"}`, 422)
	treasurer.post(pay, `{"paymentMode":"GOLD"}`, 422)
	treasurer.post(pay, `{"paymentMode":"UPI"}`, 409)
	check(0, 38000, 3)
	treasurer.post(base+"expenses", `{"clientId":"e2","title":"Large","amountPaise":38001,"paymentMode":"CASH","status":"PAID"}`, 409)
	check(0, 38000, 3)
	second := user.post(base+"donations", strings.Replace(donation, "vargani-1", "vargani-2", 1), 200)
	if second["receiptNumber"] != float64(2) {
		t.Fatal("duplicate consumed a number")
	}
	cancel := base + "donations/" + second["id"].(string) + "/cancel"
	treasurer.post(cancel, "", 422)
	for _, reason := range []string{"", "  ", strings.Repeat("a", 501), "a\u202eb"} {
		body, _ := json.Marshal(map[string]string{"reason": reason})
		treasurer.post(cancel, string(body), 422)
	}
	check(50000, 38000, 4)
	for range 2 {
		treasurer.post(base+"donations/"+second["id"].(string)+"/cancel", `{"reason":"Wrong amount"}`, 200)
	}
	check(0, 38000, 5)
	if d := treasurer.call("GET", base+"donations/"+second["id"].(string), "", 200)["data"].(map[string]any); d["cancelReason"] != "Wrong amount" {
		t.Error("cancel reason", d)
	}
	exec("UPDATE festivals SET locked=true")
	dashboard := user.call("GET", base+"dashboard", "", 200)["data"].(map[string]any)
	if dashboard["closingBalancePaise"] != 38000.0 || dashboard["receiptCount"] != 1.0 || dashboard["paidExpensesPaise"] != 12000.0 || dashboard["collectionPaise"] != 50000.0 {
		t.Fatal("incorrect dashboard", dashboard)
	}
	entries := treasurer.call("GET", base+"ledger", "", 200)["data"].([]any)
	var total float64
	for _, entry := range entries {
		row := entry.(map[string]any)
		for _, key := range []string{"collectorDeltaPaise", "treasurerDeltaPaise", "bankDeltaPaise", "upiDeltaPaise"} {
			total += row[key].(float64)
		}
	}
	if total != 38000 {
		t.Fatal("ledger does not match dashboard", total)
	}
	list := user.call("GET", "mandals/mnd_one/festivals", "", 200)["data"].([]any)
	if list[0].(map[string]any)["closingBalance"] != 380.0 {
		t.Fatal("incorrect festival total")
	}
	user.post(base+"donations", donation, 409)
	treasurer.post(base+"expenses", expense, 409)
	exec("UPDATE festivals SET locked=false")
	exec("UPDATE mandals SET paid_through=current_date-1")
	user.post(base+"donations", donation, 402)
	user.call("GET", base+"dashboard", "", 402)
	exec("UPDATE memberships SET active=false WHERE account_id='usr_c'")
	user.post(base+"donations", donation, 403)
}

func TestNewFestival(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin := c.login("admin")
	const path = "mandals/mnd_one/festivals"
	const payload = `{"name":"गणेशोत्सव","year":"2027","startDate":"2027-09-01","endDate":"2027-09-12","budgetGoal":1234.50}`
	c.login("collector").post(path, payload, 403)
	admin.post("mandals/mnd_two/festivals", payload, 402)
	admin.post(path, strings.Replace(payload, "1234.50", "1234.501", 1), 422)
	admin.post(path, strings.Replace(payload, "09-12", "08-12", 1), 422)
	festival := admin.post(path, payload, 200)
	prefix := "festivals/" + festival["id"].(string) + "/"
	admin.post(prefix+"donations", `{"clientId":"a","donorName":"Test","area":"A","paymentMode":"UPI","amountPaise":2111,"receiptType":"DIGITAL"}`, 200)
	funds := admin.call("GET", prefix+"funds", "", 200)["data"].(map[string]any)
	if funds["upiPaise"] != float64(2111) {
		t.Errorf("bad UPI balance %v", funds)
	}
	data := admin.call("GET", path, "", 200)["data"].([]any)
	if len(data) != 2 {
		t.Fatal("festival list mismatch")
	}
	current, legacy := data[0].(map[string]any), data[1].(map[string]any)
	if current["ledgerReady"] != true || current["totalCollection"] != 21.11 || current["budgetGoal"] != 1234.5 || legacy["ledgerReady"] != false || legacy["totalCollection"] != nil {
		t.Error("incorrect festival totals", data)
	}
}

func TestPublicReceipt(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin := c.login("admin")
	f := admin.post("mandals/mnd_one/festivals", `{"name":"Test","year":"2028","startDate":"2028-09-01","endDate":"2028-09-10"}`, 200)
	path := "festivals/" + f["id"].(string) + "/donations"
	d := admin.post(path, `{"clientId":"test-1","donorName":"<script>bad</script>","paymentMode":"CASH","receiptType":"DIGITAL","area":"A","amountPaise":25005}`, 200)
	id := d["id"].(string)
	c.call("GET", "public/receipts/1", "", 404)
	c.call("GET", "public/receipts/"+id, "", 200)
	for _, alias := range []string{"r", "receipt", "receipts"} {
		w := httptest.NewRecorder()
		c.h.ServeHTTP(w, httptest.NewRequest("GET", "/"+alias+"/"+id, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "₹250.05") || strings.Contains(w.Body.String(), "<script>") {
			t.Fatalf("bad receipt at %s", alias)
		}
	}
	admin.post(path+"/"+id+"/cancel", `{"reason":"Wrong amount"}`, 200)
	c.call("GET", "public/receipts/"+id, "", 404)
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, httptest.NewRequest("GET", d["receiptPath"].(string), nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "CANCELLED") {
		t.Fatal("missing cancellation")
	}
}

func TestCashAccessAndRejection(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin, treasurer, user := c.login("admin"), c.login("treasurer"), c.login("collector")
	f := admin.post("mandals/mnd_one/festivals", `{"name":"Review","year":"2027","startDate":"2027-09-01","endDate":"2027-09-12"}`, 200)
	base := "festivals/" + f["id"].(string) + "/"
	for _, path := range []string{"recipients", "handovers", "ledger", "funds", "dashboard"} {
		want := 409
		if path == "handovers" { // History stays readable before reconciliation.
			want = 200
		}
		admin.call("GET", "festivals/fest_one/"+path, "", want)
		admin.call("GET", "festivals/other/"+path, "", 403)
	}
	list := func(actor client, path string) []any {
		t.Helper()
		rows, ok := actor.call("GET", base+path, "", 200)["data"].([]any)
		if !ok {
			t.Fatal("expected array", path)
		}
		return rows
	}
	recipients := list(user, "recipients")
	if len(recipients) != 1 || recipients[0].(map[string]any)["id"] != "usr_t" || len(list(treasurer, "recipients")) != 0 {
		t.Fatal("incorrect recipients", recipients)
	}
	user.call("GET", base+"handovers", "", 403)
	user.call("GET", base+"ledger", "", 403)
	const donate = `{"clientId":"retry","donorName":"Tester","paymentMode":"CASH","amountPaise":7005,"receiptType":"DIGITAL","area":"A"}`
	d := user.post(base+"donations", donate, 200)
	const submit = `{"clientId":"send","recipientId":"usr_t","amountPaise":7005}`
	user.post(base+"handovers", strings.Replace(submit, "usr_t", "usr_admin", 1), 403)
	h := user.post(base+"handovers", submit, 200)
	if len(list(admin, "handovers")) != 0 {
		t.Fatal("admin can see another recipient's inbox")
	}
	pending := list(treasurer, "handovers")
	if len(pending) != 1 || pending[0].(map[string]any)["senderName"] != "संकलक" {
		t.Fatal("missing handover")
	}
	decision := base + "handovers/" + h["id"].(string) + "/decision"
	for range 2 {
		treasurer.post(decision, `{"status":"REJECTED","pin":"1234"}`, 200)
	}
	treasurer.post(decision, `{"status":"ACCEPTED","pin":"1234"}`, 409)
	if len(list(treasurer, "handovers")) != 0 {
		t.Fatal("handover still pending")
	}
	admin.post(base+"donations/"+d["id"].(string)+"/cancel", `{"reason":"Wrong amount"}`, 200)
	page := list(admin, "ledger?limit=1")
	if len(page) != 1 || page[0].(map[string]any)["kind"] != "DONATION" {
		t.Fatal(page)
	}
	rest := list(admin, fmt.Sprintf("ledger?after=%.0f", page[0].(map[string]any)["id"]))
	if len(rest) != 1 || rest[0].(map[string]any)["collectorDeltaPaise"] != -7005.0 {
		t.Fatal(rest)
	}
	newest := list(admin, "ledger?before=0&limit=1")
	if len(newest) != 1 || newest[0].(map[string]any)["kind"] != "REVERSAL" || newest[0].(map[string]any)["about"] == nil {
		t.Fatal(newest)
	}
	older := list(admin, fmt.Sprintf("ledger?before=%.0f", newest[0].(map[string]any)["id"]))
	if len(older) != 1 || older[0].(map[string]any)["kind"] != "DONATION" {
		t.Fatal(older)
	}
	for _, q := range []string{"?limit=0", "?before=-1", "?before=1&after=1", "?limit=101", "?after=-1", "?after=ABC"} {
		admin.call("GET", base+"ledger"+q, "", 422)
	}
	for range 5 {
		treasurer.post(decision, `{"status":"REJECTED","pin":"0000"}`, 403)
	}
	treasurer.post(decision, `{"status":"REJECTED","pin":"0000"}`, 429)
}
