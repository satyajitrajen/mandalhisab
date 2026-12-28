package importer

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/identity"
	paise "mandalhisab/internal/money"
)

type (
	area struct {
		ID, Name string
		Mandal   string     `json:"mandal_id"`
		Ward     string     `json:"ward_number"`
		Created  *time.Time `json:"created_at"`
	}
	book struct {
		ID, Status string
		Festival   string `json:"festival_id"`
		Number     string `json:"book_number"`
		First      int64  `json:"start_number"`
		Last       int64  `json:"end_number"`
		Used       int64  `json:"used_count"`
		Assigned   string `json:"assigned_to_user_id"`
	}
	donation struct {
		ID, Amount, Area, Address, Notes string
		Festival                         string     `json:"festival_id"`
		Receipt                          int64      `json:"receipt_number"`
		Donor                            string     `json:"donor_name"`
		Mobile                           string     `json:"mobile_number"`
		Mode                             string     `json:"payment_mode"`
		Collector                        string     `json:"collector_id"`
		Book                             string     `json:"receipt_book_id"`
		Cancelled                        bool       `json:"is_cancelled"`
		CancelledAt                      *time.Time `json:"cancelled_at"`
		Client                           string     `json:"client_uuid"`
		Signature                        string     `json:"signature_url"`
		Created                          *time.Time `json:"created_at"`
	}
	expense struct {
		ID, Title, Category, Amount, Date, Status, Notes string
		Festival                                         string     `json:"festival_id"`
		Mode                                             string     `json:"payment_mode"`
		PaidTo                                           string     `json:"paid_to"`
		Bill                                             string     `json:"bill_url"`
		Reason                                           string     `json:"bill_pending_reason"`
		Author                                           string     `json:"created_by_user_id"`
		Client                                           string     `json:"client_uuid"`
		Created                                          *time.Time `json:"created_at"`
	}
	handover struct {
		ID, Amount, Status string
		Festival           string     `json:"festival_id"`
		Client             string     `json:"client_uuid"`
		From               string     `json:"from_user_id"`
		To                 string     `json:"to_user_id"`
		Decided            *time.Time `json:"verified_at"`
		Created            *time.Time `json:"created_at"`
	}
	income struct {
		ID, Title, Amount, Date, Notes string
		Festival                       string     `json:"festival_id"`
		Author                         string     `json:"created_by_user_id"`
		Created                        *time.Time `json:"created_at"`
	}
	bank struct {
		ID, IFSC string
		Festival string     `json:"festival_id"`
		Name     string     `json:"bank_name"`
		Number   string     `json:"account_number"`
		Type     string     `json:"account_type"`
		UPI      string     `json:"upi_id"`
		Active   bool       `json:"is_active"`
		Created  *time.Time `json:"created_at"`
	}
	transfer struct {
		ID, Amount, Notes string
		Festival          string     `json:"festival_id"`
		From              string     `json:"from_bucket"`
		To                string     `json:"to_bucket"`
		Bank              string     `json:"bank_account_id"`
		Author            string     `json:"created_by_user_id"`
		Created           *time.Time `json:"created_at"`
	}
	balance struct {
		Bank, UPI  string
		Festival   string `json:"festival_id"`
		Treasurer  string `json:"cash_treasurer"`
		Collectors string `json:"cash_collectors"`
	}
	sequence struct {
		Festival string `json:"festival_id"`
		Next     int64  `json:"next_number"`
	}
	audit struct {
		Festival    string     `json:"festival_id"`
		President   string     `json:"president_user_id"`
		PresidentAt *time.Time `json:"president_signed_at"`
		Treasurer   string     `json:"treasurer_user_id"`
		TreasurerAt *time.Time `json:"treasurer_signed_at"`
	}
	deletion struct {
		ID        string
		User      string     `json:"user_id"`
		Scheduled *time.Time `json:"scheduled_for"`
		Created   *time.Time `json:"created_at"`
	}
)

