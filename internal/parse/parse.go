// Package parse reads TODO, closing and blocker lines and hashtags from entry text.
package parse

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
)

const (
	s      = pytext.Space
	bullet = `(` + s + `*[-*]` + s + `*)?`
	todoID = `[0-9]{6}-[1-9][0-9]*`
)

var (
	// An ID line may have no text: older versions stored such todos.
	todoWithID = regexp.MustCompile(`(?i)^` + bullet + `(TODO(\[` + todoID + `\]):(?:` + s + `+|$))(.*)$`)
	todoNew    = regexp.MustCompile(`(?i)^` + bullet + `(TODO:` + s + `+)(.+)$`)
	closing    = regexp.MustCompile(`(?i)^(?:` + s + `*[-*]` + s + `*)?(DONE|CLOSE|CANCELLED|CANCEL)\[(` +
		todoID + `)\](?::(.*)|` + s + `*)$`)
	blocker = regexp.MustCompile(`(?i)^(?:` + s + `*[-*]` + s + `*)?(BLOCKED|UNBLOCKED)\[(` +
		todoID + `)\](?::(.*)|` + s + `*)$`)
	field = regexp.MustCompile(`(?i)^(due|plan|prio|priority):(` + pytext.NotSpace + `+)$`)
	word  = regexp.MustCompile(s + `*(` + pytext.NotSpace + `+)`)
)

// TodoLine is the parts of a TODO line.
type TodoLine struct {
	Bullet string
	// Prefix is "TODO:" or "TODO[id]:" with the spaces after it.
	Prefix string
	// ID is empty for a new todo.
	ID   string
	Text string
}

// MatchTodo splits a TODO line, or reports that the line is none.
func MatchTodo(line string) (TodoLine, bool) {
	if found := todoWithID.FindStringSubmatch(line); found != nil {
		id := found[3]
		return TodoLine{found[1], found[2], id[1 : len(id)-1], found[4]}, true
	}
	if found := todoNew.FindStringSubmatch(line); found != nil {
		return TodoLine{Bullet: found[1], Prefix: found[2], Text: found[3]}, true
	}
	return TodoLine{}, false
}

var statusID = regexp.MustCompile(`(?i)^((?:` + s + `*[-*]` + s + `*)?(?:DONE|CLOSE|CANCELLED|CANCEL|BLOCKED|UNBLOCKED))\[` +
	todoID + `\]`)

// DropStatusID turns a closing or blocker line into plain text by removing the todo
// ID it names, so that it no longer acts on a todo.
func DropStatusID(line string) string {
	if closing.MatchString(line) || blocker.MatchString(line) {
		return statusID.ReplaceAllString(line, "$1")
	}
	return line
}

// Todo is a todo named by a line of an entry.
type Todo struct {
	Line int
	ID   string
	Text string
}

// Closing is a DONE or CANCELLED line.
type Closing struct {
	Status string
	ID     string
	Note   string
}

// Blocker is a BLOCKED or UNBLOCKED line. Note is the reason of a BLOCKED line.
type Blocker struct {
	Blocked bool
	ID      string
	Note    string
}

// Entry is the parsed text of one entry.
type Entry struct {
	// Subject is set by the caller; it is not part of the text. "" for none.
	Subject  string
	Body     string
	Tags     []string
	Todos    []Todo
	Closings []Closing
	Blockers []Blocker
}

var closingStatus = map[string]string{
	"done": "done", "close": "done", "cancelled": "cancelled", "cancel": "cancelled",
}

// Text reads an entry.
func Text(text string) Entry {
	entry := Entry{Body: text, Tags: Tags(text)}
	for index, line := range pytext.SplitLines(text) {
		if found := closing.FindStringSubmatch(line); found != nil {
			status := closingStatus[pytext.Casefold(found[1])]
			entry.Closings = append(entry.Closings, Closing{status, found[2], pytext.Strip(found[3])})
		}
		if found := blocker.FindStringSubmatch(line); found != nil {
			blocked := pytext.Casefold(found[1]) == "blocked"
			entry.Blockers = append(entry.Blockers, Blocker{blocked, found[2], pytext.Strip(found[3])})
		}
		if found, ok := MatchTodo(line); ok && pytext.Strip(found.Text) != "" {
			entry.Todos = append(entry.Todos, Todo{index, found.ID, pytext.Strip(found.Text)})
		}
	}
	return entry
}

type tagSpan struct{ start, end int }

func tagRune(r rune) bool { return r == '-' || pytext.IsWord(r) }

// tagSpans finds every #tag not preceded by a word character.
func tagSpans(text string) []tagSpan {
	var spans []tagSpan
	for i := 0; i < len(text); {
		at := strings.IndexByte(text[i:], '#')
		if at < 0 {
			break
		}
		at += i
		i = at + 1
		if before, size := utf8.DecodeLastRuneInString(text[:at]); size > 0 && pytext.IsWord(before) {
			continue
		}
		rest := text[at+1:]
		end := strings.IndexFunc(rest, func(r rune) bool { return !tagRune(r) })
		if end < 0 {
			end = len(rest)
		}
		if end > 0 {
			spans = append(spans, tagSpan{at, at + 1 + end})
			i = at + 1 + end
		}
	}
	return spans
}

