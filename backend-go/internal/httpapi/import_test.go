package httpapi_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/importer"
)

const oldMoney = `,
"mandal_areas":[{"id":"ar1","mandal_id":"mnd_one","name":"पेठ","ward_number":"4","created_at":"2025-01-01T00:00:00+05:30"}],
"receipt_books":[{"id":"bk1","festival_id":"fest_one","book_number":"1","start_number":101,"end_number":150,"assigned_to_user_id":"usr_c","status":"ACTIVE","used_count":1},
 {"id":"bk2","festival_id":"fest_one","book_number":"1","start_number":201,"end_number":250,"assigned_to_user_id":"","status":"ACTIVE","used_count":0}],
"vargani_entries":[
 {"id":"v1","festival_id":"fest_one","receipt_number":1,"donor_name":"दाता","amount":"500.10","payment_mode":"CASH","area":"पेठ","collector_id":"usr_c","is_cancelled":false,"client_uuid":"same","signature_url":"https://old.example/storage/signatures/a.png","created_at":"2026-09-15T23:30:00+05:30"},
 {"id":"v2","festival_id":"fest_one","receipt_number":2,"donor_name":"B","amount":"70","payment_mode":"UPI","area":"","collector_id":"usr_c","is_cancelled":true,"cancelled_at":"2026-09-16T10:00:00+05:30","client_uuid":"same","created_at":"2026-09-16T09:00:00+05:30"},
 {"id":"v3","festival_id":"fest_one","receipt_number":101,"donor_name":"C","amount":"30.00","payment_mode":"CHEQUE","area":"","collector_id":"usr_t","receipt_book_id":"bk1","is_cancelled":false,"signature_url":"signatures/gone.png","created_at":"2026-09-16T09:30:00+05:30"}],
"expense_entries":[
 {"id":"e1","festival_id":"fest_one","title":"Mandap","category":"STAGE_MANDAP","amount":"100.05","payment_mode":"CASH","paid_to":"R","date":"2026-09-17","status":"PAID","bill_url":"bills/fest_one/b.pdf","created_by_user_id":"usr_t","created_at":"2026-09-17T09:00:00+05:30"},
 {"id":"e2","festival_id":"fest_one","title":"Later","category":"MISCELLANEOUS","amount":"9999","payment_mode":"CASH","date":"2026-09-17","status":"PENDING","created_by_user_id":"usr_t","created_at":"2026-09-17T09:00:00+05:30"}],
"cash_handovers":[{"id":"h1","festival_id":"fest_one","from_user_id":"usr_c","to_user_id":"usr_t","amount":"300","status":"VERIFIED_ACCEPTED","verified_at":"2026-09-16T12:00:00+05:30","created_at":"2026-09-16T11:00:00+05:30"},
 {"id":"h2","festival_id":"fest_one","from_user_id":"usr_c","to_user_id":"usr_t","amount":"10","status":"REJECTED","created_at":"2026-09-16T11:00:00+05:30"}],
"other_income":[{"id":"o1","festival_id":"fest_one","title":"Ad","amount":"50","date":"2026-09-16","created_by_user_id":"usr_t","created_at":"2026-09-16T13:00:00+05:30"}],
"bank_accounts":[{"id":"k1","festival_id":"fest_one","bank_name":"Bank","account_number":"123456789012","ifsc":"MAHB0000001","account_type":"SAVINGS","is_active":true,"created_at":"2026-09-16T13:00:00+05:30"}],
"fund_transfers":[{"id":"t1","festival_id":"fest_one","from_bucket":"CASH_TREASURER","to_bucket":"BANK","bank_account_id":"k1","amount":"20","created_by_user_id":"usr_t","created_at":"2026-09-16T14:00:00+05:30"}],
"festival_balances":[{"festival_id":"fest_one","cash_treasurer":"229.95","cash_collectors":"200.10","bank":"50.00","upi":"0.00"}],
"receipt_sequences":[{"festival_id":"fest_one","next_number":3}],
"final_hisab_audits":[{"festival_id":"fest_one","president_user_id":"usr_admin","president_signed_at":"2026-09-25T10:00:00+05:30","treasurer_user_id":"usr_t","treasurer_signed_at":"2026-09-25T11:00:00+05:30"}],
"account_deletion_requests":[{"id":"r1","user_id":"usr_c","scheduled_for":"2099-01-01T00:00:00+05:30","created_at":"2026-09-24T00:00:00+05:30"}]
}`

func withMoney(t *testing.T, change ...string) string {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.TrimSuffix(strings.TrimSpace(string(raw)), "}") + oldMoney
	return strings.NewReplacer(append([]string{`"opening_balance":"0.00"`, `"opening_balance":"1000.00"`}, change...)...).Replace(s)
}

