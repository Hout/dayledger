package store

import (
	"strconv"
	"strings"

	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/strftime"
	"github.com/Hout/dayledger/internal/todos"
)

// oneLine is todo text as one line; older databases may hold multiline text.
func oneLine(text string) string {
	var parts []string
	for _, part := range pytext.SplitLines(text) {
		if stripped := pytext.Strip(part); stripped != "" {
			parts = append(parts, stripped)
		}
	}
	return strings.Join(parts, " ")
}

// isTodoLine: a blank "TODO:" is prose; a blank ID line belongs to a stored todo.
func isTodoLine(line string) bool {
	found, ok := parse.MatchTodo(line)
	return ok && (found.ID != "" || pytext.Strip(found.Text) != "")
}

func finish(lines []string, original string) string {
	joined := strings.Join(lines, "\n")
	if strings.HasSuffix(original, "\n") {
		joined += "\n"
	}
	return joined
}

// renderEntryBody is edited prose plus the TODO lines of the stored todos.
func renderEntryBody(prose string, rows []Todo) string {
	var lines []string
	for _, line := range pytext.SplitLines(prose) {
		if !isTodoLine(line) {
			lines = append(lines, line)
		}
	}
	for _, row := range rows {
		lines = append(lines, "TODO["+row.ID+"]: "+oneLine(row.Text))
	}
	return finish(lines, prose)
}

// isLiteral: todo text that ends in field tokens was set literally, so it stays
// literal. So was text that repeats a token, which no TODO line can hold.
func isLiteral(text string) bool {
	fields, err := parse.SplitFields(text)
	return err != nil || fields.Text != text
}

// dateToken is a stored date as one word that a TODO line reads back.
func dateToken(cfg config.Config, value string) (string, error) {
	day, err := cfg.ParseISODate(value)
	if err != nil {
		return "", err
	}
	shown := cfg.FmtDate(day)
	// A format with spaces cannot be typed back; one without the year would read
	// back as the year nearest the day of saving.
	if words := pytext.Fields(shown); len(words) == 1 && words[0] == shown && strftime.HasYear(cfg.DateFormat) {
		if found, _, err := todos.ResolveDay("due", shown, day, cfg); err == nil && found == day {
			return shown, nil
		}
	}
	return value, nil
}

// editorLineText is todo text followed by its set fields, as tokens.
func editorLineText(cfg config.Config, row Todo) (string, error) {
	text := oneLine(row.Text)
	// A blank line, as older versions stored it, shows nothing either.
	if text == "" || isLiteral(text) {
		return text, nil
	}
	words := []string{text}
	for _, field := range [][2]string{{"due", row.Due}, {"plan", row.Scheduled}} {
		if field[1] == "" {
			continue
		}
		token, err := dateToken(cfg, field[1])
		if err != nil {
			return "", err
		}
		words = append(words, field[0]+":"+token)
	}
	if row.Priority != "normal" {
		words = append(words, "prio:"+row.Priority)
	}
	return strings.Join(words, " "), nil
}

func withTodoTexts(body string, texts map[string]string) string {
	lines := pytext.SplitLines(body)
	for i, line := range lines {
		if found, ok := parse.MatchTodo(line); ok && found.ID != "" {
			if text, known := texts[found.ID]; known {
				lines[i] = found.Bullet + "TODO[" + found.ID + "]: " + text
			}
		}
	}
	return finish(lines, body)
}

func editorTexts(cfg config.Config, rows []Todo) (map[string]string, error) {
	texts := map[string]string{}
	for _, row := range rows {
		text, err := editorLineText(cfg, row)
		if err != nil {
			return nil, err
		}
		texts[row.ID] = text
	}
	return texts, nil
}

// EditorBody is the entry text to edit: TODO lines show the todo's fields.
func EditorBody(cfg config.Config, body string, rows []Todo) (string, error) {
	texts, err := editorTexts(cfg, rows)
	return withTodoTexts(body, texts), err
}

// EditableBody is the stored body with TODO lines refreshed from the todos.
func EditableBody(body string, rows []Todo) string {
	texts := map[string]string{}
	for _, row := range rows {
		texts[row.ID] = oneLine(row.Text)
	}
	return withTodoTexts(body, texts)
}

type editedLine struct{ id, line string }

