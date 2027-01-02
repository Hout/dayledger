package store

import (
	"strconv"
	"strings"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/todos"
)

// assignTodoIDs validates explicit IDs and allocates the rest, by line.
func (s *Store) assignTodoIDs(parsed []parse.Todo, prefix string) (map[int]string, error) {
	highest := 0
	seen := map[string]bool{}
	for _, todo := range parsed {
		if todo.ID == "" {
			continue
		}
		if err := s.checkExplicitID(todo.ID, prefix, seen); err != nil {
			return nil, err
		}
		_, ordinal, _ := strings.Cut(todo.ID, "-")
		n, _ := strconv.Atoi(ordinal)
		highest = max(highest, n)
	}
	stored, err := values[string](s, "SELECT id FROM todos WHERE id LIKE ?1 "+
		"UNION ALL SELECT id FROM reserved_ids WHERE kind = 'todo' AND id LIKE ?1", prefix+"-%")
	if err != nil {
		return nil, err
	}
	for _, id := range stored {
		_, ordinal, _ := strings.Cut(id, "-")
		// Earlier versions accepted ordinals of any length; skip the absurd ones.
		if n, err := strconv.Atoi(ordinal); err == nil && len(ordinal) <= 9 {
			highest = max(highest, n)
		}
	}
	assigned := map[int]string{}
	for _, todo := range parsed {
		if todo.ID == "" {
			highest++
			assigned[todo.Line] = prefix + "-" + strconv.Itoa(highest)
		}
	}
	return assigned, nil
}

func (s *Store) checkExplicitID(id, prefix string, seen map[string]bool) error {
	if err := todos.ValidateExplicitID(id, prefix); err != nil {
		return err
	}
	if seen[id] {
		return errs.Invalid("Duplicate todo ID in entry: " + id)
	}
	seen[id] = true
	used, err := s.exists("SELECT 1 FROM todos WHERE id = ?1 "+
		"UNION ALL SELECT 1 FROM reserved_ids WHERE kind = 'todo' AND id = ?1", id)
	if err == nil && used {
		return errs.Invalid("Todo ID already exists: " + id)
	}
	return err
}

// newTodo holds the fields of a todo to insert.
type newTodo struct {
	text, due, scheduled, priority string
}

func (s *Store) setTags(table, column string, id any, tags []string) error {
	for _, tag := range tags {
		if err := s.exec("INSERT INTO "+table+" ("+column+", tag) VALUES (?, ?)", id, tag); err != nil {
			return err
		}
	}
	return nil
}

// insertTodo inserts an open todo with its tags and 'created' event.
func (s *Store) insertTodo(id string, entryID, ordinal int64, todo newTodo, createdAt string) (Todo, error) {
	err := s.exec("INSERT INTO todos (id, entry_id, ordinal, text, status, due, scheduled, priority, created_at) "+
		"VALUES (?, ?, ?, ?, 'open', ?, ?, ?, ?)",
		id, entryID, ordinal, todo.text, null(todo.due), null(todo.scheduled), todo.priority, createdAt)
	if err == nil {
		err = s.setTags("todo_tags", "todo_id", id, parse.Tags(todo.text))
	}
	if err == nil {
		err = s.exec("INSERT INTO todo_events (todo_id, at, action, new_value) VALUES (?, ?, 'created', ?)",
			id, createdAt, todos.CreatedValue("open", todo.due, todo.priority, todo.scheduled))
	}
	if err != nil {
		return Todo{}, err
	}
	return s.todoByID(id)
}

func (s *Store) todoByID(id string) (Todo, error) {
	found, err := s.todos("WHERE t.id = ?", id)
	if err != nil || len(found) == 0 {
		return Todo{}, orNotFound(err, "No todo "+pytext.Repr(id))
	}
	return found[0], nil
}

func orNotFound(err error, message string) error {
	if err != nil {
		return err
	}
	return errs.NotFoundf("%s", message)
}

// lineKey is a TODO line of the entry of a day.
type lineKey struct {
	day  civil.Date
	line string
}

// Dated records the day relative tokens on a TODO line count from: the day it was
// first saved.
type Dated map[lineKey]civil.Date

func (d Dated) day(entry civil.Date, line string, today civil.Date) civil.Date {
	key := lineKey{entry, line}
	if found, ok := d[key]; ok {
		return found
	}
	d[key] = today
	return today
}

// dating is what reading the dates of new todos needs.
type dating struct {
	cfg          config.Config
	entry, today civil.Date
	dated        Dated
}

// date is the value of a due: or plan: token, or the default without one.
func (d dating) date(
	key, token string, base civil.Date, fallback func() (civil.Date, error),
) (civil.Date, []string, error) {
	if token == "" {
		day, err := fallback()
		return day, nil, err
	}
	return todos.ResolveDay(key, token, base, d.cfg)
}

