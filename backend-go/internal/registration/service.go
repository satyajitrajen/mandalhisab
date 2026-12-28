// Package registration sells one year of access to a mandal. Access is only
// extended after Razorpay or Apple confirms the payment.
package registration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"mandalhisab/internal/identity"
)

type Config struct {
	Razorpay    Razorpay
	Apple       *Apple // nil disables in-app purchase
	AmountPaise int64
	Currency    string
	RenewalDays int
}

type Service struct {
	Pool *pgxpool.Pool
	Config
}

type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string { return e.Code }

var (
	unavailable  = &Error{503, "PAYMENT_UNAVAILABLE", "This payment method is not available."}
	gatewayDown  = &Error{502, "PAYMENT_GATEWAY_ERROR", "Could not reach the payment service. Try again."}
	unverified   = &Error{400, "PAYMENT_VERIFICATION_FAILED", "Payment verification failed."}
	unknownOrder = &Error{404, "PAYMENT_ORDER_NOT_FOUND", "Payment order not found."}
	confirming   = &Error{409, "PAYMENT_PENDING", "Your payment is still being confirmed. Try again in a few minutes."}
	otherMandal  = &Error{409, "SUBSCRIPTION_IN_USE", "This subscription belongs to another mandal."}
)

type Status struct {
	Paid        bool    `json:"paid"`
	Active      bool    `json:"active"`
	Renewable   bool    `json:"renewable"`
	PaidThrough *string `json:"paidThrough"`
	MandalID    string  `json:"mandalId"`
	MandalName  string  `json:"mandalName"`
}

type Prefill struct {
	Name    string  `json:"name"`
	Contact *string `json:"contact"`
	Email   *string `json:"email"`
}

type Order struct {
	Status
	AlreadyPaid bool    `json:"alreadyPaid"`
	KeyID       string  `json:"keyId"`
	OrderID     *string `json:"orderId"`
	AmountPaise int64   `json:"amountPaise"`
	Currency    string  `json:"currency"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Prefill     Prefill `json:"prefill"`
	ThemeColor  string  `json:"themeColor"`
}

// status also proves that the caller administers the mandal.
func (s Service) status(ctx context.Context, uid, mandal string) (Status, Prefill, error) {
	var out Status
	var who Prefill
	err := s.Pool.QueryRow(ctx, `SELECT m.id,m.name,m.paid_through::text,coalesce(m.paid_through>=current_date,false),
 coalesce(m.paid_through>=current_date AND m.paid_through<current_date+$3::int,false),a.full_name,'+91'||a.phone,a.email
 FROM memberships x JOIN mandals m ON m.id=x.mandal_id JOIN accounts a ON a.id=x.account_id
 WHERE x.account_id=$1 AND m.id=$2 AND x.active AND x.role IN ('ADMIN','SUPER_ADMIN') AND m.deleted_at IS NULL AND a.deleted_at IS NULL`,
		uid, mandal, s.RenewalDays).Scan(&out.MandalID, &out.MandalName, &out.PaidThrough, &out.Active, &out.Renewable, &who.Name, &who.Contact, &who.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		err = identity.ErrForbidden
	}
	out.Paid = out.Active
	return out, who, err
}

// CreateOrder first settles any earlier order that was paid but never confirmed,
// for example because the app closed. Only then does it offer a new payment.
func (s Service) CreateOrder(ctx context.Context, uid, mandal string) (Order, error) {
	st, who, err := s.status(ctx, uid, mandal)
	if err != nil {
		return Order{}, err
	}
	if s.Razorpay.KeyID == "" || s.Razorpay.KeySecret == "" {
		return Order{}, unavailable
	}
	out := Order{Status: st, KeyID: s.Razorpay.KeyID, AmountPaise: s.AmountPaise, Currency: s.Currency,
		Name: "MandalHishob", Description: "Mandal registration (1 year) — " + rupees(s.AmountPaise), Prefill: who, ThemeColor: "#FF7800"}
	if st.Active && !st.Renewable {
		out.AlreadyPaid = true
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT razorpay_order_id,status='CREATED' AND amount_paise=$2 AND currency=$3 FROM registration_payments
 WHERE mandal_id=$1 AND status IN ('CREATED','UNCONFIRMED') ORDER BY 2,created_at DESC,id LIMIT 10`, mandal, s.AmountPaise, s.Currency)
	if err != nil {
		return out, err
	}
	type open struct {
		ID      string
		Current bool
	}
	orders, err := pgx.CollectRows(rows, pgx.RowToStructByPos[open])
	if err != nil {
		return out, err
	}
	for _, o := range orders {
		captured, pending, refunded, err := s.Razorpay.attempts(ctx, o.ID)
		switch {
		case errors.Is(err, errUnknown):
			// It cannot be paid or offered again, so make room for a new order.
			slog.Warn("Razorpay does not know a stored registration order")
			if _, err = s.Pool.Exec(ctx, "UPDATE registration_payments SET status='UNCONFIRMED' WHERE razorpay_order_id=$1 AND status='CREATED'", o.ID); err != nil {
				return out, err
			}
		case err != nil:
			slog.Error("registration order lookup failed", "error", err)
			return out, gatewayDown
		case captured != "":
			if err = s.settle(ctx, o.ID, captured); err != nil {
				return out, err
			}
			out.Status, _, err = s.status(ctx, uid, mandal)
			out.AlreadyPaid = true
			return out, err
		case pending:
			return out, confirming
		case refunded:
			if _, err = s.Pool.Exec(ctx, "UPDATE registration_payments SET status='REFUNDED' WHERE razorpay_order_id=$1 AND status IN ('CREATED','UNCONFIRMED')", o.ID); err != nil {
				return out, err
			}
		case o.Current:
			out.OrderID = &o.ID
			return out, nil
		}
	}
	id, err := s.Razorpay.createOrder(ctx, s.AmountPaise, s.Currency, "mndreg_"+mandal[:min(len(mandal), 20)])
	if err != nil {
		slog.Error("registration order creation failed", "error", err)
		return out, gatewayDown
	}
	if _, err = s.Pool.Exec(ctx, `INSERT INTO registration_payments(id,mandal_id,account_id,gateway,razorpay_order_id,amount_paise,currency,status)
 VALUES($1,$2,$3,'RAZORPAY',$4,$5,$6,'CREATED') ON CONFLICT (mandal_id,amount_paise,currency) WHERE status='CREATED' DO NOTHING`,
		"pay_"+identity.Token(), mandal, uid, id, s.AmountPaise, s.Currency); err != nil {
		return out, err
	}
	// Another device may have created the shared order a moment earlier.
	err = s.Pool.QueryRow(ctx, "SELECT razorpay_order_id FROM registration_payments WHERE mandal_id=$1 AND status='CREATED' AND amount_paise=$2 AND currency=$3",
		mandal, s.AmountPaise, s.Currency).Scan(&out.OrderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, confirming
	}
	return out, err
}

