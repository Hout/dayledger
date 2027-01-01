// Package strftime formats and parses dates with Python's strftime directives
// in the C locale, which existing configuration files use.
package strftime

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	months   = []string{
		"January", "February", "March", "April", "May", "June", "July",
		"August", "September", "October", "November", "December",
	}
)

// Directives that stand for a combination of others.
var composite = map[byte]string{
	'c': "%a %b %e %H:%M:%S %Y",
	'x': "%m/%d/%y",
	'D': "%m/%d/%y",
	'X': "%H:%M:%S",
	'T': "%H:%M:%S",
	'R': "%H:%M",
	'r': "%I:%M:%S %p",
	'F': "%Y-%m-%d",
}

type number struct {
	width int
	pad   byte
	value func(time.Time) int
}

// Monday is 0.
func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

func hour12(t time.Time) int { return (t.Hour()+11)%12 + 1 }

var numbers = map[byte]number{
	'Y': {4, '0', time.Time.Year},
	'G': {4, '0', func(t time.Time) int { y, _ := t.ISOWeek(); return y }},
	'V': {2, '0', func(t time.Time) int { _, w := t.ISOWeek(); return w }},
	'y': {2, '0', func(t time.Time) int { return t.Year() % 100 }},
	'g': {2, '0', func(t time.Time) int { y, _ := t.ISOWeek(); return y % 100 }},
	'C': {2, '0', func(t time.Time) int { return t.Year() / 100 }},
	'm': {2, '0', func(t time.Time) int { return int(t.Month()) }},
	'd': {2, '0', time.Time.Day},
	'e': {2, ' ', time.Time.Day},
	'H': {2, '0', time.Time.Hour},
	'k': {2, ' ', time.Time.Hour},
	'I': {2, '0', hour12},
	'l': {2, ' ', hour12},
	'M': {2, '0', time.Time.Minute},
	'S': {2, '0', time.Time.Second},
	'j': {3, '0', time.Time.YearDay},
	'u': {1, '0', func(t time.Time) int { return weekday(t) + 1 }},
	'w': {1, '0', func(t time.Time) int { return int(t.Weekday()) }},
	'U': {2, '0', func(t time.Time) int { return (t.YearDay() + 6 - int(t.Weekday())) / 7 }},
	'W': {2, '0', func(t time.Time) int { return (t.YearDay() + 6 - weekday(t)) / 7 }},
}

var words = map[byte]func(time.Time) string{
	'a': func(t time.Time) string { return weekdays[weekday(t)][:3] },
	'A': func(t time.Time) string { return weekdays[weekday(t)] },
	'b': func(t time.Time) string { return months[t.Month()-1][:3] },
	'h': func(t time.Time) string { return months[t.Month()-1][:3] },
	'B': func(t time.Time) string { return months[t.Month()-1] },
	'p': func(t time.Time) string {
		if t.Hour() < 12 {
			return "AM"
		}
		return "PM"
	},
	'f': func(t time.Time) string { return fmt.Sprintf("%06d", t.Nanosecond()/1000) },
	'n': func(time.Time) string { return "\n" },
	't': func(time.Time) string { return "\t" },
	'%': func(time.Time) string { return "%" },
}

// directive is one "%x", with the padding flag if any.
type directive struct {
	flag byte
	name byte
}

// token is a literal or a directive of a format.
type token struct {
	literal string
	directive
}

// tokens splits a format; a directive that is not supported is an error.
func tokens(format string) ([]token, error) {
	var out []token
	for format != "" {
		at := strings.IndexByte(format, '%')
		if at < 0 {
			return append(out, token{literal: format}), nil
		}
		if at > 0 {
			out = append(out, token{literal: format[:at]})
		}
		rest := format[at+1:]
		var d directive
		for rest != "" && strings.IndexByte("-_0", rest[0]) >= 0 {
			d.flag, rest = rest[0], rest[1:]
		}
		if rest == "" || !known(rest[0], d.flag) {
			return nil, fmt.Errorf("unsupported directive %q", format[at:min(len(format), len(format)-len(rest)+1)])
		}
		d.name = rest[0]
		out = append(out, token{directive: d})
		format = rest[1:]
	}
	return out, nil
}

func known(name, flag byte) bool {
	if _, ok := numbers[name]; ok {
		return true
	}
	_, word := words[name]
	_, combined := composite[name]
	return (word || combined) && flag == 0
}

// Validate rejects directives that are not supported.
func Validate(format string) error {
	_, err := tokens(format)
	return err
}

// Format renders t; an unsupported format is returned unchanged.
func Format(t time.Time, format string) string {
	parts, err := tokens(format)
	if err != nil {
		return format
	}
	var out strings.Builder
	for _, part := range parts {
		switch {
		case part.name == 0:
			out.WriteString(part.literal)
		case composite[part.name] != "":
			out.WriteString(Format(t, composite[part.name]))
		case words[part.name] != nil:
			out.WriteString(words[part.name](t))
		default:
			out.WriteString(formatNumber(t, part.directive))
		}
	}
	return out.String()
}

func formatNumber(t time.Time, d directive) string {
	spec := numbers[d.name]
	pad := spec.pad
	switch d.flag {
	case '-':
		return strconv.Itoa(spec.value(t))
	case '_':
		pad = ' '
	case '0':
		pad = '0'
	}
	text := strconv.Itoa(spec.value(t))
	if missing := spec.width - len(text); missing > 0 {
		text = strings.Repeat(string(pad), missing) + text
	}
	return text
}
