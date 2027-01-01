package strftime

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/pytext"
)

// ErrMismatch means a text does not fit a format.
var ErrMismatch = errors.New("text does not match the format")

var patterns = map[byte]string{
	'd': `3[0-1]|[1-2]\d|0[1-9]|[1-9]| [1-9]`,
	'e': `3[0-1]|[1-2]\d|0[1-9]|[1-9]| [1-9]`,
	'f': `[0-9]{1,6}`,
	'H': `2[0-3]|[0-1]\d|\d| \d`,
	'k': `2[0-3]|[0-1]\d|\d| \d`,
	'I': `1[0-2]|0[1-9]|[1-9]| [1-9]`,
	'l': `1[0-2]|0[1-9]|[1-9]| [1-9]`,
	'G': `\d\d\d\d`,
	'j': `36[0-6]|3[0-5]\d|[1-2]\d\d|0[1-9]\d|00[1-9]|[1-9]\d|0[1-9]|[1-9]`,
	'm': `1[0-2]|0[1-9]|[1-9]`,
	'M': `[0-5]\d|\d`,
	'S': `6[0-1]|[0-5]\d|\d`,
	'U': `5[0-3]|[0-4]\d|\d`,
	'W': `5[0-3]|[0-4]\d|\d`,
	'V': `5[0-3]|0[1-9]|[1-4]\d|\d`,
	'w': `[0-6]`,
	'u': `[1-7]`,
	'y': `\d\d`,
	'Y': `\d\d\d\d`,
	'a': names(weekdays, 3),
	'A': names(weekdays, 0),
	'b': names(months, 3),
	'B': names(months, 0),
	'p': `am|pm`,
}

// names alternates words, longest first so that no prefix wins.
func names(list []string, length int) string {
	out := make([]string, len(list))
	for i, name := range list {
		if length > 0 {
			name = name[:length]
		}
		out[i] = strings.ToLower(name)
	}
	// Python sorts by length, keeping the order of equally long names.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j]) > len(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return strings.Join(out, "|")
}

var spaceRuns = regexp.MustCompile(pytext.Space + `+`)

// Directives whose value depends on the year.
const yearless = "de"

type pattern struct {
	expression strings.Builder
	groups     []byte
	fields     []byte
}

var sameField = map[byte]byte{'e': 'd', 'k': 'H', 'l': 'I'}

func (p *pattern) add(format string) error {
	parts, err := tokens(format)
	if err != nil {
		return err
	}
	for _, part := range parts {
		if part.name == 0 {
			p.literal(part.literal)
		} else if err := p.directive(part.directive); err != nil {
			return err
		}
	}
	return nil
}

func (p *pattern) directive(d directive) error {
	switch {
	case d.flag != 0:
		// Python formats flagged directives but does not parse them.
		return fmt.Errorf("directive %%%c%c cannot be read", d.flag, d.name)
	case composite[d.name] != "":
		return p.add(composite[d.name])
	case d.name == '%':
		p.expression.WriteByte('%')
	case d.name == 'n' || d.name == 't':
		p.expression.WriteString(pytext.Space + `*`)
	default:
		return p.group(d.name)
	}
	return nil
}

func (p *pattern) group(name byte) error {
	if patterns[name] == "" {
		return fmt.Errorf("directive %%%c cannot be read", name)
	}
	// Python cannot read a field twice; %e, %k and %l share %d, %H and %I.
	field := cmp.Or(sameField[name], name)
	if bytes.IndexByte(p.fields, field) >= 0 {
		return fmt.Errorf("directive %%%c repeats a field", name)
	}
	p.fields = append(p.fields, field)
	p.expression.WriteByte('(')
	p.expression.WriteString(patterns[name])
	p.expression.WriteByte(')')
	p.groups = append(p.groups, name)
	return nil
}

func (p *pattern) literal(text string) {
	for i, piece := range spaceRuns.Split(text, -1) {
		if i > 0 {
			p.expression.WriteString(pytext.Space + `+`)
		}
		p.expression.WriteString(regexp.QuoteMeta(piece))
	}
}

// fields are the values read from a text; absent ones are -1.
type fields struct {
	year, month, day, hour, minute, second, micro     int
	weekday, yearDay, week, weekStart, isoYear, isoWk int
	pm, twelveHour                                    bool
}

