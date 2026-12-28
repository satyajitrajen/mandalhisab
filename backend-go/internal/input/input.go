// Package input holds the limits and cleanup rules for text people type.
// The Flutter copy is lib/core/utils/input_limits.dart; a test compares them.
package input

import (
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	NameMin               = 2
	NameMax               = 80
	EmailMax              = 190
	PasswordMin           = 8
	PasswordMax           = 64
	PasswordBytes         = 72 // bcrypt ignores anything longer
	PasswordCheckMax      = 128
	MandalNameMin         = 2
	MandalNameMax         = 150
	AddressMin            = 5
	AddressMax            = 500
	CityMin               = 2
	CityMax               = 100
	WardMax               = 50
	RegistrationNumberMax = 100
	UpiMax                = 100
	YearMin               = 1800
	ResetCodeMin          = 32
	ResetCodeMax          = 128
	FestivalNameMin       = 2
	FestivalNameMax       = 150
	DescriptionMax        = 500
	DonorNameMax          = 120
	AreaNameMax           = 100
	TitleMax              = 150
	PaidToMax             = 120
	NotesMax              = 250
	BankNameMin           = 2
	BankNameMax           = 100
	AccountNumberMin      = 9
	AccountNumberMax      = 18
	BookNumberMax         = 50
	ReasonMax             = 500
)

type Issue struct {
	Field string `json:"field"`
	Issue string `json:"issue"`
}

// Error carries rejected fields out of a service.
type Error struct{ Issues Issues }

func (*Error) Error() string { return "invalid fields" }

// Err returns nil when nothing was rejected.
func (e Issues) Err() error {
	if len(e) == 0 {
		return nil
	}
	return &Error{e}
}

// Issues collects at most one message for each field.
type Issues []Issue

func (e *Issues) Add(field, message string) {
	if message == "" {
		return
	}
	for _, v := range *e {
		if v.Field == field {
			return
		}
	}
	*e = append(*e, Issue{field, message})
}

var (
	personName = regexp.MustCompile(`^\p{L}[\p{L}\p{M}\x{200C}\x{200D} .'\-]*$`)
	emailShape = regexp.MustCompile(`^[^\s@]+@[^\s@.]+(\.[^\s@.]+)+$`)
	mobile     = regexp.MustCompile(`^[6-9][0-9]{9}$`)
	pincode    = regexp.MustCompile(`^[1-9][0-9]{5}$`)
	upi        = regexp.MustCompile(`^[A-Za-z0-9._\-]{2,}@[A-Za-z]{2,}$`)
	ifsc       = regexp.MustCompile(`^[A-Z]{4}0[A-Z0-9]{6}$`)
	account    = regexp.MustCompile(`^[0-9]{9,18}$`)
	nonDigits  = regexp.MustCompile(`[^0-9]`)
)

// Line collapses whitespace in a single-line field.
func Line(s string) string { return strings.Join(strings.Fields(s), " ") }

func Email(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Phone returns the ten digits of an Indian mobile number, or "".
func Phone(s string) string {
	d := nonDigits.ReplaceAllString(s, "")
	if len(d) == 12 && strings.HasPrefix(d, "91") {
		d = d[2:]
	} else if len(d) == 11 && d[0] == '0' {
		d = d[1:]
	}
	if !mobile.MatchString(d) {
		return ""
	}
	return d
}

// Hidden reports control characters, direction overrides, byte-order marks and
// invalid UTF-8. Zero-width joiners stay allowed because Marathi needs them.
func Hidden(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r >= 0x7F && r <= 0x9F || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0xFEFF {
			return true
		}
	}
	return false
}

// Text checks an already cleaned single-line value. A minimum of 0 makes it optional.
func Text(s string, min, max int) string {
	n := utf8.RuneCountInString(s)
	switch {
	case s == "" && min == 0:
		return ""
	case s == "":
		return "This field is required."
	case Hidden(s):
		return "Contains hidden or invalid characters."
	case n < min:
		return "This is too short."
	case n > max:
		return "This is too long."
	}
	return ""
}

func CheckName(s string) string {
	if m := Text(s, NameMin, NameMax); m != "" {
		return m
	}
	if !personName.MatchString(s) {
		return "Use letters, spaces, dots, hyphens and apostrophes only."
	}
	return ""
}

func CheckEmail(s string) string {
	if m := Text(s, 1, EmailMax); m != "" {
		return m
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || !emailShape.MatchString(s) {
		return "Enter a valid email address."
	}
	return ""
}

func CheckPassword(s string) string {
	n := utf8.RuneCountInString(s)
	var letter, number bool
	for _, r := range s {
		letter = letter || unicode.IsLetter(r)
		number = number || unicode.IsNumber(r)
	}
	switch {
	case Hidden(s):
		return "Contains hidden or invalid characters."
	case n < PasswordMin:
		return "Use at least 8 characters."
	case n > PasswordMax || len(s) > PasswordBytes:
		return "This password is too long."
	case !letter || !number:
		return "Use both letters and numbers."
	}
	return ""
}

func CheckMobile(s string) string {
	if !mobile.MatchString(s) {
		return "Enter a valid 10-digit Indian mobile number."
	}
	return ""
}

func CheckPincode(s string) string {
	if !pincode.MatchString(s) {
		return "Enter a valid 6-digit pincode."
	}
	return ""
}

func CheckUPI(s string) string {
	if m := Text(s, 0, UpiMax); m != "" || s == "" {
		return m
	}
	if !upi.MatchString(s) {
		return "Enter a valid UPI ID."
	}
	return ""
}

func CheckIFSC(s string) string {
	if !ifsc.MatchString(s) {
		return "Enter a valid 11-character IFSC code."
	}
	return ""
}

func CheckAccountNumber(s string) string {
	if !account.MatchString(s) {
		return "Enter a valid account number of 9 to 18 digits."
	}
	return ""
}

// CheckDate accepts a real calendar date from this century.
func CheckDate(s string) string {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil || d.Year() < 2000 || d.Year() > 2100 {
		return "Enter a valid date."
	}
	return ""
}

// Note cleans multi-line text: at most one blank line in a row.
func Note(s string) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s), "\n")
	var out []string
	for _, l := range lines {
		l = strings.TrimRight(l, " \t")
		if l != "" || len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, l)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// CheckNote is Text for optional multi-line values.
func CheckNote(s string, max int) string {
	return Text(strings.NewReplacer("\n", " ", "\t", " ").Replace(s), 0, max)
}
