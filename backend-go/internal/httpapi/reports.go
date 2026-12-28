package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"mandalhisab/internal/input"
)

// Every report returns the same shape: labelled rows, grouped where useful.
// $2 and $3 are optional first and last days in Indian time.
const donationDays = ` AND ($2='' OR (created_at AT TIME ZONE 'Asia/Kolkata')::date>=$2::date) AND ($3='' OR (created_at AT TIME ZONE 'Asia/Kolkata')::date<=$3::date)`
const expenseDays = ` AND ($2='' OR spent_on>=$2::date) AND ($3='' OR spent_on<=$3::date)`
const incomeDays = ` AND ($2='' OR received_on>=$2::date) AND ($3='' OR received_on<=$3::date)`

var reportQueries = map[string]string{
	"collections": `SELECT 'paymentMode' g,payment_mode l,sum(amount_paise) a,count(*) n FROM donations WHERE festival_id=$1 AND cancelled_at IS NULL` + donationDays + ` GROUP BY payment_mode
 UNION ALL SELECT 'area',area,sum(amount_paise),count(*) FROM donations WHERE festival_id=$1 AND cancelled_at IS NULL` + donationDays + ` GROUP BY area`,
	"expenses": `SELECT 'category' g,category l,sum(amount_paise) a,count(*) n FROM expenses WHERE festival_id=$1` + expenseDays + ` GROUP BY category
 UNION ALL SELECT 'status',state,sum(amount_paise),count(*) FROM expenses WHERE festival_id=$1` + expenseDays + ` GROUP BY state`,
	"collectors": `SELECT 'collector' g,u.full_name l,sum(amount_paise) a,count(*) n FROM donations d JOIN accounts u ON u.id=d.collector_id
 WHERE festival_id=$1 AND cancelled_at IS NULL` + donationDays + ` GROUP BY u.id,u.full_name`,
	"income-expense": `SELECT 'total' g,'VARGANI' l,coalesce(sum(amount_paise),0) a,count(*) n FROM donations WHERE festival_id=$1 AND cancelled_at IS NULL` + donationDays + `
 UNION ALL SELECT 'total','OTHER_INCOME',coalesce(sum(amount_paise),0),count(*) FROM other_income WHERE festival_id=$1` + incomeDays + `
 UNION ALL SELECT 'total','EXPENSES',-coalesce(sum(amount_paise),0),count(*) FROM expenses WHERE festival_id=$1 AND state='PAID'` + expenseDays,
	"cash": `SELECT 'balance' g,l,a,0::bigint n FROM balances CROSS JOIN LATERAL (VALUES('CASH_COLLECTORS',collector_cash),('CASH_TREASURER',treasurer_cash),('BANK',bank),('UPI',upi)) v(l,a)
 WHERE festival_id=$1 AND $2='' AND $3=''`,
	"receipt-books": `SELECT 'book' g,b.book_number||coalesce(' · '||u.full_name,'') l,0::bigint a,next_no-first_no n FROM receipt_books b LEFT JOIN accounts u ON u.id=assigned_to
 WHERE festival_id=$1 AND $2='' AND $3=''`,
}

func period(r *http.Request) (string, string, error) {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	var bad input.Issues
	for name, v := range map[string]string{"from": from, "to": to} {
		if v != "" {
			bad.Add(name, input.CheckDate(v))
		}
	}
	if from != "" && to != "" && to < from {
		bad.Add("to", "The end date must not be before the start date.")
	}
	if len(bad) > 0 {
		return "", "", reject(bad)
	}
	return from, to, nil
}

func (a *api) registerReports(mux *http.ServeMux) {
	const base = "/api/v2/festivals/{festival}/"
	mux.Handle("GET "+base+"reports/{type}", a.endpoint(a.readFunds(managers, func(r *http.Request, v fundView) (any, error) {
		kind := r.PathValue("type")
		query, ok := reportQueries[kind]
		if !ok {
			return nil, &problem{404, "NOT_FOUND", "Unknown report."}
		}
		from, to, err := period(r)
		if err != nil {
			return nil, err
		}
		if (kind == "cash" || kind == "receipt-books") && from+to != "" {
			return nil, reject(input.Issues{{Field: "from", Issue: "This report always shows the current state."}})
		}
		rows, err := v.list(r.Context(), `SELECT json_build_object('group',g,'label',l,'amountPaise',a,'count',n) FROM (`+query+`) q ORDER BY g,abs(a) DESC,l`, v.festival, from, to)
		return map[string]any{"type": kind, "from": from, "to": to, "rows": rows}, err
	}), true))
	export := func(name string, access audience, header []string, query string) {
		mux.HandleFunc("GET "+base+name+"/export", func(w http.ResponseWriter, r *http.Request) {
			uid, err := a.auth.Resolve(r.Context(), bearer(r))
			var out any
			if err == nil {
				out, err = a.readRecords(access, func(r *http.Request, v fundView) (any, error) {
					from, to, err := period(r)
					if err != nil {
						return nil, err
					}
					args := []any{v.festival, from, to}
					if name == "donations" {
						args = append(args, v.user, v.mandal)
					}
					return v.list(r.Context(), query, args...)
				})(r, uid)
			}
			if err != nil {
				a.fail(w, r, err)
				return
			}
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, name))
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte("\xEF\xBB\xBF")) // Excel needs this mark to read Marathi
			c := csv.NewWriter(w)
			c.Write(header)
			for _, raw := range out.([]json.RawMessage) {
				var cells []string
				if json.Unmarshal(raw, &cells) == nil {
					for i := range cells {
						cells[i] = cell(cells[i])
					}
					c.Write(cells)
				}
			}
			c.Flush()
		})
	}
	export("donations", depositors, []string{"Receipt", "Date", "Donor", "Mobile", "Area", "Amount", "Payment mode", "Status"},
		`SELECT json_build_array(receipt_number::text,(created_at AT TIME ZONE 'Asia/Kolkata')::date::text,donor_name,coalesce(mobile,''),area,
 trim(to_char(amount_paise/100.0,'FM999999999990.00')),payment_mode,CASE WHEN cancelled_at IS NULL THEN 'ISSUED' ELSE 'CANCELLED' END)
 FROM donations WHERE festival_id=$1`+donationDays+` AND (collector_id=$4 OR EXISTS(SELECT 1 FROM memberships
 WHERE mandal_id=$5 AND account_id=$4 AND active AND role IN ('ADMIN','TREASURER','SUPER_ADMIN'))) ORDER BY receipt_number`)
	export("expenses", managers, []string{"Date", "Title", "Category", "Paid to", "Amount", "Payment mode", "Status"},
		`SELECT json_build_array(spent_on::text,title,category,coalesce(paid_to,''),trim(to_char(amount_paise/100.0,'FM999999999990.00')),payment_mode,state)
 FROM expenses WHERE festival_id=$1`+expenseDays+` ORDER BY spent_on,created_at,id`)
}

// cell stops spreadsheet programs from running text as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
