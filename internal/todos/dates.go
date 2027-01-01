// Package todos holds todo IDs, relative date values, working-day dates and the
// reschedule planner.
package todos

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/strftime"
)

// AddWorkingDays advances count working days, skipping the start day.
func AddWorkingDays(start civil.Date, count int, working func(civil.Date) bool) (civil.Date, error) {
	current := start
	for count > 0 {
		if current == civil.Max {
			return 0, errs.Inputf("%s", "Cannot compute due date: "+start.String()+
				" is too close to "+civil.Max.String())
		}
		current++
		if working(current) {
			count--
		}
	}
	return current, nil
}

func subtractWorkingDays(start civil.Date, count int, working func(civil.Date) bool) (civil.Date, error) {
	current := start
	for count > 0 {
		if current == civil.Min {
			return 0, errs.Inputf("%s", "Cannot compute a date: "+start.String()+
				" is too close to "+civil.Min.String())
		}
		current--
		if working(current) {
			count--
		}
	}
	return current, nil
}

// DefaultDue is the due date of a todo that names none; zero if off.
func DefaultDue(entry civil.Date, cfg config.Config) (civil.Date, error) {
	if cfg.DueDays == 0 {
		return 0, nil
	}
	return AddWorkingDays(entry, cfg.DueDays, cfg.IsWorkingDay)
}

// DefaultPlan is the planned day of a todo that names none; never after due.
func DefaultPlan(entry civil.Date, cfg config.Config, due civil.Date) (civil.Date, error) {
	if cfg.PlanDays == 0 {
		return 0, nil
	}
	planned, err := AddWorkingDays(entry, cfg.PlanDays, cfg.IsWorkingDay)
	if err == nil && due != 0 {
		planned = min(planned, due)
	}
	return planned, err
}

var (
	fullWeekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}
	numberWords  = []string{
		"one", "two", "three", "four", "five", "six",
		"seven", "eight", "nine", "ten", "eleven", "twelve",
	}
	// Four digits at most, so that no count can make the workday walk run for long.
	spanRe = regexp.MustCompile(`^(?:in-)?(?:([1-9][0-9]{0,3})-?|(a|an|` +
		strings.Join(numberWords, "|") + `)-)(workdays?|days?|weeks?|months?|years?|d|w|m|y)$`)
	// A date written after a space, which leaves it as todo text.
	spacedRe = regexp.MustCompile(`(?i)(?:^|` + pytext.Space + `)(due|plan|scheduled):` + pytext.Space +
		`*([^\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}#:][^#:]*?)` +
		`(?:` + pytext.Space + `+#[\p{L}\p{N}_-]+)*` + pytext.Space + `*$`)
)

// DateWords names the relative values in messages.
const DateWords = "today, tomorrow, day-after-tomorrow, mon..sun, 3d, 2w, 2m, 1y or 3-workdays"

// addMonths is the same day number count months later, else that month's last day.
func addMonths(start civil.Date, count int) (civil.Date, bool) {
	months := start.Year()*12 + int(start.Month()) - 1 + count
	year, month := months/12, time.Month(months%12+1)
	if months < 12 || year > 9999 {
		return 0, false
	}
	return civil.New(year, month, min(start.Day(), civil.DaysIn(year, month)))
}

// span is a relative value applied to a date.
type span struct {
	day civil.Date
	// checkWorkday: warn on a day off. clamped: the day number changed.
	checkWorkday, clamped bool
}

func spanCount(digits, word string) int {
	if word == "" {
		count, _ := strconv.Atoi(digits)
		return count
	}
	// "a" and "an" are one, which is also the value for a word not listed.
	return max(slices.Index(numberWords, word)+1, 1)
}

func workdaySpan(start civil.Date, count int, cfg config.Config, sign int) (span, error) {
	walk := AddWorkingDays
	if sign < 0 {
		walk = subtractWorkingDays
	}
	day, err := walk(start, count, cfg.IsWorkingDay)
	return span{day: day}, err
}

