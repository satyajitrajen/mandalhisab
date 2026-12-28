package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/input"
)

var ErrResetInvalid = errors.New("invalid or expired reset code")

const (
	ResetMinutes  = 60
	resetsPerHour = 5
)

type Reset struct{ Code, Email, Name, Language string }

// IssueReset returns nil when there is nobody to email or the account has
// already received enough messages. Callers must not reveal the difference.
func (s Service) IssueReset(ctx context.Context, identifier string) (*Reset, error) {
	key := Normalize(identifier)
	if phone := input.Phone(identifier); phone != "" {
		key = phone
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	out := Reset{Code: hex.EncodeToString(raw)}
	send := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var uid string
		err := tx.QueryRow(ctx, `SELECT a.id,coalesce(a.email,''),a.full_name,a.language FROM accounts a JOIN login_identifiers l ON l.account_id=a.id
 WHERE l.identifier=$1 AND a.deleted_at IS NULL FOR UPDATE OF a`, key).Scan(&uid, &out.Email, &out.Name, &out.Language)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && out.Email == "" {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "DELETE FROM password_resets WHERE account_id=$1 AND expires_at<=now()", uid); err != nil {
			return err
		}
		var recent int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM password_resets WHERE account_id=$1", uid).Scan(&recent); err != nil {
			return err
		}
		if recent >= resetsPerHour {
			return nil
		}
		_, err = tx.Exec(ctx, "INSERT INTO password_resets(token_hash,account_id,expires_at) VALUES($1,$2,now()+make_interval(mins=>$3))", digest(out.Code), uid, ResetMinutes)
		send = err == nil
		return err
	})
	if err != nil || !send {
		return nil, err
	}
	return &out, nil
}

// ResetPassword consumes a code once and signs the account out everywhere.
func (s Service) ResetPassword(ctx context.Context, code, password string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var uid string
		err := tx.QueryRow(ctx, "DELETE FROM password_resets WHERE token_hash=$1 AND expires_at>now() RETURNING account_id", digest(code)).Scan(&uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrResetInvalid
		}
		if err != nil {
			return err
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "UPDATE accounts SET password_hash=$2 WHERE id=$1 AND deleted_at IS NULL", uid, string(hash))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrResetInvalid
		}
		for _, table := range []string{"password_resets", "sessions"} {
			if _, err = tx.Exec(ctx, "DELETE FROM "+table+" WHERE account_id=$1", uid); err != nil {
				return err
			}
		}
		return nil
	})
}
