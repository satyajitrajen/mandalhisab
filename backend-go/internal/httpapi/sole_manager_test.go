package httpapi_test

import (
	"strings"
	"testing"

	"mandalhisab/internal/httpapi"
)

func TestSoleManager(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	collector, treasurer := c.login("collector"), c.login("treasurer")
	f := newFestival(treasurer, "0")
	donation := `{"clientId":"d1","donorName":"Donor","area":"A","paymentMode":"CASH","receiptType":"DIGITAL","amountPaise":50000}`
	treasurer.post(f+"donations", donation, 200)
	collector.post(f+"donations", strings.Replace(donation, `"d1"`, `"d2"`, 1), 200)
	own := `{"clientId":"own","recipientId":"usr_t","amountPaise":30000,"pin":"1234"}`
	listed := func() bool {
		for _, r := range rows(t, treasurer.call("GET", f+"recipients", "", 200)) {
			if r.(map[string]any)["id"] == "usr_t" {
				return true
			}
		}
		return false
	}
	exec := func(query string) {
		t.Helper()
		if _, err := p.Exec(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}

	// The admin has no PIN and still counts as a second manager.
	exec("UPDATE accounts SET pin_hash=NULL WHERE id='usr_admin'")
	treasurer.post(f+"handovers", own, 403)
	if listed() {
		t.Fatal("listed beside another manager")
	}

	exec("UPDATE memberships SET active=false,preferred=false WHERE mandal_id='mnd_one' AND account_id='usr_admin'")
	if !listed() {
		t.Fatal("sole manager not listed")
	}
	treasurer.post(f+"handovers", strings.Replace(own, `,"pin":"1234"`, "", 1), 403)
	treasurer.post(f+"handovers", strings.Replace(own, "1234", "9999", 1), 403)
	collector.post(f+"handovers", strings.Replace(own, "usr_t", "usr_c", 1), 403)
	// The collector's 50000 is in the same pool but is not the treasurer's.
	treasurer.post(f+"handovers", strings.Replace(own, "30000", "50001", 1), 409)
	if got := funds(treasurer, f); got != "100000 0 0 0" {
		t.Fatal(got)
	}

	first := treasurer.post(f+"handovers", own, 200)
	if again := treasurer.post(f+"handovers", own, 200); first["status"] != "ACCEPTED" || again["id"] != first["id"] {
		t.Fatal(first, again)
	}
	treasurer.post(f+"handovers", strings.Replace(own, `"own"`, `"more"`, 1), 409) // only 20000 is left
	if got := funds(treasurer, f); got != "70000 30000 0 0" {
		t.Fatal(got)
	}
	var entries, decided int
	if err := p.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM ledger WHERE kind='HANDOVER' AND reference_id=$1 AND actor_id='usr_t' AND treasurer_delta=30000 AND collector_delta=-30000),
 (SELECT count(*) FROM cash_handovers WHERE id=$1 AND decided_at IS NOT NULL)`, first["id"]).Scan(&entries, &decided); err != nil || entries != 1 || decided != 1 {
		t.Fatal(entries, decided, err)
	}
	treasurer.post(f+"expenses", `{"clientId":"e1","title":"Flowers","paymentMode":"CASH","status":"PAID","amountPaise":30000}`, 200)
}
