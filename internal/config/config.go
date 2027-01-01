// Package config loads the journal configuration and converts dates and times
// at the input and output boundary.
package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	// Zone data for systems that have none.
	_ "time/tzdata"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/strftime"
)

// YearWindowDays is how far from the reference day a date typed without a year may be.
const YearWindowDays = 183

// Config is the journal's settings.
type Config struct {
	DataDir        string
	DateFormat     string
	DatetimeFormat string
	// Timezone is the configured name; TZName is the resolved one.
	Timezone        string
	TZName          string
	Zone            *time.Location
	DefaultPriority string
	DueDays         int
	PlanDays        int
	MaxPerWorkday   int
	// DoneEntry: completing a todo writes a DONE entry.
	DoneEntry bool
	// WorkingDays is indexed from Monday.
	WorkingDays [7]bool
	Holidays    map[civil.Date]bool
	// Yearly holds holidays that return every year, as "MM-DD".
	Yearly map[string]bool
}

// Default is the configuration without a config file, in UTC.
func Default(dataDir string) Config {
	return Config{
		DataDir:         dataDir,
		DateFormat:      "%Y-%m-%d",
		DatetimeFormat:  "%Y-%m-%d %H:%M",
		Timezone:        "UTC",
		TZName:          "UTC",
		Zone:            time.UTC,
		DefaultPriority: "normal",
		PlanDays:        2,
		MaxPerWorkday:   5,
		DoneEntry:       true,
		WorkingDays:     [7]bool{true, true, true, true, true},
		Holidays:        map[civil.Date]bool{},
		Yearly:          map[string]bool{},
	}
}

// IsWorkingDay is the only test for a working day.
func (c Config) IsWorkingDay(day civil.Date) bool {
	return c.WorkingDays[day.Weekday()] && !c.Holidays[day] && !c.Yearly[day.String()[5:]]
}

var errNoLocalZone = errs.Configf("Cannot resolve local IANA timezone; " +
	`Set timezone = "Europe/Amsterdam" (or your IANA zone) in config.toml.`)

// load reads an IANA zone; Go's aliases for "UTC" and "local" are not zone names.
func load(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, errors.New("not an IANA zone")
	}
	return time.LoadLocation(name)
}

func localZone() (string, *time.Location, error) {
	if name := os.Getenv("TZ"); name != "" {
		zone, err := load(name)
		if err != nil {
			return "", nil, errs.Wrap(err, errs.Config, "TZ=%s is not a valid IANA timezone", pytext.Repr(name))
		}
		return name, zone, nil
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, key, found := strings.Cut(target, "zoneinfo/"); found {
			key = strings.TrimLeft(key, "/")
			if zone, err := load(key); err == nil {
				return key, zone, nil
			}
		}
	}
	if content, err := os.ReadFile("/etc/timezone"); err == nil {
		key := pytext.Strip(string(content))
		if zone, err := load(key); err == nil {
			return key, zone, nil
		}
	}
	return "", nil, errNoLocalZone
}

// WithZone is a copy of this config in the named zone; "local" is resolved.
func (c Config) WithZone(name string) (Config, error) {
	c.Timezone = name
	if name == "local" {
		resolved, zone, err := localZone()
		c.TZName, c.Zone = resolved, zone
		return c, err
	}
	zone, err := load(name)
	if err != nil {
		return c, errs.Wrap(err, errs.Config, "Unknown IANA timezone: %s", pytext.Repr(name))
	}
	c.TZName, c.Zone = name, zone
	return c, nil
}

// FmtDate renders a date in the configured format.
func (c Config) FmtDate(day civil.Date) string {
	return strftime.Format(day.Time(), c.DateFormat)
}

// FmtISODate renders a stored YYYY-MM-DD date in the configured format.
func (c Config) FmtISODate(text string) string {
	day, ok := civil.Parse(text)
	if !ok {
		return text
	}
	return c.FmtDate(day)
}

// FmtDatetime renders an instant in the configured zone, with the zone's name.
func (c Config) FmtDatetime(t time.Time) string {
	return strftime.Format(t.In(c.Zone), c.DatetimeFormat) + " " + c.TZName
}

// Today is the date in the configured zone.
func (c Config) Today() civil.Date { return civil.Of(clock.Now().In(c.Zone)) }

// NotNearError is a date without a year that has no occurrence near the reference day.
type NotNearError struct{ parsed time.Time }