func TestImportMoney(t *testing.T) {
	p := database(t)
	files := fstest.MapFS{"public/signatures/a.png": {Data: picture(5)}, "bills/fest_one/b.pdf": {Data: []byte("%PDF-1.4\nold")}}
	report, err := importer.Load(t.Context(), p, strings.NewReader(withMoney(t)), files)
	if err != nil {
		t.Fatal(err)
	}
	if m := report.Money; m.Reconciled != 1 || len(m.Unreconciled) != 0 || m.Files != 2 || m.MissingFiles != 1 || m.Donations != 3 {
		t.Fatalf("%+v", m)
	}
	h := httpapi.New(p)
	treasurer, collector := client{t, h, ""}.login("treasurer"), client{t, h, ""}.login("collector")
	const f = "festivals/fest_one/"
	// The opening balance joins the treasurer's cash.
	if got := funds(treasurer, f); got != "20010 122995 5000 0" {
		t.Error(got)
	}
	d := treasurer.call("GET", f+"reports/final-hisab", "", 200)["data"].(map[string]any)
	if d["closingPaise"] != 148005.0 {
		t.Error(d)
	}
	if got := raw(treasurer, "GET", f+"expenses/e1/bill", nil, 200).Body.String(); got != "%PDF-1.4\nold" {
		t.Error(got)
	}
	raw(collector, "GET", f+"donations/v1/signature", nil, 200)
	var sum string
	if err = p.QueryRow(t.Context(), "SELECT concat_ws(' ',sum(collector_delta),sum(treasurer_delta),sum(bank_delta),sum(upi_delta),count(*)) FROM ledger").Scan(&sum); err != nil || sum != "20010 122995 5000 0 9" {
		t.Error(sum, err)
	}
	// New entries continue the old numbering, on paper and digitally.
	give := func(c client, id, extra string) float64 {
		out := c.post(f+"donations", `{"clientId":"`+id+`","donorName":"N","area":"A","amountPaise":100,"paymentMode":"UPI",`+extra+`}`, 200)
		return out["receiptNumber"].(float64)
	}
	if n := give(treasurer, "n1", `"receiptType":"DIGITAL"`); n != 3 {
		t.Error(n)
	}
	if n := give(collector, "n2", `"receiptType":"BOOK","bookId":"bk1"`); n != 102 {
		t.Error(n)
	}
	collector.post(f+"handovers", `{"clientId":"x1","recipientId":"usr_t","amountPaise":20011}`, 409)
	collector.post(f+"handovers", `{"clientId":"x2","recipientId":"usr_t","amountPaise":20010}`, 200)
	if me := collector.call("GET", "auth/me", "", 200)["data"].(map[string]any); me["accountDeletion"] == nil {
		t.Error("the scheduled deletion was dropped")
	}
}

func TestImportMoneyProblems(t *testing.T) {
	t.Run("different balance", func(t *testing.T) {
		p := database(t)
		report, err := importer.Load(t.Context(), p, strings.NewReader(withMoney(t, `"cash_treasurer":"229.95"`, `"cash_treasurer":"229.94"`)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if m := report.Money; m.Reconciled != 0 || len(m.Unreconciled) != 1 || m.Unreconciled[0].Records[1] != 22995 || m.Unreconciled[0].Laravel[1] != 22994 {
			t.Fatalf("%+v", m)
		}
		// Old records stay readable, and nothing new can be posted on top.
		c := client{t, httpapi.New(p), ""}.login("treasurer")
		if got := rows(t, c.call("GET", "festivals/fest_one/donations", "", 200)); len(got) != 3 {
			t.Error(got)
		}
		c.post("festivals/fest_one/other-income", `{"clientId":"i1","title":"x","amountPaise":1,"date":"2026-10-11"}`, 409)
	})
	t.Run("locked", func(t *testing.T) {
		p := database(t)
		if _, err := importer.Load(t.Context(), p, strings.NewReader(withMoney(t, `"is_locked":false`, `"is_locked":true`)), nil); err != nil {
			t.Fatal(err)
		}
		c := client{t, httpapi.New(p), ""}.login("treasurer")
		d := c.call("GET", "festivals/fest_one/reports/final-hisab", "", 200)
		if raw, _ := json.Marshal(d); !strings.Contains(string(raw), `"presidentId":"usr_admin"`) {
			t.Error("old signatures are missing", string(raw))
		}
		c.post("festivals/fest_one/other-income", `{"clientId":"i1","title":"x","amountPaise":1,"date":"2026-10-11"}`, 409)
	})
	t.Run("refused", func(t *testing.T) {
		p := database(t)
		for _, change := range [][]string{
			{`"collector_id":"usr_c"`, `"collector_id":"nobody"`}, {`"amount":"500.10"`, `"amount":"-500.10"`}, {`"payment_mode":"CHEQUE"`, `"payment_mode":"GOLD"`},
			{`"date":"2026-09-17"`, `"date":"soon"`}, {`"mandal_areas":`, `"mandal_areas":null,"x":`}, {`"status":"REJECTED"`, `"status":"LOST"`},
		} {
			if _, err := importer.Load(t.Context(), p, strings.NewReader(withMoney(t, change...)), nil); err == nil {
				t.Error("accepted", change)
			}
		}
		var n int
		if err := p.QueryRow(t.Context(), "SELECT count(*) FROM accounts").Scan(&n); err != nil || n != 0 {
			t.Error("partial import", n, err)
		}
	})
}
