package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"regexp"
	"strings"
	"time"
)

type Service struct{ Pool *pgxpool.Pool }

var ErrUnauthorized = errors.New("invalid credentials or session")
var ErrForbidden = errors.New("active membership required")
var phonePattern = regexp.MustCompile(`^(?:\+?91)?([6-9][0-9]{9})$`)

func Normalize(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if m := phonePattern.FindStringSubmatch(value); m != nil {
		return m[1]
	}
	return value
}

type Pair struct {
	Access    string `json:"accessToken"`
	Refresh   string `json:"refreshToken"`
	ExpiresIn int    `json:"expiresIn"`
}

func Token() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func digest(token string) []byte { sum := sha256.Sum256([]byte(token)); return sum[:] }
func newPair() Pair              { return Pair{"goa_" + Token(), "gor_" + Token(), 3600} }
func (s Service) Login(ctx context.Context, input, password string) (Pair, string, error) {
	var uid, hash string
	err := s.Pool.QueryRow(ctx, `SELECT a.id,a.password_hash FROM accounts a JOIN login_identifiers l ON a.id=l.account_id WHERE l.identifier=$1 AND a.deleted_at IS NULL`, Normalize(input)).Scan(&uid, &hash)
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		return Pair{}, "", err
	}
	// Keep an absent account on the slow verification path too.
	if missing {
		hash = "$2y$10$FE9lg22.nXoLufco2IW6cO9pkWb0h9kZSmPAWwdK8g4xJ3OCHe412"
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || missing {
		return Pair{}, "", ErrUnauthorized
	}
	pair := newPair()
	tag, err := s.Pool.Exec(ctx, `INSERT INTO sessions(access_hash,refresh_hash,account_id,expires_at,refresh_until)
 SELECT $1,$2,id,now()+interval '1 hour',now()+interval '30 days' FROM accounts
 WHERE id=$3 AND password_hash=$4 AND deleted_at IS NULL FOR SHARE`, digest(pair.Access), digest(pair.Refresh), uid, hash)
	if err == nil && tag.RowsAffected() != 1 {
		return Pair{}, "", ErrUnauthorized
	}
	return pair, uid, err
}
func (s Service) Refresh(ctx context.Context, raw string) (Pair, error) {
	pair := newPair()
	var uid string
	// A competing refresh must no longer match the old hash after the first update.
	err := s.Pool.QueryRow(ctx, `UPDATE sessions s SET access_hash=$1,refresh_hash=$2,expires_at=now()+interval '1 hour',refresh_until=now()+interval '30 days'
 FROM accounts a WHERE s.account_id=a.id AND a.deleted_at IS NULL AND s.refresh_hash=$3 AND s.refresh_until>now() RETURNING s.account_id`, digest(pair.Access), digest(pair.Refresh), digest(raw)).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Pair{}, ErrUnauthorized
	}
	return pair, err
}
func (s Service) Resolve(ctx context.Context, access string) (string, error) {
	var uid string
	if !strings.HasPrefix(access, "goa_") {
		return "", ErrUnauthorized
	}
	err := s.Pool.QueryRow(ctx, `SELECT account_id FROM sessions JOIN accounts ON accounts.id=account_id WHERE access_hash=$1 AND expires_at>now() AND accounts.deleted_at IS NULL`, digest(access)).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnauthorized
	}
	return uid, err
}
func (s Service) Logout(ctx context.Context, access string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM sessions WHERE access_hash=$1", digest(access))
	return err
}

type Mandal struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Role    string  `json:"role"`
	Contact *string `json:"contactNumber"`
	Default bool    `json:"isDefault"`
	Paid    bool    `json:"registrationPaid"`
	Through *string `json:"registrationPaidThrough"`
}
type Profile struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Username    *string  `json:"username"`
	Phone       *string  `json:"phone"`
	Email       *string  `json:"email"`
	Language    string   `json:"defaultLanguage"`
	Mandals     []Mandal `json:"mandals"`
	Required    bool     `json:"registrationPaymentRequired"`
	Unpaid      *Mandal  `json:"unpaidMandal"`
	PaidThrough *string  `json:"registrationPaidThrough"`
	Festival    *string  `json:"activeFestivalId"`
	// Set while a deletion can still be cancelled.
	Deletion *Deletion `json:"accountDeletion"`
}

func (s Service) Profile(ctx context.Context, uid string) (Profile, error) {
	p := Profile{ID: uid, Mandals: []Mandal{}}
	var deletion *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT full_name,username,phone,email,language,
 (SELECT scheduled_for FROM account_deletions WHERE account_id=a.id AND source='APP' AND status='PENDING')
 FROM accounts a WHERE id=$1 AND deleted_at IS NULL`, uid).Scan(&p.Name, &p.Username, &p.Phone, &p.Email, &p.Language, &deletion)
	if err != nil {
		return p, err
	}
	if deletion != nil {
		p.Deletion = newDeletion(*deletion)
	}
	rows, err := s.Pool.Query(ctx, `SELECT m.id,m.name,x.role,m.contact_number,x.preferred,coalesce(m.paid_through>=current_date,false),m.paid_through::text,
 (SELECT id FROM festivals f WHERE f.mandal_id=m.id AND status='ACTIVE' ORDER BY start_date DESC,id LIMIT 1)
 FROM memberships x JOIN mandals m ON x.mandal_id=m.id WHERE x.account_id=$1 AND x.active AND m.deleted_at IS NULL ORDER BY x.preferred DESC,m.id`, uid)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Mandal
		var festival *string
		if err = rows.Scan(&m.ID, &m.Name, &m.Role, &m.Contact, &m.Default, &m.Paid, &m.Through, &festival); err != nil {
			return p, err
		}
		if len(p.Mandals) == 0 {
			m.Default = true
			p.PaidThrough = m.Through
			p.Festival = festival
			if !m.Paid && (m.Role == "ADMIN" || m.Role == "SUPER_ADMIN") {
				p.Required = true
				p.Unpaid = &m
			}
		}
		p.Mandals = append(p.Mandals, m)
	}
	return p, rows.Err()
}
func (s Service) Select(ctx context.Context, uid, mid string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", uid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE memberships SET preferred=false WHERE account_id=$1 AND preferred", uid); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE memberships AS x SET preferred=true FROM mandals m WHERE x.account_id=$1 AND x.mandal_id=m.id AND m.id=$2 AND x.active AND m.deleted_at IS NULL`, uid, mid)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrForbidden
		}
		return nil
	})
}

// RegisterDevice ties a push token to the current session. A phone that
// changes hands moves with its newest sign-in.
func (s Service) RegisterDevice(ctx context.Context, access, token, platform string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM device_tokens WHERE session_hash=$1 AND token<>$2", digest(access), token); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO device_tokens(token,session_hash,platform) VALUES($1,$2,$3)
 ON CONFLICT (token) DO UPDATE SET session_hash=excluded.session_hash,platform=excluded.platform`, token, digest(access), platform)
		return err
	})
}
