package finance

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/input"
)

type Signature struct {
	Role, PIN, Reason string
	Revision          int64
}

func (s Service) Sign(ctx context.Context, a Actor, b Signature, unlock bool) (Posting, error) {
	if unlock {
		b.Reason = input.Line(b.Reason)
		var bad input.Issues
		bad.Add("reason", input.Text(b.Reason, 1, input.ReasonMax))
		if err := bad.Err(); err != nil {
			return Posting{}, err
		}
	}
	if b.Revision < 1 || (!unlock && b.Role != "PRESIDENT" && b.Role != "TREASURER") {
		return Posting{}, Invalid
	}
	p := Posting{ID: a.Festival}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		sc := scope{Actor: a, tx: tx}
		var rev int64
		var paid, locked, ready bool
		err := tx.QueryRow(ctx, `SELECT x.role,m.id,f.revision,f.locked,coalesce(m.paid_through>=current_date,false),b.festival_id IS NOT NULL FROM festivals f JOIN mandals m ON m.id=f.mandal_id JOIN memberships x ON x.mandal_id=m.id LEFT JOIN balances b ON b.festival_id=f.id
 WHERE f.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL FOR UPDATE OF f FOR SHARE OF x,m`, a.Festival, a.User).Scan(&sc.role, &sc.mandal, &rev, &locked, &paid, &ready)
		if errors.Is(err, pgx.ErrNoRows) {
			return identity.ErrForbidden
		}
		if err != nil {
			return err
		}
		if !sc.manages() || unlock && sc.role != "SUPER_ADMIN" || b.Role == "PRESIDENT" && sc.role == "TREASURER" {
			return identity.ErrForbidden
		}
		if !paid {
			return Unpaid
		}
		if !ready {
			return Unreconciled
		}
		if rev != b.Revision {
			return Conflict
		}
		if err = sc.confirm(ctx, b.PIN, true); err != nil {
			return err
		}
		if unlock {
			if !locked {
				return Conflict
			}
			tag, err := tx.Exec(ctx, `UPDATE hisab_versions SET unlocked_by=$3,unlocked_at=now(),reason=$4 WHERE festival_id=$1 AND revision=$2 AND unlocked_at IS NULL AND president IS NOT NULL AND treasurer IS NOT NULL`, a.Festival, rev, a.User, b.Reason)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return Conflict
			}
			_, err = tx.Exec(ctx, "UPDATE festivals SET locked=false,revision=revision+1 WHERE id=$1", a.Festival)
			if err != nil {
				return err
			}
			p.State = "UNLOCKED"
			return sc.notify(ctx, "FINAL_HISAB_UNLOCKED", a.Festival, everyone, 0, "", 0)
		}
		var balanced bool
		err = tx.QueryRow(ctx, `SELECT closing_paise=collector_cash+treasurer_cash+upi+bank AND NOT EXISTS(SELECT 1 FROM cash_handovers WHERE festival_id=$1 AND state='PENDING') FROM festival_totals JOIN balances USING(festival_id) WHERE festival_id=$1`, a.Festival).Scan(&balanced)
		if err != nil {
			return err
		}
		if !balanced {
			return Conflict
		}
		_, err = tx.Exec(ctx, `INSERT INTO hisab_versions(festival_id,revision,totals)
 SELECT festival_id,$2,to_jsonb(t) FROM festival_totals t WHERE festival_id=$1 ON CONFLICT DO NOTHING`, a.Festival, rev)
		if err != nil {
			return err
		}
		var complete bool
		err = tx.QueryRow(ctx, `UPDATE hisab_versions SET
 president=CASE WHEN $3='PRESIDENT' THEN $4 ELSE president END,
 president_at=CASE WHEN $3='PRESIDENT' THEN coalesce(president_at,now()) ELSE president_at END,
 treasurer=CASE WHEN $3='TREASURER' THEN $4 ELSE treasurer END,
 treasurer_at=CASE WHEN $3='TREASURER' THEN coalesce(treasurer_at,now()) ELSE treasurer_at END
 WHERE festival_id=$1 AND revision=$2 AND
 (($3='PRESIDENT' AND (president IS NULL OR president=$4) AND treasurer IS DISTINCT FROM $4)
 OR ($3='TREASURER' AND (treasurer IS NULL OR treasurer=$4) AND president IS DISTINCT FROM $4))
 RETURNING president IS NOT NULL AND treasurer IS NOT NULL`, a.Festival, rev, b.Role, a.User).Scan(&complete)
		if errors.Is(err, pgx.ErrNoRows) {
			return Conflict
		}
		if err != nil {
			return err
		}
		p.State = "SIGNED"
		if complete {
			p.State = "LOCKED"
			_, err = tx.Exec(ctx, "UPDATE festivals SET locked=true WHERE id=$1", a.Festival)
			if err != nil {
				return err
			}
			return sc.notify(ctx, "FINAL_HISAB_SIGNED", a.Festival, everyone, 0, "", 0)
		}
		return nil
	})
	return p, err
}