func rupees(paise int64) string {
	if paise%100 == 0 {
		return fmt.Sprintf("₹%d", paise/100)
	}
	return fmt.Sprintf("₹%d.%02d", paise/100, paise%100)
}

type Checkout struct{ RazorpayOrderID, RazorpayPaymentID, RazorpaySignature string }

func (s Service) Verify(ctx context.Context, uid string, in Checkout) (Status, error) {
	if s.Razorpay.KeySecret == "" {
		return Status{}, unavailable
	}
	if !s.Razorpay.signed(in.RazorpayOrderID, in.RazorpayPaymentID, in.RazorpaySignature) {
		return Status{}, unverified
	}
	var mandal string
	err := s.Pool.QueryRow(ctx, "SELECT mandal_id FROM registration_payments WHERE razorpay_order_id=$1", in.RazorpayOrderID).Scan(&mandal)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, unknownOrder
	}
	if err != nil {
		return Status{}, err
	}
	if _, _, err = s.status(ctx, uid, mandal); err != nil {
		return Status{}, err
	}
	if err = s.settle(ctx, in.RazorpayOrderID, in.RazorpayPaymentID); err != nil {
		return Status{}, err
	}
	st, _, err := s.status(ctx, uid, mandal)
	return st, err
}

// settle adds exactly one year for each order, however often it is confirmed.
func (s Service) settle(ctx context.Context, order, payment string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT id FROM mandals WHERE id=(SELECT mandal_id FROM registration_payments WHERE razorpay_order_id=$1) FOR UPDATE", order); err != nil {
			return err
		}
		var mandal, state string
		if err := tx.QueryRow(ctx, "SELECT mandal_id,status FROM registration_payments WHERE razorpay_order_id=$1 FOR UPDATE", order).Scan(&mandal, &state); err != nil {
			return err
		}
		switch state {
		case "PAID":
			return nil
		case "REFUNDED":
			return unverified
		}
		if _, err := tx.Exec(ctx, `UPDATE registration_payments p SET status='PAID',razorpay_payment_id=$2,paid_at=now(),
 period_start=greatest(current_date,m.paid_through),period_end=(greatest(current_date,m.paid_through)+interval '1 year')::date
 FROM mandals m WHERE m.id=p.mandal_id AND p.razorpay_order_id=$1`, order, payment); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE mandals SET paid_through=(SELECT period_end FROM registration_payments WHERE razorpay_order_id=$2) WHERE id=$1", mandal, order)
		return err
	})
}

var transactionID = regexp.MustCompile(`^[0-9]{1,64}$`)

func ValidTransactionID(id string) bool { return transactionID.MatchString(id) }

