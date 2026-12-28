package httpapi

import (
	"net/http"

	"mandalhisab/internal/finance"
)

func (a *api) registerFunds(mux *http.ServeMux) {
	s := finance.Service{Pool: a.pool}
	const base = "/api/v2/festivals/{festival}/"
	list := func(query string) http.HandlerFunc {
		return a.endpoint(a.readRecords(managers, func(r *http.Request, v fundView) (any, error) {
			return v.list(r.Context(), query, v.festival)
		}), true)
	}
	mux.Handle("GET "+base+"handovers/{id}", a.endpoint(a.readRecords(depositors, handover), true))
	mux.Handle("POST "+base+"other-income", a.endpoint(post(s.Receive), true))
	mux.Handle("GET "+base+"other-income", list(`SELECT json_build_object('id',id,'title',title,'amountPaise',amount_paise,'paymentMode',payment_mode,
 'date',received_on,'notes',notes,'authorId',author_id,'createdAt',created_at) FROM other_income WHERE festival_id=$1 ORDER BY received_on DESC,created_at DESC,id`))
	mux.Handle("POST "+base+"transfers", a.endpoint(post(s.Move), true))
	mux.Handle("GET "+base+"transfers", list(`SELECT json_build_object('id',id,'fromBucket',from_bucket,'toBucket',to_bucket,'bankAccountId',bank_account_id,
 'amountPaise',amount_paise,'notes',notes,'authorId',author_id,'createdAt',created_at) FROM fund_transfers WHERE festival_id=$1 ORDER BY created_at DESC,id`))
	mux.Handle("POST "+base+"bank-accounts", a.endpoint(post(s.AddBank), true))
	// Only the last digits leave the server.
	mux.Handle("GET "+base+"bank-accounts", list(`SELECT json_build_object('id',id,'bankName',bank_name,'accountNumber','••••'||right(account_number,4),
 'ifscCode',ifsc,'accountType',account_type,'upiId',upi_id,'isActive',active) FROM bank_accounts WHERE festival_id=$1 ORDER BY active DESC,created_at,id`))
	mux.Handle("PATCH "+base+"bank-accounts/{id}", a.endpoint(change(s.ChangeBank), true))
	mux.Handle("PATCH "+base+"expenses/{id}", a.endpoint(change(s.EditExpense), true))
}
