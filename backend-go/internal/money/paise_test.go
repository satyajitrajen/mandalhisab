package money

import "testing"

func TestPaise(t *testing.T) {
	for input, want := range map[string]int64{"0": 0, "1": 100, "0.01": 1, "-0.05": -5, "101.00": 10100, "123.4": 12340, "9999999999999.99": 999999999999999} {
		got, err := Paise(input)
		if err != nil || got != want {
			t.Errorf("%q got %d, %v", input, got, err)
		}
	}
	for _, input := range []string{"1.234", "", "+12", "1e6", "1.", "1,00", "1.-1", "NaN", "9999999999999999999"} {
		if _, err := Paise(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
