package httpapi

import (
	"errors"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/identity"
	limits "mandalhisab/internal/input"
	"net/http"
	"strings"
)

func (a *api) security(r *http.Request, uid string) (any, error) {
	var input struct{ CurrentPassword, NewPassword, Pin, MandalID string }
	if decode(r, &input) != nil || input.CurrentPassword == "" {
		return nil, invalid
	}
	pin := r.URL.Path == "/api/v2/auth/security-pin"
	secret := input.NewPassword
	if pin {
		if input.MandalID == "" || len(input.Pin) != 4 || strings.Trim(input.Pin, "0123456789") != "" || secret != "" {
			return nil, invalid
		}
		secret = input.Pin
	} else if limits.CheckPassword(secret) != "" || secret == input.CurrentPassword || input.Pin != "" {
		return nil, invalid
	}
	ctx := r.Context()
	var old string
	err := a.pool.QueryRow(ctx, "SELECT password_hash FROM accounts WHERE id=$1 AND deleted_at IS NULL", uid).Scan(&old)
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(old), []byte(input.CurrentPassword)) != nil {
		return nil, identity.ErrForbidden
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		if pin {
			var ok bool
			err := tx.QueryRow(ctx, `SELECT true FROM memberships x JOIN mandals m ON m.id=x.mandal_id WHERE x.account_id=$1 AND m.id=$2 AND x.active AND x.role IN ('SUPER_ADMIN','ADMIN','TREASURER') AND m.deleted_at IS NULL AND m.paid_through>=current_date FOR SHARE OF x,m`, uid, input.MandalID).Scan(&ok)
			if errors.Is(err, pgx.ErrNoRows) {
				return identity.ErrForbidden
			}
			if err != nil {
				return err
			}
		}
		sql := "UPDATE accounts SET password_hash=$1 WHERE id=$2 AND password_hash=$3 AND deleted_at IS NULL"
		if pin {
			sql = "UPDATE accounts SET pin_hash=$1 WHERE id=$2 AND password_hash=$3 AND deleted_at IS NULL"
		}
		tag, err := tx.Exec(ctx, sql, string(hash), uid, old)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return identity.ErrForbidden
		}
		if !pin {
			_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE account_id=$1", uid)
		}
		return err
	})
	return map[string]bool{"loginRequired": !pin}, err
}
