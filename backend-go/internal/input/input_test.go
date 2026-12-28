package input

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestRules(t *testing.T) {
	long := strings.Repeat("अ", 25) + "1"
	for _, c := range []struct {
		name  string
		check func(string) string
		value string
		ok    bool
	}{
		{"marathi name", CheckName, "श्री गणेश क्षीरसागर", true},
		{"latin name", CheckName, "D'Souza-Patil Jr.", true},
		{"joiner", CheckName, "र" + string(rune(0x200D)) + "य", true},
		{"short name", CheckName, "A", false},
		{"digit name", CheckName, "Ram 2", false},
		{"override", CheckName, "Ram" + string(rune(0x202E)) + "x", false},
		{"long name", CheckName, strings.Repeat("a", NameMax+1), false},
		{"email", CheckEmail, "a.b@example.co.in", true},
		{"email display name", CheckEmail, "a<b@example.com>", false},
		{"email no dot", CheckEmail, "a@localhost", false},
		{"email newline", CheckEmail, "a@example.com\nbcc:x@y.zz", false},
		{"email long", CheckEmail, strings.Repeat("a", EmailMax) + "@example.com", false},
		{"password", CheckPassword, "secret12", true},
		{"password letters", CheckPassword, "secretsecret", false},
		{"password numbers", CheckPassword, "1234567890", false},
		{"password bytes", CheckPassword, long, false},
		{"password long", CheckPassword, strings.Repeat("a1", 33), false},
		{"pincode", CheckPincode, "411001", true},
		{"pincode zero", CheckPincode, "011001", false},
		{"upi", CheckUPI, "mandal@okhdfcbank", true},
		{"upi optional", CheckUPI, "", true},
		{"upi bad", CheckUPI, "mandal", false},
		{"ifsc", CheckIFSC, "SBIN0001234", true},
		{"ifsc fifth letter", CheckIFSC, "SBIN1001234", false},
		{"account", CheckAccountNumber, "123456789", true},
		{"account short", CheckAccountNumber, "12345678", false},
		{"account long", CheckAccountNumber, strings.Repeat("1", 19), false},
		{"date", CheckDate, "2024-02-29", true},
		{"date bad", CheckDate, "2026-02-29", false},
		{"note lines", func(s string) string { return CheckNote(s, NotesMax) }, "एक\nदोन", true},
		{"note long", func(s string) string { return CheckNote(s, NotesMax) }, strings.Repeat("अ", NotesMax+1), false},
		{"note hidden", func(s string) string { return CheckNote(s, NotesMax) }, "a" + string(rune(0x202E)), false},
	} {
		if got := c.check(c.value); (got == "") != c.ok {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	for in, want := range map[string]string{"+91 98765-43210": "9876543210", "09876543210": "9876543210", "5876543210": "", "98765": ""} {
		if got := Phone(in); got != want {
			t.Errorf("phone %s: %s", in, got)
		}
	}
	if Line("  a \t b\n") != "a b" {
		t.Error("whitespace")
	}
}

// The Flutter app lives in its own repository, checked out beside this one.
func TestFlutterLimits(t *testing.T) {
	raw, err := os.ReadFile("../../../mobileapp/lib/core/utils/input_limits.dart")
	if os.IsNotExist(err) {
		t.Skip("Flutter checkout not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	dart := map[string]int{}
	for _, m := range regexp.MustCompile(`static const int (\w+) = (\d+);`).FindAllStringSubmatch(string(raw), -1) {
		dart[m[1]], _ = strconv.Atoi(m[2])
	}
	want := map[string]int{"nameMin": NameMin, "nameMax": NameMax, "emailMax": EmailMax, "passwordMin": PasswordMin, "passwordMax": PasswordMax,
		"passwordBytes": PasswordBytes, "passwordCheckMax": PasswordCheckMax, "mandalNameMin": MandalNameMin, "mandalNameMax": MandalNameMax,
		"addressMin": AddressMin, "addressMax": AddressMax, "cityMin": CityMin, "cityMax": CityMax, "wardMax": WardMax,
		"registrationNumberMax": RegistrationNumberMax, "upiMax": UpiMax, "yearMin": YearMin, "resetCodeMin": ResetCodeMin, "resetCodeMax": ResetCodeMax,
		"festivalNameMin": FestivalNameMin, "festivalNameMax": FestivalNameMax, "descriptionMax": DescriptionMax, "donorNameMax": DonorNameMax,
		"areaNameMax": AreaNameMax, "titleMax": TitleMax, "paidToMax": PaidToMax, "notesMax": NotesMax, "bankNameMin": BankNameMin,
		"bankNameMax": BankNameMax, "accountNumberMin": AccountNumberMin, "accountNumberMax": AccountNumberMax,
		"bookNumberMax": BookNumberMax, "reasonMax": ReasonMax}
	for k, v := range want {
		if dart[k] != v {
			t.Errorf("%s: Go %d, Flutter %d", k, v, dart[k])
		}
	}
	if len(dart) != len(want) {
		t.Errorf("Flutter has %d limits, Go has %d", len(dart), len(want))
	}
}
