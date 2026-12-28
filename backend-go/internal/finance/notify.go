package finance

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"mandalhisab/internal/identity"
)

// Audiences other than a single account id.
const (
	officers = "officers" // administrators and treasurers, except the actor
	everyone = "everyone"
)

// notify writes messages in the posting's own transaction, so a notification
// exists exactly when its record does. Each is written in the reader's language.
func (sc scope) notify(ctx context.Context, kind, ref, audience string, paise int64, name string, receipt int64) error {
	var actor, festival string
	if err := sc.tx.QueryRow(ctx, `SELECT (SELECT full_name FROM accounts WHERE id=$1),(SELECT name FROM festivals WHERE id=$2)`, sc.User, sc.Festival).Scan(&actor, &festival); err != nil {
		return err
	}
	var title, body [2]string // English, Marathi
	amount := rupees(paise)
	switch kind {
	case "VARGANI_CREATED":
		title = [2]string{"New vargani received", "नवीन वर्गणी जमा"}
		body = [2]string{fmt.Sprintf("%s paid %s (receipt #%d).", name, amount, receipt), fmt.Sprintf("%s यांनी %s दिले (पावती #%d).", name, amount, receipt)}
	case "EXPENSE_CREATED":
		title = [2]string{"Expense recorded", "खर्च नोंदवला"}
		body = [2]string{name + " · " + amount, name + " · " + amount}
	case "HANDOVER_INITIATED":
		title = [2]string{"Cash handover submitted", "रोख हस्तांतरण पाठवले"}
		body = [2]string{fmt.Sprintf("%s submitted %s for verification.", actor, amount), fmt.Sprintf("%s यांनी पडताळणीसाठी %s पाठवले.", actor, amount)}
	case "HANDOVER_APPROVED":
		title = [2]string{"Cash handover approved", "रोख हस्तांतरण मंजूर"}
		body = [2]string{fmt.Sprintf("%s accepted %s.", actor, amount), fmt.Sprintf("%s यांनी %s स्वीकारले.", actor, amount)}
	case "HANDOVER_REJECTED":
		title = [2]string{"Cash handover rejected", "रोख हस्तांतरण नाकारले"}
		body = [2]string{fmt.Sprintf("%s rejected the %s handover.", actor, amount), fmt.Sprintf("%s यांनी %s चे हस्तांतरण नाकारले.", actor, amount)}
	case "FINAL_HISAB_SIGNED":
		title = [2]string{"Final hisab locked", "अंतिम हिशोब बंद"}
		body = [2]string{festival + " is signed and locked.", festival + " चा हिशोब सही करून बंद केला आहे."}
	case "FINAL_HISAB_UNLOCKED":
		title = [2]string{"Final hisab unlocked", "अंतिम हिशोब पुन्हा उघडला"}
		body = [2]string{festival + " was unlocked. Entries can be corrected.", festival + " चा हिशोब पुन्हा उघडला आहे. नोंदी दुरुस्त करता येतील."}
	default:
		return fmt.Errorf("unknown notification %s", kind)
	}
	_, err := sc.tx.Exec(ctx, `INSERT INTO notifications(id,account_id,mandal_id,festival_id,kind,reference_id,title,body)
 SELECT 'ntf_'||$1||'_'||row_number() OVER (ORDER BY u.id),u.id,$2,$3,$4,$5,
  CASE u.language WHEN 'mr' THEN $7 ELSE $6 END,CASE u.language WHEN 'mr' THEN $9 ELSE $8 END
 FROM memberships x JOIN accounts u ON u.id=x.account_id
 WHERE x.mandal_id=$2 AND x.active AND u.deleted_at IS NULL AND (u.id=$10 OR $10='everyone'
  OR $10='officers' AND x.role IN ('ADMIN','SUPER_ADMIN','TREASURER') AND u.id<>$11)`,
		identity.Token(), sc.mandal, sc.Festival, kind, ref, title[0], title[1], body[0], body[1], audience, sc.User)
	return err
}

// rupees groups digits the Indian way: ₹12,34,567.50.
func rupees(paise int64) string {
	s := strconv.FormatInt(paise/100, 10)
	out := s[max(0, len(s)-3):]
	for s = s[:max(0, len(s)-3)]; s != ""; s = s[:max(0, len(s)-2)] {
		out = s[max(0, len(s)-2):] + "," + out
	}
	if paise%100 != 0 {
		out += fmt.Sprintf(".%02d", paise%100)
	}
	return "₹" + strings.TrimPrefix(out, ",")
}
