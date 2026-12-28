package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/finance"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
	"mandalhisab/internal/money"
)

func (a *api) registerMandals(mux *http.ServeMux) {
	const one = "/api/v2/mandals/{mandal}"
	for path, op := range map[string]memberOperation{
		"GET " + one:                      mandalDetails,
		"PATCH " + one:                    changeMandal,
		"POST " + one + "/archive":        archiveMandal,
		"GET " + one + "/areas":           areas,
		"POST " + one + "/areas":          saveArea,
		"PATCH " + one + "/areas/{area}":  saveArea,
		"DELETE " + one + "/areas/{area}": deleteArea,
	} {
		h := a.memberHandler(op)
		if path == "POST "+one+"/archive" {
			h = a.withPinLimit(h)
		}
		mux.Handle(path, a.endpoint(h, true))
	}
	mux.Handle("GET /api/v2/festivals/{festival}", a.endpoint(a.festival, true))
	mux.Handle("PATCH /api/v2/festivals/{festival}", a.endpoint(a.changeFestival, true))
}

func mandalDetails(r *http.Request, s memberScope) (any, error) {
	var out json.RawMessage
	err := s.QueryRow(r.Context(), `SELECT json_build_object('id',id,'name',name,'registrationNumber',registration_number,'establishedYear',established_year,
 'address',address,'city',city,'pincode',pincode,'wardNumber',ward_number,'contactNumber',contact_number,'upiId',upi_id,
 'hasLogo',logo_file IS NOT NULL,'registrationPaidThrough',paid_through,'role',$2::text) FROM mandals WHERE id=$1`, s.mandal, s.role).Scan(&out)
	return out, err
}

