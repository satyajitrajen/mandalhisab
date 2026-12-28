package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/jobs"
	"mandalhisab/internal/push"
)

// newFestival creates a festival with a ledger and returns its API prefix.
func newFestival(c client, opening string) string {
	c.t.Helper()
	out := c.post("mandals/mnd_one/festivals", `{"name":"नवरात्र","year":"2026","startDate":"2026-10-10","endDate":"2026-10-20","openingBalance":`+opening+`}`, 200)
	id, _ := out["id"].(string)
	if id == "" {
		c.t.Fatal(out)
	}
	return "festivals/" + id + "/"
}

func rows(t *testing.T, out map[string]any) []any {
	t.Helper()
	list, ok := out["data"].([]any)
	if !ok {
		t.Fatal(out)
	}
	return list
}

func funds(c client, f string) string {
	d := c.call("GET", f+"funds", "", 200)["data"].(map[string]any)
	return fmt.Sprint(d["collectorCashPaise"], " ", d["treasurerCashPaise"], " ", d["bankPaise"], " ", d["upiPaise"])
}

func TestFunds(t *testing.T) {
	p := database(t)
	seed(t, p)
	h := httpapi.New(p)
	collector, treasurer, admin := client{t, h, ""}.login("collector"), client{t, h, ""}.login("treasurer"), client{t, h, ""}.login("admin")
	f := newFestival(admin, "1000.50")
	if got := funds(treasurer, f); got != "0 100050 0 0" {
		t.Fatal("opening balance", got)
	}

	income := `{"clientId":"i1","title":"जाहिरात","amountPaise":50000,"date":"2026-10-11","paymentMode":"UPI"}`
	collector.post(f+"other-income", income, 403)
	first := treasurer.post(f+"other-income", income, 200)
	if again := treasurer.post(f+"other-income", income, 200); again["id"] != first["id"] {
		t.Error("retry created another income")
	}
	treasurer.post(f+"other-income", strings.Replace(income, "50000", "60000", 1), 409)
	if got := fields(treasurer.call("POST", f+"other-income", `{"clientId":"i2","title":" ","amountPaise":1,"date":"2026-13-01"}`, 422)); got != "title,date" {
		t.Error(got)
	}

	bank := `{"bankName":"Bank of Maharashtra","accountNumber":"1234 5678 9012","ifscCode":"mahb0000123","upiId":"mandal@okaxis"}`
	collector.post(f+"bank-accounts", bank, 403)
	account := treasurer.post(f+"bank-accounts", bank, 200)["id"].(string)
	treasurer.post(f+"bank-accounts", bank, 409)
	if got := fields(treasurer.call("POST", f+"bank-accounts", `{"bankName":"x","accountNumber":"12","ifscCode":"ABC","accountType":"LOAN"}`, 422)); got != "bankName,accountNumber,ifscCode,accountType" {
		t.Error(got)
	}
	shown := rows(t, treasurer.call("GET", f+"bank-accounts", "", 200))[0].(map[string]any)
	if shown["accountNumber"] != "••••9012" || shown["ifscCode"] != "MAHB0000123" {
		t.Error(shown)
	}

	move := fmt.Sprintf(`{"clientId":"m1","fromBucket":"CASH_TREASURER","toBucket":"BANK","bankAccountId":%q,"amountPaise":100000}`, account)
	collector.post(f+"transfers", move, 403)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { treasurer.post(f+"transfers", move, 200) })
	}
	wg.Wait()
	if got := funds(treasurer, f); got != "0 50 100000 50000" {
		t.Error("transfer", got)
	}
	treasurer.post(f+"transfers", strings.NewReplacer("m1", "m2", "100000", "51").Replace(move), 409)
	treasurer.post(f+"transfers", strings.NewReplacer("m1", "m3", "CASH_TREASURER", "CASH_COLLECTORS").Replace(move), 422)
	treasurer.call("PATCH", f+"bank-accounts/"+account, `{"isActive":false}`, 200)
	treasurer.post(f+"transfers", strings.NewReplacer("m1", "m4", "100000", "1").Replace(move), 422)

	// Correcting a paid expense posts only the difference, once.
	id := treasurer.post(f+"expenses", `{"clientId":"e1","title":"Mandap","amountPaise":30000,"paymentMode":"NET_BANKING","status":"PAID","category":"STAGE_MANDAP","paidTo":"राजू","date":"2026-10-12"}`, 200)["id"].(string)
	edit := `{"amountPaise":40000,"paymentMode":"UPI"}`
	collector.call("PATCH", f+"expenses/"+id, edit, 403)
	treasurer.call("PATCH", f+"expenses/"+id, edit, 200)
	treasurer.call("PATCH", f+"expenses/"+id, edit, 200)
	treasurer.call("PATCH", f+"expenses/"+id, `{"amountPaise":999999}`, 409)
	treasurer.call("PATCH", f+"expenses/"+id, `{"category":"SNACKS"}`, 422)
	treasurer.call("PATCH", f+"expenses/exp_none", edit, 404)
	if got := funds(treasurer, f); got != "0 50 100000 10000" {
		t.Error("edited expense", got)
	}
	edited := treasurer.call("GET", f+"expenses/"+id, "", 200)["data"].(map[string]any)
	if edited["amountPaise"] != 40000.0 || edited["category"] != "STAGE_MANDAP" || edited["paidTo"] != "राजू" || edited["date"] != "2026-10-12" {
		t.Error(edited)
	}

	report := treasurer.call("GET", f+"reports/final-hisab", "", 200)["data"].(map[string]any)
	if report["closingPaise"] != 110050.0 || report["otherIncomePaise"] != 50000.0 {
		t.Error(report)
	}
	// Ledger movements add up to the balances.
	var same bool
	if err := p.QueryRow(t.Context(), `SELECT bool_and(collector_cash=c AND treasurer_cash=t AND bank=b AND upi=u) FROM balances JOIN
 (SELECT festival_id,sum(collector_delta) c,sum(treasurer_delta) t,sum(bank_delta) b,sum(upi_delta) u FROM ledger GROUP BY 1) l USING(festival_id)`).Scan(&same); err != nil || !same {
		t.Error("ledger and balances differ", err)
	}

	summary := map[string]float64{}
	for _, v := range treasurer.call("GET", f+"reports/income-expense?from=2026-10-01&to=2026-10-31", "", 200)["data"].(map[string]any)["rows"].([]any) {
		r := v.(map[string]any)
		summary[r["label"].(string)] = r["amountPaise"].(float64)
	}
	if summary["OTHER_INCOME"] != 50000 || summary["EXPENSES"] != -40000 {
		t.Error(summary)
	}
	for _, kind := range []string{"collections", "expenses", "collectors", "cash", "receipt-books"} {
		treasurer.call("GET", f+"reports/"+kind, "", 200)
		collector.call("GET", f+"reports/"+kind, "", 403)
	}
	treasurer.call("GET", f+"reports/secrets", "", 404)
	treasurer.call("GET", f+"reports/expenses?from=2026-10-31&to=2026-10-01", "", 422)
	treasurer.call("GET", f+"reports/cash?from=2026-10-01", "", 422)

	if _, err := p.Exec(t.Context(), "UPDATE festivals SET locked=true WHERE id=$1", strings.Split(f, "/")[1]); err != nil {
		t.Fatal(err)
	}
	treasurer.post(f+"other-income", strings.Replace(income, "i1", "i9", 1), 409)
	treasurer.post(f+"transfers", strings.Replace(move, "m1", "m9", 1), 409)
	treasurer.call("PATCH", f+"expenses/"+id, `{"title":"x"}`, 409)
	treasurer.post(f+"bank-accounts", strings.Replace(bank, "9012", "9013", 1), 409)
}

