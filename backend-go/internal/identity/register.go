package identity

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/input"
)

// ErrUnpaidMandal stops a repeated tap or retry from creating a second mandal.
var ErrUnpaidMandal = errors.New("an earlier mandal is still unpaid")

// FieldError reports rejected fields. Taken means a login is already in use.
type FieldError struct {
	Issues input.Issues
	Taken  bool
}

func (*FieldError) Error() string { return "invalid fields" }

type Registration struct {
	FullName, UsernameOrPhone, Email, Password string
	MandalName, MandalContactNumber            string
	DefaultLanguage                            string
	// Accepted for Flutter compatibility only.
	DeviceToken, Platform string
}

type NewMandal struct {
	Name, Address, City, Pincode, ContactNumber string
	RegistrationNumber, WardNumber, UpiID       string
	EstablishedYear                             string
}

const sameContact = "Use a number other than your own mobile number."

func (s Service) Register(ctx context.Context, in Registration) (Pair, string, error) {
	name, phone, email := input.Line(in.FullName), input.Phone(in.UsernameOrPhone), input.Email(in.Email)
	mandal := NewMandal{Name: input.Line(in.MandalName), ContactNumber: input.Phone(in.MandalContactNumber)}
	var bad input.Issues
	bad.Add("fullName", input.CheckName(name))
	bad.Add("usernameOrPhone", input.CheckMobile(phone))
	bad.Add("email", input.CheckEmail(email))
	bad.Add("password", input.CheckPassword(in.Password))
	withMandal := mandal.Name != "" || in.MandalContactNumber != ""
	if withMandal {
		bad.Add("mandalName", input.Text(mandal.Name, input.MandalNameMin, input.MandalNameMax))
		// Optional: a new mandal often has no number of its own yet.
		if in.MandalContactNumber != "" {
			bad.Add("mandalContactNumber", input.CheckMobile(mandal.ContactNumber))
		}
		if phone != "" && phone == mandal.ContactNumber {
			bad.Add("mandalContactNumber", sameContact)
		}
	}
	if in.DefaultLanguage == "" {
		in.DefaultLanguage = "en"
	}
	if in.DefaultLanguage != "en" && in.DefaultLanguage != "mr" {
		bad.Add("defaultLanguage", "Choose en or mr.")
	}
	if len(bad) > 0 {
		return Pair{}, "", &FieldError{Issues: bad}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return Pair{}, "", err
	}
	uid, pair := "usr_"+Token(), newPair()
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO accounts(id,full_name,username,phone,email,password_hash,language) VALUES($1,$2,$3,$3,$4,$5,$6)`,
			uid, name, phone, email, string(hash), in.DefaultLanguage); err != nil {
			return err
		}
		var taken input.Issues
		for _, id := range []struct{ field, value, message string }{
			{"usernameOrPhone", phone, "This mobile number is already registered."},
			{"email", email, "This email is already registered."},
		} {
			tag, err := tx.Exec(ctx, "INSERT INTO login_identifiers(identifier,account_id) VALUES($1,$2) ON CONFLICT DO NOTHING", id.value, uid)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				taken.Add(id.field, id.message)
			}
		}
		if len(taken) > 0 {
			return &FieldError{taken, true}
		}
		if withMandal {
			if _, err := addMandal(ctx, tx, uid, mandal, nil); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO sessions(access_hash,refresh_hash,account_id,expires_at,refresh_until)
 VALUES($1,$2,$3,now()+interval '1 hour',now()+interval '30 days')`, digest(pair.Access), digest(pair.Refresh), uid)
		return err
	})
	if err != nil {
		return Pair{}, "", err
	}
	return pair, uid, nil
}

// CreateMandal adds an unpaid mandal and makes the caller its administrator.
func (s Service) CreateMandal(ctx context.Context, uid string, in NewMandal) (string, error) {
	in.Name, in.Address, in.City = input.Line(in.Name), input.Line(in.Address), input.Line(in.City)
	in.RegistrationNumber, in.WardNumber = input.Line(in.RegistrationNumber), input.Line(in.WardNumber)
	in.UpiID, in.Pincode = input.Line(in.UpiID), input.Line(in.Pincode)
	in.ContactNumber = input.Phone(in.ContactNumber)
	var bad input.Issues
	bad.Add("name", input.Text(in.Name, input.MandalNameMin, input.MandalNameMax))
	bad.Add("address", input.Text(in.Address, input.AddressMin, input.AddressMax))
	bad.Add("city", input.Text(in.City, input.CityMin, input.CityMax))
	bad.Add("pincode", input.CheckPincode(in.Pincode))
	bad.Add("contactNumber", input.CheckMobile(in.ContactNumber))
	bad.Add("registrationNumber", input.Text(in.RegistrationNumber, 0, input.RegistrationNumberMax))
	bad.Add("wardNumber", input.Text(in.WardNumber, 0, input.WardMax))
	bad.Add("upiId", input.CheckUPI(in.UpiID))
	var year *int
	if in.EstablishedYear != "" {
		y, err := strconv.Atoi(in.EstablishedYear)
		if err != nil || y < input.YearMin || y > time.Now().Year() {
			bad.Add("establishedYear", "Enter a valid year.")
		}
		year = &y
	}
	if len(bad) > 0 {
		return "", &FieldError{Issues: bad}
	}
	var id string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// Serialize with other membership changes of the same person.
		var phone string
		err := tx.QueryRow(ctx, "SELECT coalesce(phone,'') FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", uid).Scan(&phone)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthorized
		}
		if err != nil {
			return err
		}
		if input.Phone(phone) == in.ContactNumber {
			bad.Add("contactNumber", sameContact)
			return &FieldError{Issues: bad}
		}
		var unpaid bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memberships x JOIN mandals m ON m.id=x.mandal_id
 WHERE x.account_id=$1 AND x.active AND x.role IN ('ADMIN','SUPER_ADMIN') AND m.deleted_at IS NULL AND m.paid_through IS NULL)`, uid).Scan(&unpaid); err != nil {
			return err
		}
		if unpaid {
			return ErrUnpaidMandal
		}
		id, err = addMandal(ctx, tx, uid, in, year)
		return err
	})
	return id, err
}

func addMandal(ctx context.Context, tx pgx.Tx, uid string, m NewMandal, year *int) (string, error) {
	id := "mnd_" + Token()
	if _, err := tx.Exec(ctx, `INSERT INTO mandals(id,name,contact_number,address,city,pincode,ward_number,registration_number,established_year,upi_id,created_by,created_at)
 VALUES($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),nullif($6,''),nullif($7,''),nullif($8,''),$9,nullif($10,''),$11,now())`,
		id, m.Name, m.ContactNumber, m.Address, m.City, m.Pincode, m.WardNumber, m.RegistrationNumber, year, m.UpiID, uid); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "UPDATE memberships SET preferred=false WHERE account_id=$1 AND preferred", uid); err != nil {
		return "", err
	}
	// The person chose this login, so no mandal may manage its password.
	_, err := tx.Exec(ctx, `INSERT INTO memberships(id,mandal_id,account_id,role,active,preferred,joined_at,managed_login)
 VALUES($1,$2,$3,'ADMIN',true,true,now(),false)`, "mm_"+Token(), id, uid)
	return id, err
}
