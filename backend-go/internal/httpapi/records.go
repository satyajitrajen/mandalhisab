package httpapi

import (
	"encoding/json"
	"mandalhisab/internal/finance"
	"net/http"
)

func (a *api) registerRecords(mux *http.ServeMux) {
	const root = "/api/v2/festivals/{festival}/"
	s := finance.Service{Pool: a.pool}
	mux.Handle("POST "+root+"receipt-books", a.endpoint(post(s.CreateBook), true))
	mux.Handle("PATCH "+root+"receipt-books/{id}", a.endpoint(func(r *http.Request, uid string) (any, error) {
		var body struct{ AssignedToID, Status string }
		if decode(r, &body) != nil {
			return nil, invalid
		}
		p, err := s.ChangeBook(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, r.PathValue("id"), body.AssignedToID, body.Status)
		return p, financeError(err)
	}, true))
	for _, route := range []struct {
		path   string
		access audience
		query  string
	}{
		{"receipt-books", members, `SELECT json_build_object('id',b.id,'bookNumber',book_number,'startNumber',first_no,'endNumber',last_no,
 'nextNumber',CASE WHEN next_no<=last_no THEN next_no END,'used',next_no-first_no,'assignedToId',assigned_to,'assignedTo',u.full_name,'status',status)
 FROM receipt_books b LEFT JOIN accounts u ON u.id=assigned_to WHERE festival_id=$1 AND ($2='' OR b.id=$2) ORDER BY first_no`},
		{"donations", depositors, `SELECT json_build_object('id',d.id,'donorName',donor_name,'area',area,'amountPaise',amount_paise,
 'collectorId',collector_id,'collectorName',(SELECT full_name FROM accounts WHERE id=d.collector_id),'receiptNumber',receipt_number,'bookId',book_id,'paymentMode',payment_mode,
 'createdAt',created_at,'mobileNumber',mobile,'address',address,'notes',notes,'cancelReason',cancel_reason,'hasSignature',signature_file IS NOT NULL,'status',CASE WHEN cancelled_at IS NULL THEN 'ISSUED' ELSE 'CANCELLED' END)
 FROM donations d WHERE festival_id=$1 AND ($2='' OR d.id=$2)
 AND (collector_id=$3 OR EXISTS(SELECT 1 FROM memberships WHERE mandal_id=$4 AND account_id=$3 AND active AND role IN ('ADMIN','TREASURER','SUPER_ADMIN'))) ORDER BY created_at DESC,id`},
		{"expenses", managers, `SELECT json_build_object('id',id,'title',title,'amountPaise',amount_paise,'paymentMode',payment_mode,'status',state,'createdAt',created_at,'authorId',author_id,
 'category',category,'paidTo',paid_to,'date',spent_on,'notes',notes,'billPendingReason',bill_pending_reason,'hasBill',bill_file IS NOT NULL)
 FROM expenses WHERE festival_id=$1 AND ($2='' OR id=$2) ORDER BY created_at DESC,id`},
	} {
		read := a.endpoint(a.readRecords(route.access, func(r *http.Request, v fundView) (any, error) {
			id := r.PathValue("id")
			args := []any{v.festival, id}
			if route.path == "donations" {
				args = append(args, v.user, v.mandal)
			}
			records, err := v.list(r.Context(), route.query, args...)
			if err != nil || id == "" {
				return records, err
			}
			if len(records) == 0 {
				return nil, financeError(finance.NotFound)
			}
			return records[0], nil
		}), true)
		mux.Handle("GET "+root+route.path, read)
		mux.Handle("GET "+root+route.path+"/{id}", read)
	}
	mux.Handle("GET "+root+"reports/overview", a.endpoint(a.readFunds(managers, dashboard), true))
	mux.Handle("GET "+root+"reports/final-hisab", a.endpoint(a.readFunds(managers, hisab), true))
	mux.Handle("POST "+root+"reports/final-hisab/sign", a.endpoint(a.withPinLimit(a.sign(false)), true))
	mux.Handle("POST "+root+"reports/final-hisab/unlock", a.endpoint(a.withPinLimit(a.sign(true)), true))
}

func hisab(r *http.Request, v fundView) (any, error) {
	var out json.RawMessage
	err := v.tx.QueryRow(r.Context(), `SELECT json_build_object('revision',f.revision,'isLocked',f.locked,'presidentId',h.president,'treasurerId',h.treasurer,
 'presidentName',(SELECT full_name FROM accounts WHERE id=h.president),'treasurerName',(SELECT full_name FROM accounts WHERE id=h.treasurer),
 'openingPaise',t.opening_paise,'collectionPaise',t.collection_paise,'otherIncomePaise',t.other_income_paise,'expensesPaise',t.paid_expenses_paise,'closingPaise',t.closing_paise,
 'previous',coalesce((SELECT json_agg(json_build_object('revision',revision,'totals',totals,'presidentId',president,'treasurerId',treasurer,'reason',reason) ORDER BY revision DESC)
 FROM hisab_versions WHERE festival_id=f.id AND revision<f.revision),'[]'))
 FROM festivals f JOIN festival_totals t ON t.festival_id=f.id LEFT JOIN hisab_versions h ON h.festival_id=f.id AND h.revision=f.revision WHERE f.id=$1`, v.festival).Scan(&out)
	return out, err
}
func (a *api) sign(unlock bool) handler {
	return func(r *http.Request, uid string) (any, error) {
		var b finance.Signature
		if decode(r, &b) != nil {
			return nil, invalid
		}
		result, err := (finance.Service{Pool: a.pool}).Sign(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, b, unlock)
		return result, financeError(err)
	}
}