func raw(c client, method, path string, body []byte, want int) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(method, "/api/v2/"+path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+c.token)
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != want {
		c.t.Errorf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body)
	}
	return w
}

func picture(size int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, size, size)))
	return b.Bytes()
}

func TestAttachmentsAndExports(t *testing.T) {
	p := database(t)
	seed(t, p)
	h := httpapi.New(p)
	collector, treasurer, admin := client{t, h, ""}.login("collector"), client{t, h, ""}.login("treasurer"), client{t, h, ""}.login("admin")
	f := newFestival(admin, "0")
	give := func(c client, id, donor string) string {
		return c.post(f+"donations", fmt.Sprintf(`{"clientId":%q,"donorName":%q,"area":"पेठ","amountPaise":12345,"paymentMode":"CASH","receiptType":"DIGITAL","mobileNumber":"+91 98765 43210","notes":"दोन\n\n\nओळी"}`, id, donor), 200)["id"].(string)
	}
	own, other := give(collector, "d1", `=HYPERLINK("x")`), give(admin, "d2", "श्री, पाटील")
	bill := treasurer.post(f+"expenses", `{"clientId":"e1","title":"Lights","amountPaise":5,"paymentMode":"CASH","status":"PENDING","billPendingReason":"उद्या"}`, 200)["id"].(string)

	image := picture(20)
	raw(collector, "PUT", f+"donations/"+own+"/signature", image, 200)
	raw(collector, "PUT", f+"donations/"+other+"/signature", image, 403)
	raw(collector, "GET", f+"donations/"+other+"/signature", nil, 404)
	raw(treasurer, "GET", f+"donations/"+own+"/signature", nil, 200)
	raw(collector, "PUT", f+"expenses/"+bill+"/bill", image, 403)
	raw(treasurer, "PUT", f+"expenses/"+bill+"/bill", []byte("<html><script>alert(1)</script>"), 422)
	raw(treasurer, "PUT", f+"expenses/"+bill+"/bill", image[:30], 422)
	raw(treasurer, "PUT", f+"expenses/"+bill+"/bill", append([]byte("%PDF-1.4\n"), make([]byte, 5<<20)...), 422)
	raw(treasurer, "PUT", f+"expenses/none/bill", image, 404)
	raw(treasurer, "PUT", f+"expenses/"+bill+"/bill", []byte("%PDF-1.4\nx"), 200)
	got := raw(treasurer, "GET", f+"expenses/"+bill+"/bill", nil, 200)
	if got.Header().Get("Content-Type") != "application/pdf" || got.Body.String() != "%PDF-1.4\nx" || got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error(got.Header())
	}
	raw(collector, "GET", f+"expenses/"+bill+"/bill", nil, 404)
	raw(client{t, h, ""}, "GET", f+"expenses/"+bill+"/bill", nil, 401)

	raw(treasurer, "PUT", "mandals/mnd_one/logo", image, 403)
	raw(admin, "PUT", "mandals/mnd_one/logo", picture(2100), 422)
	raw(admin, "PUT", "mandals/mnd_one/logo", image, 200)
	raw(admin, "PUT", "mandals/mnd_one/logo", picture(30), 200)
	if !bytes.Equal(raw(collector, "GET", "mandals/mnd_one/logo", nil, 200).Body.Bytes(), picture(30)) {
		t.Error("logo was not replaced")
	}

	csv := raw(collector, "GET", f+"donations/export", nil, 200).Body.String()
	if !strings.HasPrefix(csv, "\xEF\xBB\xBFReceipt,") || !strings.Contains(csv, `"'=HYPERLINK(""x"")",9876543210,पेठ,123.45,CASH,ISSUED`) || strings.Contains(csv, "पाटील") {
		t.Error(csv)
	}
	if csv = raw(treasurer, "GET", f+"donations/export", nil, 200).Body.String(); !strings.Contains(csv, `"श्री, पाटील"`) {
		t.Error(csv)
	}
	if csv = raw(treasurer, "GET", f+"expenses/export", nil, 200).Body.String(); !strings.Contains(csv, "Lights,MISCELLANEOUS,,0.05,CASH,PENDING") {
		t.Error(csv)
	}
	raw(collector, "GET", f+"expenses/export", nil, 403)
	note := collector.call("GET", f+"donations/"+own, "", 200)["data"].(map[string]any)
	if note["notes"] != "दोन\n\nओळी" || note["hasSignature"] != true {
		t.Error(note)
	}
}

