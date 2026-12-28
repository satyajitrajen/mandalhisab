package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/finance"
	"mandalhisab/internal/identity"
)

type fundView struct {
	tx                     pgx.Tx
	user, festival, mandal string
}

type readOperation func(*http.Request, fundView) (any, error)

type audience int

const (
	managers audience = iota
	depositors
	members
)

// Authorization and results share a single snapshot, including changes to a
// membership, payment or ledger. Hisab locks apply only to writes.
func (a *api) readFunds(access audience, read readOperation) handler {
	return a.readFestival(access, true, read)
}

// readRecords also serves imported festivals whose balances could not be
// confirmed: their records are readable, but no total is.
func (a *api) readRecords(access audience, read readOperation) handler {
	return a.readFestival(access, false, read)
}

func (a *api) readFestival(access audience, totals bool, read readOperation) handler {
	return func(r *http.Request, uid string) (any, error) {
		ctx := r.Context()
		var result any
		err := pgx.BeginTxFunc(ctx, a.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			v := fundView{tx: tx, user: uid, festival: r.PathValue("festival")}
			var paid, ready bool
			err := tx.QueryRow(ctx, `SELECT m.id,coalesce(m.paid_through>=current_date,false),b.festival_id IS NOT NULL
 FROM festivals f JOIN mandals m ON m.id=f.mandal_id JOIN memberships x ON x.mandal_id=m.id
 LEFT JOIN balances b ON b.festival_id=f.id
 WHERE f.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL
 AND (x.role IN ('ADMIN','SUPER_ADMIN','TREASURER') OR ($3 AND x.role='COLLECTOR') OR $4)`, v.festival, uid, access == depositors, access == members).Scan(&v.mandal, &paid, &ready)
			if errors.Is(err, pgx.ErrNoRows) {
				return identity.ErrForbidden
			}
			if err != nil {
				return err
			}
			if !paid {
				return payment
			}
			if totals && !ready {
				return financeError(finance.Unreconciled)
			}
			result, err = read(r, v)
			return err
		})
		return result, err
	}
}

func summary(r *http.Request, v fundView) (any, error) {
	var c, t, b, u int64
	err := v.tx.QueryRow(r.Context(), "SELECT collector_cash,treasurer_cash,bank,upi FROM balances WHERE festival_id=$1", v.festival).Scan(&c, &t, &b, &u)
	return map[string]int64{"collectorCashPaise": c, "treasurerCashPaise": t, "bankPaise": b, "upiPaise": u}, err
}

// myCash is what the caller holds themselves, so a collector can see it without
// seeing the festival's balances.
func myCash(r *http.Request, v fundView) (any, error) {
	var held, waiting int64
	err := v.tx.QueryRow(r.Context(), "SELECT "+finance.CashHeld+`,
 coalesce((SELECT sum(amount_paise) FROM cash_handovers WHERE festival_id=$1 AND sender_id=$2 AND state='PENDING'),0)`, v.festival, v.user).Scan(&held, &waiting)
	return map[string]int64{"heldPaise": held, "waitingPaise": waiting}, err
}

func (v fundView) list(ctx context.Context, query string, args ...any) ([]json.RawMessage, error) {
	rows, err := v.tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
}

func recipients(r *http.Request, v fundView) (any, error) {
	return v.list(r.Context(), `SELECT json_build_object('id',u.id,'fullName',u.full_name,'role',x.role)
 FROM memberships x JOIN accounts u ON u.id=x.account_id
 WHERE x.mandal_id=$1 AND x.active AND u.deleted_at IS NULL AND (u.id<>$2 OR `+finance.SoleManager+`) AND u.pin_hash IS NOT NULL
 AND x.role IN ('ADMIN','SUPER_ADMIN','TREASURER') ORDER BY u.full_name,u.id`, v.mandal, v.user)
}

