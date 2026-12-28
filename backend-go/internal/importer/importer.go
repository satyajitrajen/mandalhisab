// Package importer loads a narrowly defined Laravel snapshot into a fresh Go schema.
package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"io"
	"io/fs"
	"mandalhisab/internal/identity"
	paise "mandalhisab/internal/money"
	"time"
)

type User struct {
	ID, Username, Phone, Email, Password string
	Name                                 string  `json:"full_name"`
	PIN                                  string  `json:"security_pin"`
	Language                             string  `json:"default_language"`
	Deleted                              *string `json:"deleted_at"`
}
type Mandal struct {
	ID, Name               string
	Address, City, Pincode string
	Number                 string  `json:"registration_number"`
	Year                   string  `json:"established_year"`
	Ward                   string  `json:"ward_number"`
	Logo                   string  `json:"logo_url"`
	UPI                    string  `json:"upi_id"`
	Contact                string  `json:"contact_number"`
	Through                *string `json:"registration_paid_through"`
	Deleted                *string `json:"deleted_at"`
}
type Membership struct {
	Area     *string
	Joined   *time.Time `json:"joined_at"`
	ID, Role string
	Mandal   string `json:"mandal_id"`
	User     string `json:"user_id"`
	Active   *bool  `json:"is_active"`
	Default  bool   `json:"is_default"`
	// Whether the mandal created this login, so its admins may reset it.
	Managed *bool `json:"managed_login"`
}
type Festival struct {
	ID, Name, Year, Status, Description string
	Mandal                              string `json:"mandal_id"`
	Start                               string `json:"start_date"`
	End                                 string `json:"end_date"`
	Budget                              string `json:"budget_goal"`
	Opening                             string `json:"opening_balance"`
	Locked                              *bool  `json:"is_locked"`
}
type Payment struct {
	ID, Gateway, Currency, Status string
	Mandal                        string     `json:"mandal_id"`
	User                          string     `json:"user_id"`
	Order                         string     `json:"razorpay_order_id"`
	Payment                       string     `json:"razorpay_payment_id"`
	Transaction                   string     `json:"apple_transaction_id"`
	Original                      string     `json:"apple_original_transaction_id"`
	Amount                        *int64     `json:"amount_paise"`
	Paid                          *time.Time `json:"paid_at"`
	Start                         *string    `json:"period_start"`
	End                           *string    `json:"period_end"`
	Created                       *time.Time `json:"created_at"`
	Deleted                       *string    `json:"deleted_at"`
}
type Snapshot struct {
	Key         string `json:"source_key"`
	Users       []User
	Mandals     []Mandal
	Memberships []Membership `json:"mandal_members"`
	Festivals   []Festival
	Payments    []Payment `json:"registration_payments"`
	money
}
type Report struct {
	Accounts    int
	Mandals     int
	Memberships int
	Festivals   int
	Payments    int
	// Orders to check with Razorpay, and deleted rows that were left out.
	UnconfirmedPayments, DeletedPayments int
	AlreadyApplied                       bool
	Money                                *MoneyReport `json:",omitempty"`
}

// Reject PostgreSQL date expressions and relative values before binding SQL.
func civilDate(value string) bool {
	d, err := time.Parse(time.DateOnly, value)
	return err == nil && d.Year() > 0
}