// todo reads one TODO line's text into fields, with warnings. Relative days in
// tokens count from today, defaults from the later of today and the entry date.
func (d dating) todo(text string) (newTodo, []string, error) {
	fields, err := parse.SplitFields(text)
	if err != nil {
		return newTodo{}, nil, err
	}
	if fields.Text == "" {
		return newTodo{}, nil, errs.Invalid("Todo has no text: " + pytext.Repr(text))
	}
	priority := d.cfg.DefaultPriority
	if fields.Priority != "" {
		priority = pytext.Lower(fields.Priority)
	}
	base := d.dated.day(d.entry, text, d.today)
	basis := max(d.entry, base)
	if priority != "low" && priority != "normal" && priority != "high" {
		return newTodo{}, nil, errs.Invalid("Invalid priority " + pytext.Repr(priority) + "; use low, normal or high")
	}
	due, warned, err := d.date("due", fields.Due, base, func() (civil.Date, error) {
		return todos.DefaultDue(basis, d.cfg)
	})
	if err != nil {
		return newTodo{}, nil, err
	}
	plan, more, err := d.date("plan", fields.Plan, base, func() (civil.Date, error) {
		return todos.DefaultPlan(basis, d.cfg, due)
	})
	if err != nil {
		return newTodo{}, nil, err
	}
	warned = append(warned, more...)
	if note := todos.SpacedDateNote(fields.Text, base, d.cfg); note != "" {
		warned = append(warned, note)
	}
	todo := newTodo{fields.Text, due.String(), plan.String(), priority}
	return todo, warned, todos.CheckPlan(todo.scheduled, todo.due)
}

// todoFields reads every new todo of an entry, keyed by line.
func (d dating) all(parsed []parse.Todo) (map[int]newTodo, map[int][]string, error) {
	fields, warnings := map[int]newTodo{}, map[int][]string{}
	for _, item := range parsed {
		todo, warned, err := d.todo(item.Text)
		if err != nil {
			return nil, nil, err
		}
		fields[item.Line] = todo
		warnings[item.Line] = append(warnings[item.Line], warned...)
	}
	return fields, warnings, nil
}

func named(id string, notes []string) []string {
	out := make([]string, len(notes))
	for i, note := range notes {
		out[i] = id + " " + note
	}
	return out
}

// Added is what adding an entry did.
type Added struct {
	EntryID int64
	Todos   []Todo
	// Closed are the todos named by closing and blocker lines.
	Closed []Todo
}

// adding is one entry to insert.
type adding struct {
	cfg   config.Config
	now   time.Time
	today civil.Date
	dated Dated
	notes *[]string
}

func (s *Store) insertBody(createdAt, zone, localDate, body, subject string) (int64, error) {
	// The next ID, also past those of entries that undo removed.
	return s.insert("INSERT INTO entries (id, created_at, tz, local_date, body, subject) VALUES (1 + max("+
		"coalesce((SELECT max(id) FROM entries), 0), "+
		"coalesce((SELECT max(CAST(id AS INTEGER)) FROM reserved_ids WHERE kind = 'entry'), 0)), ?, ?, ?, ?, ?)",
		createdAt, zone, localDate, body, null(subject))
}

// insertRow inserts the entry itself, with its subject and tags.
func (s *Store) insertRow(parsed parse.Entry, a adding, local civil.Date, body string) (int64, error) {
	subject, err := s.subjectFor(parsed.Subject)
	if err != nil {
		return 0, err
	}
	id, err := s.insertBody(config.UTCISO(a.now), a.cfg.TZName, local.String(), body, subject)
	if err != nil {
		return 0, err
	}
	return id, s.setTags("entry_tags", "entry_id", id, parsed.Tags)
}

// insertEntry is AddEntry inside a transaction the caller has opened.
func (s *Store) insertEntry(parsed parse.Entry, a adding) (Added, error) {
	createdAt := config.UTCISO(a.now)
	local := civil.Of(a.now.In(a.cfg.Zone))
	fields, warnings, err := dating{a.cfg, local, a.today, a.dated}.all(parsed.Todos)
	if err != nil {
		return Added{}, err
	}
	stripped := map[int]string{}
	for _, todo := range parsed.Todos {
		if fields[todo.Line].text != todo.Text {
			stripped[todo.Line] = fields[todo.Line].text
		}
	}
	assigned, err := s.assignTodoIDs(parsed.Todos, local.Time().Format("060102"))
	if err != nil {
		return Added{}, err
	}
	var added Added
	added.EntryID, err = s.insertRow(parsed, a, local, parse.Annotate(parsed.Body, assigned, stripped))
	if err != nil {
		return Added{}, err
	}
	for i, todo := range parsed.Todos {
		id := todo.ID
		if id == "" {
			id = assigned[todo.Line]
		}
		row, err := s.insertTodo(id, added.EntryID, int64(i+1), fields[todo.Line], createdAt)
		if err != nil {
			return Added{}, err
		}
		added.Todos = append(added.Todos, row)
		*a.notes = append(*a.notes, named(id, warnings[todo.Line])...)
	}
	// After the inserts, so an entry may close a todo it creates.
	blockers := make([]blockerLine, len(parsed.Blockers))
	for i, line := range parsed.Blockers {
		blockers[i] = blockerLine{line: line}
	}
	added.Closed, err = s.applyStatusLines(a.cfg, parsed.Closings, blockers)
	return added, err
}

// AddEntry inserts an entry and creates, closes and blocks todos atomically. now
// is the entry's time; a zero today means the clock's. Warnings about dates are
// added to notes, which may be nil.
func (s *Store) AddEntry(
	cfg config.Config, parsed parse.Entry, now time.Time, today civil.Date, notes *[]string,
) (Added, error) {
	if today == 0 {
		today = civil.Of(clock.Now().In(cfg.Zone))
	}
	if notes == nil {
		notes = new([]string)
	}
	var added Added
	err := s.write("add", func() error {
		var err error
		added, err = s.insertEntry(parsed, adding{cfg, now, today, Dated{}, notes})
		return err
	})
	return added, err
}