// Tags are the lowercased #tags of a text, each once, in order.
func Tags(text string) []string {
	tags := []string{}
	for _, span := range tagSpans(text) {
		if tag := pytext.Lower(text[span.start+1 : span.end]); !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	return tags
}

// MaxSubject is the longest subject, in characters.
const MaxSubject = 100

// timeStart is the start of an entry header, which no subject may look like.
var timeStart = regexp.MustCompile(`^[0-9]{1,2}:[0-9]{2}`)

// NormalizeSubject is a subject as stored: without spaces around it. It refuses
// one that starts with "#" (a mistyped entry ID or tag) or with a time, a long one and control
// characters and line separators. "" is no subject.
func NormalizeSubject(name string) (string, error) {
	subject := pytext.Strip(name)
	switch {
	case strings.HasPrefix(subject, "#"):
		return "", errs.Inputf("%s", "Invalid subject "+pytext.Repr(name)+": it cannot start with '#'")
	case timeStart.MatchString(subject):
		// "## 10:00 x" is an entry header, so it cannot be a subject heading.
		return "", errs.Inputf("%s", "Invalid subject "+pytext.Repr(name)+": it cannot start with a time")
	case utf8.RuneCountInString(subject) > MaxSubject:
		return "", errs.Inputf("Subject is longer than %d characters", MaxSubject)
	case strings.ContainsFunc(subject, func(r rune) bool {
		// U+2028 and U+2029 are no control characters, but Python splits lines there.
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}):
		return "", errs.Inputf("%s", "Invalid subject "+pytext.Repr(name)+": no control characters")
	}
	return subject, nil
}

// NormalizeTag is a tag name as stored: lowercased, without its optional "#".
func NormalizeTag(name string) (string, error) {
	tag := pytext.Lower(strings.TrimPrefix(name, "#"))
	if !slices.Equal(Tags("#"+tag), []string{tag}) {
		return "", errs.Inputf("%s",
			"Invalid tag name: "+pytext.Repr(name)+" (use letters, digits, '_' or '-')")
	}
	return tag, nil
}

// RenameTag replaces whole #old tags, in any case, with #new.
func RenameTag(text, old, renamed string) string {
	var out strings.Builder
	at := 0
	for _, span := range tagSpans(text) {
		if pytext.Lower(text[span.start+1:span.end]) == old {
			out.WriteString(text[at:span.start])
			out.WriteByte('#')
			out.WriteString(renamed)
			at = span.end
		}
	}
	out.WriteString(text[at:])
	return out.String()
}

func isKeywordLine(line string) bool {
	_, todo := MatchTodo(line)
	return todo || closing.MatchString(line) || blocker.MatchString(line)
}

// Ignored are TODO and status lines that indentation turns into plain text; only
// those not in before.
func Ignored(text, before string) []string {
	seen := map[string]int{}
	if before != "" {
		for _, line := range Ignored(before, "") {
			seen[line]++
		}
	}
	var ignored []string
	for _, line := range pytext.SplitLines(text) {
		first, _ := utf8.DecodeRuneInString(line)
		if line == "" || !pytext.IsSpace(first) || isKeywordLine(line) {
			continue
		}
		stripped := pytext.Strip(line)
		if !isKeywordLine(stripped) {
			continue
		}
		if seen[stripped] > 0 {
			seen[stripped]--
		} else {
			ignored = append(ignored, stripped)
		}
	}
	return ignored
}

// IgnoredWarning tells that a line was not read as a todo.
func IgnoredWarning(line string) string {
	return "warning: indented line is plain text, not a todo or status line: " + line
}

// Fields are the due:, plan: and prio: tokens of a todo; an empty value is absent.
type Fields struct {
	Text     string
	Due      string
	Priority string
	Plan     string
}

// SplitFields takes the tokens off the end of todo text. Only the trailing run of
// tokens and #tags counts.
func SplitFields(text string) (Fields, error) {
	values := map[string]string{}
	var spans [][]int
	words := word.FindAllStringSubmatchIndex(text, -1)
	for i := len(words) - 1; i >= 0; i-- {
		current := text[words[i][2]:words[i][3]]
		if found := field.FindStringSubmatch(current); found != nil {
			key := pytext.Casefold(found[1])
			if key == "prio" {
				key = "priority"
			}
			if _, twice := values[key]; twice {
				return Fields{}, errs.Invalid("Todo has " + key + " twice: " + pytext.Repr(text))
			}
			values[key] = found[2]
			spans = append(spans, words[i][:2])
		} else if found := tagSpans(current); len(found) != 1 || found[0] != (tagSpan{0, len(current)}) {
			break
		}
	}
	if len(spans) == 0 {
		return Fields{Text: text}, nil
	}
	for _, span := range spans { // last first, so earlier offsets stay valid
		text = text[:span[0]] + text[span[1]:]
	}
	return Fields{pytext.Strip(text), values["due"], values["priority"], values["plan"]}, nil
}

// Annotate embeds generated IDs on TODO lines and replaces the todo text of the
// lines in texts.
func Annotate(text string, assigned, texts map[int]string) string {
	lines := pytext.SplitLines(text)
	for index, line := range lines {
		id, isNew := assigned[index]
		replacement, replaced := texts[index]
		if !isNew && !replaced {
			continue
		}
		found, ok := MatchTodo(line)
		if !ok {
			continue
		}
		if !replaced {
			replacement = found.Text
		}
		switch {
		case found.ID != "":
			lines[index] = found.Bullet + found.Prefix + replacement
		case isNew:
			lines[index] = found.Bullet + "TODO[" + id + "]: " + replacement
		}
	}
	joined := strings.Join(lines, "\n")
	if strings.HasSuffix(text, "\n") {
		joined += "\n"
	}
	return joined
}