// Load imports a snapshot. files holds a copy of Laravel's storage/app folder,
// or is nil to leave bills, signatures and logos out.
func Load(ctx context.Context, p *pgxpool.Pool, r io.Reader, files fs.FS) (Report, error) {
	var in Snapshot
	h := sha256.New()
	dec := json.NewDecoder(io.TeeReader(r, h))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return Report{}, fmt.Errorf("invalid snapshot at offset %d", dec.InputOffset())
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Report{}, errors.New("trailing snapshot data")
	}
	if in.Key == "" || len(in.Users) == 0 || in.Mandals == nil || in.Memberships == nil || in.Festivals == nil || in.Payments == nil {
		return Report{}, errors.New("source_key, users and all four related arrays are required")
	}
	if err := in.money.check(); err != nil {
		return Report{}, err
	}
	report := Report{Accounts: len(in.Users), Mandals: len(in.Mandals), Memberships: len(in.Memberships), Festivals: len(in.Festivals)}
	for _, v := range in.Payments {
		switch {
		case v.Deleted != nil:
			report.DeletedPayments++
		case v.unconfirmed():
			report.UnconfirmedPayments++
			fallthrough
		default:
			report.Payments++
		}
	}
	err := pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "INSERT INTO imports(source_key,digest) VALUES($1,$2) ON CONFLICT DO NOTHING", in.Key, h.Sum(nil))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var old []byte
			if err = tx.QueryRow(ctx, "SELECT digest FROM imports WHERE source_key=$1", in.Key).Scan(&old); err != nil {
				return err
			}
			if !bytes.Equal(old, h.Sum(nil)) {
				return errors.New("source_key already used for a different snapshot")
			}
			report.AlreadyApplied = true
			return nil
		}
		for i, u := range in.Users {
			if cost, err := bcrypt.Cost([]byte(u.Password)); err != nil || cost > 16 || len(u.Password) != 60 {
				return fmt.Errorf("users row %d: unsupported password hash", i+1)
			}
			if u.PIN != "" {
				if cost, err := bcrypt.Cost([]byte(u.PIN)); err != nil || cost > 16 || len(u.PIN) != 60 {
					return fmt.Errorf("users row %d: unsupported PIN hash", i+1)
				}
			}
			if u.Language == "" {
				u.Language = "en"
			}
			_, err = tx.Exec(ctx, `INSERT INTO accounts(id,full_name,username,phone,email,password_hash,pin_hash,language,deleted_at) VALUES($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6,nullif($7,''),$8,$9)`, u.ID, u.Name, u.Username, u.Phone, u.Email, u.Password, u.PIN, u.Language, u.Deleted)
			if err != nil {
				return rowErr("users", i, err)
			}
			ids := map[string]bool{}
			for _, raw := range []string{u.Username, u.Phone, u.Email} {
				key := identity.Normalize(raw)
				if key == "" || ids[key] || u.Deleted != nil {
					continue
				}
				ids[key] = true
				if _, err = tx.Exec(ctx, "INSERT INTO login_identifiers VALUES($1,$2)", key, u.ID); err != nil {
					return rowErr("login identifiers", i, err)
				}
			}
			if len(ids) == 0 && u.Deleted == nil {
				return fmt.Errorf("users row %d: no login identifier", i+1)
			}
		}
		for i, m := range in.Mandals {
			if m.Through != nil && !civilDate(*m.Through) {
				return fmt.Errorf("mandals row %d: invalid registration date", i+1)
			}
			_, err = tx.Exec(ctx, `INSERT INTO mandals(id,name,contact_number,paid_through,deleted_at,address,city,pincode,registration_number,established_year,ward_number,upi_id)
 VALUES($1,$2,nullif($3,''),$4,$5,nullif($6,''),nullif($7,''),nullif($8,''),nullif($9,''),nullif($10,'')::int,nullif($11,''),nullif($12,''))`,
				m.ID, m.Name, m.Contact, m.Through, m.Deleted, m.Address, m.City, m.Pincode, m.Number, m.Year, m.Ward, m.UPI)
			if err != nil {
				return rowErr("mandals", i, err)
			}
		}
		for i, m := range in.Memberships {
			if m.Managed == nil {
				return fmt.Errorf("mandal_members row %d: explicit login ownership required", i+1)
			}
			_, err = tx.Exec(ctx, `INSERT INTO memberships(id,mandal_id,account_id,role,active,preferred,area,joined_at,managed_login) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, m.ID, m.Mandal, m.User, m.Role, m.Active, m.Default, m.Area, m.Joined, m.Managed)
			if err != nil {
				return rowErr("mandal_members", i, err)
			}
		}
		for i, f := range in.Festivals {
			if !civilDate(f.Start) || !civilDate(f.End) {
				return fmt.Errorf("festivals row %d: invalid festival dates", i+1)
			}
			opening, e1 := paise.Paise(f.Opening)
			budget, e2 := paise.Paise(f.Budget)
			if e1 != nil || e2 != nil || f.Locked == nil {
				return fmt.Errorf("festivals row %d: valid amounts and explicit lock state required", i+1)
			}
			_, err = tx.Exec(ctx, `INSERT INTO festivals(id,mandal_id,name,year,start_date,end_date,status,description,budget_paise,opening_paise,locked) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, f.ID, f.Mandal, f.Name, f.Year, f.Start, f.End, f.Status, f.Description, budget, opening, f.Locked)
			if err != nil {
				return rowErr("festivals", i, err)
			}
		}
		for i, v := range in.Payments {
			if v.Deleted != nil {
				continue
			}
			if err = loadPayment(ctx, tx, v); err != nil {
				return rowErr("registration_payments", i, err)
			}
		}
		if in.Donations == nil {
			return nil // identity only: no ledger is opened
		}
		report.Money, err = loadMoney(ctx, tx, in, files)
		return err
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

// Laravel marks an order FAILED for any bad signature, even when the payer was
// charged. Neither open nor failed orders prove that no money was taken.
func (v Payment) unconfirmed() bool { return v.Status == "CREATED" || v.Status == "FAILED" }

func loadPayment(ctx context.Context, tx pgx.Tx, v Payment) error {
	for _, d := range []*string{v.Start, v.End} {
		if d != nil && !civilDate(*d) {
			return errors.New("invalid period")
		}
	}
	status := v.Status
	if v.unconfirmed() {
		if v.Gateway != "razorpay" {
			return errors.New("unconfirmed App Store payment")
		}
		status = "UNCONFIRMED"
	}
	if v.Gateway == "apple" {
		if v.Transaction == "" || v.Original == "" {
			return errors.New("missing App Store transaction")
		}
		// The newest payer owns later renewals, as in Laravel.
		tag, err := tx.Exec(ctx, `INSERT INTO apple_subscriptions AS s VALUES($1,$2,$3)
 ON CONFLICT (original_transaction_id) DO UPDATE SET account_id=CASE WHEN $4::timestamptz>=
  (SELECT max(created_at) FROM registration_payments WHERE apple_original_id=$1) THEN excluded.account_id ELSE s.account_id END
 WHERE s.mandal_id=excluded.mandal_id`, v.Original, v.Mandal, v.User, v.Created)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("subscription used by two mandals")
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO registration_payments(id,mandal_id,account_id,gateway,razorpay_order_id,razorpay_payment_id,
 apple_transaction_id,apple_original_id,amount_paise,currency,status,period_start,period_end,paid_at,created_at)
 VALUES($1,$2,$3,upper($4),nullif($5,''),nullif($6,''),nullif($7,''),nullif($8,''),$9,$10,$11,$12,$13,$14,$15)`,
		v.ID, v.Mandal, v.User, v.Gateway, v.Order, v.Payment, v.Transaction, v.Original, v.Amount, v.Currency, status, v.Start, v.End, v.Paid, v.Created)
	return err
}
func rowErr(table string, index int, err error) error {
	// Do not include values in error messages: inputs contain credentials and PII.
	return fmt.Errorf("%s row %d: invalid value, duplicate or missing reference (%T)", table, index+1, err)
}
