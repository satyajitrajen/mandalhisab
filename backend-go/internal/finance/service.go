// Package finance serializes posting and closing against the same festival row.
// Registration and roles come from PostgreSQL, never from client headers.
package finance

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
	"strings"
)

var (
	Invalid      = errors.New("invalid financial request")
	Conflict     = errors.New("transaction conflicts with an existing record")
	Locked       = errors.New("final hisab is locked")
	Unpaid       = errors.New("registration expired")
	Unreconciled = errors.New("festival balances are not initialized")
	Insufficient = errors.New("insufficient funds")
	NotFound     = errors.New("record not found")
)

type Service struct{ Pool *pgxpool.Pool }
type Actor struct{ User, Festival string }
type Posting struct {
	ID          string `json:"id"`
	Receipt     int64  `json:"receiptNumber,omitempty"`
	ReceiptPath string `json:"receiptPath,omitempty"`
	State       string `json:"status"`
}
type scope struct {
	Actor
	tx           pgx.Tx
	role, mandal string
}

func (s scope) manages() bool {
	return s.role == "ADMIN" || s.role == "SUPER_ADMIN" || s.role == "TREASURER"
}

type operation func(context.Context, scope) (Posting, error)

func (s Service) post(ctx context.Context, a Actor, op operation) (Posting, error) {
	var result Posting
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		sc := scope{Actor: a, tx: tx}
		var paid, locked, ready bool
		err := tx.QueryRow(ctx, `SELECT x.role,m.id,coalesce(m.paid_through>=current_date,false),f.locked,EXISTS(SELECT 1 FROM balances WHERE festival_id=f.id)
   FROM festivals f JOIN mandals m ON m.id=f.mandal_id JOIN memberships x ON x.mandal_id=m.id
   WHERE f.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL FOR UPDATE OF f FOR SHARE OF x,m`, a.Festival, a.User).Scan(&sc.role, &sc.mandal, &paid, &locked, &ready)
		if errors.Is(err, pgx.ErrNoRows) {
			return identity.ErrForbidden
		}
		if err != nil {
			return err
		}
		if !paid {
			return Unpaid
		}
		if locked {
			return Locked
		}
		if !ready {
			return Unreconciled
		}
		result, err = op(ctx, sc)
		return err
	})
	if err == nil && result.Receipt > 0 {
		result.ReceiptPath = "/receipt/" + result.ID
	}
	return result, err
}

func valid(id string, amount int64) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 128 && amount > 0 && amount <= 999999999999999
}

type delta struct{ collector, treasurer, bank, upi int64 }