// calendarSpan counts days, weeks, months or years, back when count is negative.
func calendarSpan(unit string, start civil.Date, count int) span {
	switch unit {
	case "d", "day":
		return span{start + civil.Date(count), true, false}
	case "w", "week":
		return span{start + civil.Date(7*count), true, false}
	case "y", "year":
		count *= 12
	}
	day, _ := addMonths(start, count)
	return span{day, true, day.Valid() && day.Day() != start.Day()}
}

// spanDate reads a span such as 2w or two-months; sign -1 counts back from start.
// found is false when word is no span.
func spanDate(word string, start civil.Date, cfg config.Config, sign int) (result span, found bool, err error) {
	match := spanRe.FindStringSubmatch(word)
	if match == nil {
		return span{}, false, nil
	}
	count := spanCount(match[1], match[2])
	unit := strings.TrimSuffix(match[3], "s")
	if unit == "workday" {
		result, err = workdaySpan(start, count, cfg, sign)
		return result, true, err
	}
	result = calendarSpan(unit, start, count*sign)
	if !result.day.Valid() {
		return span{}, true, errs.Inputf("%s", "Cannot compute a date "+word+" from "+start.String())
	}
	return result, true, nil
}

func weekdayName(day civil.Date) string { return strftime.Format(day.Time(), "%A") }

func workdayNote(key string, day, today civil.Date, cfg config.Config) string {
	kind := weekdayName(day)
	if cfg.WorkingDays[day.Weekday()] {
		kind = "holiday"
	}
	var near []string
	for before := day; before > today; {
		before--
		if cfg.IsWorkingDay(before) {
			near = append(near, cfg.FmtDate(before))
			break
		}
	}
	if next, err := AddWorkingDays(day, 1, cfg.IsWorkingDay); err == nil {
		near = append(near, cfg.FmtDate(next))
	}
	return key + " " + cfg.FmtDate(day) + " is a " + kind + ", not a workday; nearest: " +
		strings.Join(near, ", ")
}

