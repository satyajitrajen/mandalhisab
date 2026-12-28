package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/identity"
)

func (a *api) registerMembers(mux *http.ServeMux) {
	const base = "/api/v2/mandals/{mandal}/members"
	const one = base + "/{member}"
	for path, op := range map[string]memberOperation{
		"GET " + base:                       memberDirectory,
		"GET " + one:                        memberDirectory,
		"GET " + one + "/financial-summary": memberSummary,
		"POST " + base:                      addMember,
		"PATCH " + one:                      updateMember("edit"),
		"POST " + one + "/deactivate":       updateMember("deactivate"),
		"POST " + one + "/reactivate":       updateMember("reactivate"),
		"POST " + one + "/reset-login":      updateMember("reset"),
	} {
		mux.Handle(path, a.endpoint(a.memberHandler(op), true))
	}
}

type memberScope struct {
	pgx.Tx
	mandal, user, role, contact, member string
}
type memberOperation func(*http.Request, memberScope) (any, error)

func memberAdmin(role string) bool { return role == "ADMIN" || role == "SUPER_ADMIN" }

func (a *api) memberHandler(op memberOperation) handler {
	return func(r *http.Request, uid string) (any, error) {
		ctx := r.Context()
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		opts := pgx.TxOptions{}
		if !write {
			opts = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
		}
		var out any
		err := pgx.BeginTxFunc(ctx, a.pool, opts, func(tx pgx.Tx) error {
			s := memberScope{Tx: tx, mandal: r.PathValue("mandal"), user: uid, member: r.PathValue("member")}
			// Serialize membership changes with each other and finance postings
			// (which take a shared lock on the mandal). Recheck roles after waiting.
			if write {
				if _, err := tx.Exec(ctx, "SELECT id FROM mandals WHERE id=$1 FOR UPDATE", s.mandal); err != nil {
					return err
				}
			}
			var paid bool
			err := tx.QueryRow(ctx, `SELECT x.role,coalesce(m.contact_number,''),coalesce(m.paid_through>=current_date,false)
 FROM memberships x JOIN mandals m ON m.id=x.mandal_id JOIN accounts a ON a.id=x.account_id
 WHERE m.id=$1 AND x.account_id=$2 AND x.active AND m.deleted_at IS NULL AND a.deleted_at IS NULL`, s.mandal, uid).Scan(&s.role, &s.contact, &paid)
			if errors.Is(err, pgx.ErrNoRows) {
				return identity.ErrForbidden
			}
			if err != nil {
				return err
			}
			// Treasurers may also look after the list of areas.
			areas := strings.Contains(r.URL.Path, "/areas")
			if write && !memberAdmin(s.role) && !(areas && s.role == "TREASURER") {
				return identity.ErrForbidden
			}
			if !paid {
				return payment
			}
			out, err = op(r, s)
			return err
		})
		if errorType(err) == "23505" {
			return nil, &problem{409, "CONFLICT", "That membership or login already exists."}
		}
		return out, err
	}
}

type memberInput struct{ FullName, Phone, Role, Area *string }

var memberPhone = regexp.MustCompile("^[6-9][0-9]{9}$")
var contactSeparators = regexp.MustCompile("[^0-9]")

func assignable(role string) bool {
	return role == "COLLECTOR" || role == "MEMBER" || role == "ADMIN" || role == "TREASURER"
}

func (b *memberInput) valid(r *http.Request) bool {
	if decode(r, b) != nil {
		return false
	}
	if b.FullName != nil {
		*b.FullName = strings.TrimSpace(*b.FullName)
		if *b.FullName == "" || utf8.RuneCountInString(*b.FullName) > 80 || strings.ContainsRune(*b.FullName, 0) {
			return false
		}
	}
	if b.Phone != nil {
		*b.Phone = identity.Normalize(*b.Phone)
		if !memberPhone.MatchString(*b.Phone) {
			return false
		}
	}
	if b.Area != nil {
		*b.Area = strings.TrimSpace(*b.Area)
		if utf8.RuneCountInString(*b.Area) > 255 || strings.ContainsRune(*b.Area, 0) {
			return false
		}
	}
	return b.Role == nil || assignable(*b.Role)
}

