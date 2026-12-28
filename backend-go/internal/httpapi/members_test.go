package httpapi_test

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"mandalhisab/internal/httpapi"
)

const roster = "mandals/mnd_one/members"

func TestMemberLifecycle(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin, collector := c.login("admin"), c.login("collector")
	admin.call("GET", "mandals/mnd_two/members", "", 402)
	collector.call("GET", "mandals/mnd_two/members", "", 403)
	collector.call("GET", roster+"/mm_4", "", 404)
	collector.call("GET", roster+"/mm_1/financial-summary", "", 403)
	admin.call("GET", roster+"/mm_1/financial-summary", "", 409)
	admin.call("GET", roster+"?festivalId=missing", "", 404)
	admin.call("GET", roster+"?limit=101", "", 422)
	admin.call("PATCH", roster+"/mm_3", `{"role":"COLLECTOR"}`, 409)
	admin.post(roster+"/mm_3/deactivate", "", 409)
	admin.post(roster+"/mm_3/reset-login", "", 403)
	admin.post(roster+"/mm_4/reset-login", "", 404)
	admin.call("PATCH", roster+"/mm_1", `{"role":"SUPER_ADMIN"}`, 422)
	const create = `{"fullName":"प्रिया","phone":"+919876543211","role":"MEMBER","area":"West"}`
	collector.post(roster, create, 403)
	collector.post(roster+"/mm_1/reset-login", "", 403)
	created := admin.post(roster, create, 200)
	admin.post(roster, create, 409)
	path := roster + "/" + created["id"].(string)
	login := func(user string, pw any, status int) client {
		x := c
		if pair := x.post("auth/login", fmt.Sprintf(`{"usernameOrPhone":%q,"password":%q}`, user, pw), status); pair != nil {
			x.token = pair["accessToken"].(string)
		}
		return x
	}
	member := login("9876543211", created["temporaryPassword"], 200)
	filtered := member.call("GET", roster+"?search=West&role=MEMBER", "", 200)["data"].([]any)
	if len(filtered) != 0 {
		t.Fatal(filtered)
	}
	filtered = member.call("GET", roster+"?search=3211&role=MEMBER", "", 200)["data"].([]any)
	if len(filtered) != 1 || filtered[0].(map[string]any)["temporaryPassword"] != nil {
		t.Fatal(filtered)
	}
	admin.call("PATCH", path, `{"phone":"9876543210"}`, 409)
	updated := admin.call("PATCH", path, `{"phone":"9876543212","fullName":"नवीन","role":"COLLECTOR","area":""}`, 200)["data"].(map[string]any)
	if updated["area"] != nil || updated["fullName"] != "नवीन" || updated["role"] != "COLLECTOR" {
		t.Fatal(updated)
	}
	login("9876543211", created["temporaryPassword"], 401)
	admin.post(path+"/deactivate", "", 200)
	member.call("GET", roster, "", 403)
	admin.post(path+"/reset-login", "", 403)
	admin.post(path+"/reactivate", "", 200)
	member.call("GET", path, "", 200)
	reset := admin.post(path+"/reset-login", "", 200)
	member.call("GET", "auth/me", "", 401)
	login("9876543212", created["temporaryPassword"], 401)
	login("9876543212", reset["temporaryPassword"], 200)
	if _, err := p.Exec(t.Context(), `UPDATE mandals SET paid_through=current_date+1 WHERE id='mnd_two'`); err != nil {
		t.Fatal(err)
	}
	other := "mandals/mnd_two/members"
	linked := admin.post(other, `{"phone":"9876543212","fullName":"Wrong","role":"MEMBER"}`, 200)
	if linked["temporaryPassword"] != nil || linked["fullName"] != "नवीन" {
		t.Fatal("existing credentials or identity exposed/changed")
	}
	admin.post(other+"/"+linked["id"].(string)+"/reset-login", "", 403)
	admin.post(path+"/reset-login", "", 403)
	admin.call("PATCH", path, `{"phone":"9876543222"}`, 403)
}

// Only mm_1's login was created by its mandal. The treasurer already had an
// account when they were added, so nobody else may open or rename it.
func TestImportedLoginOwnership(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin := c.login("admin")
	admin.post(roster+"/mm_2/reset-login", "", 403)
	admin.call("PATCH", roster+"/mm_2", `{"phone":"9876543299"}`, 403)
	admin.call("PATCH", roster+"/mm_2", `{"fullName":"Someone"}`, 403)
	c.login("treasurer")
	admin.post(roster+"/mm_1/reset-login", "", 200)
	// A membership added without saying who owns the login is not managed.
	if _, err := p.Exec(t.Context(), `INSERT INTO accounts(id,full_name,username,password_hash,language)
 SELECT 'usr_x','X','x',password_hash,'en' FROM accounts WHERE id='usr_t'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(t.Context(), `INSERT INTO memberships(id,mandal_id,account_id,role,active,preferred) VALUES('mm_x','mnd_one','usr_x','MEMBER',true,true)`); err != nil {
		t.Fatal(err)
	}
	admin.post(roster+"/mm_x/reset-login", "", 403)
}

func TestMemberCash(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin, collector, treasurer := c.login("admin"), c.login("collector"), c.login("treasurer")
	if _, err := p.Exec(t.Context(), "INSERT INTO balances(festival_id) VALUES ('fest_one')"); err != nil {
		t.Fatal(err)
	}
	const base = "festivals/fest_one/"
	collector.post(base+"donations", `{"clientId":"cash","donorName":"Donor","area":"A","paymentMode":"CASH","receiptType":"DIGITAL","amountPaise":50013}`, 200)
	const path = roster + "/mm_1"
	admin.post(path+"/deactivate", "", 409)
	admin.call("PATCH", path, `{"role":"MEMBER"}`, 409)
	h := collector.post(base+"handovers", `{"clientId":"sent","recipientId":"usr_t","amountPaise":50013}`, 200)
	admin.post(roster+"/mm_2/deactivate", "", 409)
	admin.call("PATCH", roster+"/mm_2", `{"role":"COLLECTOR"}`, 409)
	detail := admin.call("GET", path, "", 200)["data"].(map[string]any)
	if detail["cashPending"] != 500.13 || detail["collectedAmount"] != 500.13 {
		t.Fatal(detail)
	}
	treasurer.post(base+"handovers/"+h["id"].(string)+"/decision", `{"status":"ACCEPTED","pin":"1234"}`, 200)
	data := treasurer.call("GET", path+"/financial-summary?festivalId=fest_one", "", 200)["data"].(map[string]any)
	if data["cashPending"] != float64(0) || data["cashSubmitted"] != 500.13 || data["receiptCount"] != float64(1) || len(data["recentHandovers"].([]any)) != 1 {
		t.Fatal(data)
	}
	admin.post(path+"/deactivate", "", 200)
}

func TestMemberConcurrentAdminRemoval(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin, other := c.login("admin"), c.login("treasurer")
	admin.call("PATCH", roster+"/mm_2", `{"role":"ADMIN"}`, 200)
	done := make(chan int, 2)
	remove := func(actor client, id string) {
		r := httptest.NewRequest("POST", "/api/v2/"+roster+"/"+id+"/deactivate", nil)
		r.Header.Set("Authorization", "Bearer "+actor.token)
		w := httptest.NewRecorder()
		actor.h.ServeHTTP(w, r)
		done <- w.Code
	}
	go remove(admin, "mm_3")
	go remove(other, "mm_2")
	a, b := <-done, <-done
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("expected one successful removal and one conflict, got %d and %d", a, b)
	}
}
