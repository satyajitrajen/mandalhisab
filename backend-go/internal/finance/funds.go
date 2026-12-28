package finance

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
)

type Income struct {
	ClientID, Title, PaymentMode, Date, Notes string
	AmountPaise                               int64
}

// Receive records money other than donations: sponsors, sales or interest.
func (s Service) Receive(ctx context.Context, a Actor, in Income) (Posting, error) {
	if in.PaymentMode == "" {
		in.PaymentMode = "CASH"
	}
	in.Title, in.Notes = input.Line(in.Title), input.Note(in.Notes)
	var bad input.Issues
	bad.Add("title", input.Text(in.Title, 1, input.TitleMax))
	bad.Add("date", input.CheckDate(in.Date))
	bad.Add("notes", input.CheckNote(in.Notes, input.NotesMax))
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	if !valid(in.ClientID, in.AmountPaise) {
		return Posting{}, Invalid
	}
	// Cash goes straight to the treasurer; no collector holds it.
	d, err := payment(in.PaymentMode, in.AmountPaise, true)
	if err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		p := Posting{State: "RECEIVED"}
		var same bool
		err := sc.tx.QueryRow(ctx, `SELECT id,author_id=$3 AND title=$4 AND amount_paise=$5 AND payment_mode=$6 AND received_on::text=$7 AND coalesce(notes,'')=$8
 FROM other_income WHERE festival_id=$1 AND client_id=$2`, a.Festival, in.ClientID, a.User, in.Title, in.AmountPaise, in.PaymentMode, in.Date, in.Notes).Scan(&p.ID, &same)
		if err == nil && !same {
			return Posting{}, Conflict
		}
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		p.ID = "inc_" + identity.Token()
		if _, err = sc.tx.Exec(ctx, `INSERT INTO other_income(id,festival_id,author_id,client_id,title,amount_paise,payment_mode,received_on,notes)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,''))`, p.ID, a.Festival, a.User, in.ClientID, in.Title, in.AmountPaise, in.PaymentMode, in.Date, in.Notes); err != nil {
			return p, err
		}
		return p, sc.apply(ctx, "INCOME", p.ID, d)
	})
}

type Transfer struct {
	ClientID, FromBucket, ToBucket, BankAccountID, Notes string
	AmountPaise                                          int64
}

func bucket(d *delta, name string, amount int64) bool {
	switch name {
	case "CASH_TREASURER":
		d.treasurer += amount
	case "BANK":
		d.bank += amount
	case "UPI":
		d.upi += amount
	default:
		return false
	}
	return true
}

func (s Service) Move(ctx context.Context, a Actor, in Transfer) (Posting, error) {
	in.Notes = input.Note(in.Notes)
	var bad input.Issues
	var d delta
	if !bucket(&d, in.FromBucket, -in.AmountPaise) {
		bad.Add("fromBucket", "Choose treasurer cash, bank or UPI.")
	}
	if !bucket(&d, in.ToBucket, in.AmountPaise) || in.FromBucket == in.ToBucket {
		bad.Add("toBucket", "Choose a different place for the money.")
	}
	bad.Add("notes", input.CheckNote(in.Notes, input.NotesMax))
	if in.BankAccountID != "" && in.FromBucket != "BANK" && in.ToBucket != "BANK" {
		bad.Add("bankAccountId", "This transfer does not use a bank account.")
	}
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	if !valid(in.ClientID, in.AmountPaise) {
		return Posting{}, Invalid
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		p := Posting{State: "TRANSFERRED"}
		var same bool
		err := sc.tx.QueryRow(ctx, `SELECT id,author_id=$3 AND from_bucket=$4 AND to_bucket=$5 AND amount_paise=$6 AND coalesce(bank_account_id,'')=$7 AND coalesce(notes,'')=$8
 FROM fund_transfers WHERE festival_id=$1 AND client_id=$2`, a.Festival, in.ClientID, a.User, in.FromBucket, in.ToBucket, in.AmountPaise, in.BankAccountID, in.Notes).Scan(&p.ID, &same)
		if err == nil && !same {
			return Posting{}, Conflict
		}
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		if in.BankAccountID != "" {
			var active bool
			err = sc.tx.QueryRow(ctx, "SELECT active FROM bank_accounts WHERE festival_id=$1 AND id=$2", a.Festival, in.BankAccountID).Scan(&active)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && !active {
				return p, &input.Error{Issues: input.Issues{{Field: "bankAccountId", Issue: "Choose an active bank account."}}}
			}
			if err != nil {
				return p, err
			}
		}
		p.ID = "trf_" + identity.Token()
		if _, err = sc.tx.Exec(ctx, `INSERT INTO fund_transfers(id,festival_id,author_id,client_id,from_bucket,to_bucket,bank_account_id,amount_paise,notes)
 VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8,nullif($9,''))`, p.ID, a.Festival, a.User, in.ClientID, in.FromBucket, in.ToBucket, in.BankAccountID, in.AmountPaise, in.Notes); err != nil {
			return p, err
		}
		return p, sc.apply(ctx, "TRANSFER", p.ID, d)
	})
}