func nth(number int) string {
	suffix := "th"
	if number%100 < 10 || number%100 > 20 {
		switch number % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(number) + suffix
}

func spanNotes(key string, found span, start, today civil.Date, cfg config.Config) []string {
	var notes []string
	if found.clamped {
		notes = append(notes, key+" "+cfg.FmtDate(found.day)+": "+
			strftime.Format(found.day.Time(), "%B")+" has no day "+strconv.Itoa(start.Day())+
			", used the "+nth(found.day.Day()))
	}
	if found.checkWorkday && !cfg.IsWorkingDay(found.day) {
		notes = append(notes, workdayNote(key, found.day, today, cfg))
	}
	return notes
}

// Shift is a span to move a todo's own date by, back when Sign is negative.
type Shift struct {
	Span string
	Sign int
}

// NewShift checks that the span can be read.
func NewShift(text string, sign int) (*Shift, error) {
	if !spanRe.MatchString(pytext.Lower(text)) {
		return nil, errs.Inputf("%s", "Invalid shift "+pytext.Repr(text)+
			"; use 3d, 2w, 1m, 1y or 3-workdays")
	}
	return &Shift{text, sign}, nil
}

// Apply moves start by the shift, with what to warn about; it refuses a day before
// today.
func (s Shift) Apply(key string, start, today civil.Date, cfg config.Config) (civil.Date, []string, error) {
	found, _, err := spanDate(pytext.Lower(s.Span), start, cfg, s.Sign)
	if err != nil {
		return 0, nil, err
	}
	if found.day < today {
		way := "on"
		if s.Sign < 0 {
			way = "back"
		}
		return 0, nil, errs.Inputf("%s", "Moving "+key+" "+cfg.FmtDate(start)+" "+way+" by "+s.Span+
			" gives "+cfg.FmtDate(found.day)+", which is in the past; to count from today use "+
			"'dayledger todo postpone <id> --to "+s.Span+"'")
	}
	return found.day, spanNotes(key, found, start, today, cfg), nil
}

func weekdayIndex(word string) int {
	for i, name := range fullWeekdays {
		if word == name || word == name[:3] {
			return i
		}
	}
	return -1
}

// ResolveDay reads a due: or plan: value, with what to warn about; relative days
// count from today. "none" gives the zero date.
func ResolveDay(key, value string, today civil.Date, cfg config.Config) (civil.Date, []string, error) {
	word := pytext.Lower(value)
	switch word {
	case "none":
		return 0, nil, nil
	case "today":
		return today, nil, nil
	}
	if weekday := weekdayIndex(word); weekday >= 0 {
		day, err := AddWorkingDays(today, 1, func(d civil.Date) bool { return d.Weekday() == weekday })
		return day, nil, err
	}
	// ParseDate takes ISO too, since a format with spaces cannot be typed in one token.
	day, err := cfg.ParseDate(value, today)
	if err == nil {
		return day, nil, nil
	}
	var far *config.NotNearError
	if errors.As(err, &far) {
		return 0, nil, errs.Inputf("%s", "Invalid "+key+":"+value+": "+far.Error())
	}
	return relativeDay(key, value, word, today, cfg)
}

func relativeDay(key, value, word string, today civil.Date, cfg config.Config) (civil.Date, []string, error) {
	var found span
	switch word {
	case "tomorrow", "day-after-tomorrow":
		count := civil.Date(1)
		if word != "tomorrow" {
			count = 2
		}
		if !(today + count).Valid() {
			return 0, nil, errs.Inputf("%s", "Cannot compute due date: "+today.String()+
				" is too close to "+civil.Max.String())
		}
		found = span{day: today + count, checkWorkday: true}
	default:
		result, ok, err := spanDate(word, today, cfg, 1)
		if err != nil {
			return 0, nil, err
		}
		if !ok {
			return 0, nil, unreadable(key, value, word, cfg)
		}
		found = result
	}
	return found.day, spanNotes(key, found, today, today, cfg), nil
}

func unreadable(key, value, word string, cfg config.Config) error {
	if word != "" && strings.ContainsRune("+-", rune(word[0])) && spanRe.MatchString(word[1:]) {
		return errs.Inputf("%s", "Invalid "+key+":"+value+"; a todo line cannot shift a date, "+
			"use 'dayledger todo edit <id> --"+key+" "+value+"'")
	}
	return errs.Inputf("%s", "Invalid "+key+":"+value+"; use a date ("+cfg.DateFormat+
		" or YYYY-MM-DD), "+DateWords+", or none")
}

// SpacedDateNote warns when text ends in "due: two months" or alike, which sets no
// date; "" when it does not.
func SpacedDateNote(text string, today civil.Date, cfg config.Config) string {
	match := spacedRe.FindStringSubmatch(text)
	if match == nil {
		return ""
	}
	key := pytext.Casefold(match[1])
	if key == "scheduled" {
		key = "plan"
	}
	value := pytext.Lower(strings.Join(pytext.Fields(match[2]), "-"))
	if _, _, err := ResolveDay(key, value, today, cfg); err != nil {
		return ""
	}
	return "got no date from " + pytext.Repr(pytext.Strip(match[0])) + "; write " + key + ":" + value
}

// CheckPlan fails when the planned day is after the deadline; both are ISO dates or "".
func CheckPlan(scheduled, due string) error {
	if scheduled != "" && due != "" && scheduled > due {
		return errs.Inputf("%s", "Plan date "+scheduled+" is after due date "+due+
			"; change the due date or the plan")
	}
	return nil
}

// idRe bounds what a user may choose; a huge ordinal would break numbering.
var idRe = regexp.MustCompile(`^[0-9]{6}-[1-9][0-9]{0,5}$`)

// ValidateExplicitID checks a typed ID against the entry's date prefix.
func ValidateExplicitID(id, prefix string) error {
	if !idRe.MatchString(id) {
		return errs.Inputf("%s", "Invalid todo ID "+pytext.Repr(id)+"; expected YYMMDD-N, N up to 999999")
	}
	if before, _, _ := strings.Cut(id, "-"); before != prefix {
		return errs.Inputf("%s", "Explicit todo ID "+pytext.Repr(id)+" does not match entry date prefix "+prefix)
	}
	return nil
}

// CreatedValue describes a new todo in its history.
func CreatedValue(status, due, priority, scheduled string) string {
	if due == "" {
		due = "none"
	}
	value := "status=" + status + " due=" + due + " priority=" + priority
	if scheduled != "" {
		value += " scheduled=" + scheduled
	}
	return value
}
