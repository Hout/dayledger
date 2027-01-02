package day

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/difflib"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
)

// content is what a section holds, apart from its ID.
type content struct {
	day     civil.Date
	time    string
	subject string
	body    string
}

// sectionsByID keeps the order in which IDs first appear.
type sectionsByID struct {
	ids   []int64
	items map[int64]content
}

func byID(sections []Section) sectionsByID {
	out := sectionsByID{items: map[int64]content{}}
	for _, s := range sections {
		if !s.HasID() {
			continue
		}
		if _, seen := out.items[s.EntryID]; !seen {
			out.ids = append(out.ids, s.EntryID)
		}
		out.items[s.EntryID] = content{s.Day, s.Time, s.Subject, s.Body}
	}
	return out
}

// Conflict is a section changed both in the edited text and elsewhere; empty where
// removed.
type Conflict struct {
	EntryID int64
	Theirs  string
	Mine    string
}

// key is what a line is aligned by: a stored todo by its ID, anything else by its text.
type key struct{ kind, value string }

func keys(lines []string) []key {
	out := make([]key, len(lines))
	for i, line := range lines {
		if found, ok := parse.MatchTodo(line); ok && found.ID != "" {
			out[i] = key{"todo", found.ID}
		} else {
			out[i] = key{"line", line}
		}
	}
	return out
}

// pick is the side that differs from base; false if both differ from it and each other.
func pick[T comparable](base, mine, theirs T) (T, bool) {
	if mine == base {
		return theirs, true
	}
	return mine, theirs == base || theirs == mine
}

// splitTodos reads the parts of the base, edited and stored versions of one line.
func splitTodos(lines [3]string) (heads [3]string, fields [3]parse.Fields, ok bool) {
	for i, line := range lines {
		found, isTodo := parse.MatchTodo(line)
		if !isTodo {
			return heads, fields, false
		}
		split, err := parse.SplitFields(pytext.Strip(found.Text))
		if err != nil {
			return heads, fields, false
		}
		heads[i], fields[i] = found.Bullet+found.Prefix, split
	}
	return heads, fields, true
}

// pickAll picks for each column of base, mine and theirs.
func pickAll(rows [3][]string) ([]string, bool) {
	out := make([]string, len(rows[0]))
	for i := range out {
		value, ok := pick(rows[0][i], rows[1][i], rows[2][i])
		if !ok {
			return nil, false
		}
		out[i] = value
	}
	return out, true
}

// mergeTodo merges one TODO[id] line by its fields: text, due, priority and plan.
func mergeTodo(base, mine, theirs string) (string, bool) {
	if picked, ok := pick(base, mine, theirs); ok {
		return picked, true
	}
	heads, fields, ok := splitTodos([3]string{base, mine, theirs})
	if !ok {
		return "", false
	}
	var rows [3][]string
	for i, f := range fields {
		rows[i] = []string{heads[i], f.Text, f.Due, f.Plan, f.Priority}
	}
	merged, ok := pickAll(rows)
	if !ok {
		return "", false
	}
	words := []string{merged[1]}
	for i, name := range []string{"due", "plan", "prio"} {
		if merged[i+2] != "" {
			words = append(words, name+":"+merged[i+2])
		}
	}
	return merged[0] + strings.Join(words, " "), true
}

type hunk struct {
	start, end int
	lines      []string
}

func sameHunk(a, b hunk) bool {
	return a.start == b.start && a.end == b.end && slices.Equal(a.lines, b.lines)
}

func overlap(a, b hunk) bool {
	return a.start == b.start || (a.start < b.end && b.start < a.end)
}

// changes are the lines of base that other replaces, and the line it has for each
// one it keeps.
func changes(base, other []string) ([]hunk, map[int]string) {
	var hunks []hunk
	kept := map[int]string{}
	for _, c := range difflib.Opcodes(keys(base), keys(other), false) {
		if c.Tag != "equal" {
			hunks = append(hunks, hunk{c.I1, c.I2, other[c.J1:c.J2]})
			continue
		}
		for i := c.I1; i < c.I2; i++ {
			kept[i] = other[c.J1+i-c.I1]
		}
	}
	return hunks, kept
}

func clashing(ours, others []hunk) bool {
	for _, a := range ours {
		for _, b := range others {
			if overlap(a, b) && !sameHunk(a, b) {
				return true
			}
		}
	}
	return false
}

// combine sorts the hunks of both sides, those they share only once.
func combine(ours, others []hunk) []hunk {
	hunks := slices.Clone(ours)
	for _, b := range others {
		if !slices.ContainsFunc(ours, func(a hunk) bool { return sameHunk(a, b) }) {
			hunks = append(hunks, b)
		}
	}
	slices.SortStableFunc(hunks, func(a, b hunk) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})
	return hunks
}

type lineSides struct {
	old          []string
	ours, theirs map[int]string
}

// kept merges the lines from start to end that neither side replaced.
func (l lineSides) kept(start, end int) ([]string, bool) {
	var merged []string
	for i := start; i < end; i++ {
		line, ok := mergeTodo(l.old[i], l.ours[i], l.theirs[i])
		if !ok {
			return nil, false
		}
		merged = append(merged, line)
	}
	return merged, true
}

// untouched reports that neither side changed a line from start to end.
func (l lineSides) untouched(start, end int) bool {
	for i := start; i < end; i++ {
		for _, side := range []map[int]string{l.ours, l.theirs} {
			if line, ok := side[i]; ok && line != l.old[i] {
				return false
			}
		}
	}
	return true
}