type BankAccount struct {
	BankName, AccountNumber, IfscCode, AccountType, UpiID string
}

func (s Service) AddBank(ctx context.Context, a Actor, in BankAccount) (Posting, error) {
	in.BankName, in.UpiID = input.Line(in.BankName), input.Line(in.UpiID)
	in.AccountNumber = strings.Join(strings.Fields(in.AccountNumber), "")
	in.IfscCode = strings.ToUpper(strings.TrimSpace(in.IfscCode))
	if in.AccountType == "" {
		in.AccountType = "SAVINGS"
	}
	var bad input.Issues
	bad.Add("bankName", input.Text(in.BankName, input.BankNameMin, input.BankNameMax))
	bad.Add("accountNumber", input.CheckAccountNumber(in.AccountNumber))
	bad.Add("ifscCode", input.CheckIFSC(in.IfscCode))
	bad.Add("upiId", input.CheckUPI(in.UpiID))
	if in.AccountType != "SAVINGS" && in.AccountType != "CURRENT" && in.AccountType != "FIXED_DEPOSIT" {
		bad.Add("accountType", "Choose a listed account type.")
	}
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		p := Posting{ID: "bnk_" + identity.Token(), State: "ACTIVE"}
		// The festival row is locked, so two taps cannot both pass this check.
		tag, err := sc.tx.Exec(ctx, `INSERT INTO bank_accounts(id,festival_id,bank_name,account_number,ifsc,account_type,upi_id)
 SELECT $1,$2,$3,$4,$5,$6,nullif($7,'') WHERE NOT EXISTS(SELECT 1 FROM bank_accounts WHERE festival_id=$2 AND account_number=$4 AND ifsc=$5)`,
			p.ID, a.Festival, in.BankName, in.AccountNumber, in.IfscCode, in.AccountType, in.UpiID)
		if err == nil && tag.RowsAffected() == 0 {
			err = Conflict
		}
		return p, err
	})
}

// BankChange leaves nil fields alone. Numbers cannot change: add a new account.
type BankChange struct {
	BankName, UpiID *string
	IsActive        *bool
}

func (s Service) ChangeBank(ctx context.Context, a Actor, id string, in BankChange) (Posting, error) {
	var bad input.Issues
	if in.BankName != nil {
		*in.BankName = input.Line(*in.BankName)
		bad.Add("bankName", input.Text(*in.BankName, input.BankNameMin, input.BankNameMax))
	}
	if in.UpiID != nil {
		*in.UpiID = input.Line(*in.UpiID)
		bad.Add("upiId", input.CheckUPI(*in.UpiID))
	}
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		p := Posting{ID: id}
		err := sc.tx.QueryRow(ctx, `UPDATE bank_accounts SET bank_name=coalesce($3,bank_name),upi_id=nullif(coalesce($4,upi_id),''),active=coalesce($5,active)
 WHERE festival_id=$1 AND id=$2 RETURNING CASE WHEN active THEN 'ACTIVE' ELSE 'INACTIVE' END`, a.Festival, id, in.BankName, in.UpiID, in.IsActive).Scan(&p.State)
		if errors.Is(err, pgx.ErrNoRows) {
			return p, NotFound
		}
		return p, err
	})
}

// ExpenseChange leaves nil fields alone.
type ExpenseChange struct {
	Title, Category, PaymentMode, PaidTo, Date, Notes, BillPendingReason *string
	AmountPaise                                                          *int64
}

