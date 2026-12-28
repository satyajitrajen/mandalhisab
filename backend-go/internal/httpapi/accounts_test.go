package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/mail"
)

const signUp = `{"fullName":"  गणेश   पाटील ","usernameOrPhone":"+91 91234 56789","email":" New@Example.test ","password":"secret123","mandalName":"शिवाजी मंडळ","mandalContactNumber":"9988776655"}`

func fields(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	list, _ := e["details"].([]any)
	var names []string
	for _, v := range list {
		names = append(names, v.(map[string]any)["field"].(string))
	}
	return strings.Join(names, ",")
}

func TestSignUp(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	for name, v := range map[string]struct{ body, fields string }{
		"empty":        {`{}`, "fullName,usernameOrPhone,email,password"},
		"same contact": {strings.Replace(signUp, "9988776655", "9123456789", 1), "mandalContactNumber"},
		"bad contact":  {strings.Replace(signUp, "9988776655", "12345", 1), "mandalContactNumber"},
		"weak":         {strings.Replace(signUp, "secret123", "secretsecret", 1), "password"},
	} {
		if got := fields(c.call("POST", "auth/register", v.body, 422)); got != v.fields {
			t.Errorf("%s: %s", name, got)
		}
	}
	c.post("auth/register", strings.Replace(signUp, `"fullName"`, `"role":"SUPER_ADMIN","fullName"`, 1), 422)
	// Both logins of the seeded collector are reserved, and nothing is half-created.
	taken := strings.NewReplacer("+91 91234 56789", "9876543210", "New@Example.test", "COLLECTOR@example.test").Replace(signUp)
	if got := fields(c.call("POST", "auth/register", taken, 409)); got != "usernameOrPhone,email" {
		t.Error(got)
	}
	var n int
	if err := p.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM accounts)+(SELECT count(*) FROM mandals)").Scan(&n); err != nil || n != 5 {
		t.Fatal("partial account", n, err)
	}

	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for range 4 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			c.h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v2/auth/register", strings.NewReader(signUp)))
			codes <- w.Code
		})
	}
	wg.Wait()
	close(codes)
	created := 0
	for code := range codes {
		if code == 200 {
			created++
		} else if code != 409 {
			t.Error("unexpected status", code)
		}
	}
	if created != 1 {
		t.Fatal("concurrent sign-ups created", created)
	}

	c.token = c.post("auth/login", `{"usernameOrPhone":"new@example.test","password":"secret123"}`, 200)["accessToken"].(string)
	user := c.call("GET", "auth/me", "", 200)["data"].(map[string]any)
	if user["name"] != "गणेश पाटील" || user["phone"] != "9123456789" || user["registrationPaymentRequired"] != true {
		t.Error(user)
	}
	mandal := user["unpaidMandal"].(map[string]any)["id"].(string)
	c.call("GET", "mandals/"+mandal+"/festivals", "", 402)
	c.post("mandals", newMandal, 409)
	// Another administrator cannot take over a login its owner created.
	admin := client{t, c.h, ""}.login("admin")
	added := admin.post("mandals/mnd_one/members", `{"fullName":"x y","phone":"9123456789","role":"MEMBER"}`, 200)
	id, _ := added["id"].(string)
	if id == "" {
		t.Fatal(added)
	}
	admin.post("mandals/mnd_one/members/"+id+"/reset-login", "", 403)
}

const newMandal = `{"name":"नवे मंडळ","address":"12 Main Road","city":"Pune","pincode":"411001","contactNumber":"9988776655","establishedYear":"1990","upiId":"mandal@okaxis"}`