func payment(mode string, amount int64, expense bool) (delta, error) {
	switch mode {
	case "CASH":
		if expense {
			return delta{treasurer: amount}, nil
		}
		return delta{collector: amount}, nil
	case "UPI":
		return delta{upi: amount}, nil
	case "CHEQUE", "NET_BANKING":
		return delta{bank: amount}, nil
	}
	return delta{}, Invalid
}
func (sc scope) apply(ctx context.Context, kind, ref string, d delta) error {
	tag, err := sc.tx.Exec(ctx, `UPDATE balances SET collector_cash=collector_cash+$2,treasurer_cash=treasurer_cash+$3,bank=bank+$4,upi=upi+$5
 WHERE festival_id=$1 AND collector_cash+$2>=0 AND treasurer_cash+$3>=0 AND bank+$4>=0 AND upi+$5>=0`, sc.Festival, d.collector, d.treasurer, d.bank, d.upi)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return Insufficient
	}
	_, err = sc.tx.Exec(ctx, `INSERT INTO ledger(festival_id,actor_id,kind,reference_id,collector_delta,treasurer_delta,bank_delta,upi_delta) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, sc.Festival, sc.User, kind, ref, d.collector, d.treasurer, d.bank, d.upi)
	return err
}

type Donation struct {
	ClientID, DonorName, Area, PaymentMode, ReceiptType, BookID string
	MobileNumber, Address, Notes                                string
	AmountPaise                                                 int64
}

func (s Service) Donate(ctx context.Context, a Actor, in Donation) (Posting, error) {
	if !valid(in.ClientID, in.AmountPaise) || strings.TrimSpace(in.DonorName) == "" || strings.TrimSpace(in.Area) == "" || !(in.ReceiptType == "DIGITAL" && in.BookID == "" || in.ReceiptType == "BOOK" && in.BookID != "") {
		return Posting{}, Invalid
	}
	in.DonorName, in.Area, in.Address, in.Notes = input.Line(in.DonorName), input.Line(in.Area), input.Line(in.Address), input.Note(in.Notes)
	var bad input.Issues
	bad.Add("donorName", input.Text(in.DonorName, 1, input.DonorNameMax))
	bad.Add("area", input.Text(in.Area, 1, input.AreaNameMax))
	bad.Add("address", input.Text(in.Address, 0, input.AddressMax))
	bad.Add("notes", input.CheckNote(in.Notes, input.NotesMax))
	if in.MobileNumber != "" {
		in.MobileNumber = input.Phone(in.MobileNumber)
		bad.Add("mobileNumber", input.CheckMobile(in.MobileNumber))
	}
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	d, err := payment(in.PaymentMode, in.AmountPaise, false)
	if err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() && sc.role != "COLLECTOR" {
			return Posting{}, identity.ErrForbidden
		}
		var p Posting
		var same bool
		err := sc.tx.QueryRow(ctx, `SELECT id,receipt_number,CASE WHEN cancelled_at IS NULL THEN 'ISSUED' ELSE 'CANCELLED' END,
  collector_id=$3 AND donor_name=$4 AND amount_paise=$5 AND payment_mode=$6 AND area=$7 AND coalesce(book_id,'')=$8
  AND coalesce(mobile,'')=$9 AND coalesce(address,'')=$10 AND coalesce(notes,'')=$11 FROM donations WHERE festival_id=$1 AND client_id=$2`, a.Festival, in.ClientID, a.User, in.DonorName, in.AmountPaise, in.PaymentMode, in.Area, in.BookID, in.MobileNumber, in.Address, in.Notes).Scan(&p.ID, &p.Receipt, &p.State, &same)
		if err == nil {
			if !same {
				return Posting{}, Conflict
			}
			return p, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		p.ID = "vrg_" + identity.Token()
		p.State = "ISSUED"
		p.Receipt, err = sc.number(ctx, in.BookID)
		if err != nil {
			return p, err
		}
		_, err = sc.tx.Exec(ctx, `INSERT INTO donations(id,festival_id,collector_id,client_id,donor_name,area,amount_paise,payment_mode,receipt_number,book_id,mobile,address,notes)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,''),nullif($11,''),nullif($12,''),nullif($13,''))`, p.ID, a.Festival, a.User, in.ClientID, in.DonorName, in.Area, in.AmountPaise, in.PaymentMode, p.Receipt, in.BookID, in.MobileNumber, in.Address, in.Notes)
		if err != nil {
			return p, err
		}
		if err = sc.apply(ctx, "DONATION", p.ID, d); err != nil {
			return p, err
		}
		return p, sc.notify(ctx, "VARGANI_CREATED", p.ID, officers, in.AmountPaise, in.DonorName, p.Receipt)
	})
}

// Cancellation says why a receipt is cancelled. The reason stays on record.
type Cancellation struct{ Reason string }

func (s Service) Cancel(ctx context.Context, a Actor, id string, in Cancellation) (Posting, error) {
	in.Reason = input.Line(in.Reason)
	var bad input.Issues
	bad.Add("reason", input.Text(in.Reason, 1, input.ReasonMax))
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		var mode string
		var amount int64
		var cancelled bool
		var collector string
		p := Posting{ID: id, State: "CANCELLED"}
		err := sc.tx.QueryRow(ctx, "SELECT payment_mode,amount_paise,receipt_number,cancelled_at IS NOT NULL,collector_id FROM donations WHERE id=$1 AND festival_id=$2", id, a.Festival).Scan(&mode, &amount, &p.Receipt, &cancelled, &collector)
		if errors.Is(err, pgx.ErrNoRows) {
			return p, NotFound
		}
		if err != nil || cancelled {
			return p, err
		}
		if mode == "CASH" {
			available, err := sc.availableCash(ctx, collector)
			if err != nil {
				return p, err
			}
			if available < amount {
				return p, Insufficient
			}
		}
		d, err := payment(mode, -amount, false)
		if err != nil {
			return p, err
		}
		if _, err = sc.tx.Exec(ctx, "UPDATE donations SET cancelled_at=now(),cancel_reason=$3 WHERE id=$1 AND festival_id=$2", id, a.Festival, in.Reason); err != nil {
			return p, err
		}
		return p, sc.apply(ctx, "REVERSAL", id, d)
	})
}

type Expense struct {
	ClientID, Title, PaymentMode, Status string
	Category, PaidTo, Date, Notes        string
	BillPendingReason                    string
	AmountPaise                          int64
}

func (in *Expense) check() error {
	in.Title, in.PaidTo, in.Notes, in.BillPendingReason = input.Line(in.Title), input.Line(in.PaidTo), input.Note(in.Notes), input.Line(in.BillPendingReason)
	if in.Category == "" {
		in.Category = "MISCELLANEOUS"
	}
	var bad input.Issues
	bad.Add("title", input.Text(in.Title, 1, input.TitleMax))
	bad.Add("paidTo", input.Text(in.PaidTo, 0, input.PaidToMax))
	bad.Add("notes", input.CheckNote(in.Notes, input.NotesMax))
	bad.Add("billPendingReason", input.Text(in.BillPendingReason, 0, input.NotesMax))
	if in.Date != "" {
		bad.Add("date", input.CheckDate(in.Date))
	}
	switch in.Category {
	case "STAGE_MANDAP", "SOUND_LIGHTING", "MURTI_DECORATION", "POOJA_PRASAD", "SECURITY_LOGISTICS", "MISCELLANEOUS":
	default:
		bad.Add("category", "Choose a listed category.")
	}
	return bad.Err()
}

func (s Service) Spend(ctx context.Context, a Actor, in Expense) (Posting, error) {
	if !valid(in.ClientID, in.AmountPaise) || strings.TrimSpace(in.Title) == "" || (in.Status != "PENDING" && in.Status != "PAID") {
		return Posting{}, Invalid
	}
	if err := in.check(); err != nil {
		return Posting{}, err
	}
	d, err := payment(in.PaymentMode, -in.AmountPaise, true)
	if err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		var p Posting
		var same bool
		err := sc.tx.QueryRow(ctx, `SELECT id,state, author_id=$3 AND amount_paise=$4 AND payment_mode=$5 AND title=$6 AND initial_state=$7
  AND category=$8 AND coalesce(paid_to,'')=$9 AND ($10='' OR spent_on::text=$10) AND coalesce(notes,'')=$11 AND coalesce(bill_pending_reason,'')=$12
  FROM expenses WHERE festival_id=$1 AND client_id=$2`, a.Festival, in.ClientID, a.User, in.AmountPaise, in.PaymentMode, in.Title, in.Status, in.Category, in.PaidTo, in.Date, in.Notes, in.BillPendingReason).Scan(&p.ID, &p.State, &same)
		if err == nil {
			if !same {
				return Posting{}, Conflict
			}
			return p, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		p.ID = "exp_" + identity.Token()
		p.State = in.Status
		_, err = sc.tx.Exec(ctx, `INSERT INTO expenses(id,festival_id,author_id,client_id,title,amount_paise,payment_mode,state,initial_state,category,paid_to,spent_on,notes,bill_pending_reason)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,nullif($10,''),coalesce(nullif($11,'')::date,(now() AT TIME ZONE 'Asia/Kolkata')::date),nullif($12,''),nullif($13,''))`, p.ID, a.Festival, a.User, in.ClientID, in.Title, in.AmountPaise, in.PaymentMode, in.Status, in.Category, in.PaidTo, in.Date, in.Notes, in.BillPendingReason)
		if err != nil {
			return p, err
		}
		if p.State == "PAID" {
			if err = sc.apply(ctx, "EXPENSE", p.ID, d); err != nil {
				return p, err
			}
		}
		return p, sc.notify(ctx, "EXPENSE_CREATED", p.ID, officers, in.AmountPaise, in.Title, 0)
	})
}

// Payment says how and when a bill was paid. Empty fields keep what the
// expense already says.
type Payment struct{ PaymentMode, Date string }

func (s Service) Pay(ctx context.Context, a Actor, id string, in Payment) (Posting, error) {
	if in.Date != "" {
		var bad input.Issues
		bad.Add("date", input.CheckDate(in.Date))
		if err := bad.Err(); err != nil {
			return Posting{}, err
		}
	}

	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		var mode string
		var amount int64
		p := Posting{ID: id}
		err := sc.tx.QueryRow(ctx, "SELECT payment_mode,amount_paise,state FROM expenses WHERE id=$1 AND festival_id=$2", id, a.Festival).Scan(&mode, &amount, &p.State)
		if errors.Is(err, pgx.ErrNoRows) {
			return p, NotFound
		}
		if err != nil || p.State == "PAID" {
			return p, err
		}
		if in.PaymentMode != "" {
			mode = in.PaymentMode
		}
		d, err := payment(mode, -amount, true)
		if err != nil {
			return p, err
		}
		p.State = "PAID"
		if _, err = sc.tx.Exec(ctx, "UPDATE expenses SET state='PAID',payment_mode=$3,spent_on=coalesce(nullif($4,'')::date,spent_on) WHERE id=$1 AND festival_id=$2", id, a.Festival, mode, in.Date); err != nil {
			return p, err
		}
		return p, sc.apply(ctx, "EXPENSE", id, d)
	})
}
func (sc scope) confirm(ctx context.Context, pin string, required bool) error {
	var hash *string
	if err := sc.tx.QueryRow(ctx, "SELECT pin_hash FROM accounts WHERE id=$1", sc.User).Scan(&hash); err != nil {
		return err
	}
	if hash == nil && !required {
		return nil
	}
	if hash == nil || len(pin) != 4 || strings.Trim(pin, "0123456789") != "" || bcrypt.CompareHashAndPassword([]byte(*hash), []byte(pin)) != nil {
		return identity.ErrForbidden
	}
	return nil
}

// CashHeld is the cash account $2 still holds in festival $1. Cash waiting for
// a recipient's decision is already set aside.
const CashHeld = `(coalesce((SELECT sum(amount_paise) FROM donations WHERE festival_id=$1 AND collector_id=$2 AND payment_mode='CASH' AND cancelled_at IS NULL),0)
   - coalesce((SELECT sum(amount_paise) FROM cash_handovers WHERE festival_id=$1 AND sender_id=$2 AND state<>'REJECTED'),0))`

func (sc scope) availableCash(ctx context.Context, collector string) (int64, error) {
	var available int64
	err := sc.tx.QueryRow(ctx, "SELECT "+CashHeld, sc.Festival, collector).Scan(&available)
	return available, err
}

type Handover struct {
	ClientID, RecipientID, PIN string
	AmountPaise                int64
}

// SoleManager tells whether account $2 is the only person who can manage money
// in mandal $1. A colleague counts even before setting a PIN.
const SoleManager = `(SELECT count(*)=1 AND bool_and(m.account_id=$2) FROM memberships m JOIN accounts a ON a.id=m.account_id
 WHERE m.mandal_id=$1 AND m.active AND a.deleted_at IS NULL AND m.role IN ('ADMIN','SUPER_ADMIN','TREASURER'))`

// Submit reserves cash until the recipient accepts it. A sole manager has
// nobody to accept it, so their own cash moves at once with their PIN.
func (s Service) Submit(ctx context.Context, a Actor, in Handover) (Posting, error) {
	if !valid(in.ClientID, in.AmountPaise) || in.RecipientID == "" {
		return Posting{}, Invalid
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() && sc.role != "COLLECTOR" {
			return Posting{}, identity.ErrForbidden
		}
		own := a.User == in.RecipientID
		if err := sc.confirm(ctx, in.PIN, own); err != nil {
			return Posting{}, err
		}
		var p Posting
		var same bool
		err := sc.tx.QueryRow(ctx, `SELECT id,state,sender_id=$3 AND recipient_id=$4 AND amount_paise=$5 FROM cash_handovers WHERE festival_id=$1 AND client_id=$2`, a.Festival, in.ClientID, a.User, in.RecipientID, in.AmountPaise).Scan(&p.ID, &p.State, &same)
		if err == nil {
			if !same {
				return Posting{}, Conflict
			}
			return p, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		var allowed bool
		err = sc.tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memberships x JOIN accounts u ON u.id=x.account_id WHERE x.mandal_id=$1 AND x.account_id=$2 AND x.active AND u.deleted_at IS NULL AND u.pin_hash IS NOT NULL AND x.role IN ('ADMIN','SUPER_ADMIN','TREASURER'))`, sc.mandal, in.RecipientID).Scan(&allowed)
		if err != nil {
			return p, err
		}
		if allowed && own {
			if err = sc.tx.QueryRow(ctx, "SELECT "+SoleManager, sc.mandal, a.User).Scan(&allowed); err != nil {
				return p, err
			}
		}
		if !allowed {
			return p, identity.ErrForbidden
		}
		// Reserve only cash that this collector still holds. Pending handovers do not change the ledger.
		available, err := sc.availableCash(ctx, a.User)
		if err != nil {
			return p, err
		}
		if available < in.AmountPaise {
			return p, Insufficient
		}
		p.ID = "hnd_" + identity.Token()
		p.State = "PENDING"
		if own {
			p.State = "ACCEPTED"
		}
		_, err = sc.tx.Exec(ctx, `INSERT INTO cash_handovers(id,festival_id,client_id,sender_id,recipient_id,amount_paise,state,decided_at) VALUES($1,$2,$3,$4,$5,$6,$7,CASE WHEN $7='ACCEPTED' THEN now() END)`, p.ID, a.Festival, in.ClientID, a.User, in.RecipientID, in.AmountPaise, p.State)
		if err != nil {
			return p, err
		}
		if own {
			return p, sc.apply(ctx, "HANDOVER", p.ID, delta{collector: -in.AmountPaise, treasurer: in.AmountPaise})
		}
		return p, sc.notify(ctx, "HANDOVER_INITIATED", p.ID, in.RecipientID, in.AmountPaise, "", 0)
	})
}

