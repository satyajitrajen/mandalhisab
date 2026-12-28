package httpapi_test

import (
	"fmt"
	"testing"

	"mandalhisab/internal/httpapi"
)

// Exercise the same API with each membership, including operations hidden
// from that role in Flutter. Each case gets its own PostgreSQL schema.
func TestRoleMatrix(t *testing.T) {
	for _, tc := range []struct {
		role            string
		manage, collect int
	}{
		{"SUPER_ADMIN", 200, 200}, {"ADMIN", 200, 200}, {"TREASURER", 200, 200},
		{"COLLECTOR", 403, 200}, {"MEMBER", 403, 403},
	} {
		t.Run(tc.role, func(t *testing.T) {
			p := database(t)
			seed(t, p)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := p.Exec(t.Context(), query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec("UPDATE memberships SET role=$1 WHERE id='mm_3'", tc.role)
			exec("UPDATE accounts SET pin_hash=(SELECT pin_hash FROM accounts WHERE id='usr_t') WHERE id='usr_admin'")
			c := client{t, httpapi.New(p), ""}
			treasurer, sender := c.login("treasurer"), c.login("collector")
			login := c.post("auth/login", `{"usernameOrPhone":"admin","password":"TestPass!234"}`, 200)
			actor := c
			actor.token = actor.post("auth/token/refresh", fmt.Sprintf(`{"refreshToken":%q}`, login["refreshToken"]), 200)["accessToken"].(string)
			actor.call("GET", "mandals", "", 200)
			actor.post("mandals/mnd_one/select", "", 200)
			profile := actor.call("GET", "auth/me", "", 200)["data"].(map[string]any)
			if profile["mandals"].([]any)[0].(map[string]any)["role"] != tc.role {
				t.Fatal("wrong role")
			}
			const festivals = "mandals/mnd_one/festivals"
			const festival = `{"name":"Matrix","year":"2028","startDate":"2028-09-01","endDate":"2028-09-10"}`
			actor.call("GET", festivals, "", 200)
			actor.post(festivals, festival, tc.manage)
			id := treasurer.post(festivals, festival, 200)["id"].(string)
			base := "festivals/" + id + "/"
			actor.call("GET", base+"dashboard", "", 200)
			for _, path := range []string{"funds", "ledger", "handovers"} {
				actor.call("GET", base+path, "", tc.manage)
			}
			actor.call("GET", base+"recipients", "", tc.collect)
			actor.call("GET", base+"my-cash", "", tc.collect)
			const donate = `{"clientId":"cash","donorName":"Role donor","area":"A","paymentMode":"CASH","receiptType":"DIGITAL","amountPaise":5000}`
			actor.post(base+"donations", donate, tc.collect)
			actor.post(base+"handovers", `{"clientId":"sent","recipientId":"usr_t","amountPaise":1000,"pin":"1234"}`, tc.collect)
			const upi = `{"clientId":"digital","donorName":"Another","area":"A","paymentMode":"UPI","receiptType":"DIGITAL","amountPaise":5000}`
			receipt := sender.post(base+"donations", upi, 200)["id"].(string)
			actor.call("GET", "public/receipts/"+receipt, "", 200)
			actor.post(base+"donations/"+receipt+"/cancel", `{"reason":"Wrong amount"}`, tc.manage)
			const expense = `{"clientId":"bill","title":"Supplies","paymentMode":"UPI","amountPaise":100,"status":"PENDING"}`
			actor.post(base+"expenses", expense, tc.manage)
			sender.post(base+"donations", `{"clientId":"fund","donorName":"Supplies","area":"B","paymentMode":"UPI","receiptType":"DIGITAL","amountPaise":1000}`, 200)
			bill := treasurer.post(base+"expenses", `{"clientId":"other","title":"Flowers","paymentMode":"UPI","amountPaise":200,"status":"PENDING"}`, 200)
			pay := base + "expenses/" + bill["id"].(string) + "/pay"
			actor.post(pay, "", tc.manage)
			sender.post(base+"donations", `{"clientId":"sender","donorName":"Test","area":"C","paymentMode":"CASH","receiptType":"DIGITAL","amountPaise":1000}`, 200)
			const transfer = `{"clientId":"received","recipientId":"usr_admin","amountPaise":500}`
			sender.post(base+"handovers", transfer, tc.manage)
			other := sender.post(base+"handovers", `{"clientId":"theirs","recipientId":"usr_t","amountPaise":500}`, 200)
			const decision = `{"status":"ACCEPTED","pin":"1234"}`
			wrongRecipient := 403
			if tc.manage == 200 {
				wrongRecipient = 404
				pending := actor.call("GET", base+"handovers", "", 200)["data"].([]any)
				if len(pending) != 1 {
					t.Fatalf("expected just the assigned handover, got %d", len(pending))
				}
				actor.post(base+"handovers/"+pending[0].(map[string]any)["id"].(string)+"/decision", decision, 200)
			}
			actor.post(base+"handovers/"+other["id"].(string)+"/decision", decision, wrongRecipient)
			var count int
			if err := p.QueryRow(t.Context(), "SELECT count(*) FROM ledger WHERE actor_id='usr_admin'").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if want := map[string]int{"MEMBER": 0, "COLLECTOR": 1, "SUPER_ADMIN": 4, "ADMIN": 4, "TREASURER": 4}[tc.role]; count != want {
				t.Fatalf("actor ledger count %d want %d", count, want)
			}
			// The other mandal is paid and has its own ledger. The same user
			// is only a member there, even when privileged in the first one.
			exec("UPDATE mandals SET paid_through=current_date+1 WHERE id='mnd_two'")
			exec("UPDATE memberships SET role='MEMBER' WHERE id='mm_4'")
			exec("INSERT INTO festivals(id,mandal_id,name,year,start_date,end_date,status) VALUES ('foreign_f','mnd_two','Other','2028','2028-09-01','2028-09-12','ACTIVE')")
			exec("INSERT INTO balances(festival_id) VALUES ('foreign_f')")
			actor.post("mandals/mnd_two/select", "", 200)
			actor.call("GET", "festivals/foreign_f/dashboard", "", 200)
			actor.call("GET", "festivals/foreign_f/funds", "", 403)
			actor.post("festivals/foreign_f/donations", donate, 403)
			actor.post("mandals/mnd_two/festivals", festival, 403)
			exec("UPDATE memberships SET active=false WHERE id='mm_4'")
			actor.call("GET", "festivals/foreign_f/dashboard", "", 403)
			actor.post("mandals/mnd_one/select", "", 200)
			actor.call("GET", base+"funds", "", tc.manage)
			// A live session must also lose permissions after demotion.
			exec("UPDATE memberships SET role='MEMBER' WHERE id='mm_3'")
			actor.call("GET", base+"funds", "", 403)
			actor.post(base+"donations", donate, 403)
			actor.post(pay, "", 403)
			exec("UPDATE memberships SET role=$1 WHERE id='mm_3'", tc.role)
			// Recheck authorization using the original token as the account loses access.
			exec("UPDATE festivals SET locked=true WHERE id=$1", id)
			actor.call("GET", base+"dashboard", "", 200)
			actor.post(base+"donations", donate, 409)
			actor.post(pay, "", 409)
			exec("UPDATE mandals SET paid_through=current_date-1 WHERE id='mnd_one'")
			actor.call("GET", festivals, "", 402)
			actor.call("GET", base+"dashboard", "", 402)
			actor.post(base+"donations", donate, 402)
			exec("UPDATE memberships SET active=false WHERE id='mm_3'")
			actor.post("mandals/mnd_one/select", "", 403)
			actor.call("GET", festivals, "", 403)
			for _, path := range []string{"dashboard", "funds", "ledger", "recipients", "handovers"} {
				actor.call("GET", base+path, "", 403)
			}
			actor.post(base+"donations", donate, 403)
			actor.post(pay, "", 403)
			actor.post("auth/logout", "", 200)
			actor.call("GET", "auth/me", "", 401)
		})
	}
}