type money struct {
	Areas     []area     `json:"mandal_areas"`
	Books     []book     `json:"receipt_books"`
	Donations []donation `json:"vargani_entries"`
	Expenses  []expense  `json:"expense_entries"`
	Handovers []handover `json:"cash_handovers"`
	Income    []income   `json:"other_income"`
	Banks     []bank     `json:"bank_accounts"`
	Transfers []transfer `json:"fund_transfers"`
	Balances  []balance  `json:"festival_balances"`
	Sequences []sequence `json:"receipt_sequences"`
	Audits    []audit    `json:"final_hisab_audits"`
	Deletions []deletion `json:"account_deletion_requests"`
}

// check refuses a snapshot with only some of the money tables. The missing
// ones would look like empty ones.
func (m money) check() error {
	present := []bool{m.Areas != nil, m.Books != nil, m.Donations != nil, m.Expenses != nil, m.Handovers != nil, m.Income != nil,
		m.Banks != nil, m.Transfers != nil, m.Balances != nil, m.Sequences != nil, m.Audits != nil, m.Deletions != nil}
	if slices.Contains(present, true) && slices.Contains(present, false) {
		return errors.New("the snapshot has only some of the money tables")
	}
	return nil
}

type MoneyReport struct {
	Donations, Expenses, Handovers, OtherIncome, Transfers int
	// Festivals open for new entries, and those whose old records and old
	// balances disagree. The second kind can be read but not changed.
	Reconciled   int
	Unreconciled []Mismatch
	Files        int
	MissingFiles int // also counts files of a type or size Go does not accept
	// Locked festivals without two different signers cannot be unlocked in the app.
	LockedWithoutSignatures int
	// Pending handovers from a person to themselves, imported as rejected.
	SelfHandoversClosed int
}

type Mismatch struct {
	Festival, Reason string
	// Paise in the order collectors, treasurer, bank, UPI.
	Records, Laravel buckets
}

type buckets [4]int64

func (b *buckets) add(o buckets) {
	for i := range b {
		b[i] += o[i]
	}
}
func (b buckets) negated() buckets { return buckets{-b[0], -b[1], -b[2], -b[3]} }

type entry struct {
	at               time.Time
	kind, ref, actor string
	d                buckets
}

func byMode(mode string, amount int64, spent bool) (buckets, error) {
	switch mode {
	case "CASH":
		if spent {
			return buckets{1: amount}, nil
		}
		return buckets{0: amount}, nil
	case "UPI":
		return buckets{3: amount}, nil
	case "CHEQUE", "NET_BANKING":
		return buckets{2: amount}, nil
	}
	return buckets{}, errors.New("unknown payment mode")
}

func when(t *time.Time) time.Time {
	if t == nil {
		return time.Unix(0, 0)
	}
	return *t
}