func TestMandalSettings(t *testing.T) {
	p := database(t)
	seed(t, p)
	h := httpapi.New(p)
	collector, treasurer, admin := client{t, h, ""}.login("collector"), client{t, h, ""}.login("treasurer"), client{t, h, ""}.login("admin")
	collector.call("PATCH", "mandals/mnd_one", `{"name":"x"}`, 403)
	if got := fields(admin.call("PATCH", "mandals/mnd_one", `{"name":"","pincode":"1","contactNumber":"9876543210","establishedYear":1500}`, 422)); got != "name,pincode,contactNumber,establishedYear" {
		t.Error(got)
	}
	d := admin.call("PATCH", "mandals/mnd_one", `{"name":" नवा  गणेश ","upiId":"mandal@okaxis"}`, 200)["data"].(map[string]any)
	if d["name"] != "नवा गणेश" || d["upiId"] != "mandal@okaxis" {
		t.Error(d)
	}
	d = admin.call("PATCH", "mandals/mnd_one", `{"upiId":""}`, 200)["data"].(map[string]any)
	if d["name"] != "नवा गणेश" || d["upiId"] != nil {
		t.Error("clearing one optional field", d)
	}
	admin.call("PATCH", "mandals/mnd_one", `{"contactNumber":"9988776655"}`, 200)
	admin.call("PATCH", "mandals/mnd_one", `{"contactNumber":"12345"}`, 422)
	if d = admin.call("GET", "mandals/mnd_one", "", 200)["data"].(map[string]any); d["contactNumber"] != "9988776655" {
		t.Error("a mistyped number removed the saved one", d)
	}
	if d = admin.call("PATCH", "mandals/mnd_one", `{"contactNumber":""}`, 200)["data"].(map[string]any); d["contactNumber"] != nil {
		t.Error("contact not cleared", d)
	}
	collector.call("GET", "mandals/mnd_one", "", 200)
	collector.call("GET", "mandals/mnd_two", "", 403)
	admin.call("GET", "mandals/mnd_two", "", 402)

	collector.post("mandals/mnd_one/areas", `{"name":"पेठ"}`, 403)
	area := treasurer.post("mandals/mnd_one/areas", `{"name":"Peth","wardNumber":"4"}`, 200)["id"].(string)
	treasurer.post("mandals/mnd_one/areas", `{"name":"PETH"}`, 409)
	treasurer.post("mandals/mnd_one/areas", `{"name":""}`, 422)
	treasurer.call("PATCH", "mandals/mnd_one/areas/"+area, `{"name":"Peth 2"}`, 200)
	treasurer.call("PATCH", "mandals/mnd_one/areas/none", `{"name":"q"}`, 404)
	if got := rows(t, collector.call("GET", "mandals/mnd_one/areas", "", 200)); len(got) != 1 || got[0].(map[string]any)["name"] != "Peth 2" {
		t.Error(got)
	}
	treasurer.call("DELETE", "mandals/mnd_one/areas/"+area, "", 200)
	treasurer.call("DELETE", "mandals/mnd_one/areas/"+area, "", 404)

	f := strings.TrimSuffix(newFestival(admin, "0"), "/")
	collector.call("PATCH", f, `{"budgetGoal":5}`, 403)
	treasurer.call("PATCH", f, `{"budgetGoal":500.5}`, 200)
	treasurer.call("PATCH", f, `{"name":"Changed"}`, 403)
	if got := fields(admin.call("PATCH", f, `{"endDate":"2026-10-01"}`, 422)); got != "endDate" {
		t.Error(got)
	}
	d = admin.call("PATCH", f, `{"name":"Changed","status":"COMPLETED"}`, 200)["data"].(map[string]any)
	if d["name"] != "Changed" || d["status"] != "COMPLETED" || d["budgetGoal"] != 500.5 {
		t.Error(d)
	}
	if got := fields(admin.call("POST", "mandals/mnd_one/festivals", `{"name":"x","year":"26","startDate":"2026-10-10","endDate":"2026-10-01","openingBalance":-1}`, 422)); got != "name,year,endDate,openingBalance" {
		t.Error(got)
	}

	admin.post("mandals/mnd_one/archive", `{"currentPassword":"wrong"}`, 403)
	treasurer.post("mandals/mnd_one/archive", `{"currentPassword":"TestPass!234"}`, 403)
	admin.post("mandals/mnd_one/archive", `{"currentPassword":"TestPass!234"}`, 200)
	collector.call("GET", "mandals/mnd_one", "", 403)
}

