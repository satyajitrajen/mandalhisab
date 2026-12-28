package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/finance"
	"mandalhisab/internal/identity"
)

func (s memberScope) festival(ctx context.Context, id string) (string, error) {
	var festival string
	var ready bool
	err := s.QueryRow(ctx, `SELECT f.id,b.festival_id IS NOT NULL FROM festivals f LEFT JOIN balances b ON b.festival_id=f.id
 WHERE f.mandal_id=$1 AND ($2='' OR f.id=$2) ORDER BY (f.status='ACTIVE') DESC,f.start_date DESC,f.id LIMIT 1`, s.mandal, id).Scan(&festival, &ready)
	if errors.Is(err, pgx.ErrNoRows) {
		if id != "" {
			return "", financeError(finance.NotFound)
		}
		return "", nil
	}
	if !ready {
		return "", err
	}
	return festival, err
}

const memberRows = `SELECT jsonb_build_object('id',x.id,'membershipId',x.id,'userId',u.id,'fullName',u.full_name,'name',u.full_name,
 'phone',u.phone,'role',x.role,'area',x.area,'isActive',x.active,'isDefault',x.preferred,'joinedAt',x.joined_at,
 'collectedAmount',CASE WHEN $3<>'' THEN d.collected/100.0 END,
 'cashPending',CASE WHEN $3<>'' THEN greatest(d.cash-h.submitted,0)/100.0 END) || $4::jsonb
 FROM memberships x JOIN accounts u ON u.id=x.account_id
 CROSS JOIN LATERAL (SELECT coalesce(sum(amount_paise),0) collected,coalesce(sum(amount_paise) FILTER(WHERE payment_mode='CASH'),0) cash
 FROM donations WHERE festival_id=$3 AND collector_id=u.id AND cancelled_at IS NULL) d
 CROSS JOIN LATERAL (SELECT coalesce(sum(amount_paise),0) submitted FROM cash_handovers
 WHERE festival_id=$3 AND sender_id=u.id AND state='ACCEPTED') h
 WHERE x.mandal_id=$1 AND ($2='' OR x.id=$2) AND u.deleted_at IS NULL`

func memberResult(ctx context.Context, s memberScope, extra map[string]any) (json.RawMessage, error) {
	festival, err := s.festival(ctx, "")
	if err != nil {
		return nil, err
	}
	if extra == nil {
		extra = map[string]any{}
	}
	var result json.RawMessage
	err = s.QueryRow(ctx, memberRows, s.mandal, s.member, festival, extra).Scan(&result)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missingMember
	}
	return result, err
}

func memberDirectory(r *http.Request, s memberScope) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	role, search := q.Get("role"), q.Get("search")
	page, limit := 1, 100
	var err error
	if q.Has("page") {
		page, err = strconv.Atoi(q.Get("page"))
		if err != nil || page < 1 || page > 10000000 {
			return nil, invalid
		}
	}
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return nil, invalid
		}
	}
	if utf8.RuneCountInString(search) > 100 || role != "" && role != "SUPER_ADMIN" && !assignable(role) {
		return nil, invalid
	}
	festival, err := s.festival(ctx, q.Get("festivalId"))
	if err != nil {
		return nil, err
	}
	if s.member != "" {
		var data json.RawMessage
		err = s.QueryRow(ctx, memberRows, s.mandal, s.member, festival, map[string]any{}).Scan(&data)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, missingMember
		}
		return data, err
	}
	rows, err := s.Query(ctx, memberRows+` AND ($5='' OR x.role=$5)
 AND ($6='' OR strpos(lower(u.full_name),lower($6))>0 OR strpos(u.phone,$6)>0)
 ORDER BY x.joined_at DESC NULLS LAST,x.id LIMIT $7 OFFSET $8`, s.mandal, "", festival, map[string]any{}, role, search, limit, (page-1)*limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
}

func memberSummary(r *http.Request, s memberScope) (any, error) {
	if !memberAdmin(s.role) && s.role != "TREASURER" {
		return nil, identity.ErrForbidden
	}
	ctx := r.Context()
	festival, err := s.festival(ctx, r.URL.Query().Get("festivalId"))
	if err != nil {
		return nil, err
	}
	if festival == "" {
		return nil, financeError(finance.Unreconciled)
	}
	var data json.RawMessage
	err = s.QueryRow(ctx, `WITH target AS (
 SELECT x.account_id FROM memberships x JOIN accounts a ON a.id=x.account_id WHERE x.mandal_id=$1 AND x.id=$2 AND a.deleted_at IS NULL),
 receipts AS (SELECT d.* FROM donations d JOIN target t ON d.collector_id=t.account_id WHERE d.festival_id=$3 AND d.cancelled_at IS NULL),
 transfers AS (SELECT h.* FROM cash_handovers h JOIN target t ON h.sender_id=t.account_id WHERE h.festival_id=$3 AND h.state='ACCEPTED')
 SELECT json_build_object('memberId',$2,'receiptCount',d.n,'expenseCount',e.n,'totalExpensesCreated',e.paid/100.0,
 'totalVarganiCollected',d.total/100.0,'upiAmount',d.upi/100.0,'cashAmount',d.cash/100.0,
 'cashSubmitted',h.sent/100.0,'cashPending',greatest(d.cash-h.sent,0)/100.0,
 'assignedBookNumber',(SELECT book_number FROM receipt_books WHERE festival_id=$3 AND assigned_to=t.account_id AND status='ACTIVE' ORDER BY id LIMIT 1),'assignedBookDate',null,
 'recentCollections',ARRAY(SELECT json_build_object('id',id,'timeText',to_char(created_at AT TIME ZONE 'Asia/Kolkata','DD Mon YYYY, HH12:MI AM'),'amount',amount_paise/100.0) FROM receipts ORDER BY created_at DESC,id LIMIT 5),
 'recentHandovers',ARRAY(SELECT json_build_object('id',id,'dateText',to_char(created_at AT TIME ZONE 'Asia/Kolkata','DD Mon YYYY'),'amount',amount_paise/100.0) FROM transfers ORDER BY created_at DESC,id LIMIT 5))
 FROM target t
 CROSS JOIN (SELECT count(*) n,coalesce(sum(amount_paise),0) total,coalesce(sum(amount_paise) FILTER(WHERE payment_mode='CASH'),0) cash,
 coalesce(sum(amount_paise) FILTER(WHERE payment_mode='UPI'),0) upi FROM receipts) d
 CROSS JOIN (SELECT coalesce(sum(amount_paise),0) sent FROM transfers) h
 CROSS JOIN LATERAL (SELECT count(*) n,coalesce(sum(amount_paise),0) paid FROM expenses WHERE festival_id=$3 AND author_id=t.account_id AND state='PAID') e`, s.mandal, s.member, festival).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missingMember
	}
	return data, err
}