func (s Service) VerifyApple(ctx context.Context, uid, mandal, id string) (Status, error) {
	st, _, err := s.status(ctx, uid, mandal)
	if err != nil {
		return st, err
	}
	if s.Apple == nil {
		return st, unavailable
	}
	var owner, state string
	err = s.Pool.QueryRow(ctx, "SELECT mandal_id,status FROM registration_payments WHERE apple_transaction_id=$1", id).Scan(&owner, &state)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return st, err
	}
	if owner != "" && owner != mandal {
		return st, otherMandal
	}
	if state == "PAID" && st.Active {
		return st, nil
	}
	t, err := s.Apple.fetch(ctx, id)
	if err != nil {
		slog.Error("Apple transaction lookup failed", "error", err)
		return st, gatewayDown
	}
	if state == "REFUNDED" || !s.Apple.valid(t, id) || t.RevocationDate != 0 || t.ExpiresDate <= time.Now().UnixMilli() {
		return st, unverified
	}
	if err = s.recordApple(ctx, mandal, uid, t); err != nil {
		return st, err
	}
	st, _, err = s.status(ctx, uid, mandal)
	return st, err
}

func (s Service) recordApple(ctx context.Context, mandal, uid string, t transaction) error {
	if t.PurchaseDate == 0 {
		t.PurchaseDate = time.Now().UnixMilli()
	}
	if t.Currency == "" {
		t.Currency = s.Currency
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT id FROM mandals WHERE id=$1 FOR UPDATE", mandal); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO apple_subscriptions VALUES($1,$2,$3) ON CONFLICT DO NOTHING", t.OriginalTransactionID, mandal, uid); err != nil {
			return err
		}
		var owner string
		if err := tx.QueryRow(ctx, "SELECT mandal_id FROM apple_subscriptions WHERE original_transaction_id=$1", t.OriginalTransactionID).Scan(&owner); err != nil {
			return err
		}
		if owner != mandal {
			return otherMandal
		}
		tag, err := tx.Exec(ctx, `INSERT INTO registration_payments AS p(id,mandal_id,account_id,gateway,apple_transaction_id,apple_original_id,amount_paise,currency,status,period_start,period_end,paid_at)
 VALUES($1,$2,$3,'APPLE',$4,$5,$6,$7,'PAID',(to_timestamp($8::float8/1000) AT TIME ZONE 'Asia/Kolkata')::date,(to_timestamp($9::float8/1000) AT TIME ZONE 'Asia/Kolkata')::date,now())
 ON CONFLICT (apple_transaction_id) DO UPDATE SET period_end=excluded.period_end WHERE p.status='PAID'`,
			"pay_"+identity.Token(), mandal, uid, t.TransactionID, t.OriginalTransactionID, (t.Price+5)/10, t.Currency, t.PurchaseDate, t.ExpiresDate)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return unverified
		}
		// A year already bought through Razorpay may end later; never shorten it.
		_, err = tx.Exec(ctx, "UPDATE mandals SET paid_through=greatest(paid_through,(SELECT period_end FROM registration_payments WHERE apple_transaction_id=$2)) WHERE id=$1", mandal, t.TransactionID)
		return err
	})
}

// AppleNotification applies renewals and refunds. The message only names a
// transaction; its state always comes from Apple, so a forged one does nothing.
func (s Service) AppleNotification(ctx context.Context, signed string) error {
	var note struct {
		Data struct{ SignedTransactionInfo string }
	}
	var hint transaction
	if s.Apple == nil || !decodeJWS(signed, &note) || !decodeJWS(note.Data.SignedTransactionInfo, &hint) || !ValidTransactionID(hint.TransactionID) {
		return nil
	}
	var mandal, uid string
	owner := func(original string) error {
		return s.Pool.QueryRow(ctx, "SELECT mandal_id,account_id FROM apple_subscriptions WHERE original_transaction_id=$1", original).Scan(&mandal, &uid)
	}
	// Ignore subscriptions the app has not verified yet, without calling Apple.
	if err := owner(hint.OriginalTransactionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	t, err := s.Apple.fetch(ctx, hint.TransactionID)
	if err != nil {
		slog.Error("Apple notification lookup failed", "error", err)
		return &Error{503, gatewayDown.Code, gatewayDown.Message}
	}
	if !s.Apple.valid(t, hint.TransactionID) {
		return nil
	}
	if t.OriginalTransactionID != hint.OriginalTransactionID {
		return nil
	}
	if t.RevocationDate != 0 {
		// Matches Laravel: record the refund and keep access already granted.
		_, err = s.Pool.Exec(ctx, "UPDATE registration_payments SET status='REFUNDED' WHERE apple_transaction_id=$1", t.TransactionID)
		return err
	}
	err = s.recordApple(ctx, mandal, uid, t)
	if errors.Is(err, unverified) {
		return nil
	}
	return err
}
