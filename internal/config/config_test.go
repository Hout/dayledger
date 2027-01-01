package config_test

import (
	"errors"
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/golden"
)

func date(t *testing.T, text string) civil.Date {
	t.Helper()
	day, ok := civil.Parse(text)
	if !ok {
		t.Fatalf("bad date %q", text)
	}
	return day
}

func TestParseNearLikePython(t *testing.T) {
	type nearCase struct{ Today, Text, Found string }
	for _, c := range golden.Load[nearCase](t, "near") {
		got := ""
		found, err := config.ParseNear(c.Text, "%d-%m", date(t, c.Today))
		var far *config.NotNearError
		switch {
		case err == nil:
			got = civil.Of(found).String()
		case errors.As(err, &far):
			got = err.Error()
		}
		if got != c.Found {
			t.Errorf("ParseNear(%q, %s) = %q, want %q", c.Text, c.Today, got, c.Found)
		}
	}
}

func TestDatetimesLikePython(t *testing.T) {
	type datetimeCase struct {
		Zone, Text, Day, OK, Error string
		Bounds                     []string
	}
	today := date(t, "2026-12-28")
	for _, c := range golden.Load[datetimeCase](t, "datetimes") {
		cfg, err := config.Default("").WithZone(c.Zone)
		if err != nil {
			t.Fatal(err)
		}
		if c.Day != "" {
			from, to := cfg.DayBounds(date(t, c.Day))
			if from != c.Bounds[0] || to != c.Bounds[1] {
				t.Errorf("%s DayBounds(%s) = %q, %q, want %q", c.Zone, c.Day, from, to, c.Bounds)
			}
			continue
		}
		got, message := "", ""
		if parsed, err := cfg.ParseDatetime(c.Text, today); err != nil {
			message = err.Error()
		} else {
			got = config.UTCISO(parsed)
		}
		if got != c.OK || message != c.Error {
			t.Errorf("%s ParseDatetime(%q) = %q %q, want %q %q", c.Zone, c.Text, got, message, c.OK, c.Error)
		}
	}
}
