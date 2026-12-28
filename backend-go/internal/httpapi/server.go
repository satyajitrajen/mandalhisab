package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
	"mandalhisab/internal/mail"
	"mandalhisab/internal/registration"
)

type api struct {
	pool                              *pgxpool.Pool
	auth                              identity.Service
	authLimit, receiptLimit, pinLimit limiter
	loginLimit, uploadLimit           limiter
	paymentLimit, webhookLimit        limiter
	registration                      registration.Config
	mail                              mail.Sender
	mailSlots                         chan struct{}
	publicURL, webRoot                string
	release                           Release
}
type problem struct {
	status        int
	code, message string
}

func (p *problem) Error() string { return p.code }

var invalid = &problem{422, "VALIDATION_FAILED", "Check the submitted fields."}
var rateLimit = &problem{429, "RATE_LIMITED", "Try again later."}
var payment = &problem{402, "PAYMENT_REQUIRED", "Registration must be renewed."}

type handler func(*http.Request, string) (any, error)

func New(pool *pgxpool.Pool) http.Handler { return NewWith(pool, Options{}) }

func NewWith(pool *pgxpool.Pool, o Options) http.Handler {
	a := &api{pool: pool, auth: identity.Service{Pool: pool}, registration: o.Registration,
		mail: o.Mail, publicURL: o.PublicURL, webRoot: o.WebRoot, release: o.Release, mailSlots: make(chan struct{}, 8)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /up", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if pool.Ping(ctx) != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.Handle("POST /api/v2/auth/login", a.endpoint(a.login, false))
	mux.Handle("POST /api/v2/auth/token/refresh", a.endpoint(a.refresh, false))
	mux.Handle("POST /api/v2/auth/logout", a.endpoint(a.logout, true))
	mux.Handle("GET /api/v2/auth/me", a.endpoint(a.me, true))
	mux.Handle("GET /api/v2/mandals", a.endpoint(a.mandals, true))
	mux.Handle("POST /api/v2/mandals/{mandal}/select", a.endpoint(a.choose, true))
	mux.Handle("POST /api/v2/mandals/{mandal}/festivals", a.endpoint(a.createFestival, true))
	mux.Handle("GET /api/v2/mandals/{mandal}/festivals", a.endpoint(a.festivals, true))
	mux.Handle("PUT /api/v2/auth/security-pin", a.endpoint(a.withPinLimit(a.security), true))
	mux.Handle("PUT /api/v2/auth/password", a.endpoint(a.withPinLimit(a.security), true))
	a.registerFinance(mux)
	a.registerRecords(mux)
	a.registerMembers(mux)
	a.registerAccounts(mux)
	a.registerPayments(mux)
	a.registerMandals(mux)
	a.registerFiles(mux)
	a.registerFunds(mux)
	a.registerReports(mux)
	a.registerDeletion(mux)
	a.registerNotifications(mux)
	a.registerWeb(mux)
	mux.Handle("GET /api/v2/public/receipts/{id}", a.endpoint(a.publicReceipt, false))
	for _, path := range []string{"/r/{id}", "/receipt/{id}", "/receipts/{id}"} {
		mux.HandleFunc("GET "+path, a.receiptPage)
	}
	return fromClient(o.TrustedProxies, mux)
}

func bearer(r *http.Request) string {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return value
}
func (a *api) endpoint(h handler, private bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var uid string
		var err error
		if private {
			uid, err = a.auth.Resolve(r.Context(), bearer(r))
		} else if r.Method == http.MethodGet {
			if !a.receiptLimit.allowHost(r.RemoteAddr, 120) {
				err = rateLimit
			}
		} else if !a.authLimit.allowHost(r.RemoteAddr, 20) {
			err = rateLimit
		}
		var data any
		if err == nil {
			data, err = h(r, uid)
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeData(w, data)
	}
}

func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var p *problem
	var fields input.Issues
	var detailed *rejected
	if errors.As(err, &detailed) {
		fields = detailed.fields
	}
	switch {
	case errors.As(err, &p):
	case errors.Is(err, identity.ErrUnauthorized):
		p = &problem{401, "UNAUTHORIZED", "Invalid credentials or session."}
	case errors.Is(err, identity.ErrForbidden):
		p = &problem{403, "FORBIDDEN", "Not authorized for this action."}
	default:
		slog.Error("API operation failed", "route", r.Pattern, "type", errorType(err))
		p = &problem{500, "INTERNAL_ERROR", "The operation failed."}
	}
	writeProblem(w, p, fields)
}