// todoLines are the TODO lines of an edited entry, matched against its todos.
type todoLines struct {
	added []parse.Todo
	// edited are the lines whose text differs from the stored todo.
	edited []editedLine
	// relinked are IDs to write back on lines that lost theirs.
	relinked map[int]string
}

// matching pairs the lines of an edited text with the todos of the entry.
type matching struct {
	stored, shown map[string]string
	// order of the stored todos, and of the IDs found in the text.
	order, found []string
	lines        map[string]string
	unnamed      []parse.Todo
}

func (m *matching) named(parsed []parse.Todo) error {
	for _, todo := range parsed {
		if todo.ID == "" {
			m.unnamed = append(m.unnamed, todo)
			continue
		}
		where := "Line " + strconv.Itoa(todo.Line+1)
		if _, twice := m.lines[todo.ID]; twice {
			return errs.Invalid(where + ": duplicate todo ID " + todo.ID)
		}
		if _, known := m.stored[todo.ID]; !known {
			return errs.Invalid(where + ": todo " + todo.ID + " is not in this entry; write 'TODO:' for a new one")
		}
		m.add(todo.ID, todo.Text)
	}
	return nil
}

func (m *matching) add(id, line string) {
	m.found = append(m.found, id)
	m.lines[id] = line
}

// relink matches a line that only lost its ID, when its text is unambiguous.
func (m *matching) relink(missing []string) (map[int]string, error) {
	relinked := map[int]string{}
	for _, id := range missing {
		var lines []parse.Todo
		for _, todo := range m.unnamed {
			fields, err := parse.SplitFields(todo.Text)
			if err != nil {
				return nil, err
			}
			if fields.Text == m.stored[id] {
				lines = append(lines, todo)
			}
		}
		alike := 0
		for _, other := range missing {
			if m.stored[other] == m.stored[id] {
				alike++
			}
		}
		if len(lines) == 1 && alike == 1 {
			relinked[lines[0].Line] = id
			m.add(id, lines[0].Text)
		}
	}
	return relinked, nil
}

// missing are the todos whose line is gone, though the stored body had one.
func (m *matching) missing(body string, rows []Todo) []string {
	kept := map[string]bool{}
	for _, todo := range parse.Text(EditableBody(body, rows)).Todos {
		kept[todo.ID] = true
	}
	var missing []string
	for _, id := range m.order {
		if _, found := m.lines[id]; kept[id] && !found {
			missing = append(missing, id)
		}
	}
	return missing
}

func checkRemoved(missing []string, closings []parse.Closing, relinked map[int]string) error {
	gone := map[string]bool{}
	for _, item := range closings {
		gone[item.ID] = true
	}
	for _, id := range relinked {
		gone[id] = true
	}
	for _, id := range missing {
		if !gone[id] {
			return errs.Invalid("The TODO line of " + id + " is missing; restore it, or replace it with CANCELLED[" + id + "]")
		}
	}
	return nil
}

func newMatching(cfg config.Config, rows []Todo) (*matching, error) {
	shown, err := editorTexts(cfg, rows)
	if err != nil {
		return nil, err
	}
	m := &matching{stored: map[string]string{}, shown: shown, lines: map[string]string{}}
	for _, row := range rows {
		m.stored[row.ID] = oneLine(row.Text)
		m.order = append(m.order, row.ID)
	}
	return m, nil
}

// matchTodoLines matches lines to todos by ID; unknown, repeated or missing IDs are
// refused.
func matchTodoLines(cfg config.Config, text, body string, rows []Todo) (todoLines, error) {
	var out todoLines
	m, err := newMatching(cfg, rows)
	if err != nil {
		return out, err
	}
	parsed := parse.Text(text)
	if err := m.named(parsed.Todos); err != nil {
		return out, err
	}
	// A line may be gone when the stored body had none, or a closing line names its todo.
	missing := m.missing(body, rows)
	if out.relinked, err = m.relink(missing); err != nil {
		return out, err
	}
	if err := checkRemoved(missing, parsed.Closings, out.relinked); err != nil {
		return out, err
	}
	for _, todo := range m.unnamed {
		if _, ok := out.relinked[todo.Line]; !ok {
			out.added = append(out.added, todo)
		}
	}
	for _, id := range m.found {
		if m.lines[id] != m.shown[id] {
			out.edited = append(out.edited, editedLine{id, m.lines[id]})
		}
	}
	return out, nil
}