func temporaryCredential() (string, string, error) {
	password := identity.Token()[:18]
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return password, string(hash), err
}

func addMember(r *http.Request, s memberScope) (any, error) {
	var b memberInput
	if !b.valid(r) || b.Phone == nil || b.FullName == nil || b.Role == nil || strings.HasSuffix(contactSeparators.ReplaceAllString(s.contact, ""), *b.Phone) {
		return nil, invalid
	}
	ctx := r.Context()
	var account, username, phone string
	var temporary *string
	err := s.QueryRow(ctx, `SELECT a.id,coalesce(a.username,a.phone,''),coalesce(a.phone,'') FROM accounts a JOIN login_identifiers l ON l.account_id=a.id
 WHERE l.identifier=$1 AND a.deleted_at IS NULL FOR UPDATE OF a`, *b.Phone).Scan(&account, &username, &phone)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		password, hash, err := temporaryCredential()
		if err != nil {
			return nil, err
		}
		temporary = &password
		account = "usr_" + identity.Token()
		username = *b.Phone
		if _, err = s.Exec(ctx, `INSERT INTO accounts(id,full_name,username,phone,password_hash) VALUES($1,$2,$3,$3,$4)`, account, b.FullName, username, hash); err != nil {
			return nil, err
		}
		if _, err = s.Exec(ctx, "INSERT INTO login_identifiers(identifier,account_id) VALUES($1,$2)", username, account); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case identity.Normalize(phone) != *b.Phone:
		return nil, invalid
	}
	s.member = "mm_" + identity.Token()
	_, err = s.Exec(ctx, `INSERT INTO memberships(id,mandal_id,account_id,role,active,preferred,area,joined_at,managed_login)
 VALUES($1,$2,$3,$4,true,false,nullif($5,''),now(),$6)`, s.member, s.mandal, account, b.Role, b.Area, temporary != nil)
	if err != nil {
		return nil, err
	}
	return memberResult(ctx, s, map[string]any{"username": username, "temporaryPassword": temporary})
}

var missingMember = &problem{404, "NOT_FOUND", "Member not found."}

