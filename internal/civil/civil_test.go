package civil

import (
	"testing"
	"time"
)

func TestDates(t *testing.T) {
	for text, want := range map[string]Date{"0001-01-01": Min, "9999-12-31": Max} {
		if day, ok := Parse(text); !ok || day != want || day.String() != text {
			t.Errorf("Parse(%s) = %d, %v", text, day, ok)
		}
	}
	for _, text := range []string{"2026-02-29", "2026-1-1", "x026-01-01", "0000-01-01"} {
		if _, ok := Parse(text); ok {
			t.Errorf("Parse(%s) passed", text)
		}
	}
	monday, _ := New(2026, time.December, 28)
	if monday.Weekday() != 0 || monday.Year() != 2026 || monday.Month() != time.December || monday.Day() != 28 {
		t.Errorf("monday = %v", monday)
	}
	if Date(0).String() != "" || Date(0).Valid() || !Max.Valid() {
		t.Error("zero date")
	}
}