type fakePush struct {
	sync.Mutex
	sent []push.Message
	err  error
}

func (f *fakePush) Send(_ context.Context, m push.Message) error {
	f.Lock()
	defer f.Unlock()
	f.sent = append(f.sent, m)
	return f.err
}

func TestNotifications(t *testing.T) {
	p := database(t)
	seed(t, p)
	h := httpapi.New(p)
	collector, treasurer, admin := client{t, h, ""}.login("collector"), client{t, h, ""}.login("treasurer"), client{t, h, ""}.login("admin")
	f := newFestival(admin, "0")
	treasurer.call("PUT", "devices/token", `{"deviceToken":"phone-1","token":"phone-1","platform":"android"}`, 200)
	treasurer.call("PUT", "devices/token", `{"deviceToken":"phone-1","platform":"toaster"}`, 422)
	donation := `{"clientId":"d1","donorName":"सुरेश","area":"x","amountPaise":123456789,"paymentMode":"CASH","receiptType":"DIGITAL"}`
	collector.post(f+"donations", donation, 200)
	collector.post(f+"donations", donation, 200)
	hand := collector.post(f+"handovers", `{"clientId":"h1","recipientId":"usr_t","amountPaise":10000}`, 200)["id"].(string)
	treasurer.post(f+"handovers/"+hand+"/decision", `{"status":"ACCEPTED","pin":"1234"}`, 200)
	collector.call("GET", f+"handovers/"+hand, "", 200)
	collector.call("GET", f+"handovers/none", "", 404)

	list := func(c client, query string) (float64, []any) {
		d := c.call("GET", "notifications"+query, "", 200)["data"].(map[string]any)
		return d["unread"].(float64), d["items"].([]any)
	}
	unread, items := list(treasurer, "")
	if unread != 2 || len(items) != 2 {
		t.Fatal("retry must not notify twice", unread, items)
	}
	var donated map[string]any
	for _, v := range items {
		if m := v.(map[string]any); m["type"] == "VARGANI_CREATED" {
			donated = m
		}
	}
	if donated["body"] != "सुरेश paid ₹12,34,567.89 (receipt #1)." {
		t.Error(donated)
	}
	// The collector reads Marathi and is told only about the handover.
	if _, own := list(collector, ""); len(own) != 1 || own[0].(map[string]any)["title"] != "रोख हस्तांतरण मंजूर" {
		t.Error(own)
	}
	collector.call("PATCH", "notifications/"+donated["id"].(string)+"/read", "", 404)
	treasurer.call("PATCH", "notifications/"+donated["id"].(string)+"/read", "", 200)
	if unread, items = list(treasurer, "?unread=true"); unread != 1 || len(items) != 1 {
		t.Error(unread, items)
	}
	treasurer.post("notifications/read-all", "", 200)
	if unread, _ = list(treasurer, ""); unread != 0 {
		t.Error(unread)
	}

	fake := &fakePush{}
	w := jobs.Worker{Pool: p, Push: fake}
	for range 2 {
		if err := w.Deliver(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(fake.sent) != 2 || fake.sent[0].Token != "phone-1" || fake.sent[0].Data["type"] == "" {
		t.Error("each message is sent once to the treasurer's phone", fake.sent)
	}
	fake.err = errors.New("busy")
	if sent, failed, err := w.Broadcast(t.Context(), push.Message{Title: "x"}, false); sent != 0 || failed != 1 || err != nil {
		t.Error(sent, failed, err)
	}
	// Signing out stops messages to that phone.
	treasurer.post("auth/logout", "", 200)
	if n, _, err := w.Broadcast(t.Context(), push.Message{}, true); n != 0 || err != nil {
		t.Error("device survived logout", n, err)
	}
	collector.call("PUT", "devices/token", `{"deviceToken":"phone-2","platform":"ios"}`, 200)
	fake.err = push.ErrUnregistered
	_, _, _ = w.Broadcast(t.Context(), push.Message{}, false)
	if n, _, _ := w.Broadcast(t.Context(), push.Message{}, true); n != 0 {
		t.Error("dead device kept")
	}
}

func due(t *testing.T, p *pgxpool.Pool) int {
	t.Helper()
	n, err := (identity.Service{Pool: p}).PurgeDue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAccountDeletionAndProfile(t *testing.T) {
	p := database(t)
	seed(t, p)
	h := httpapi.New(p)
	collector, treasurer, admin := client{t, h, ""}.login("collector"), client{t, h, ""}.login("treasurer"), client{t, h, ""}.login("admin")
	if got := collector.call("PATCH", "auth/me", `{"name":"नवे नाव","defaultLanguage":"en"}`, 200)["data"].(map[string]any); got["name"] != "नवे नाव" || got["defaultLanguage"] != "en" {
		t.Error(got)
	}
	collector.call("PATCH", "auth/me", `{"email":"new@example.test"}`, 403)
	collector.call("PATCH", "auth/me", `{"email":"new@example.test","currentPassword":"TestPass!234"}`, 200)
	client{t, h, ""}.post("auth/login", `{"usernameOrPhone":"collector@example.test","password":"TestPass!234"}`, 401)
	client{t, h, ""}.post("auth/login", `{"usernameOrPhone":"new@example.test","password":"TestPass!234"}`, 200)
	if got := fields(treasurer.call("PATCH", "auth/me", `{"email":"new@example.test","currentPassword":"TestPass!234"}`, 409)); got != "email" {
		t.Error(got)
	}

	f := newFestival(admin, "0")
	collector.post(f+"donations", `{"clientId":"d1","donorName":"x","area":"x","amountPaise":500,"paymentMode":"CASH","receiptType":"DIGITAL"}`, 200)
	hand := collector.post(f+"handovers", `{"clientId":"h1","recipientId":"usr_t","amountPaise":500}`, 200)["id"].(string)

	treasurer.call("DELETE", "auth/me", `{"password":"wrong"}`, 403)
	first := treasurer.call("DELETE", "auth/me", `{"password":"TestPass!234"}`, 200)["data"].(map[string]any)
	again := treasurer.call("DELETE", "auth/me", `{"password":"TestPass!234"}`, 200)["data"].(map[string]any)
	if first["daysRemaining"] != 7.0 || first["scheduledFor"] != again["scheduledFor"] {
		t.Error(first, again)
	}
	if me := treasurer.call("GET", "auth/me", "", 200)["data"].(map[string]any); me["accountDeletion"] == nil {
		t.Error("pending deletion hidden")
	}
	treasurer.post("auth/me/cancel-deletion", "", 200)
	treasurer.post("auth/me/cancel-deletion", "", 404)
	treasurer.call("DELETE", "auth/me", `{"password":"TestPass!234"}`, 200)
	if due(t, p) != 0 {
		t.Fatal("deleted before the waiting period ended")
	}
	// Anyone can send the web form, so it must never lead to a deletion.
	for _, path := range []string{"/api/v2/public/account-deletion-request", "/api/v1/public/account-deletion-request"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{"phoneOrUsername":"admin","mandalName":null,"reason":null}`)))
		if w.Code != 200 || strings.Contains(w.Body.String(), "usr_") {
			t.Error(path, w.Code, w.Body)
		}
	}
	if _, err := p.Exec(t.Context(), "UPDATE account_deletions SET scheduled_for=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if n := due(t, p); n != 1 {
		t.Fatal("deleted", n)
	}
	treasurer.call("GET", "auth/me", "", 401)
	admin.call("GET", "auth/me", "", 200)
	client{t, h, ""}.post("auth/login", `{"usernameOrPhone":"treasurer","password":"TestPass!234"}`, 401)
	var name, state string
	var left int
	if err := p.QueryRow(t.Context(), `SELECT full_name,(SELECT state FROM cash_handovers WHERE id=$1),(SELECT count(*) FROM login_identifiers WHERE account_id='usr_t')
 FROM accounts WHERE id='usr_t' AND username IS NULL AND phone IS NULL AND email IS NULL AND pin_hash IS NULL`, hand).Scan(&name, &state, &left); err != nil || name != "Deleted User" || state != "REJECTED" || left != 0 {
		t.Error(name, state, left, err)
	}
}

func TestPublicPages(t *testing.T) {
	root := t.TempDir()
	if err := errors.Join(os.Mkdir(filepath.Join(root, "assets"), 0o700), os.WriteFile(filepath.Join(root, "index.html"), []byte("<p>home</p>"), 0o600),
		os.WriteFile(filepath.Join(root, "assets", "a.js"), []byte("1"), 0o600), os.WriteFile(filepath.Join(root, "secret.txt"), []byte("s"), 0o600),
		os.WriteFile(filepath.Join(root, "mandalhishob.apk"), []byte("apk"), 0o600)); err != nil {
		t.Fatal(err)
	}
	h := httpapi.NewWith(nil, httpapi.Options{WebRoot: root, PublicURL: "https://example.test", Release: httpapi.Release{Version: "2.0.0", Build: 12, MinBuild: 11}})
	get := func(path string, want int) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: %d", path, w.Code)
		}
		return w
	}
	for _, path := range []string{"/", "/privacy", "/privacy-policy", "/terms", "/terms-and-conditions", "/delete-account", "/data-deletion"} {
		if got := get(path, 200); got.Body.String() != "<p>home</p>" || !strings.HasPrefix(got.Header().Get("Content-Type"), "text/html") {
			t.Error(path, got.Header())
		}
	}
	get("/assets/a.js", 200)
	get("/assets/%2e%2e%2fsecret.txt", 404)
	get("/assets/", 404)
	get("/secret.txt", 404)
	get("/docs", 200)
	if !strings.HasPrefix(get("/openapi.yaml", 200).Body.String(), "openapi:") {
		t.Error("contract missing")
	}
	if got := get("/download", 200); got.Body.String() != "apk" || !strings.Contains(got.Header().Get("Content-Disposition"), "MandalHishob.apk") {
		t.Error(got.Header())
	}
	for build, want := range map[string]string{"10": "true true", "11": "true false", "12": "false false", "": "true false"} {
		var out struct{ Data map[string]any }
		if err := json.Unmarshal(get("/api/v2/app/version?buildNumber="+build, 200).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(out.Data["updateAvailable"], " ", out.Data["isForceUpdate"]); got != want {
			t.Error(build, got)
		}
	}
	var _ http.Handler = h
}
