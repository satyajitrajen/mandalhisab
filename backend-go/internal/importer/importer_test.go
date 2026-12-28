package importer

import "testing"

func TestCivilDate(t *testing.T) {
	for _, date := range []string{"", "0000-01-01", "infinity", "today", "2026-02-29", "2099-01-01 00:00:00", "1/2/2026"} {
		if civilDate(date) {
			t.Errorf("accepted %q", date)
		}
	}
	if !civilDate("2024-02-29") {
		t.Fatal("rejected leap day")
	}
}
