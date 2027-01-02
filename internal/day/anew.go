package day

import (
	"strings"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
)

// AsNew makes sections of text that were kept although their entry was removed
// elsewhere, such as by undo, into new ones: the entry and todo IDs they name are
// gone for good. base and current are the stored texts before and after.
func AsNew(text, base, current string, date civil.Date) (string, error) {
	parsed, err := parseAll(date, base, current)
	if err != nil {
		return "", err
	}
	sections, err := Parse(text, date)
	if err != nil {
		return "", err
	}
	for i, section := range sections {
		_, had := parsed[0].items[section.EntryID]
		_, has := parsed[1].items[section.EntryID]
		if had && !has {
			sections[i].EntryID, sections[i].Body = NoID, newTodos(section.Body)
		}
	}
	return Render(sections, date), nil
}

// newTodos turns the TODO[id] lines of a text into lines for new todos, and drops
// the IDs from closing and blocker lines, which name todos that are gone.
func newTodos(body string) string {
	lines := pytext.SplitLines(body)
	for i, line := range lines {
		if found, ok := parse.MatchTodo(line); ok && found.ID != "" {
			lines[i] = found.Bullet + "TODO: " + found.Text
		} else {
			lines[i] = parse.DropStatusID(line)
		}
	}
	return strings.Join(lines, "\n")
}