func (f *fields) set(name byte, text string) {
	value, _ := strconv.Atoi(strings.TrimSpace(text))
	targets := map[byte]*int{
		'Y': &f.year, 'G': &f.isoYear, 'm': &f.month, 'd': &f.day, 'e': &f.day,
		'H': &f.hour, 'k': &f.hour, 'M': &f.minute, 'S': &f.second, 'j': &f.yearDay,
		'V': &f.isoWk,
	}
	if target := targets[name]; target != nil {
		*target = value
		return
	}
	switch name {
	case 'y':
		f.year = value + 1900
		if value <= 68 {
			f.year = value + 2000
		}
	case 'I', 'l':
		f.hour, f.twelveHour = value, true
	case 'p':
		f.pm = strings.EqualFold(text, "pm")
	case 'f':
		f.micro, _ = strconv.Atoi((text + "000000")[:6])
	case 'B', 'b':
		f.month = indexOf(months, strings.ToLower(text)) + 1
	default:
		f.setWeek(name, strings.ToLower(text), value)
	}
}

func (f *fields) setWeek(name byte, word string, value int) {
	switch name {
	case 'A', 'a':
		f.weekday = indexOf(weekdays, word)
	case 'w':
		f.weekday = (value + 6) % 7
	case 'u':
		f.weekday = value - 1
	case 'U':
		f.week, f.weekStart = value, 6
	case 'W':
		f.week, f.weekStart = value, 0
	}
}

func indexOf(list []string, word string) int {
	for i, name := range list {
		name = strings.ToLower(name)
		if name == word || name[:3] == word {
			return i
		}
	}
	return -1
}

// Parse reads text as Python's datetime.strptime does, in UTC.
// A format that names a day of the month needs a year.
func Parse(text, format string) (time.Time, error) {
	var p pattern
	if err := p.add(format); err != nil {
		return time.Time{}, err
	}
	if missingYear(format) {
		return time.Time{}, ErrMismatch
	}
	expression, err := regexp.Compile(`(?i)^(?:` + p.expression.String() + `)`)
	if err != nil {
		return time.Time{}, ErrMismatch
	}
	found := expression.FindStringSubmatch(text)
	if found == nil || len(found[0]) != len(text) {
		return time.Time{}, ErrMismatch
	}
	f := fields{year: -1, month: 1, day: 1, weekday: -1, yearDay: -1, week: -1, isoYear: -1, isoWk: -1}
	for i, name := range p.groups {
		f.set(name, found[i+1])
	}
	return f.build()
}

func missingYear(format string) bool {
	parts, err := tokens(format)
	if err != nil {
		return true
	}
	day, year := false, false
	for _, part := range parts {
		switch {
		case part.name == 0:
		case strings.IndexByte("YyGcxDF", part.name) >= 0:
			year = true
		case strings.IndexByte(yearless, part.name) >= 0:
			day = day || part.name == 'd'
		}
	}
	return day && !year
}

func (f *fields) date() (civil.Date, bool) {
	if f.isoYear >= 0 {
		if f.yearDay >= 0 || f.isoWk < 0 || f.weekday < 0 {
			return 0, false
		}
		return isoDate(f.isoYear, f.isoWk, f.weekday)
	}
	if f.isoWk >= 0 {
		return 0, false
	}
	year := f.year
	if year < 0 {
		year = 1900
	}
	return f.calendarDate(year)
}

func (f *fields) calendarDate(year int) (civil.Date, bool) {
	first, ok := civil.New(year, time.January, 1)
	if !ok {
		return 0, false
	}
	yearDay := f.yearDay
	if yearDay < 0 && f.weekday >= 0 && f.week >= 0 {
		yearDay = julianFromWeek(first, f.week, f.weekday, f.weekStart)
	} else if yearDay < 0 {
		return civil.New(year, time.Month(f.month), f.day)
	}
	return first + civil.Date(yearDay-1), true
}

func isoDate(year, week, day int) (civil.Date, bool) {
	fourth, ok := civil.New(year, time.January, 4)
	if !ok || week < 1 || week > 53 {
		return 0, false
	}
	date := fourth - civil.Date(fourth.Weekday()) + civil.Date((week-1)*7+day)
	isoYear, isoWeek := date.Time().ISOWeek()
	return date, date.Valid() && isoYear == year && isoWeek == week
}

func julianFromWeek(first civil.Date, week, day, weekStart int) int {
	firstWeekday := first.Weekday()
	if weekStart == 6 {
		firstWeekday = (firstWeekday + 1) % 7
		day = (day + 1) % 7
	}
	weekZero := (7 - firstWeekday) % 7
	if week == 0 {
		return 1 + day - firstWeekday
	}
	return 1 + weekZero + 7*(week-1) + day
}

func (f *fields) build() (time.Time, error) {
	if f.twelveHour {
		f.hour %= 12
		if f.pm {
			f.hour += 12
		}
	}
	date, ok := f.date()
	// 60 and 61 are leap seconds, which Python's datetime rejects.
	if !ok || !date.Valid() || f.second > 59 {
		return time.Time{}, ErrMismatch
	}
	t := date.Time()
	return time.Date(t.Year(), t.Month(), t.Day(), f.hour, f.minute, f.second, f.micro*1000, time.UTC), nil
}