func changeMandal(r *http.Request, s memberScope) (any, error) {
	var b struct {
		Name, Address, City, Pincode, ContactNumber *string
		RegistrationNumber, WardNumber, UpiID       *string
		EstablishedYear                             json.Number
	}
	if decode(r, &b) != nil {
		return nil, invalid
	}
	var bad input.Issues
	for _, f := range []struct {
		name  string
		value *string
		check func(string) string
	}{
		{"name", b.Name, func(v string) string { return input.Text(v, input.MandalNameMin, input.MandalNameMax) }},
		{"address", b.Address, func(v string) string { return input.Text(v, input.AddressMin, input.AddressMax) }},
		{"city", b.City, func(v string) string { return input.Text(v, input.CityMin, input.CityMax) }},
		{"pincode", b.Pincode, input.CheckPincode},
		{"registrationNumber", b.RegistrationNumber, func(v string) string { return input.Text(v, 0, input.RegistrationNumberMax) }},
		{"wardNumber", b.WardNumber, func(v string) string { return input.Text(v, 0, input.WardMax) }},
		{"upiId", b.UpiID, input.CheckUPI},
	} {
		if f.value != nil {
			*f.value = input.Line(*f.value)
			bad.Add(f.name, f.check(*f.value))
		}
	}
	ctx := r.Context()
	if b.ContactNumber != nil {
		// Only an empty field removes the number; a mistyped one is refused.
		clear := input.Line(*b.ContactNumber) == ""
		*b.ContactNumber = input.Phone(*b.ContactNumber)
		if !clear {
			bad.Add("contactNumber", input.CheckMobile(*b.ContactNumber))
		}
		var taken bool
		if err := s.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memberships x JOIN accounts a ON a.id=x.account_id
 WHERE x.mandal_id=$1 AND x.active AND a.deleted_at IS NULL AND right(regexp_replace(a.phone,'\D','','g'),10)=$2)`, s.mandal, *b.ContactNumber).Scan(&taken); err != nil {
			return nil, err
		}
		if taken && !clear {
			bad.Add("contactNumber", "Use a number other than a member's own mobile number.")
		}
	}
	var year *int
	if b.EstablishedYear != "" {
		y, err := strconv.Atoi(b.EstablishedYear.String())
		if err != nil || y < input.YearMin || y > time.Now().Year() {
			bad.Add("establishedYear", "Enter a valid year.")
		}
		year = &y
	}
	if len(bad) > 0 {
		return nil, reject(bad)
	}
	if _, err := s.Exec(ctx, `UPDATE mandals SET name=coalesce($2,name),address=coalesce($3,address),city=coalesce($4,city),pincode=coalesce($5,pincode),
 contact_number=nullif(coalesce($6,contact_number),''),registration_number=nullif(coalesce($7,registration_number),''),ward_number=nullif(coalesce($8,ward_number),''),
 upi_id=nullif(coalesce($9,upi_id),''),established_year=coalesce($10,established_year) WHERE id=$1`,
		s.mandal, b.Name, b.Address, b.City, b.Pincode, b.ContactNumber, b.RegistrationNumber, b.WardNumber, b.UpiID, year); err != nil {
		return nil, err
	}
	return mandalDetails(r, s)
}

// archiveMandal hides a mandal from everyone. Its records stay in the database.
func archiveMandal(r *http.Request, s memberScope) (any, error) {
	var b struct{ CurrentPassword string }
	if decode(r, &b) != nil || b.CurrentPassword == "" {
		return nil, invalid
	}
	var hash string
	if err := s.QueryRow(r.Context(), "SELECT password_hash FROM accounts WHERE id=$1", s.user).Scan(&hash); err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(b.CurrentPassword)) != nil {
		return nil, identity.ErrForbidden
	}
	_, err := s.Exec(r.Context(), "UPDATE mandals SET deleted_at=now() WHERE id=$1", s.mandal)
	return struct{}{}, err
}

const areaRow = `json_build_object('id',id,'mandalId',mandal_id,'name',name,'wardNumber',ward_number,'createdAt',created_at)`

func areas(r *http.Request, s memberScope) (any, error) {
	rows, err := s.Query(r.Context(), "SELECT "+areaRow+" FROM areas WHERE mandal_id=$1 ORDER BY name,id", s.mandal)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
}

var missingArea = &problem{404, "NOT_FOUND", "Area not found."}

func saveArea(r *http.Request, s memberScope) (any, error) {
	var b struct{ Name, WardNumber string }
	if decode(r, &b) != nil {
		return nil, invalid
	}
	b.Name, b.WardNumber = input.Line(b.Name), input.Line(b.WardNumber)
	var bad input.Issues
	bad.Add("name", input.Text(b.Name, 1, input.AreaNameMax))
	bad.Add("wardNumber", input.Text(b.WardNumber, 0, input.WardMax))
	if len(bad) > 0 {
		return nil, reject(bad)
	}
	ctx := r.Context()
	id := r.PathValue("area")
	// The mandal row is locked, so this check holds until commit.
	var taken bool
	if err := s.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM areas WHERE mandal_id=$1 AND lower(name)=lower($2) AND id<>$3)", s.mandal, b.Name, id).Scan(&taken); err != nil {
		return nil, err
	}
	if taken {
		return nil, &rejected{&problem{409, "CONFLICT", "This area already exists."}, input.Issues{{Field: "name", Issue: "This area already exists."}}}
	}
	query := "INSERT INTO areas(id,mandal_id,name,ward_number) VALUES($1,$2,$3,nullif($4,'')) RETURNING " + areaRow
	if id != "" {
		query = "UPDATE areas SET name=$3,ward_number=nullif($4,'') WHERE id=$1 AND mandal_id=$2 RETURNING " + areaRow
	} else {
		id = "area_" + identity.Token()
	}
	var out json.RawMessage
	err := s.QueryRow(ctx, query, id, s.mandal, b.Name, b.WardNumber).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missingArea
	}
	return out, err
}

func deleteArea(r *http.Request, s memberScope) (any, error) {
	tag, err := s.Exec(r.Context(), "DELETE FROM areas WHERE id=$1 AND mandal_id=$2", r.PathValue("area"), s.mandal)
	if err == nil && tag.RowsAffected() == 0 {
		err = missingArea
	}
	return struct{}{}, err
}

const festivalRow = `json_build_object('id',f.id,'mandalId',f.mandal_id,'name',f.name,'mandalName',m.name,'year',f.year,
 'startDate',f.start_date,'endDate',f.end_date,'status',f.status,'description',f.description,'isLocked',f.locked,
 'ledgerReady',b.festival_id IS NOT NULL,'budgetGoal',f.budget_paise/100.0,'openingBalance',f.opening_paise/100.0,'totalCollection',b.collection_paise/100.0,
 'otherIncome',b.other_income_paise/100.0,'totalExpense',b.paid_expenses_paise/100.0,'closingBalance',b.closing_paise/100.0)`

func (a *api) festival(r *http.Request, uid string) (any, error) {
	var paid bool
	var out json.RawMessage
	err := a.pool.QueryRow(r.Context(), `SELECT coalesce(m.paid_through>=current_date,false),`+festivalRow+`
 FROM festivals f LEFT JOIN festival_totals b ON b.festival_id=f.id JOIN mandals m ON m.id=f.mandal_id JOIN memberships x ON x.mandal_id=m.id
 WHERE f.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL`, r.PathValue("festival"), uid).Scan(&paid, &out)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, identity.ErrForbidden
	}
	if err == nil && !paid {
		return nil, payment
	}
	return out, err
}

func festivalInput(name, start, end, description *string, budget json.Number) (int64, input.Issues) {
	var bad input.Issues
	if name != nil {
		*name = input.Line(*name)
		bad.Add("name", input.Text(*name, input.FestivalNameMin, input.FestivalNameMax))
	}
	if start != nil {
		bad.Add("startDate", input.CheckDate(*start))
	}
	if end != nil {
		bad.Add("endDate", input.CheckDate(*end))
	}
	if description != nil {
		*description = input.Note(*description)
		bad.Add("description", input.CheckNote(*description, input.DescriptionMax))
	}
	paise := int64(0)
	if budget != "" {
		var err error
		if paise, err = money.Paise(budget.String()); err != nil || paise < 0 || paise > 999999999999999 {
			bad.Add("budgetGoal", "Enter a valid amount.")
		}
	}
	return paise, bad
}

// changeFestival lets treasurers set the budget and administrators the rest.
// After the final hisab is locked, only the status can still change.
func (a *api) changeFestival(r *http.Request, uid string) (any, error) {
	var b struct {
		Name, StartDate, EndDate, Description, Status *string
		BudgetGoal                                    json.Number
	}
	if decode(r, &b) != nil {
		return nil, invalid
	}
	budget, bad := festivalInput(b.Name, b.StartDate, b.EndDate, b.Description, b.BudgetGoal)
	if b.Status != nil && *b.Status != "ACTIVE" && *b.Status != "UPCOMING" && *b.Status != "COMPLETED" {
		bad.Add("status", "Choose a listed status.")
	}
	if len(bad) > 0 {
		return nil, reject(bad)
	}
	ctx, id := r.Context(), r.PathValue("festival")
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		var role, start, end string
		var paid, locked bool
		err := tx.QueryRow(ctx, `SELECT x.role,coalesce(m.paid_through>=current_date,false),f.locked,coalesce($3,f.start_date::text),coalesce($4,f.end_date::text)
 FROM festivals f JOIN mandals m ON m.id=f.mandal_id JOIN memberships x ON x.mandal_id=m.id
 WHERE f.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL FOR UPDATE OF f FOR SHARE OF x,m`, id, uid, b.StartDate, b.EndDate).Scan(&role, &paid, &locked, &start, &end)
		if errors.Is(err, pgx.ErrNoRows) {
			return identity.ErrForbidden
		}
		if err != nil {
			return err
		}
		details := b.Name != nil || b.StartDate != nil || b.EndDate != nil || b.Description != nil
		if !memberAdmin(role) && (role != "TREASURER" || details || b.Status != nil) {
			return identity.ErrForbidden
		}
		if !paid {
			return payment
		}
		if locked && (details || b.BudgetGoal != "") {
			return financeError(finance.Locked)
		}
		if end < start {
			return reject(input.Issues{{Field: "endDate", Issue: "The end date must not be before the start date."}})
		}
		// A signature covers what the report shows, so changing that needs a new one.
		_, err = tx.Exec(ctx, `UPDATE festivals SET name=coalesce($2,name),start_date=$3,end_date=$4,description=coalesce($5,description),
 status=coalesce($6,status),budget_paise=CASE WHEN $7 THEN $8 ELSE budget_paise END,
 revision=revision+CASE WHEN $9 THEN 1 ELSE 0 END WHERE id=$1`, id, b.Name, start, end, b.Description, b.Status, b.BudgetGoal != "", budget, details || b.BudgetGoal != "")
		return err
	})
	if err != nil {
		return nil, err
	}
	return a.festival(r, uid)
}
