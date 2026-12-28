package httpapi_test

import (
	"fmt"
	"mandalhisab/internal/httpapi"
	"strings"
	"testing"
)

func TestBooksAndSignatures(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin, collector, treasurer := c.login("admin"), c.login("collector"), c.login("treasurer")
	if _, err := p.Exec(t.Context(), "UPDATE accounts SET pin_hash=(SELECT pin_hash FROM accounts WHERE id='usr_t') WHERE id='usr_admin'"); err != nil {
		t.Fatal(err)
	}
	f := admin.post("mandals/mnd_one/festivals", `{"name":"Festival","year":"2028","startDate":"2028-09-01","endDate":"2028-09-10"}`, 200)
	base := "festivals/" + f["id"].(string) + "/"
	book := `{"bookNumber":"A","startNumber":1,"endNumber":2,"assignedToId":"usr_c"}`
	collector.post(base+"receipt-books", book, 403)
	id := admin.post(base+"receipt-books", book, 200)["id"].(string)
	admin.post(base+"receipt-books", strings.Replace(book, "A", "B", 1), 409)
	path := base + "receipt-books/" + id
	collector.call("GET", path, "", 200)
	admin.call("PATCH", path, `{"status":"LOST"}`, 200)
	donate := fmt.Sprintf(`{"clientId":"sale1","donorName":"Donor","area":"North","amountPaise":1500,"receiptType":"BOOK","bookId":%q,"paymentMode":"CASH"}`, id)
	collector.post(base+"donations", donate, 409)
	admin.call("PATCH", path, `{"status":"ACTIVE"}`, 200)
	admin.post(base+"donations", donate, 409)
	for _, n := range []int{1, 1, 2, 2, 3} {
		want := 200
		if n == 3 {
			want = 409
		}
		row := collector.post(base+"donations", strings.Replace(donate, "sale1", fmt.Sprintf("sale%d", n), 1), want)
		if want == 200 && row["receiptNumber"] != float64(n) {
			t.Fatal(row)
		}
	}
	digital := `{"clientId":"digital","donorName":"Dev","area":"East","amountPaise":100,"receiptType":"DIGITAL","paymentMode":"UPI"}`
	if admin.post(base+"donations", digital, 200)["receiptNumber"] != 3.0 {
		t.Fatal("digital sequence")
	}
	report := base + "reports/final-hisab"
	get := func() map[string]any { return admin.call("GET", report, "", 200)["data"].(map[string]any) }
	sign := func(role string) string {
		return fmt.Sprintf(`{"revision":%.0f,"role":%q,"pin":"1234"}`, get()["revision"], role)
	}
	president := sign("PRESIDENT")
	treasurer.post(report+"/sign", president, 403)
	admin.post(report+"/sign", president, 200)
	admin.post(report+"/sign", sign("TREASURER"), 409)
	collector.post(base+"donations", strings.Replace(digital, "digital", "next", 1), 200)
	admin.post(report+"/sign", president, 409)
	if get()["presidentId"] != nil {
		t.Fatal("stale signature")
	}
	admin.post(report+"/sign", sign("PRESIDENT"), 200)
	treasurer.post(report+"/sign", sign("TREASURER"), 200)
	if get()["isLocked"] != true || get()["closingPaise"] != 3200.0 {
		t.Fatal(get())
	}
	collector.post(base+"donations", digital, 409)
	unlock := fmt.Sprintf(`{"revision":%.0f,"reason":"Correction","pin":"1234"}`, get()["revision"])
	admin.post(report+"/unlock", unlock, 403)
	if _, err := p.Exec(t.Context(), "UPDATE memberships SET role='SUPER_ADMIN' WHERE id='mm_3'"); err != nil {
		t.Fatal(err)
	}
	admin.post(report+"/unlock", unlock, 200)
	if get()["isLocked"] != false || len(get()["previous"].([]any)) != 2 {
		t.Fatal(get())
	}
}