// loadMoney copies the old records, rebuilds every ledger from them, and
// opens a festival only when the result equals the balance Laravel kept.
func loadMoney(ctx context.Context, tx pgx.Tx, in Snapshot, files fs.FS) (*MoneyReport, error) {
	report := &MoneyReport{Donations: len(in.Donations), Expenses: len(in.Expenses), Handovers: len(in.Handovers), OtherIncome: len(in.Income), Transfers: len(in.Transfers),
		Unreconciled: []Mismatch{}}
	mandalOf, admins := map[string]string{}, map[string]string{}
	for _, f := range in.Festivals {
		mandalOf[f.ID] = f.Mandal
	}
	for _, role := range []string{"MEMBER", "COLLECTOR", "TREASURER", "ADMIN", "SUPER_ADMIN"} {
		for _, m := range in.Memberships {
			if m.Role == role {
				admins[m.Mandal] = m.User
			}
		}
	}
	entries := map[string][]entry{}
	add := func(festival string, e entry) { entries[festival] = append(entries[festival], e) }
	exec := func(table string, i int, query string, args ...any) error {
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return rowErr(table, i, err)
		}
		return nil
	}
	attach := func(url, mandal, user string, allowPDF bool) (*string, error) {
		if url == "" {
			return nil, nil
		}
		kind, raw := oldFile(files, url, allowPDF)
		if raw == nil {
			report.MissingFiles++
			return nil, nil
		}
		id := "fil_" + identity.Token()
		_, err := tx.Exec(ctx, "INSERT INTO files(id,mandal_id,content_type,content,created_by) VALUES($1,$2,$3,$4,$5)", id, mandal, kind, raw, user)
		report.Files++
		return &id, err
	}
	// A phone may still hold an entry it already sent, so its key must survive.
	// Laravel did not keep keys unique, so later repeats get a new one.
	keys := map[string]bool{}
	key := func(kind, festival, client, id string) string {
		k := kind + "\x00" + festival + "\x00" + client
		if client == "" || keys[k] {
			return "laravel:" + id
		}
		keys[k] = true
		return client
	}

	for i, m := range in.Mandals {
		file, err := attach(m.Logo, m.ID, admins[m.ID], false)
		if err != nil {
			return nil, rowErr("mandals", i, err)
		}
		if file != nil {
			if err = exec("mandals", i, "UPDATE mandals SET logo_file=$2 WHERE id=$1", m.ID, file); err != nil {
				return nil, err
			}
		}
	}
	for i, v := range in.Areas {
		if err := exec("mandal_areas", i, "INSERT INTO areas(id,mandal_id,name,ward_number,created_at) VALUES($1,$2,$3,nullif($4,''),$5)", v.ID, v.Mandal, v.Name, v.Ward, when(v.Created)); err != nil {
			return nil, err
		}
	}
	highest := map[string]int64{}
	for _, v := range in.Donations {
		highest[v.Book] = max(highest[v.Book], v.Receipt)
	}
	names := map[string]bool{}
	for i, v := range in.Books {
		if names[v.Festival+"\x00"+v.Number] {
			v.Number = fmt.Sprintf("%s (%d)", v.Number, v.First)
		}
		names[v.Festival+"\x00"+v.Number] = true
		if err := exec("receipt_books", i, "INSERT INTO receipt_books(id,festival_id,book_number,first_no,last_no,next_no,assigned_to,status) VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8)",
			v.ID, v.Festival, v.Number, v.First, v.Last, min(max(v.First+v.Used, highest[v.ID]+1), v.Last+1), v.Assigned, v.Status); err != nil {
			return nil, err
		}
	}
	for i, v := range in.Donations {
		amount, err := paise.Paise(v.Amount)
		d, err2 := byMode(v.Mode, amount, false)
		if err = errors.Join(err, err2); err != nil {
			return nil, rowErr("vargani_entries", i, err)
		}
		file, err := attach(v.Signature, mandalOf[v.Festival], v.Collector, false)
		if err != nil {
			return nil, rowErr("vargani_entries", i, err)
		}
		add(v.Festival, entry{when(v.Created), "DONATION", v.ID, v.Collector, d})
		var cancelled *time.Time
		if v.Cancelled {
			at := when(cmp.Or(v.CancelledAt, v.Created))
			cancelled = &at
			add(v.Festival, entry{at, "REVERSAL", v.ID, v.Collector, d.negated()})
		}
		if err = exec("vargani_entries", i, `INSERT INTO donations(id,festival_id,collector_id,client_id,donor_name,area,amount_paise,payment_mode,receipt_number,
 cancelled_at,created_at,book_id,mobile,address,notes,signature_file) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,nullif($12,''),nullif($13,''),nullif($14,''),nullif($15,''),$16)`,
			v.ID, v.Festival, v.Collector, key("d", v.Festival, v.Client, v.ID), v.Donor, v.Area, amount, v.Mode, v.Receipt, cancelled, when(v.Created), v.Book, v.Mobile, v.Address, v.Notes, file); err != nil {
			return nil, err
		}
	}
	for i, v := range in.Expenses {
		amount, err := paise.Paise(v.Amount)
		d, err2 := byMode(v.Mode, -amount, true)
		if err = errors.Join(err, err2); err != nil || !civilDate(v.Date) {
			return nil, rowErr("expense_entries", i, err)
		}
		file, err := attach(v.Bill, mandalOf[v.Festival], v.Author, true)
		if err != nil {
			return nil, rowErr("expense_entries", i, err)
		}
		if v.Status == "PAID" {
			add(v.Festival, entry{when(v.Created), "EXPENSE", v.ID, v.Author, d})
		}
		if err = exec("expense_entries", i, `INSERT INTO expenses(id,festival_id,author_id,client_id,title,amount_paise,payment_mode,initial_state,state,created_at,
 category,paid_to,spent_on,notes,bill_pending_reason,bill_file) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$10,nullif($11,''),$12,nullif($13,''),nullif($14,''),$15)`,
			v.ID, v.Festival, v.Author, key("e", v.Festival, v.Client, v.ID), v.Title, amount, v.Mode, v.Status, when(v.Created), v.Category, v.PaidTo, v.Date, v.Notes, v.Reason, file); err != nil {
			return nil, err
		}
	}
	states := map[string]string{"PENDING_APPROVAL": "PENDING", "VERIFIED_ACCEPTED": "ACCEPTED", "REJECTED": "REJECTED"}
	for i, v := range in.Handovers {
		amount, err := paise.Paise(v.Amount)
		if err != nil {
			return nil, rowErr("cash_handovers", i, err)
		}
		state := states[v.Status]
		if state == "PENDING" && v.From == v.To {
			// Nobody may approve their own cash. It never moved any money.
			state, v.Decided = "REJECTED", v.Created
			report.SelfHandoversClosed++
		}
		if state == "ACCEPTED" {
			add(v.Festival, entry{when(cmp.Or(v.Decided, v.Created)), "HANDOVER", v.ID, v.To, buckets{-amount, amount}})
		}
		if err = exec("cash_handovers", i, "INSERT INTO cash_handovers(id,festival_id,sender_id,recipient_id,client_id,amount_paise,state,created_at,decided_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)",
			v.ID, v.Festival, v.From, v.To, key("h", v.Festival, v.Client, v.ID), amount, state, when(v.Created), v.Decided); err != nil {
			return nil, err
		}
	}
	for i, v := range in.Income {
		amount, err := paise.Paise(v.Amount)
		if err != nil || !civilDate(v.Date) {
			return nil, rowErr("other_income", i, err)
		}
		// Laravel had no payment mode here and always credited treasurer cash.
		add(v.Festival, entry{when(v.Created), "INCOME", v.ID, v.Author, buckets{1: amount}})
		if err = exec("other_income", i, "INSERT INTO other_income(id,festival_id,author_id,client_id,title,amount_paise,payment_mode,received_on,notes,created_at) VALUES($1,$2,$3,$4,$5,$6,'CASH',$7,nullif($8,''),$9)",
			v.ID, v.Festival, v.Author, "laravel:"+v.ID, v.Title, amount, v.Date, v.Notes, when(v.Created)); err != nil {
			return nil, err
		}
	}
	for i, v := range in.Banks {
		if err := exec("bank_accounts", i, "INSERT INTO bank_accounts(id,festival_id,bank_name,account_number,ifsc,account_type,upi_id,active,created_at) VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8,$9)",
			v.ID, v.Festival, v.Name, v.Number, v.IFSC, v.Type, v.UPI, v.Active, when(v.Created)); err != nil {
			return nil, err
		}
	}
	places := map[string]int{"CASH_COLLECTORS": 0, "CASH_TREASURER": 1, "BANK": 2, "UPI": 3}
	for i, v := range in.Transfers {
		amount, err := paise.Paise(v.Amount)
		if err != nil {
			return nil, rowErr("fund_transfers", i, err)
		}
		var d buckets
		d[places[v.From]] -= amount
		d[places[v.To]] += amount
		add(v.Festival, entry{when(v.Created), "TRANSFER", v.ID, v.Author, d})
		if err = exec("fund_transfers", i, "INSERT INTO fund_transfers(id,festival_id,author_id,client_id,from_bucket,to_bucket,bank_account_id,amount_paise,notes,created_at) VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8,nullif($9,''),$10)",
			v.ID, v.Festival, v.Author, "laravel:"+v.ID, v.From, v.To, v.Bank, amount, v.Notes, when(v.Created)); err != nil {
			return nil, err
		}
	}
	for i, v := range in.Deletions {
		if v.Scheduled == nil {
			continue
		}
		if err := exec("account_deletion_requests", i, "INSERT INTO account_deletions(id,source,account_id,scheduled_for,created_at) VALUES($1,'APP',$2,$3,$4)", v.ID, v.User, v.Scheduled, when(v.Created)); err != nil {
			return nil, err
		}
	}

	kept := map[string]buckets{}
	for i, v := range in.Balances {
		var b buckets
		var errs [4]error
		b[0], errs[0] = paise.Paise(v.Collectors)
		b[1], errs[1] = paise.Paise(v.Treasurer)
		b[2], errs[2] = paise.Paise(v.Bank)
		b[3], errs[3] = paise.Paise(v.UPI)
		if err := errors.Join(errs[:]...); err != nil {
			return nil, rowErr("festival_balances", i, err)
		}
		kept[v.Festival] = b
	}
	next := map[string]int64{}
	for _, v := range in.Sequences {
		next[v.Festival] = v.Next
	}
	audits := map[string]audit{}
	for _, v := range in.Audits {
		audits[v.Festival] = v
	}
	for i, f := range in.Festivals {
		list := entries[f.ID]
		slices.SortStableFunc(list, func(a, b entry) int { return a.at.Compare(b.at) })
		var total buckets
		for _, e := range list {
			total.add(e.d)
		}
		opening, err := paise.Paise(f.Opening)
		if err != nil {
			return nil, rowErr("festivals", i, err)
		}
		// Laravel showed the opening balance in reports but in no bucket. It
		// starts as treasurer cash here, so the places add up to the report.
		final := total
		final[1] += opening
		reason := ""
		switch {
		case total != kept[f.ID]:
			reason = "The records and the stored balance differ."
		case slices.Min(final[:]) < 0:
			reason = "A balance is below zero."
		case opening < 0:
			reason = "The opening balance is below zero."
		case opening != 0 && admins[f.Mandal] == "":
			reason = "The mandal has no members."
		}
		if reason != "" {
			report.Unreconciled = append(report.Unreconciled, Mismatch{f.ID, reason, total, kept[f.ID]})
			continue
		}
		report.Reconciled++
		if err = exec("festivals", i, "INSERT INTO balances(festival_id,collector_cash,treasurer_cash,bank,upi,next_receipt) VALUES($1,$2,$3,$4,$5,$6)",
			f.ID, final[0], final[1], final[2], final[3], max(next[f.ID], 1)); err != nil {
			return nil, err
		}
		if opening != 0 {
			first := time.Unix(0, 0)
			if len(list) > 0 {
				first = list[0].at
			}
			list = append([]entry{{first, "OPENING", f.ID, admins[f.Mandal], buckets{1: opening}}}, list...)
		}
		for _, e := range list {
			if err = exec("festivals", i, "INSERT INTO ledger(festival_id,actor_id,kind,reference_id,collector_delta,treasurer_delta,bank_delta,upi_delta,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)",
				f.ID, e.actor, e.kind, e.ref, e.d[0], e.d[1], e.d[2], e.d[3], e.at); err != nil {
				return nil, err
			}
		}
		if f.Locked == nil || !*f.Locked {
			continue
		}
		a := audits[f.ID]
		if a.President == "" || a.Treasurer == "" || a.President == a.Treasurer {
			report.LockedWithoutSignatures++
			continue
		}
		if err = exec("final_hisab_audits", i, `INSERT INTO hisab_versions(festival_id,revision,totals,president,president_at,treasurer,treasurer_at)
 SELECT t.festival_id,f.revision,to_jsonb(t),$2,$3,$4,$5 FROM festival_totals t JOIN festivals f ON f.id=t.festival_id WHERE f.id=$1`, f.ID, a.President, a.PresidentAt, a.Treasurer, a.TreasurerAt); err != nil {
			return nil, err
		}
	}
	return report, nil
}

// oldFile finds a stored path or public address in a copy of storage/app.
func oldFile(files fs.FS, url string, allowPDF bool) (string, []byte) {
	if files == nil {
		return "", nil
	}
	if _, path, ok := strings.Cut(url, "/storage/"); ok {
		url = path
	}
	for _, name := range []string{url, "public/" + url, "private/" + url} {
		if !fs.ValidPath(name) {
			continue
		}
		f, err := files.Open(name)
		if err != nil {
			continue
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 5<<20+1))
		if err != nil || len(raw) > 5<<20 {
			return "", nil
		}
		kind := http.DetectContentType(raw)
		if kind == "application/pdf" && allowPDF {
			return kind, raw
		}
		if _, _, err = image.DecodeConfig(bytes.NewReader(raw)); err == nil && (kind == "image/png" || kind == "image/jpeg") {
			return kind, raw
		}
		return "", nil
	}
	return "", nil
}
