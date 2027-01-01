package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/config"
)

func load(t *testing.T, content string) (config.Config, error) {
	t.Helper()
	t.Setenv("TZ", "Europe/Amsterdam")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(dir, "")
}

func TestLoad(t *testing.T) {
	cfg, err := load(t, `
[format]
date = "%d-%m"
[todos]
default_priority = "low"
default_due_working_days = 3
default_plan_working_days = 0
max_per_workday = 0
done_entry = false
working_days = ["sun", " Mon "]
holidays = ["12-25", "2027-01-04", 2027-03-29]
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TZName != "Europe/Amsterdam" || cfg.DueDays != 3 || cfg.PlanDays != 0 || cfg.DoneEntry ||
		cfg.MaxPerWorkday != 0 || cfg.DefaultPriority != "low" {
		t.Errorf("config = %+v", cfg)
	}
	for day, working := range map[string]bool{
		"2026-12-27": true, "2026-12-28": true, "2026-12-29": false, "2027-01-04": false,
		"2027-03-29": false, "2028-12-25": false,
	} {
		if got := cfg.IsWorkingDay(date(t, day)); got != working {
			t.Errorf("IsWorkingDay(%s) = %v", day, got)
		}
	}
	noon := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	if got := cfg.FmtDatetime(noon); got != "2026-12-28 12:00 Europe/Amsterdam" {
		t.Error(got)
	}
	if got := cfg.FmtISODate("2026-12-28") + cfg.FmtISODate("x"); got != "28-12x" {
		t.Error(got)
	}
	if _, err := cfg.ParseISODate("x"); err == nil {
		t.Error("bad date passed")
	}
	if day, err := cfg.ParseDate("29-12", 0); err != nil || day.Day() != 29 || cfg.Today() == 0 {
		t.Error(day, err)
	}
}

func TestLoadErrors(t *testing.T) {
	for content, message := range map[string]string{
		"[format":                                   "Cannot read config",
		"format = 1":                                "must be tables",
		"[format]\ndate = \"%Z\"":                   "%Z or %z",
		"[format]\ndate = \"%Q\"":                   "Invalid strftime directive",
		"[format]\ndate = \"%d %j\"":                "",
		"[format]\ndate = \"%j\"":                   "",
		"[format]\ndatetime = \"%d %U\"":            "they need the year",
		"[format]\ntimezone = \"Nope\"":             "Unknown IANA timezone: 'Nope'",
		"[format]\ntimezone = \"Local\"":            "Unknown IANA timezone",
		"[todos]\ndefault_priority = \"x\"":         "default_priority",
		"[todos]\nmax_per_workday = -1":             "must be >= 0",
		"[todos]\nmax_per_workday = true":           "must be an integer",
		"[todos]\nworking_days = []":                "non-empty list",
		"[todos]\nworking_days = [1]":               "Invalid weekday 1; use mon..sun",
		"[todos]\ndone_entry = 1":                   "true or false",
		"[todos]\nholidays = 1":                     "list of dates",
		"[todos]\nholidays = [\"02-30\"]":           "Invalid todos.holidays date '02-30'",
		"[todos]\nholidays = [2027-01-01T10:00:00]": "'2027-01-01 10:00:00'",
		"[todos]\nholidays = [\"x\"]":               "'x'",
	} {
		_, err := load(t, content)
		if message != "" && (err == nil || !strings.Contains(err.Error(), message)) {
			t.Errorf("%q: %v, want %q", content, err, message)
		}
	}
}

func TestZonesAndPaths(t *testing.T) {
	t.Setenv("TZ", "Nope")
	if _, err := config.Default("").WithZone("local"); err == nil {
		t.Error("bad TZ passed")
	}
	t.Setenv("TZ", "")
	if cfg, err := config.Default("").WithZone("local"); err == nil && cfg.TZName == "" {
		t.Error("no zone name")
	}
	if _, err := config.Load(t.TempDir(), filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("missing --config passed")
	}
	home := t.TempDir()
	if got := config.FindDataDir(home); filepath.Base(got) != config.DataDirName {
		t.Error(got)
	}
	if config.ParseUTC("2026-12-28T10:00:00Z").Hour() != 10 || config.ParseUTC("x").Year() != 1970 {
		t.Error("ParseUTC")
	}
}

func TestPeriods(t *testing.T) {
	for _, c := range []struct{ period, day, start, end, before, after string }{
		{"day", "2026-12-31", "2026-12-31", "2026-12-31", "2026-12-30", "2027-01-01"},
		{"week", "2026-12-31", "2026-12-28", "2027-01-03", "2026-12-21", "2027-01-04"},
		{"month", "2026-12-31", "2026-12-01", "2026-12-31", "2026-11-01", "2027-01-01"},
		{"week", "9999-12-31", "9999-12-27", "9999-12-31", "9999-12-20", ""},
		{"month", "0001-01-05", "0001-01-01", "0001-01-31", "", "0001-02-01"},
	} {
		start, end := config.PeriodBounds(c.period, date(t, c.day))
		before, after := config.AdjacentPeriods(c.period, date(t, c.day))
		got := []string{start.String(), end.String(), before.String(), after.String()}
		want := []string{c.start, c.end, c.before, c.after}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s %s: %v, want %v", c.period, c.day, got, want)
		}
	}
}

func TestUnknownKeysWarn(t *testing.T) {
	cfg, err := load(t, "top = 1\n[format]\ndatte = \"%d\"\ntimezone = \"UTC\"\n[todos]\nmax_per_workdays = 3\n[todo]\nx = 1\n")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, warning := range cfg.Warnings {
		keys = append(keys, strings.Fields(warning)[3])
	}
	if got := strings.Join(keys, " "); got != "format.datte todo todos.max_per_workdays top" {
		t.Errorf("%q", cfg.Warnings)
	}
	cfg, err = load(t, "[format]\ndate = \"%d-%m\"\ndatetime = \"%H:%M\"\ntimezone = \"UTC\"\n[todos]\n"+
		"default_priority = \"low\"\ndefault_plan_working_days = 1\ndefault_due_working_days = 1\n"+
		"max_per_workday = 1\ndone_entry = false\nworking_days = [\"mon\"]\nholidays = []\n")
	if err != nil || len(cfg.Warnings) != 0 {
		t.Error(err, cfg.Warnings)
	}
}

func TestFirstBadCountIsStable(t *testing.T) {
	for range 50 {
		_, err := load(t, "[todos]\nmax_per_workday = -1\ndefault_plan_working_days = -1\ndefault_due_working_days = -1\n")
		if err == nil || !strings.Contains(err.Error(), "default_due_working_days") {
			t.Fatal(err)
		}
	}
}