// mergeBody merges two edits of an entry's text line by line.
func mergeBody(base, mine, theirs string) (string, bool) {
	old := pytext.SplitLines(base)
	ours, ourLines := changes(old, pytext.SplitLines(mine))
	others, theirLines := changes(old, pytext.SplitLines(theirs))
	if clashing(ours, others) {
		return "", false
	}
	sides := lineSides{old, ourLines, theirLines}
	var merged []string
	at := 0
	for _, h := range append(combine(ours, others), hunk{start: len(old), end: len(old)}) {
		kept, ok := sides.kept(at, h.start)
		// A replaced line must not have been changed on the other side.
		if !ok || !sides.untouched(h.start, h.end) {
			return "", false
		}
		merged = append(append(merged, kept...), h.lines...)
		at = h.end
	}
	return strings.Join(merged, "\n"), true
}

// mergeContent merges a section changed on both sides; an entry cannot move to
// another date.
func mergeContent(base, mine, theirs content) (content, bool) {
	time, timeOK := pick(base.time, mine.time, theirs.time)
	subject, subjectOK := pick(base.subject, mine.subject, theirs.subject)
	body, bodyOK := mergeBody(base.body, mine.body, theirs.body)
	if mine.day != theirs.day || !timeOK || !subjectOK || !bodyOK {
		return content{}, false
	}
	return content{mine.day, time, subject, body}, true
}

type versions struct{ base, mine, current sectionsByID }

func (v versions) clashes(id int64, value content) bool {
	mine, inMine := v.mine.items[id]
	theirs, inTheirs := v.current.items[id]
	// A section removed here only clashes if it still exists with other content.
	if inMine && mine == value {
		return false
	}
	if !inTheirs {
		// Missing elsewhere counts as unchanged only for a section removed here.
		return inMine
	}
	if theirs == value || (inMine && theirs == mine) {
		return false
	}
	if !inMine {
		return true
	}
	_, ok := mergeContent(value, mine, theirs)
	return !ok
}

func parseAll(date civil.Date, texts ...string) ([]sectionsByID, error) {
	out := make([]sectionsByID, len(texts))
	for i, text := range texts {
		sections, err := Parse(text, date)
		if err != nil {
			return nil, err
		}
		out[i] = byID(sections)
	}
	return out, nil
}

// Conflicts are the sections that edits to base and to current changed differently.
func Conflicts(base, mine, current string, date civil.Date) ([]Conflict, error) {
	parsed, err := parseAll(date, base, mine, current)
	if err != nil {
		return nil, err
	}
	v := versions{parsed[0], parsed[1], parsed[2]}
	text := func(id int64, sections sectionsByID) string {
		c, ok := sections.items[id]
		if !ok {
			return ""
		}
		section := renderSection(Section{Time: c.time, EntryID: id, Subject: c.subject, Body: c.body, Day: c.day})
		if c.subject != "" {
			return subjectHeading(c.subject) + "\n" + section
		}
		return section
	}
	var conflicts []Conflict
	for _, id := range v.base.ids {
		if v.clashes(id, v.base.items[id]) {
			conflicts = append(conflicts, Conflict{id, text(id, v.current), text(id, v.mine)})
		}
	}
	return conflicts, nil
}

func conflictError(first Conflict) error {
	how := "removed here but changed"
	if first.Mine != "" {
		how = "changed here and"
	}
	return errs.New(errs.Conflict, "%s",
		"Entry #"+strconv.FormatInt(first.EntryID, 10)+" was "+how+" elsewhere")
}

type merger struct {
	old, theirs sectionsByID
	stored      []Section
}

// section is what an edited section becomes: itself, the stored one where it was
// not edited, or a merge of both.
func (m merger) section(section Section) []Section {
	before, inOld := m.old.items[section.EntryID]
	if !section.HasID() || !inOld {
		return []Section{section}
	}
	mine := content{section.Day, section.Time, section.Subject, section.Body}
	if mine == before {
		return slices.DeleteFunc(slices.Clone(m.stored), func(s Section) bool {
			return s.EntryID != section.EntryID
		})
	}
	if other, ok := m.theirs.items[section.EntryID]; ok && other != before {
		if both, ok := mergeContent(before, mine, other); ok {
			section.Time, section.Subject, section.Body = both.time, both.subject, both.body
		}
	}
	return []Section{section}
}

// Merge combines edits to the day text made since base, per section. A section
// changed on both sides is merged by line, and TODO[id] lines by field. Where that
// clashes, it fails, or with preferMine keeps mine.
func Merge(base, mine, current string, date civil.Date, preferMine bool) (string, error) {
	conflicts, err := Conflicts(base, mine, current, date)
	if err != nil {
		return "", err
	}
	if len(conflicts) > 0 && !preferMine {
		return "", conflictError(conflicts[0])
	}
	var parsed [3][]Section
	for i, text := range []string{base, current, mine} {
		if parsed[i], err = Parse(text, date); err != nil {
			return "", err
		}
	}
	m := merger{byID(parsed[0]), byID(parsed[1]), parsed[1]}
	var merged []Section
	for _, section := range parsed[2] {
		merged = append(merged, m.section(section)...)
	}
	kept := byID(parsed[2])
	for _, s := range m.stored {
		_, inOld := m.old.items[s.EntryID]
		_, inKept := kept.items[s.EntryID]
		if !s.HasID() || (!inOld && !inKept) {
			merged = append(merged, s)
		}
	}
	return Render(merged, date), nil
}