const handoverRow = `SELECT json_build_object('id',h.id,'senderId',h.sender_id,'senderName',u.full_name,
 'recipientId',h.recipient_id,'recipientName',t.full_name,'amountPaise',h.amount_paise,'status',h.state,'createdAt',h.created_at,'decidedAt',h.decided_at)
 FROM cash_handovers h JOIN accounts u ON u.id=h.sender_id JOIN accounts t ON t.id=h.recipient_id WHERE h.festival_id=$1`

// handovers lists what waits for the caller, or with ?scope=all the festival's history.
func handovers(r *http.Request, v fundView) (any, error) {
	switch r.URL.Query().Get("scope") {
	case "":
		return v.list(r.Context(), handoverRow+" AND h.recipient_id=$2 AND h.state='PENDING' ORDER BY h.created_at,h.id", v.festival, v.user)
	case "all":
		return v.list(r.Context(), handoverRow+" ORDER BY h.created_at DESC,h.id LIMIT 500", v.festival)
	}
	return nil, invalid
}

// handover is visible to managers and to the collector who sent it.
func handover(r *http.Request, v fundView) (any, error) {
	rows, err := v.list(r.Context(), handoverRow+` AND h.id=$2 AND (h.sender_id=$3 OR EXISTS(SELECT 1 FROM memberships
 WHERE mandal_id=$4 AND account_id=$3 AND active AND role IN ('ADMIN','SUPER_ADMIN','TREASURER')))`, v.festival, r.PathValue("id"), v.user, v.mandal)
	if err == nil && len(rows) == 0 {
		err = financeError(finance.NotFound)
	}
	if err != nil {
		return nil, err
	}
	return rows[0], nil
}

func ledger(r *http.Request, v fundView) (any, error) {
	q := r.URL.Query()
	var after, before int64

	limit := 50
	var err error
	if q.Has("after") {
		after, err = strconv.ParseInt(q.Get("after"), 10, 64)
		if err != nil || after < 0 {
			return nil, invalid
		}
	}
	// before reads newest first; 0 starts at the newest entry.
	newest := q.Has("before")
	if newest {
		before, err = strconv.ParseInt(q.Get("before"), 10, 64)
		if err != nil || before < 0 || q.Has("after") {
			return nil, invalid
		}
	}
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return nil, invalid
		}
	}
	const entry = `SELECT json_build_object('id',id,'about',coalesce(
  (SELECT '#'||receipt_number||' · '||donor_name FROM donations d WHERE d.festival_id=$1 AND d.id=l.reference_id),
  (SELECT title FROM expenses e WHERE e.festival_id=$1 AND e.id=split_part(l.reference_id,'#',1)),
  (SELECT title FROM other_income o WHERE o.festival_id=$1 AND o.id=l.reference_id),
  (SELECT u.full_name FROM cash_handovers h JOIN accounts u ON u.id=h.sender_id WHERE h.festival_id=$1 AND h.id=l.reference_id)),
 'actorId',actor_id,'kind',kind,
 'referenceId',reference_id,'createdAt',created_at,'collectorDeltaPaise',collector_delta,
 'treasurerDeltaPaise',treasurer_delta,'bankDeltaPaise',bank_delta,'upiDeltaPaise',upi_delta)
 FROM ledger l WHERE festival_id=$1 AND `
	if newest {
		return v.list(r.Context(), entry+"($2=0 OR id<$2) ORDER BY id DESC LIMIT $3", v.festival, before, limit)
	}
	return v.list(r.Context(), entry+"id>$2 ORDER BY id LIMIT $3", v.festival, after, limit)
}

func dashboard(r *http.Request, v fundView) (any, error) {
	var out json.RawMessage
	err := v.tx.QueryRow(r.Context(), `SELECT json_build_object('festivalId',festival_id,
 'budgetGoalPaise',budget_paise,'openingBalancePaise',opening_paise,
 'collectionPaise',collection_paise,'otherIncomePaise',other_income_paise,'receiptCount',receipt_count,
 'paidExpensesPaise',paid_expenses_paise,'closingBalancePaise',closing_paise)
 FROM festival_totals WHERE festival_id=$1`, v.festival).Scan(&out)
	return out, err
}