// EditExpense corrects a record. When the expense is paid, the difference is
// posted as its own ledger entry; earlier entries are never rewritten.
func (s Service) EditExpense(ctx context.Context, a Actor, id string, in ExpenseChange) (Posting, error) {
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		var old Expense
		var edits int
		p := Posting{ID: id}
		err := sc.tx.QueryRow(ctx, `SELECT title,category,payment_mode,coalesce(paid_to,''),spent_on::text,coalesce(notes,''),coalesce(bill_pending_reason,''),amount_paise,state,edits
 FROM expenses WHERE festival_id=$1 AND id=$2`, a.Festival, id).Scan(&old.Title, &old.Category, &old.PaymentMode, &old.PaidTo, &old.Date, &old.Notes, &old.BillPendingReason, &old.AmountPaise, &p.State, &edits)
		if errors.Is(err, pgx.ErrNoRows) {
			return p, NotFound
		}
		if err != nil {
			return p, err
		}
		next := old
		for _, f := range []struct {
			to   *string
			from *string
		}{{&next.Title, in.Title}, {&next.Category, in.Category}, {&next.PaymentMode, in.PaymentMode}, {&next.PaidTo, in.PaidTo},
			{&next.Date, in.Date}, {&next.Notes, in.Notes}, {&next.BillPendingReason, in.BillPendingReason}} {
			if f.from != nil {
				*f.to = *f.from
			}
		}
		if in.AmountPaise != nil {
			next.AmountPaise = *in.AmountPaise
		}
		if next.Date == "" || !valid(id, next.AmountPaise) {
			return p, Invalid
		}
		if err = next.check(); err != nil {
			return p, err
		}
		back, err := payment(old.PaymentMode, old.AmountPaise, true)
		if err != nil {
			return p, err
		}
		out, err := payment(next.PaymentMode, -next.AmountPaise, true)
		if err != nil {
			return p, err
		}
		// A repeated request changes nothing, so it also posts nothing.
		if next == old {
			return p, nil
		}
		if _, err = sc.tx.Exec(ctx, `UPDATE expenses SET title=$3,category=$4,payment_mode=$5,paid_to=nullif($6,''),spent_on=$7,notes=nullif($8,''),
 bill_pending_reason=nullif($9,''),amount_paise=$10,edits=edits+1 WHERE festival_id=$1 AND id=$2`, a.Festival, id, next.Title, next.Category, next.PaymentMode,
			next.PaidTo, next.Date, next.Notes, next.BillPendingReason, next.AmountPaise); err != nil {
			return p, err
		}
		d := delta{treasurer: back.treasurer + out.treasurer, bank: back.bank + out.bank, upi: back.upi + out.upi}
		if p.State != "PAID" || d == (delta{}) {
			return p, nil
		}
		return p, sc.apply(ctx, "EXPENSE_EDIT", fmt.Sprintf("%s#%d", id, edits+1), d)
	})
}

type File struct {
	Type    string
	Content []byte
}

// Attach stores a bill for an expense or a donor's signature for a donation.
// An earlier bill stays in storage: it was evidence for a payment.
func (s Service) Attach(ctx context.Context, a Actor, id string, bill bool, f File) (Posting, error) {
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		p := Posting{ID: id, State: "ATTACHED"}
		query := "SELECT collector_id FROM donations WHERE festival_id=$1 AND id=$2 AND cancelled_at IS NULL"
		update := "UPDATE donations SET signature_file=$3 WHERE festival_id=$1 AND id=$2"
		if bill {
			query = "SELECT author_id FROM expenses WHERE festival_id=$1 AND id=$2"
			update = "UPDATE expenses SET bill_file=$3,bill_pending_reason=NULL WHERE festival_id=$1 AND id=$2"
		}
		var owner string
		err := sc.tx.QueryRow(ctx, query, a.Festival, id).Scan(&owner)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
		if !sc.manages() && (bill || owner != a.User || sc.role != "COLLECTOR") {
			return p, identity.ErrForbidden
		}
		if err != nil {
			return p, NotFound
		}
		file := "fil_" + identity.Token()
		if _, err = sc.tx.Exec(ctx, "INSERT INTO files(id,mandal_id,content_type,content,created_by) VALUES($1,$2,$3,$4,$5)", file, sc.mandal, f.Type, f.Content, a.User); err != nil {
			return p, err
		}
		_, err = sc.tx.Exec(ctx, update, a.Festival, id, file)
		return p, err
	})
}
