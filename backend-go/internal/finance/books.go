package finance

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
)

type Book struct {
	BookNumber, AssignedToID string
	StartNumber, EndNumber   int64
}

func (sc scope) eligible(ctx context.Context, id string) error {
	var ok bool
	err := sc.tx.QueryRow(ctx, `SELECT true FROM memberships x JOIN accounts u ON u.id=x.account_id WHERE x.mandal_id=$1 AND x.account_id=$2 AND x.active AND u.deleted_at IS NULL AND x.role<>'MEMBER' FOR SHARE OF x,u`, sc.mandal, id).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invalid
	}
	return err
}
func (s Service) CreateBook(ctx context.Context, a Actor, b Book) (Posting, error) {
	b.BookNumber = input.Line(b.BookNumber)
	var bad input.Issues
	bad.Add("bookNumber", input.Text(b.BookNumber, 1, input.BookNumberMax))
	if b.StartNumber < 1 || b.StartNumber > 2147483647 {
		bad.Add("startNumber", "Enter a receipt number from 1.")
	}
	if b.EndNumber < b.StartNumber || b.EndNumber > 2147483647 {
		bad.Add("endNumber", "The last receipt cannot be lower than the first.")
	}
	if err := bad.Err(); err != nil {
		return Posting{}, err
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		if b.AssignedToID != "" {
			if err := sc.eligible(ctx, b.AssignedToID); err != nil {
				return Posting{}, err
			}
		}
		var overlap bool
		err := sc.tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM receipt_books WHERE festival_id=$1 AND (book_number=$4 OR (first_no<=$3 AND last_no>=$2))) OR EXISTS(SELECT 1 FROM donations WHERE festival_id=$1 AND receipt_number BETWEEN $2 AND $3)`, a.Festival, b.StartNumber, b.EndNumber, b.BookNumber).Scan(&overlap)
		if err != nil {
			return Posting{}, err
		}
		if overlap {
			return Posting{}, Conflict
		}
		p := Posting{ID: "book_" + identity.Token(), State: "ACTIVE"}
		_, err = sc.tx.Exec(ctx, `INSERT INTO receipt_books(id,festival_id,book_number,first_no,last_no,next_no,assigned_to) VALUES($1,$2,$3,$4,$5,$4,nullif($6,''))`, p.ID, a.Festival, b.BookNumber, b.StartNumber, b.EndNumber, b.AssignedToID)
		return p, err
	})
}
func (s Service) ChangeBook(ctx context.Context, a Actor, id, assignee, status string) (Posting, error) {
	if (assignee == "") == (status == "") {
		return Posting{}, Invalid
	}
	return s.post(ctx, a, func(ctx context.Context, sc scope) (Posting, error) {
		if !sc.manages() {
			return Posting{}, identity.ErrForbidden
		}
		if assignee != "" {
			if err := sc.eligible(ctx, assignee); err != nil {
				return Posting{}, err
			}
		}
		switch status {
		case "", "ACTIVE", "LOST", "CANCELLED", "COMPLETED":
		default:
			return Posting{}, Invalid
		}
		p := Posting{ID: id}
		err := sc.tx.QueryRow(ctx, `UPDATE receipt_books SET assigned_to=coalesce(nullif($3,''),assigned_to), status=coalesce(nullif($4,''),status)
 WHERE festival_id=$1 AND id=$2 AND (next_no<=last_no OR $4='COMPLETED') RETURNING status`, a.Festival, id, assignee, status).Scan(&p.State)
		if errors.Is(err, pgx.ErrNoRows) {
			return p, Conflict
		}
		return p, err
	})
}
func (sc scope) number(ctx context.Context, book string) (int64, error) {
	var n int64
	if book != "" {
		err := sc.tx.QueryRow(ctx, `UPDATE receipt_books SET next_no=next_no+1,status=CASE WHEN next_no=last_no THEN 'COMPLETED' ELSE 'ACTIVE' END
 WHERE id=$1 AND festival_id=$2 AND assigned_to=$3 AND status='ACTIVE' AND next_no<=last_no RETURNING next_no-1`, book, sc.Festival, sc.User).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, Conflict
		}
		return n, err
	}
	// Skip reserved ranges, including cancelled and lost books.
	err := sc.tx.QueryRow(ctx, `WITH RECURSIVE candidates(n) AS (
 SELECT next_receipt FROM balances WHERE festival_id=$1 UNION ALL
 SELECT last_no+1 FROM candidates JOIN receipt_books ON festival_id=$1 AND n BETWEEN first_no AND last_no)
 UPDATE balances SET next_receipt=(SELECT max(n)+1 FROM candidates) WHERE festival_id=$1 RETURNING next_receipt-1`, sc.Festival).Scan(&n)
	return n, err
}