func writeProblem(w http.ResponseWriter, p *problem, fields input.Issues) {
	body := map[string]any{"code": p.code, "message": p.message}
	if len(fields) > 0 {
		body["details"] = fields
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(p.status)
	json.NewEncoder(w).Encode(map[string]any{"success": false, "statusCode": p.status, "error": body})
}

func writeData(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{"success": true, "statusCode": 200, "data": data})
}

func errorType(err error) string {
	var sql interface{ SQLState() string }
	if errors.As(err, &sql) {
		return sql.SQLState()
	}
	return "request"
}
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}

type session struct {
	identity.Pair
	User identity.Profile `json:"user"`
}

func (a *api) login(r *http.Request, _ string) (any, error) {
	var b struct{ UsernameOrPhone, Password, DeviceToken string }
	if decode(r, &b) != nil || strings.TrimSpace(b.UsernameOrPhone) == "" || b.Password == "" {
		return nil, invalid
	}
	// Guesses spread over many addresses still count against one account.
	who := identity.Normalize(b.UsernameOrPhone)
	window, ok := a.loginLimit.reserve(who, 20)
	if !ok {
		return nil, rateLimit
	}
	pair, uid, err := a.auth.Login(r.Context(), b.UsernameOrPhone, b.Password)
	if !errors.Is(err, identity.ErrUnauthorized) {
		a.loginLimit.release(who, window)
	}
	if err != nil {
		return nil, err
	}
	user, err := a.auth.Profile(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	return session{pair, user}, nil
}
func (a *api) refresh(r *http.Request, _ string) (any, error) {
	var b struct{ RefreshToken string }
	if decode(r, &b) != nil || b.RefreshToken == "" {
		return nil, invalid
	}
	return a.auth.Refresh(r.Context(), b.RefreshToken)
}
func (a *api) logout(r *http.Request, _ string) (any, error) {
	return struct{}{}, a.auth.Logout(r.Context(), bearer(r))
}
func (a *api) me(r *http.Request, uid string) (any, error) { return a.auth.Profile(r.Context(), uid) }
func (a *api) mandals(r *http.Request, uid string) (any, error) {
	u, err := a.auth.Profile(r.Context(), uid)
	return u.Mandals, err
}
func (a *api) choose(r *http.Request, uid string) (any, error) {
	if err := a.auth.Select(r.Context(), uid, r.PathValue("mandal")); err != nil {
		return nil, err
	}
	return a.me(r, uid)
}
func (a *api) festivals(r *http.Request, uid string) (any, error) {
	mid := r.PathValue("mandal")
	var paid bool
	err := a.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM memberships x JOIN mandals m ON m.id=x.mandal_id
 WHERE x.active AND m.deleted_at IS NULL AND x.account_id=$1 AND m.id=$2 AND m.paid_through>=current_date)`, uid, mid).Scan(&paid)
	if err != nil {
		return nil, err
	}
	if !paid {
		u, err := a.auth.Profile(r.Context(), uid)
		if err != nil {
			return nil, err
		}
		for _, m := range u.Mandals {
			if m.ID == mid {
				return nil, payment
			}
		}
		return nil, identity.ErrForbidden
	}
	rows, err := a.pool.Query(r.Context(), `SELECT `+festivalRow+`
 FROM festivals f LEFT JOIN festival_totals b ON b.festival_id=f.id JOIN mandals m ON m.id=f.mandal_id JOIN memberships x ON x.mandal_id=m.id
 WHERE m.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL AND m.paid_through>=current_date ORDER BY f.start_date DESC,f.id`, mid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var row json.RawMessage
		if err = rows.Scan(&row); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (a *api) withPinLimit(h handler) handler {
	return func(r *http.Request, uid string) (any, error) {
		l := &a.pinLimit
		window, ok := l.reserve(uid, 5)
		if !ok {
			return nil, rateLimit
		}
		out, err := h(r, uid)
		if !errors.Is(err, identity.ErrForbidden) {
			l.release(uid, window)
		}
		return out, err
	}
}
