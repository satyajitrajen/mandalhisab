package identity

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/input"
)

const GraceDays = 7

var ErrNoDeletion = errors.New("no pending deletion")

type Deletion struct {
	ScheduledFor time.Time `json:"scheduledFor"`
	Days         int       `json:"daysRemaining"`
}

func newDeletion(at time.Time) *Deletion {
	return &Deletion{at, max(0, int(math.Ceil(time.Until(at).Hours()/24)))}
}

// ScheduleDeletion starts the waiting period. Repeating it changes nothing.
func (s Service) ScheduleDeletion(ctx context.Context, uid, password string) (*Deletion, error) {
	var hash string
	if err := s.Pool.QueryRow(ctx, "SELECT password_hash FROM accounts WHERE id=$1 AND deleted_at IS NULL", uid).Scan(&hash); err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, ErrForbidden
	}
	var at time.Time
	err := s.Pool.QueryRow(ctx, `INSERT INTO account_deletions(id,source,account_id,scheduled_for) VALUES($1,'APP',$2,now()+make_interval(days=>$3))
 ON CONFLICT (account_id) WHERE source='APP' AND status='PENDING' DO UPDATE SET account_id=excluded.account_id RETURNING scheduled_for`, "del_"+Token(), uid, GraceDays).Scan(&at)
	if err != nil {
		return nil, err
	}
	return newDeletion(at), nil
}

func (s Service) CancelDeletion(ctx context.Context, uid string) error {
	tag, err := s.Pool.Exec(ctx, "UPDATE account_deletions SET status='CANCELLED',closed_at=now() WHERE account_id=$1 AND source='APP' AND status='PENDING'", uid)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNoDeletion
	}
	return err
}

// RequestDeletion records a request from the website. Nobody has proved who
// sent it, so it never deletes anything by itself and never says who exists.
func (s Service) RequestDeletion(ctx context.Context, contact, mandal, reason string) error {
	contact, mandal, reason = input.Line(contact), input.Line(mandal), input.Note(reason)
	var bad input.Issues
	bad.Add("phoneOrUsername", input.Text(contact, 3, input.EmailMax))
	bad.Add("mandalName", input.Text(mandal, 0, input.MandalNameMax))
	bad.Add("reason", input.CheckNote(reason, input.DescriptionMax))
	if err := bad.Err(); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO account_deletions(id,source,account_id,contact,mandal_name,reason,scheduled_for)
 VALUES($1,'WEB',(SELECT account_id FROM login_identifiers WHERE identifier=$2),$3,nullif($4,''),nullif($5,''),now()+make_interval(days=>$6))`,
		"del_"+Token(), Normalize(contact), contact, mandal, reason, GraceDays)
	return err
}

// PurgeDue removes the personal data of accounts whose waiting period ended.
// Financial records keep pointing at the emptied account.
func (s Service) PurgeDue(ctx context.Context) (int, error) {
	done := 0
	for {
		found := false
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			var id, uid string
			err := tx.QueryRow(ctx, `SELECT id,account_id FROM account_deletions WHERE source='APP' AND status='PENDING' AND scheduled_for<=now()
 ORDER BY scheduled_for LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &uid)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			// Same lock order as postings: festivals before their records. A
			// handover nobody can answer would block the final hisab forever.
			for _, q := range []string{
				`SELECT id FROM festivals WHERE id IN (SELECT festival_id FROM cash_handovers WHERE state='PENDING' AND $1 IN (sender_id,recipient_id)) ORDER BY id FOR UPDATE`,
				`UPDATE cash_handovers SET state='REJECTED',decided_at=now() WHERE state='PENDING' AND $1 IN (sender_id,recipient_id)`,
				`UPDATE accounts SET full_name='Deleted User',username=NULL,phone=NULL,email=NULL,password_hash='deleted',pin_hash=NULL,deleted_at=now() WHERE id=$1`,
				`DELETE FROM login_identifiers WHERE account_id=$1`,
				`DELETE FROM sessions WHERE account_id=$1`,
				`DELETE FROM password_resets WHERE account_id=$1`,
				`DELETE FROM notifications WHERE account_id=$1`,
				`UPDATE memberships SET active=false,preferred=false WHERE account_id=$1`,
				`UPDATE account_deletions SET contact=NULL,reason=NULL WHERE account_id=$1`,
			} {
				if _, err = tx.Exec(ctx, q, uid); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, "UPDATE account_deletions SET status='COMPLETED',closed_at=now() WHERE id=$1", id)
			return err
		})
		if err != nil || !found {
			return done, err
		}
		done++
	}
}

// UpdateProfile changes only the fields that are present.
func (s Service) UpdateProfile(ctx context.Context, uid string, name, email, language *string) error {
	var bad input.Issues
	if name != nil {
		*name = input.Line(*name)
		bad.Add("name", input.CheckName(*name))
	}
	if email != nil {
		*email = input.Email(*email)
		bad.Add("email", input.CheckEmail(*email))
	}
	if language != nil && *language != "en" && *language != "mr" {
		bad.Add("defaultLanguage", "Choose en or mr.")
	}
	if len(bad) > 0 {
		return &FieldError{Issues: bad}
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var old, username string
		if err := tx.QueryRow(ctx, "SELECT coalesce(email,''),coalesce(username,'') FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", uid).Scan(&old, &username); err != nil {
			return err
		}
		if email != nil && *email != Normalize(old) {
			// An old email that doubles as the username keeps working.
			if _, err := tx.Exec(ctx, "DELETE FROM login_identifiers WHERE account_id=$1 AND identifier=$2 AND identifier<>$3", uid, Normalize(old), Normalize(username)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO login_identifiers(identifier,account_id) VALUES($1,$2) ON CONFLICT DO NOTHING", *email, uid); err != nil {
				return err
			}
			var mine bool
			if err := tx.QueryRow(ctx, "SELECT account_id=$2 FROM login_identifiers WHERE identifier=$1", *email, uid).Scan(&mine); err != nil {
				return err
			}
			if !mine {
				return &FieldError{input.Issues{{Field: "email", Issue: "This email is already registered."}}, true}
			}
			// Codes already sent to the old address stop working.
			if _, err := tx.Exec(ctx, "DELETE FROM password_resets WHERE account_id=$1", uid); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "UPDATE accounts SET full_name=coalesce($2,full_name),email=coalesce($3,email),language=coalesce($4,language) WHERE id=$1", uid, name, email, language)
		return err
	})
}
