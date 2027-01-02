package store

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
)

// Todo reads one todo; includeDeleted also finds those of deleted entries.
func (s *Store) Todo(id string, includeDeleted bool) (Todo, error) {
	clause := " AND e.deleted_at IS NULL"
	if includeDeleted {
		clause = ""
	}
	found, err := s.todos("JOIN entries e ON e.id = t.entry_id WHERE t.id = ?"+clause, id)
	if err != nil || len(found) == 0 {
		return Todo{}, orNotFound(err, "No todo "+pytext.Repr(id))
	}
	return found[0], nil
}

// ResolveTodoID takes an exact ID first, then a unique prefix.
func (s *Store) ResolveTodoID(query string) (string, error) {
	query = pytext.Strip(query)
	if query == "" {
		return "", errs.Inputf("Todo ID is required")
	}
	none := "No todo matching " + pytext.Repr(query)
	exact, err := values[string](s, "SELECT coalesce(e.deleted_at, '') FROM todos t JOIN entries e "+
		"ON e.id = t.entry_id WHERE t.id = ?", query)
	if err != nil {
		return "", err
	}
	if len(exact) > 0 {
		// A hidden todo still owns its ID; never fall through to a longer one.
		if exact[0] != "" {
			return "", errs.NotFoundf("%s", none)
		}
		return query, nil
	}
	ids, err := values[string](s, "SELECT t.id FROM todos t JOIN entries e ON e.id = t.entry_id "+
		"WHERE e.deleted_at IS NULL AND t.id LIKE ? ESCAPE '\\' ORDER BY t.id", EscapeLike(query)+"%")
	switch {
	case err != nil:
		return "", err
	case len(ids) == 0:
		return "", errs.NotFoundf("%s", none)
	case len(ids) > 1:
		return "", errs.New(errs.Ambiguous, "%s",
			"Ambiguous todo ID "+pytext.Repr(query)+": "+strings.Join(ids, ", "))
	}
	return ids[0], nil
}

// EntryTodos are the todos an entry created, in order.
func (s *Store) EntryTodos(entryID int64) ([]Todo, error) {
	return s.todos("WHERE t.entry_id = ? ORDER BY t.ordinal", entryID)
}

// When the block a todo (alias t) is in began: its first reason since the last unblock.
const blockedSince = "(SELECT MIN(ev.at) FROM todo_events ev " +
	"WHERE ev.todo_id = t.id AND ev.action = 'blocked' AND ev.id > COALESCE(" +
	"(SELECT MAX(u.id) FROM todo_events u " +
	"WHERE u.todo_id = t.id AND u.action = 'unblocked'), 0))"

// When a todo (alias t) was last marked done.
const completedAt = "(SELECT MAX(ev.at) FROM todo_events ev " +
	"WHERE ev.todo_id = t.id AND ev.action = 'status' AND ev.new_value = 'done')"

// BlockedSince is when a blocked todo was first blocked; "" if it is not.
func (s *Store) BlockedSince(id string) (string, error) {
	return s.text("SELECT coalesce("+blockedSince+", '') FROM todos t WHERE t.id = ? AND t.blocked IS NOT NULL", id)
}

// TodoQuery selects and orders todos. Zero values do not filter.
type TodoQuery struct {
	Status    string
	Match     Match
	Priority  string
	DueBefore civil.Date
	DueAfter  civil.Date
	Overdue   bool
	NoDue     bool
	// Slipped: planned day passed; past the deadline it counts as overdue instead.
	Slipped bool
	// Completed lists those still done, latest completion first; the bounds are
	// half-open UTC and apply only then.
	Completed       bool
	CompletedAfter  string
	CompletedBefore string
	// Blocked lists blocked todos, longest first.
	Blocked bool
	Today   civil.Date
	// Limit 0 means all.
	Limit int64
}

func (q TodoQuery) filter() (filter, error) {
	f := filter{}
	f.add("e.deleted_at IS NULL")
	if q.Status != "" {
		f.add("t.status = ?", q.Status)
	}
	f.match(q.Match, matchTodo)
	if q.Priority != "" {
		f.add("t.priority = ?", q.Priority)
	}
	q.dueClauses(&f)
	if err := q.todayClauses(&f); err != nil {
		return f, err
	}
	if q.Blocked {
		f.add("t.blocked IS NOT NULL")
	}
	q.completedClauses(&f)
	return f, nil
}

func (q TodoQuery) dueClauses(f *filter) {
	if q.DueBefore != 0 {
		f.add("t.due IS NOT NULL AND t.due < ?", q.DueBefore.String())
	}
	if q.DueAfter != 0 {
		f.add("t.due IS NOT NULL AND t.due > ?", q.DueAfter.String())
	}
	if q.NoDue {
		f.add("t.due IS NULL")
	}
}

func (q TodoQuery) todayClauses(f *filter) error {
	today := q.Today.String()
	if q.Overdue {
		if q.Today == 0 {
			return errs.Inputf("Overdue filter requires today")
		}
		f.add("t.status = 'open' AND t.due IS NOT NULL AND t.due < ?", today)
	}
	if q.Slipped {
		if q.Today == 0 {
			return errs.Inputf("Slipped filter requires today")
		}
		f.add("t.status = 'open' AND t.scheduled < ? AND (t.due IS NULL OR t.due >= ?)", today, today)
	}
	return nil
}