func (e *NotNearError) Error() string {
	return "no " + strftime.Format(e.parsed, "%-d %B") + " within half a year; write YYYY-MM-DD"
}

// HasYear reports whether a format shows the year.
func HasYear(format string) bool {
	// 2015 and 2026 have the same calendar, so only year directives differ.
	a := time.Date(2015, 3, 4, 5, 6, 0, 0, time.UTC)
	b := time.Date(2026, 3, 4, 5, 6, 0, 0, time.UTC)
	return strftime.Format(a, format) != strftime.Format(b, format)
}

func distance(a, b civil.Date) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// ParseNear parses text, giving a format without a year the year nearest to today.
// On a tie the later one wins.
func ParseNear(text, format string, today civil.Date) (time.Time, error) {
	if HasYear(format) {
		return strftime.Parse(text, format)
	}
	// 2000 is a leap year, so 29 February parses; the year is chosen below.
	parsed, err := strftime.Parse(text+" 2000", format+" %Y")
	if err != nil {
		return parsed, err
	}
	var best time.Time
	var bestDay civil.Date
	for year := today.Year() - 1; year <= today.Year()+1; year++ {
		day, ok := civil.New(year, parsed.Month(), parsed.Day())
		if !ok || distance(day, today) > YearWindowDays {
			continue
		}
		// Years ascend, so on a tie the later one replaces the earlier.
		if bestDay == 0 || distance(day, today) <= distance(bestDay, today) {
			bestDay = day
			best = time.Date(year, parsed.Month(), parsed.Day(), parsed.Hour(), parsed.Minute(),
				parsed.Second(), parsed.Nanosecond(), time.UTC)
		}
	}
	if bestDay == 0 {
		return best, &NotNearError{parsed}
	}
	return best, nil
}

// ParseDate reads a date in the configured format or ISO; without a year, the one
// nearest today. A zero today means the clock's.
func (c Config) ParseDate(text string, today civil.Date) (civil.Date, error) {
	if today == 0 {
		today = c.Today()
	}
	found, err := ParseNear(text, c.DateFormat, today)
	if err == nil {
		return civil.Of(found), nil
	}
	if day, ok := civil.Parse(text); ok {
		return day, nil
	}
	var far *NotNearError
	if errors.As(err, &far) {
		return 0, errs.Wrap(far, errs.Input, "Invalid date %s: %s", pytext.Repr(text), far.Error())
	}
	expected := c.DateFormat
	if expected != "%Y-%m-%d" {
		expected += " or YYYY-MM-DD"
	}
	return 0, errs.Inputf("%s", "Invalid date "+pytext.Repr(text)+"; expected format "+expected)
}

// ParseISODate reads a canonical date.
func (c Config) ParseISODate(text string) (civil.Date, error) {
	if day, ok := civil.Parse(text); ok {
		return day, nil
	}
	return 0, errs.Inputf("%s", "Invalid canonical date "+pytext.Repr(text))
}

// Instant resolves a wall clock time, given as if it were UTC, in the zone. An
// ambiguous time gives its first occurrence. For a time that does not exist, ok is
// false and the result uses the offset from before the gap.
func Instant(wall time.Time, zone *time.Location) (t time.Time, offset int, ok bool) {
	offsetAt := func(at time.Time) int {
		_, seconds := at.In(zone).Zone()
		return seconds
	}
	before := offsetAt(wall.Add(-48 * time.Hour))
	for _, candidate := range []int{before, offsetAt(wall), offsetAt(wall.Add(48 * time.Hour))} {
		at := wall.Add(-time.Duration(candidate) * time.Second)
		if offsetAt(at) == candidate && (!ok || at.Before(t)) {
			t, offset, ok = at, candidate, true
		}
	}
	if !ok {
		return wall.Add(-time.Duration(before) * time.Second).In(zone), before, false
	}
	return t.In(zone), offset, true
}

// Instants in this window can be shown in any zone.
var (
	minInstant = time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC)
	maxInstant = time.Date(9999, 12, 31, 9, 0, 0, 0, time.UTC)
)

var isoDatetime = regexp.MustCompile(
	`^(\d{4}-\d\d-\d\d)(?:[T ](\d\d):(\d\d)(?::(\d\d)(?:\.(\d{1,9}))?)?(Z|[+-]\d\d:?\d\d)?)?$`)

type isoValue struct {
	wall   time.Time
	offset string
}

