package store

import (
	"strings"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
)

// Entry is a row of entries; DeletedAt is "" for a visible one.
type Entry struct {
	ID        int64
	CreatedAt string
	TZ        string
	LocalDate string
	Body      string
	DeletedAt string
	// Subject is "" for an entry without one.
	Subject string
}

// Todo is a row of todos; "" stands for NULL.
type Todo struct {
	ID        string
	EntryID   int64
	Ordinal   int64
	Text      string
	Status    string
	Due       string
	Scheduled string
	Priority  string
	Blocked   string
	CreatedAt string
	// CompletedAt is set in the completed list, BlockedSince in the blocked one.
	CompletedAt  string
	BlockedSince string
	// LocalDate is the day of the todo's entry, set by ListTodos only.
	LocalDate string
}

// Event is a row of a todo's history.
type Event struct {
	ID       int64
	TodoID   string
	At       string
	Action   string
	OldValue *string
	NewValue *string
	Note     *string
}

const entryColumns = "e.id, e.created_at, e.tz, e.local_date, e.body, coalesce(e.deleted_at, ''), coalesce(e.subject, '')"

const todoColumns = "t.id, t.entry_id, t.ordinal, t.text, t.status, coalesce(t.due, ''), " +
	"coalesce(t.scheduled, ''), t.priority, coalesce(t.blocked, ''), t.created_at"

func scanEntry(scan func(...any) error) (Entry, error) {
	var e Entry
	err := scan(&e.ID, &e.CreatedAt, &e.TZ, &e.LocalDate, &e.Body, &e.DeletedAt, &e.Subject)
	return e, err
}

func todoFields(t *Todo, extra ...any) []any {
	return append([]any{
		&t.ID, &t.EntryID, &t.Ordinal, &t.Text, &t.Status, &t.Due, &t.Scheduled, &t.Priority,
		&t.Blocked, &t.CreatedAt,
	}, extra...)
}

func scanTodo(scan func(...any) error) (Todo, error) {
	var t Todo
	err := scan(todoFields(&t)...)
	return t, err
}

// entries runs a query on entries aliased e.
func (s *Store) entries(rest string, args ...any) ([]Entry, error) {
	return query(s, scanEntry, "SELECT "+entryColumns+" FROM entries e "+rest, args...)
}

// todos runs a query on todos aliased t.
func (s *Store) todos(rest string, args ...any) ([]Todo, error) {
	return query(s, scanTodo, "SELECT "+todoColumns+" FROM todos t "+rest, args...)
}

// null stores "" as NULL.
func null(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// EscapeLike escapes LIKE wildcards; use with ESCAPE '\'.
func EscapeLike(text string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text)
}

// Match holds text and tag filters; all of them must hold. Tags are not validated,
// so that every stored tag stays filterable.
type Match struct {
	Text     *string
	Tags     []string
	NotTags  []string
	Untagged bool
}

func tagNames(names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range names {
		if tag := pytext.Lower(strings.TrimPrefix(name, "#")); !seen[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	return out
}

// NewMatch normalizes the filter names; a nil text matches everything.
func NewMatch(text *string, tags, notTags []string, untagged bool) (Match, error) {
	m := Match{text, tagNames(tags), tagNames(notTags), untagged}
	if m.Untagged && len(m.Tags) > 0 {
		return m, errs.Inputf("untagged cannot be combined with a tag")
	}
	return m, nil
}

// filter collects SQL conditions and their arguments.
type filter struct {
	clauses []string
	args    []any
}

func (f *filter) add(clause string, args ...any) {
	f.clauses = append(f.clauses, clause)
	f.args = append(f.args, args...)
}

func (f *filter) where() string { return strings.Join(f.clauses, " AND ") }

// Per filtered row: its tags, and where else searched text is looked for.
type matched struct{ tags, text string }

var (
	matchEntry = matched{
		"SELECT 1 FROM entry_tags x WHERE x.entry_id = e.id",
		"casefold(e.body) LIKE ? ESCAPE '\\' OR EXISTS (SELECT 1 FROM todos s " +
			"WHERE s.entry_id = e.id AND casefold(s.text) LIKE ? ESCAPE '\\')",
	}
	matchTodo = matched{
		"SELECT 1 FROM todo_tags x WHERE x.todo_id = t.id",
		"casefold(t.text) LIKE ? ESCAPE '\\' OR EXISTS (SELECT 1 FROM todo_tags s " +
			"WHERE s.todo_id = t.id AND casefold(s.tag) LIKE ? ESCAPE '\\')",
	}
)

func (f *filter) match(m Match, kind matched) {
	if m.Text != nil {
		pattern := "%" + EscapeLike(pytext.Casefold(*m.Text)) + "%"
		f.add("("+kind.text+")", pattern, pattern)
	}
	for _, name := range m.Tags {
		f.add("EXISTS ("+kind.tags+" AND x.tag = ?)", name)
	}
	for _, name := range m.NotTags {
		f.add("NOT EXISTS ("+kind.tags+" AND x.tag = ?)", name)
	}
	if m.Untagged {
		f.add("NOT EXISTS (" + kind.tags + ")")
	}
}
