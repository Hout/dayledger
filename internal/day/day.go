// Package day is the text of a day file: "## HH:MM #ID" sections, each one an
// entry, under "# date". A file holds one day, or more when it stayed open past
// midnight.
package day

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
)

const (
	headerLike = `## (?:[0-9]{1,2}:[0-9]{2}|#[0-9]+[ \t]*$)`
	dateLine   = `# ([0-9]{4}-[0-9]{2}-[0-9]{2})[ \t]*`
)

var (
	header        = regexp.MustCompile(`^## ([0-9]{1,2}:[0-9]{2})(?: #([0-9]{1,18}))?(?:[ \t]+(\S.*?))?[ \t]*$`)
	headerLikeRe  = regexp.MustCompile(`^` + headerLike)
	dateRe        = regexp.MustCompile(`^` + dateLine + `$`)
	escapableLine = regexp.MustCompile(`^\\*(?:` + headerLike + `|# [0-9]{4}-[0-9]{2}-[0-9]{2}[ \t]*$)`)
)

// NoID marks a section that names no entry.
const NoID int64 = -1

// Section is one entry in the day text; text above a day's first header has no
// time or ID.
type Section struct {
	Time    string
	EntryID int64
	// Subject is written after the time and ID on the header; "" for none.
	Subject string
	Body    string
	// Line is the number of the header, or where the text above it starts.
	Line int
	Day  civil.Date
}

// HasID reports whether the section names an entry.
func (s Section) HasID() bool { return s.EntryID != NoID }

// TrimBlankLines drops empty lines at both ends.
func TrimBlankLines(text string) string {
	lines := pytext.SplitLines(text)
	for len(lines) > 0 && pytext.Strip(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && pytext.Strip(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// headingDate is the date of a date heading; ok is false for other lines.
func headingDate(line string) (date civil.Date, ok, valid bool) {
	found := dateRe.FindStringSubmatch(line)
	if found == nil {
		return 0, false, false
	}
	date, valid = civil.Parse(found[1])
	return date, true, valid
}

// Latest is the last day a date heading names; impossible dates are ignored.
func Latest(text string) civil.Date {
	var latest civil.Date
	for _, line := range pytext.SplitLines(text) {
		if date, ok, valid := headingDate(line); ok && valid {
			latest = max(latest, date)
		}
	}
	return latest
}

// bodyLine is a line that is not a heading, as it goes into an entry body.
func bodyLine(number int, line string) (string, error) {
	if headerLikeRe.MatchString(line) {
		return "", errs.Invalid("Line " + strconv.Itoa(number) + ": damaged header " + pytext.Repr(line) +
			"; use '## HH:MM #ID', or start the line with '\\' to keep it as text")
	}
	if strings.HasPrefix(line, `\`) && escapableLine.MatchString(line) {
		return line[1:], nil
	}
	return line, nil
}

type parser struct {
	sections []Section
	seen     map[int64]bool
	current  Section
	body     []string
}

func (p *parser) finish() {
	content := TrimBlankLines(strings.Join(p.body, "\n"))
	if p.current.Time != "" || content != "" {
		p.current.Body = content
		p.sections = append(p.sections, p.current)
	}
}

func (p *parser) start(date civil.Date, time string, id int64, line int) {
	p.current = Section{Time: time, EntryID: id, Line: line, Day: date}
	p.body = nil
}

func (p *parser) line(number int, line string) error {
	date, heading, valid := headingDate(line)
	if heading {
		if !valid {
			return errs.Invalid("Line " + strconv.Itoa(number) + ": no such date: " + pytext.Repr(line))
		}
		p.finish()
		p.start(date, "", NoID, number+1)
		return nil
	}
	found := header.FindStringSubmatch(line)
	subject := ""
	if found != nil {
		var err error
		if subject, err = parse.NormalizeSubject(found[3]); err != nil {
			// Not a header: a damaged one, as text after the time always was.
			found = nil
		}
	}
	if found == nil {
		// Text starts after the blank lines below a date heading.
		blank := !slices.ContainsFunc(p.body, func(item string) bool { return pytext.Strip(item) != "" })
		if p.current.Time == "" && blank {
			p.current.Line = number
		}
		body, err := bodyLine(number, line)
		p.body = append(p.body, body)
		return err
	}
	p.finish()
	id := NoID
	if found[2] != "" {
		id, _ = strconv.ParseInt(found[2], 10, 64)
		if p.seen[id] {
			return errs.Invalid("Line " + strconv.Itoa(number) + ": entry #" +
				strconv.FormatInt(id, 10) + " appears twice")
		}
		p.seen[id] = true
	}
	p.start(p.current.Day, found[1], id, number)
	p.current.Subject = subject
	return nil
}

// Parse reads the sections of a day file; text above the first date heading belongs
// to date.
func Parse(text string, date civil.Date) ([]Section, error) {
	p := parser{seen: map[int64]bool{}}
	p.start(date, "", NoID, 1)
	for i, line := range pytext.SplitLines(text) {
		if err := p.line(i+1, line); err != nil {
			return nil, err
		}
	}
	p.finish()
	return p.sections, nil
}

func renderSection(section Section) string {
	lines := pytext.SplitLines(section.Body)
	for i, line := range lines {
		if escapableLine.MatchString(line) {
			lines[i] = `\` + line
		}
	}
	if section.Time != "" {
		head := "## " + section.Time
		if section.HasID() {
			head += " #" + strconv.FormatInt(section.EntryID, 10)
		}
		if section.Subject != "" {
			head += " " + section.Subject
		}
		lines = append([]string{head}, lines...)
	}
	var out strings.Builder
	for _, line := range lines {
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.String()
}

// Render writes sections under a heading per date; date has one even when it has
// no sections.
func Render(sections []Section, date civil.Date) string {
	dates := []civil.Date{date}
	for _, section := range sections {
		dates = append(dates, section.Day)
	}
	slices.Sort(dates)
	var blocks []string
	for _, current := range slices.Compact(dates) {
		parts := []string{"# " + current.String() + "\n"}
		for _, section := range sections {
			if section.Day == current {
				parts = append(parts, renderSection(section))
			}
		}
		blocks = append(blocks, strings.Join(parts, "\n"))
	}
	return strings.Join(blocks, "\n")
}

// Group orders the sections of each day by subject: those without one first, then
// each subject at its earliest section, with the order inside a group kept. A
// text above a day's first header stays first. Sections of other days keep their
// place relative to the days.
func Group(sections []Section) []Section {
	var out []Section
	for start := 0; start < len(sections); {
		end := start
		for end < len(sections) && sections[end].Day == sections[start].Day {
			end++
		}
		out = append(out, groupDay(sections[start:end])...)
		start = end
	}
	return out
}

// groupDay groups the sections of one day.
func groupDay(sections []Section) []Section {
	var names []string
	for _, section := range sections {
		if section.Subject != "" && !slices.Contains(names, pytext.Casefold(section.Subject)) {
			names = append(names, pytext.Casefold(section.Subject))
		}
	}
	var out []Section
	for _, name := range append([]string{""}, names...) {
		for _, section := range sections {
			if pytext.Casefold(section.Subject) == name {
				out = append(out, section)
			}
		}
	}
	return out
}
