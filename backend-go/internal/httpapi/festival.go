package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/money"
)

// A newly created festival starts from an empty ledger. Never use this path to
// initialize imported history, which must first pass financial reconciliation.
func (a *api) createFestival(r *http.Request, uid string) (any, error) {
	var b struct {
		Name, Year, StartDate, EndDate, Description string
		BudgetGoal, OpeningBalance                  json.Number
	}
	if decode(r, &b) != nil {
		return nil, invalid
	}
	budget, bad := festivalInput(&b.Name, &b.StartDate, &b.EndDate, &b.Description, b.BudgetGoal)
	if _, err := time.Parse("2006", b.Year); err != nil || b.Year < "2000" || b.Year > "2100" {
		bad.Add("year", "Enter a valid year.")
	}
	if b.EndDate < b.StartDate {
		bad.Add("endDate", "The end date must not be before the start date.")
	}
	opening := int64(0)
	if b.OpeningBalance != "" {
		var err error
		if opening, err = money.Paise(b.OpeningBalance.String()); err != nil || opening < 0 || opening > 999999999999999 {
			bad.Add("openingBalance", "Enter a valid amount.")
		}
	}
	if len(bad) > 0 {
		return nil, reject(bad)
	}
	ctx := r.Context()
	mid := r.PathValue("mandal")
	id := "fest_" + identity.Token()
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		var paid bool
		err := tx.QueryRow(ctx, `SELECT coalesce(m.paid_through>=current_date,false)
    FROM mandals m JOIN memberships x ON x.mandal_id=m.id
    WHERE m.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL
     AND x.role IN ('ADMIN','SUPER_ADMIN','TREASURER') FOR SHARE OF m,x`, mid, uid).Scan(&paid)
		if errors.Is(err, pgx.ErrNoRows) {
			return identity.ErrForbidden
		}
		if err != nil {
			return err
		}
		if !paid {
			return payment
		}
		if _, err = tx.Exec(ctx, `INSERT INTO festivals(id,mandal_id,name,year,start_date,end_date,status,description,budget_paise,opening_paise)
    VALUES($1,$2,$3,$4,$5,$6,'ACTIVE',$7,$8,$9)`, id, mid, b.Name, b.Year, b.StartDate, b.EndDate, b.Description, budget, opening); err != nil {
			return err
		}
		// Money carried over starts as cash with the treasurer. Move it to the
		// bank with a transfer if that is where it is.
		if _, err = tx.Exec(ctx, `INSERT INTO balances(festival_id,treasurer_cash) VALUES($1,$2)`, id, opening); err != nil || opening == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO ledger(festival_id,actor_id,kind,reference_id,treasurer_delta) VALUES($1,$2,'OPENING',$1,$3)`, id, uid, opening)
		return err
	})
	if err != nil {
		return nil, err
	}
	r.SetPathValue("festival", id)
	return a.festival(r, uid)
}
