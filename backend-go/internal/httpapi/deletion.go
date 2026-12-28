package httpapi

import (
	"errors"
	"net/http"

	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/identity"
)

func (a *api) registerDeletion(mux *http.ServeMux) {
	mux.Handle("PATCH /api/v2/auth/me", a.endpoint(a.withPinLimit(a.changeProfile), true))
	mux.Handle("DELETE /api/v2/auth/me", a.endpoint(a.withPinLimit(func(r *http.Request, uid string) (any, error) {
		var b struct{ Password string }
		if decode(r, &b) != nil || b.Password == "" {
			return nil, invalid
		}
		return a.auth.ScheduleDeletion(r.Context(), uid, b.Password)
	}), true))
	mux.Handle("POST /api/v2/auth/me/cancel-deletion", a.endpoint(func(r *http.Request, uid string) (any, error) {
		err := a.auth.CancelDeletion(r.Context(), uid)
		if errors.Is(err, identity.ErrNoDeletion) {
			err = &problem{404, "NOT_FOUND", "No deletion is scheduled."}
		}
		return struct{}{}, err
	}, true))
	request := a.endpoint(func(r *http.Request, _ string) (any, error) {
		var b struct{ PhoneOrUsername, MandalName, Reason string }
		if decode(r, &b) != nil {
			return nil, invalid
		}
		return struct{}{}, financeError(a.auth.RequestDeletion(r.Context(), b.PhoneOrUsername, b.MandalName, b.Reason))
	}, false)
	mux.Handle("POST /api/v2/public/account-deletion-request", request)
	// The published website still posts here, and app stores link to its form.
	mux.Handle("POST /api/v1/public/account-deletion-request", request)
}

// changeProfile asks for the password before changing the recovery email:
// whoever controls that address can take over the account.
func (a *api) changeProfile(r *http.Request, uid string) (any, error) {
	var b struct{ Name, Email, DefaultLanguage, CurrentPassword *string }
	if decode(r, &b) != nil {
		return nil, invalid
	}
	if b.Email != nil {
		var hash string
		if err := a.pool.QueryRow(r.Context(), "SELECT password_hash FROM accounts WHERE id=$1 AND deleted_at IS NULL", uid).Scan(&hash); err != nil {
			return nil, err
		}
		if b.CurrentPassword == nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(*b.CurrentPassword)) != nil {
			return nil, identity.ErrForbidden
		}
	}
	if err := a.auth.UpdateProfile(r.Context(), uid, b.Name, b.Email, b.DefaultLanguage); err != nil {
		return nil, accountError(err)
	}
	return a.me(r, uid)
}
