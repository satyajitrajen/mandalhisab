package httpapi

import (
	"context"
	"errors"
	"net/http"

	"mandalhisab/internal/finance"
	"mandalhisab/internal/input"
)

func financeError(err error) error {
	var bad *input.Error
	if errors.As(err, &bad) {
		return reject(bad.Issues)
	}
	switch err {
	case finance.Unpaid:
		return payment
	case finance.Invalid:
		return invalid
	case finance.Locked:
		return &problem{409, "HISAB_LOCKED", "The final hisab is locked."}
	case finance.NotFound:
		return &problem{404, "NOT_FOUND", "Record not found."}
	case finance.Insufficient:
		return &problem{409, "INSUFFICIENT_FUNDS", "Insufficient available funds."}
	case finance.Conflict:
		return &problem{409, "CONFLICT", "Conflicting transaction."}
	case finance.Unreconciled:
		return &problem{409, "NOT_RECONCILED", "The festival ledger is not ready."}
	}
	return err
}
func post[T any](f func(context.Context, finance.Actor, T) (finance.Posting, error)) handler {
	return func(r *http.Request, uid string) (any, error) {
		var body T
		if decode(r, &body) != nil {
			return nil, invalid
		}
		p, err := f(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, body)
		return p, financeError(err)
	}
}
func (a *api) registerFinance(mux *http.ServeMux) {
	s := finance.Service{Pool: a.pool}
	const base = "/api/v2/festivals/{festival}/"
	mux.Handle("POST "+base+"donations", a.endpoint(post(s.Donate), true))
	mux.Handle("POST "+base+"donations/{id}/cancel", a.endpoint(change(s.Cancel), true))
	mux.Handle("POST "+base+"expenses", a.endpoint(post(s.Spend), true))
	mux.Handle("POST "+base+"expenses/{id}/pay", a.endpoint(func(r *http.Request, uid string) (any, error) {
		var body finance.Payment
		// The first version of this request had no body.
		if r.ContentLength != 0 && decode(r, &body) != nil {
			return nil, invalid
		}
		p, err := s.Pay(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, r.PathValue("id"), body)
		return p, financeError(err)
	}, true))
	mux.Handle("POST "+base+"handovers", a.endpoint(a.withPinLimit(post(s.Submit)), true))
	mux.Handle("POST "+base+"handovers/{id}/decision", a.endpoint(a.withPinLimit(func(r *http.Request, uid string) (any, error) {
		var body finance.Decision
		if decode(r, &body) != nil {
			return nil, invalid
		}
		p, err := s.Decide(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, r.PathValue("id"), body)
		return p, financeError(err)
	}), true))
	mux.Handle("GET "+base+"dashboard", a.endpoint(a.readFunds(members, dashboard), true))
	mux.Handle("GET "+base+"funds", a.endpoint(a.readFunds(managers, summary), true))
	mux.Handle("GET "+base+"my-cash", a.endpoint(a.readFunds(depositors, myCash), true))
	mux.Handle("GET "+base+"recipients", a.endpoint(a.readFunds(depositors, recipients), true))
	mux.Handle("GET "+base+"handovers", a.endpoint(a.readRecords(managers, handovers), true))
	mux.Handle("GET "+base+"ledger", a.endpoint(a.readFunds(managers, ledger), true))
}

func change[T any](f func(context.Context, finance.Actor, string, T) (finance.Posting, error)) handler {
	return func(r *http.Request, uid string) (any, error) {
		var body T
		if decode(r, &body) != nil {
			return nil, invalid
		}
		p, err := f(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, r.PathValue("id"), body)
		return p, financeError(err)
	}
}