func (q TodoQuery) completedClauses(f *filter) {
	if !q.Completed {
		return
	}
	f.add("t.status = 'done'")
	if q.CompletedAfter != "" {
		f.add(completedAt+" >= ?", q.CompletedAfter)
	}
	if q.CompletedBefore != "" {
		f.add(completedAt+" < ?", q.CompletedBefore)
	}
}

// ListTodos returns todos by priority and due date, unless the query orders them.
func (s *Store) ListTodos(q TodoQuery) ([]Todo, error) {
	f, err := q.filter()
	if err != nil {
		return nil, err
	}
	columns := todoColumns
	order := "CASE t.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, " +
		"t.due IS NULL, t.due, t.id"
	since, completed := "''", "''"
	if q.Blocked {
		since, order = "coalesce("+blockedSince+", '')", "blocked_since, t.id"
	}
	if q.Completed {
		completed, order = "coalesce("+completedAt+", '')", "completed_at DESC, t.id"
	}
	columns += ", " + since + " AS blocked_since, " + completed + " AS completed_at, e.local_date"
	limit := q.Limit
	if limit == 0 {
		limit = -1
	}
	return query(s, func(scan func(...any) error) (Todo, error) {
		var t Todo
		err := scan(todoFields(&t, &t.BlockedSince, &t.CompletedAt, &t.LocalDate)...)
		return t, err
	}, "SELECT "+columns+" FROM todos t JOIN entries e ON e.id = t.entry_id WHERE "+f.where()+
		" ORDER BY "+order+" LIMIT ?", append(f.args, limit)...)
}

// Mention is where a todo's ID is named: its creating entry ("origin"), an entry
// line ("entry") or another todo ("todo").
type Mention struct {
	Kind  string
	Entry Entry
	Todo  Todo
	// Text is the whole body for the origin, the naming line of an entry, or the
	// todo's text.
	Text string
}

func (m Mention) createdAt() string {
	if m.Kind == "todo" {
		return m.Todo.CreatedAt
	}
	return m.Entry.CreatedAt
}

// names reports whether the line holds the ID as a whole word.
func names(line, id string) bool {
	for at := 0; ; {
		found := strings.Index(line[at:], id)
		if found < 0 {
			return false
		}
		at += found
		before, size := utf8.DecodeLastRuneInString(line[:at])
		after, _ := utf8.DecodeRuneInString(line[at+len(id):])
		if (size == 0 || (before != '-' && !unicode.IsDigit(before))) && !unicode.IsDigit(after) {
			return true
		}
		at++
	}
}

func (s *Store) entryMentions(todo Todo, pattern string) ([]Mention, error) {
	entries, err := s.entries("WHERE e.deleted_at IS NULL AND e.id != ? AND e.body LIKE ? ESCAPE '\\'",
		todo.EntryID, pattern)
	if err != nil {
		return nil, err
	}
	var found []Mention
	for _, entry := range entries {
		for _, line := range pytext.SplitLines(entry.Body) {
			// Lines of stored todos are listed as todos.
			if stored, ok := parse.MatchTodo(line); names(line, todo.ID) && (!ok || stored.ID == "") {
				found = append(found, Mention{Kind: "entry", Entry: entry, Text: line})
			}
		}
	}
	return found, nil
}

// TodoMentions are the creating entry, then visible entry lines and todos naming
// the ID, oldest first.
func (s *Store) TodoMentions(id string) ([]Mention, error) {
	todo, err := s.Todo(id, false)
	if err != nil {
		return nil, err
	}
	pattern := "%" + EscapeLike(id) + "%"
	found, err := s.entryMentions(todo, pattern)
	if err != nil {
		return nil, err
	}
	others, err := s.todos("JOIN entries e ON e.id = t.entry_id "+
		"WHERE e.deleted_at IS NULL AND t.id != ? AND t.text LIKE ? ESCAPE '\\'", id, pattern)
	if err != nil {
		return nil, err
	}
	for _, other := range others {
		if names(other.Text, id) {
			found = append(found, Mention{Kind: "todo", Todo: other, Text: other.Text})
		}
	}
	slices.SortStableFunc(found, func(a, b Mention) int {
		if c := strings.Compare(a.createdAt(), b.createdAt()); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		if a.Kind == "todo" {
			return strings.Compare(a.Todo.ID, b.Todo.ID)
		}
		return cmp.Compare(a.Entry.ID, b.Entry.ID)
	})
	origin, err := s.Entry(todo.EntryID, false)
	if err != nil {
		return nil, err
	}
	return append([]Mention{{Kind: "origin", Entry: origin, Text: origin.Body}}, found...), nil
}

// History is a todo's events, oldest first.
func (s *Store) History(id string) ([]Event, error) {
	if _, err := s.Todo(id, false); err != nil {
		return nil, err
	}
	return query(s, func(scan func(...any) error) (Event, error) {
		var e Event
		err := scan(&e.ID, &e.TodoID, &e.At, &e.Action, &e.OldValue, &e.NewValue, &e.Note)
		return e, err
	}, "SELECT id, todo_id, at, action, old_value, new_value, note FROM todo_events "+
		"WHERE todo_id = ? ORDER BY at, id", id)
}