func TestCreateMandal(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	c.post("mandals", newMandal, 401)
	c = c.login("collector")
	if got := fields(c.call("POST", "mandals", `{"name":"x","upiId":"bad","establishedYear":3000}`, 422)); got != "name,address,city,pincode,contactNumber,upiId,establishedYear" {
		t.Error(got)
	}
	if got := fields(c.call("POST", "mandals", strings.Replace(newMandal, "9988776655", "9876543210", 1), 422)); got != "contactNumber" {
		t.Error(got)
	}
	// Two quick taps must leave one mandal.
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			r := httptest.NewRequest("POST", "/api/v2/mandals", strings.NewReader(newMandal))
			r.Header.Set("Authorization", "Bearer "+c.token)
			c.h.ServeHTTP(httptest.NewRecorder(), r)
		})
	}
	wg.Wait()
	list := c.call("GET", "mandals", "", 200)["data"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["role"] != "ADMIN" || list[0].(map[string]any)["isDefault"] != true {
		t.Error(list)
	}
}

type outbox chan mail.Message

func (o outbox) Send(_ context.Context, m mail.Message) error { o <- m; return nil }

func (o outbox) next(t *testing.T) mail.Message {
	t.Helper()
	select {
	case m := <-o:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no email sent")
		return mail.Message{}
	}
}

func TestRecovery(t *testing.T) {
	p := database(t)
	seed(t, p)
	client{t, httpapi.New(p), ""}.post("auth/forgot-password", `{"usernameOrPhone":"collector"}`, 503)
	sent := make(outbox, 20)
	c := client{t, httpapi.NewWith(p, httpapi.Options{Mail: sent, PublicURL: "https://example.test"}), ""}
	old := c.login("collector")
	ask := func(who string) string {
		return fmt.Sprint(c.post("auth/forgot-password", fmt.Sprintf(`{"usernameOrPhone":%q}`, who), 200))
	}
	known := ask("+91 98765 43210")
	m := sent.next(t)
	code := regexp.MustCompile(`#([0-9a-f]{64})`).FindStringSubmatch(m.Text)
	if m.To != "collector@example.test" || code == nil || !strings.Contains(m.Subject, "पासवर्ड") {
		t.Fatal("unexpected email", m.Subject)
	}
	// Unknown people and accounts without an email get the same answer.
	if ask("nobody@example.test") != known || ask("treasurer") != known {
		t.Error("answer reveals the account")
	}
	var stored int
	if err := p.QueryRow(t.Context(), "SELECT count(*) FROM password_resets WHERE encode(token_hash,'escape')=$1", code[1]).Scan(&stored); err != nil || stored != 0 {
		t.Error("code stored in plain text", err)
	}
	body := fmt.Sprintf(`{"token":%q,"newPassword":"changed123"}`, code[1])
	if got := fields(c.call("POST", "auth/reset-password", strings.Replace(body, "changed123", "short", 1), 422)); got != "newPassword" {
		t.Error(got)
	}
	c.post("auth/reset-password", body, 200)
	if got := fields(c.call("POST", "auth/reset-password", body, 422)); got != "token" {
		t.Error("code used twice", got)
	}
	old.call("GET", "auth/me", "", 401)
	c.post("auth/login", `{"usernameOrPhone":"collector","password":"changed123"}`, 200)

	for i := range 7 {
		ask("collector")
		if i < 5 {
			sent.next(t)
		}
	}
	select {
	case <-sent:
		t.Error("more than five emails in an hour")
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := p.Exec(t.Context(), "DELETE FROM password_resets"); err != nil {
		t.Fatal(err)
	}
	ask("collector")
	code = regexp.MustCompile(`#([0-9a-f]{64})`).FindStringSubmatch(sent.next(t).Text)
	if _, err := p.Exec(t.Context(), "UPDATE password_resets SET expires_at=now()"); err != nil {
		t.Fatal(err)
	}
	c.post("auth/reset-password", fmt.Sprintf(`{"token":%q,"newPassword":"changed456"}`, code[1]), 422)
}

func TestResetPage(t *testing.T) {
	w := httptest.NewRecorder()
	httpapi.New(nil).ServeHTTP(w, httptest.NewRequest("GET", "/reset-password", nil))
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'sha256-") {
		t.Fatal(w.Code, errors.New("unprotected page"))
	}
}