type Decision struct{ Status, PIN string }

func (s Service) Decide(ctx context.Context, a Actor, id string, in Decision) (Posting, error) {
	if in.Status != "ACCEPTED" && in.Status != "REJECTED" {
		return Posting{}, Invalid
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		if err := sc.confirm(ctx, in.PIN, true); err != nil {
			return Posting{}, err
		}
		var amount int64
		var sender string
		p := Posting{ID: id}
		err := sc.tx.QueryRow(ctx, "SELECT amount_paise,state,sender_id FROM cash_handovers WHERE festival_id=$1 AND id=$2 AND recipient_id=$3", a.Festival, id, a.User).Scan(&amount, &p.State, &sender)
		if errors.Is(err, pgx.ErrNoRows) {
			return p, NotFound
		}
		if err != nil || p.State == in.Status {
			return p, err
		}
		if p.State != "PENDING" {
			return p, Conflict
		}
		p.State = in.Status
		_, err = sc.tx.Exec(ctx, "UPDATE cash_handovers SET state=$1,decided_at=now() WHERE id=$2 AND festival_id=$3", p.State, p.ID, a.Festival)
		if err != nil {
			return p, err
		}
		if p.State == "REJECTED" {
			return p, sc.notify(ctx, "HANDOVER_REJECTED", id, sender, amount, "", 0)
		}
		if err = sc.apply(ctx, "HANDOVER", id, delta{collector: -amount, treasurer: amount}); err != nil {
			return p, err
		}
		return p, sc.notify(ctx, "HANDOVER_APPROVED", id, sender, amount, "", 0)
	})
}