func updateMember(action string) memberOperation {
	return func(r *http.Request, s memberScope) (any, error) {
		ctx := r.Context()
		var b memberInput
		if action == "edit" && (!b.valid(r) || (b.Area == nil && b.Role == nil && b.Phone == nil && b.FullName == nil)) {
			return nil, invalid
		}
		var uid, role, phone, name, username string
		var active, managed bool
		err := s.QueryRow(ctx, `SELECT a.id,x.role,x.active,x.managed_login,coalesce(a.phone,''),a.full_name,coalesce(a.username,a.phone,'')
 FROM memberships x JOIN accounts a ON a.id=x.account_id
 WHERE x.mandal_id=$1 AND x.id=$2 AND a.deleted_at IS NULL FOR UPDATE OF a`, s.mandal, s.member).Scan(&uid, &role, &active, &managed, &phone, &name, &username)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, missingMember
		}
		if err != nil {
			return nil, err
		}
		if role == "SUPER_ADMIN" {
			return nil, identity.ErrForbidden
		}
		nextRole := role
		if b.Role != nil {
			nextRole = *b.Role
		}
		nextActive := active
		switch action {
		case "deactivate":
			nextActive = false
		case "reactivate":
			nextActive = true
		}
		if active && (!nextActive || nextRole != role) {
			if err = s.checkRemoval(ctx, uid, role, nextRole, nextActive); err != nil {
				return nil, err
			}
		}
		changePhone := b.Phone != nil && *b.Phone != identity.Normalize(phone)
		changeName := b.FullName != nil && *b.FullName != name
		if action == "reset" || changePhone || changeName {
			if !active || !managed || memberAdmin(role) || memberAdmin(nextRole) {
				return nil, identity.ErrForbidden
			}
			var shared bool
			if err = s.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM memberships WHERE account_id=$1 AND mandal_id<>$2)", uid, s.mandal).Scan(&shared); err != nil {
				return nil, err
			}
			if shared {
				return nil, identity.ErrForbidden
			}
		}
		if action == "reset" {
			password, hash, err := temporaryCredential()
			if err != nil {
				return nil, err
			}
			if _, err = s.Exec(ctx, "UPDATE accounts SET password_hash=$2 WHERE id=$1", uid, hash); err != nil {
				return nil, err
			}
			if _, err = s.Exec(ctx, "DELETE FROM sessions WHERE account_id=$1", uid); err != nil {
				return nil, err
			}
			return map[string]string{"memberId": s.member, "username": username, "phone": phone, "temporaryPassword": password}, nil
		}
		if changePhone {
			if strings.HasSuffix(contactSeparators.ReplaceAllString(s.contact, ""), *b.Phone) {
				return nil, invalid
			}
			old := identity.Normalize(phone)
			if _, err = s.Exec(ctx, "DELETE FROM login_identifiers WHERE account_id=$1 AND identifier=$2", uid, old); err != nil {
				return nil, err
			}
			if identity.Normalize(username) == old {
				username = *b.Phone
			}
			if _, err = s.Exec(ctx, "INSERT INTO login_identifiers(identifier,account_id) VALUES($1,$2) ON CONFLICT DO NOTHING", b.Phone, uid); err != nil {
				return nil, err
			}
			tag, err := s.Exec(ctx, `UPDATE accounts SET phone=$2,username=$3 WHERE id=$1 AND EXISTS(SELECT 1 FROM login_identifiers WHERE identifier=$2 AND account_id=$1)`, uid, b.Phone, username)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() != 1 {
				return nil, &problem{409, "CONFLICT", "That login already exists."}
			}
		}
		if changeName {
			if _, err = s.Exec(ctx, "UPDATE accounts SET full_name=$2 WHERE id=$1", uid, b.FullName); err != nil {
				return nil, err
			}
		}
		_, err = s.Exec(ctx, `UPDATE memberships SET role=$2,active=$3,preferred=preferred AND $3,area=nullif(coalesce($4,area),''),
 managed_login=managed_login AND role<>'ADMIN' AND $2<>'ADMIN' WHERE id=$1`, s.member, nextRole, nextActive, b.Area)
		if err != nil {
			return nil, err
		}
		return memberResult(ctx, s, nil)
	}
}

func (s memberScope) checkRemoval(ctx context.Context, uid, role, next string, active bool) error {
	if memberAdmin(role) && (!active || !memberAdmin(next)) {
		var another bool
		err := s.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memberships x JOIN accounts a ON x.account_id=a.id
 WHERE x.mandal_id=$1 AND x.active AND x.account_id<>$2 AND x.role IN ('ADMIN','SUPER_ADMIN') AND a.deleted_at IS NULL)`, s.mandal, uid).Scan(&another)
		if err != nil {
			return err
		}
		if !another {
			return &problem{409, "LAST_ADMIN", "Keep at least one active administrator."}
		}
	}
	var outstanding bool
	err := s.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM festivals f WHERE f.mandal_id=$1 AND (
 ($3 AND (SELECT coalesce(sum(amount_paise),0) FROM donations WHERE festival_id=f.id AND collector_id=$2 AND payment_mode='CASH' AND cancelled_at IS NULL)
 > (SELECT coalesce(sum(amount_paise),0) FROM cash_handovers WHERE festival_id=f.id AND sender_id=$2 AND state='ACCEPTED'))
 OR EXISTS(SELECT 1 FROM cash_handovers WHERE festival_id=f.id AND state='PENDING' AND (($3 AND sender_id=$2) OR ($4 AND recipient_id=$2)))))`,
		s.mandal, uid, !active || next == "MEMBER", !active || next == "MEMBER" || next == "COLLECTOR").Scan(&outstanding)
	if err != nil {
		return err
	}
	if outstanding {
		return &problem{409, "OUTSTANDING_CASH", "Settle cash and pending handovers first."}
	}
	return nil
}
