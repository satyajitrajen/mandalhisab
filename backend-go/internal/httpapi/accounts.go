package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
	"mandalhisab/internal/mail"
	"mandalhisab/internal/registration"
)

// Options holds optional integrations. A missing one answers 503.
type Options struct {
	Registration registration.Config
	Mail         mail.Sender
	PublicURL    string // origin used in reset links
	// Proxies whose X-Forwarded-For header is believed. Nobody by default.
	TrustedProxies []netip.Prefix
	WebRoot        string // folder of the published website, or empty
	Release        Release
}

// rejected adds field messages to a problem.
type rejected struct {
	*problem
	fields input.Issues
}

func (e *rejected) Unwrap() error { return e.problem }

func reject(fields input.Issues) error { return &rejected{invalid, fields} }

func accountError(err error) error {
	var bad *identity.FieldError
	switch {
	case errors.As(err, &bad) && bad.Taken:
		return &rejected{&problem{409, "ACCOUNT_EXISTS", bad.Issues[0].Issue}, bad.Issues}
	case errors.As(err, &bad):
		return reject(bad.Issues)
	case errors.Is(err, identity.ErrUnpaidMandal):
		return &problem{409, "UNPAID_MANDAL", "Pay the registration of your existing mandal first."}
	}
	return err
}

func (a *api) registerAccounts(mux *http.ServeMux) {
	mux.Handle("POST /api/v2/auth/register", a.endpoint(a.signUp, false))
	mux.Handle("POST /api/v2/auth/forgot-password", a.endpoint(a.forgotPassword, false))
	mux.Handle("POST /api/v2/auth/reset-password", a.endpoint(a.resetPassword, false))
	mux.Handle("POST /api/v2/mandals", a.endpoint(a.createMandal, true))
	mux.HandleFunc("GET /reset-password", resetPage)
}

func (a *api) signUp(r *http.Request, _ string) (any, error) {
	var b identity.Registration
	if decode(r, &b) != nil {
		return nil, invalid
	}
	pair, uid, err := a.auth.Register(r.Context(), b)
	if err != nil {
		return nil, accountError(err)
	}
	user, err := a.auth.Profile(r.Context(), uid)
	return session{pair, user}, err
}

func (a *api) createMandal(r *http.Request, uid string) (any, error) {
	var b struct {
		Name, Address, City, Pincode, ContactNumber string
		RegistrationNumber, WardNumber, UpiID       string
		EstablishedYear                             json.Number
	}
	if decode(r, &b) != nil {
		return nil, invalid
	}
	id, err := a.auth.CreateMandal(r.Context(), uid, identity.NewMandal{
		Name: b.Name, Address: b.Address, City: b.City, Pincode: b.Pincode, ContactNumber: b.ContactNumber,
		RegistrationNumber: b.RegistrationNumber, WardNumber: b.WardNumber, UpiID: b.UpiID, EstablishedYear: b.EstablishedYear.String(),
	})
	if err != nil {
		return nil, accountError(err)
	}
	return map[string]any{"id": id, "name": input.Line(b.Name), "city": input.Line(b.City),
		"contactNumber": input.Phone(b.ContactNumber), "role": "ADMIN", "isDefault": true, "registrationPaid": false}, nil
}

// forgotPassword gives the same answer, at the same speed, for every account.
func (a *api) forgotPassword(r *http.Request, _ string) (any, error) {
	var b struct{ UsernameOrPhone string }
	if decode(r, &b) != nil {
		return nil, invalid
	}
	who := strings.TrimSpace(b.UsernameOrPhone)
	if message := input.Text(who, 1, 255); message != "" {
		return nil, reject(input.Issues{{Field: "usernameOrPhone", Issue: message}})
	}
	busy := &problem{503, "RECOVERY_UNAVAILABLE", "Password recovery is not available right now. Try again later."}
	if a.mail == nil {
		return nil, busy
	}
	select {
	case a.mailSlots <- struct{}{}:
	default:
		return nil, busy
	}
	go func() {
		defer func() { <-a.mailSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		reset, err := a.auth.IssueReset(ctx, who)
		if err == nil && reset != nil {
			err = a.mail.Send(ctx, resetMessage(a.publicURL, *reset))
		}
		if err != nil {
			// Never log the address or the code.
			slog.Error("password reset email failed", "error", err)
		}
	}()
	return map[string]int{"expiresInMinutes": identity.ResetMinutes}, nil
}

func (a *api) resetPassword(r *http.Request, _ string) (any, error) {
	var b struct{ Token, NewPassword string }
	if decode(r, &b) != nil {
		return nil, invalid
	}
	b.Token = strings.TrimSpace(b.Token)
	var bad input.Issues
	bad.Add("token", input.Text(b.Token, input.ResetCodeMin, input.ResetCodeMax))
	bad.Add("newPassword", input.CheckPassword(b.NewPassword))
	if len(bad) > 0 {
		return nil, reject(bad)
	}
	err := a.auth.ResetPassword(r.Context(), b.Token, b.NewPassword)
	if errors.Is(err, identity.ErrResetInvalid) {
		return nil, reject(input.Issues{{Field: "token", Issue: "This reset code is invalid or has expired."}})
	}
	return struct{}{}, err
}