func parseISO(text string) (isoValue, bool) {
	found := isoDatetime.FindStringSubmatch(text)
	if found == nil {
		return isoValue{}, false
	}
	day, ok := civil.Parse(found[1])
	clockTime := [3]int{}
	for i, field := range found[2:5] {
		if field != "" {
			clockTime[i] = int(field[0]-'0')*10 + int(field[1]-'0')
		}
	}
	if !ok || clockTime[0] > 23 || clockTime[1] > 59 || clockTime[2] > 59 {
		return isoValue{}, false
	}
	nanos := 0
	if found[5] != "" {
		for _, c := range []byte((found[5] + "00000000")[:9]) {
			nanos = nanos*10 + int(c-'0')
		}
	}
	at := day.Time()
	wall := time.Date(at.Year(), at.Month(), at.Day(), clockTime[0], clockTime[1], clockTime[2], nanos, time.UTC)
	return isoValue{wall, found[6]}, true
}

func offsetSeconds(text string) (int, bool) {
	if text == "Z" {
		return 0, true
	}
	digits := strings.Replace(text[1:], ":", "", 1)
	hours := int(digits[0]-'0')*10 + int(digits[1]-'0')
	minutes := int(digits[2]-'0')*10 + int(digits[3]-'0')
	seconds := hours*3600 + minutes*60
	if text[0] == '-' {
		seconds = -seconds
	}
	return seconds, hours < 24 && minutes < 60
}

// ParseDatetime reads an ISO datetime, or one in the configured format, in the
// configured zone. A zero today means the clock's.
func (c Config) ParseDatetime(text string, today civil.Date) (time.Time, error) {
	t, err := c.parseDatetime(text, today)
	if err != nil {
		return t, err
	}
	if t.Before(minInstant) || t.After(maxInstant) {
		return t, errs.Inputf("%s", "Datetime out of range: "+pytext.Repr(text))
	}
	return t.In(c.Zone), nil
}

func (c Config) parseDatetime(text string, today civil.Date) (time.Time, error) {
	if value, ok := parseISO(text); ok {
		if value.offset == "" {
			return c.LocalTime(value.wall)
		}
		if seconds, ok := offsetSeconds(value.offset); ok {
			return value.wall.Add(-time.Duration(seconds) * time.Second), nil
		}
	}
	if today == 0 {
		today = c.Today()
	}
	naive, err := ParseNear(strings.TrimSuffix(text, " "+c.TZName), c.DatetimeFormat, today)
	if err != nil {
		return naive, errs.Wrap(err, errs.Input, "%s", "Invalid datetime "+pytext.Repr(text)+
			"; expected ISO 8601 with offset or "+c.DatetimeFormat)
	}
	return c.LocalTime(naive)
}

// LocalTime is the instant of a wall clock time in the zone; times skipped by a
// DST change are rejected.
func (c Config) LocalTime(wall time.Time) (time.Time, error) {
	t, offset, ok := Instant(wall, c.Zone)
	if !ok {
		shown := wall.Format("2006-01-02 15:04:05") +
			time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("", offset)).Format("-07:00")
		return t, errs.Inputf("%s", "Nonexistent local time in "+c.TZName+": "+shown)
	}
	return t, nil
}

// DayBounds are the UTC bounds [day 00:00, next day 00:00) in the configured zone.
// A bound outside the representable range is "" (unbounded).
func (c Config) DayBounds(day civil.Date) (from, to string) {
	midnight := func(day civil.Date) string {
		if !day.Valid() {
			return ""
		}
		// Where DST skips midnight this is the day's first valid instant.
		t, _, _ := Instant(day.Time(), c.Zone)
		if year := t.UTC().Year(); year < 1 || year > 9999 {
			return ""
		}
		return UTCISO(t)
	}
	return midnight(day), midnight(day + 1)
}

// UTCISO is the stored form of an instant.
func UTCISO(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// ParseUTC reads a stored instant.
func ParseUTC(text string) time.Time {
	t, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Unix(0, 0).UTC()
	}
	return t
}

// DataDirName is the journal directory looked for in the working directory.
const DataDirName = "data"

// FindDataDir is the default journal directory: ./data in start.
func FindDataDir(start string) string {
	if resolved, err := filepath.EvalSymlinks(start); err == nil {
		start = resolved
	}
	return filepath.Join(start, DataDirName)
}
