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

// lineEdit is a changed TODO line; due:, plan: and prio: tokens set those fields.
type lineEdit struct {
	id, line string
	today    civil.Date
	// clear: the line showed every set field, so a missing token clears it.
	clear bool
	notes *[]string
}

// fieldsOf splits a changed line, unless the stored text is literal.
func (l lineEdit) fieldsOf(stored string) (parse.Fields, error) {
	fields := parse.Fields{Text: l.line}
	if isLiteral(stored) {
		return fields, nil
	}
	fields, err := parse.SplitFields(l.line)
	if err != nil {
		return fields, err
	}
	if l.clear && stored != "" {
		if fields.Due == "" {
			fields.Due = "none"
		}
		if fields.Plan == "" {
			fields.Plan = "none"
		}
		if fields.Priority == "" {
			fields.Priority = "normal"
		}
	}
	return fields, nil
}

// day is the change a token asks for. An unchanged date is left out, so the plan
// still follows a moved deadline.
func (l lineEdit) day(cfg config.Config, key, value, old string) (DateChange, error) {
	if value == "" {
		return DateChange{}, nil
	}
	day, warned, err := todos.ResolveDay(key, value, l.today, cfg)
	if err != nil || day.String() == old {
		return DateChange{}, err
	}
	*l.notes = append(*l.notes, named(l.id, warned)...)
	if day == 0 {
		return DateChange{None: true}, nil
	}
	return DateChange{Day: day}, nil
}

func priorityOf(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	priority := pytext.Lower(value)
	if priority != "low" && priority != "normal" && priority != "high" {
		return "", errs.Invalid("Invalid priority " + pytext.Repr(priority) + "; use low, normal or high")
	}
	return priority, nil
}

func (s *Store) editFromLine(cfg config.Config, l lineEdit) (bool, error) {
	row, err := s.Todo(l.id, false)
	if err != nil {
		return false, err
	}
	stored := oneLine(row.Text)
	fields, err := l.fieldsOf(stored)
	if err != nil {
		return false, err
	}
	if fields.Text == "" {
		return false, errs.Invalid("Todo " + l.id + " has no text: " + pytext.Repr(l.line))
	}
	edit := TodoEdit{}
	if edit.Priority, err = priorityOf(fields.Priority); err != nil {
		return false, err
	}
	if fields.Text != stored {
		edit.Text = &fields.Text
		if note := todos.SpacedDateNote(fields.Text, l.today, cfg); note != "" {
			*l.notes = append(*l.notes, l.id+" "+note)
		}
	}
	if edit.Due, err = l.day(cfg, "due", fields.Due, row.Due); err != nil {
		return false, err
	}
	if edit.Plan, err = l.day(cfg, "plan", fields.Plan, row.Scheduled); err != nil {
		return false, err
	}
	return s.applyTodoEdit(cfg, l.id, edit)
}

// editing is one edit of an entry.
type editing struct {
	cfg  config.Config
	edit EntryEdit
	row  Entry
	rows []Todo
}

// linesResult is what applying the TODO lines of an edited text did.
type linesResult struct {
	// body is the text with all IDs.
	body string
	// saved are the IDs of todos created or updated.
	saved   []string
	changed bool
}

// strippedLines are the texts without field tokens, which never stay in the body.
func strippedLines(text string, rows []Todo) (map[int]string, error) {
	literal := map[string]bool{}
	for _, row := range rows {
		literal[row.ID] = isLiteral(oneLine(row.Text))
	}
	stripped := map[int]string{}
	for _, todo := range parse.Text(text).Todos {
		if todo.ID != "" && !literal[todo.ID] {
			fields, err := parse.SplitFields(todo.Text)
			if err != nil {
				return nil, err
			}
			stripped[todo.Line] = fields.Text
		}
	}
	return stripped, nil
}

func (s *Store) updateLines(e editing, lines todoLines, date, today civil.Date) ([]string, error) {
	relinked := map[string]bool{}
	for _, id := range lines.relinked {
		relinked[id] = true
	}
	var saved []string
	for _, edited := range lines.edited {
		changed, err := s.editFromLine(e.cfg, lineEdit{
			id: edited.id, line: edited.line, today: e.edit.Dated.day(date, edited.line, today),
			clear: !relinked[edited.id], notes: e.edit.Notes,
		})
		if err != nil {
			return nil, err
		}
		if changed {
			saved = append(saved, edited.id)
		}
	}
	return saved, nil
}

// insertLines creates the todos of new lines and returns their texts and IDs.
func (s *Store) insertLines(e editing, added []parse.Todo, date, today civil.Date) (map[int]newTodo, map[int]string, error) {
	fields, warnings, err := dating{e.cfg, date, today, e.edit.Dated}.all(added)
	if err != nil {
		return nil, nil, err
	}
	assigned, err := s.assignTodoIDs(added, date.Time().Format("060102"))
	if err != nil {
		return nil, nil, err
	}
	var last int64
	for _, row := range e.rows {
		last = max(last, row.Ordinal)
	}
	createdAt := config.UTCISO(e.edit.Now)
	for i, todo := range added {
		ordinal := last + 1 + int64(i)
		if _, err := s.insertTodo(assigned[todo.Line], e.row.ID, ordinal, fields[todo.Line], createdAt); err != nil {
			return nil, nil, err
		}
	}
	for _, todo := range added {
		*e.edit.Notes = append(*e.edit.Notes, named(assigned[todo.Line], warnings[todo.Line])...)
	}
	return fields, assigned, nil
}

// applyTodoLines creates and updates todos from an edited entry, in the caller's
// transaction.
func (s *Store) applyTodoLines(e editing, text string, date civil.Date) (linesResult, error) {
	var out linesResult
	lines, err := matchTodoLines(e.cfg, text, e.row.Body, e.rows)
	if err != nil {
		return out, err
	}
	stripped, err := strippedLines(text, e.rows)
	if err != nil {
		return out, err
	}
	today := e.edit.Today
	if today == 0 {
		today = civil.Of(e.edit.Now.In(e.cfg.Zone))
	}
	saved, err := s.updateLines(e, lines, date, today)
	if err != nil {
		return out, err
	}
	fields, assigned, err := s.insertLines(e, lines.added, date, today)
	if err != nil {
		return out, err
	}
	for index, todo := range fields {
		stripped[index] = todo.text
	}
	ids := map[int]string{}
	for index, id := range assigned {
		ids[index] = id
	}
	for index, id := range lines.relinked {
		ids[index] = id
	}
	out.body = parse.Annotate(text, ids, stripped)
	out.saved = saved
	for _, todo := range lines.added {
		out.saved = append(out.saved, assigned[todo.Line])
	}
	out.changed = len(saved) > 0 || len(assigned) > 0
	return out, nil
}

// EntryEdit is a change to an entry; nil and zero values leave things as they are.
type EntryEdit struct {
	Text *string
	At   *string
	TZ   *string
	// Subject is the new subject; "" removes it.
	Subject *string
	// EditorBase is the EditorBody the editor started from; nil for edits that
	// replace prose only.
	EditorBase *string
	Now        time.Time
	Today      civil.Date
	Dated      Dated
	// Notes collects warnings about dates.
	Notes *[]string
}

// Edited is what an entry edit did.
type Edited struct {
	Changed bool
	// Todos were created or updated, Closed named by new status lines.
	Todos  []Todo
	Closed []Todo
}

type entryTime struct{ createdAt, tz, localDate string }

func (e editing) time() (entryTime, error) {
	zone := e.row.TZ
	if e.edit.TZ != nil {
		zone = *e.edit.TZ
	}
	cfg, err := e.cfg.WithZone(zone)
	if err != nil {
		return entryTime{}, err
	}
	out := entryTime{createdAt: e.row.CreatedAt, tz: cfg.TZName}
	moment := config.ParseUTC(e.row.CreatedAt)
	if e.edit.At != nil {
		if moment, err = cfg.ParseDatetime(*e.edit.At, e.edit.Today); err != nil {
			return out, err
		}
		out.createdAt = config.UTCISO(moment)
	}
	out.localDate = civil.Of(moment.In(cfg.Zone)).String()
	return out, nil
}

// newClosings are the DONE and CANCELLED lines the stored body does not have yet.
func newClosings(text *string, body string) []parse.Closing {
	if text == nil {
		return nil
	}
	known := map[[2]string]bool{}
	for _, item := range parse.Text(body).Closings {
		known[[2]string{item.Status, item.ID}] = true
	}
	var out []parse.Closing
	for _, item := range parse.Text(*text).Closings {
		if !known[[2]string{item.Status, item.ID}] {
			out = append(out, item)
		}
	}
	return out
}

// newBlockers are the BLOCKED and UNBLOCKED lines the stored body does not have as
// often.
func newBlockers(text *string, body string) []blockerLine {
	if text == nil {
		return nil
	}
	stored := parse.Text(body).Blockers
	known := map[parse.Blocker]int{}
	for _, line := range stored {
		known[line]++
	}
	var added []parse.Blocker
	for _, line := range parse.Text(*text).Blockers {
		if known[line] > 0 {
			known[line]--
		} else {
			added = append(added, line)
		}
	}
	var out []blockerLine
	for _, line := range added {
		item := blockerLine{line: line}
		for _, old := range stored {
			if known[old] > 0 && old.ID == line.ID && old.Blocked == line.Blocked {
				known[old]--
				item.old = &old
				break
			}
		}
		out = append(out, item)
	}
	return out
}

// body is the new stored body, or nil when the text does not change it.
func (e editing) body(text *string) (*string, error) {
	if text == nil {
		return nil, nil
	}
	if pytext.Strip(*text) == "" {
		return nil, errs.Inputf("Entry text cannot be empty")
	}
	var updated string
	if e.edit.EditorBase != nil {
		// Editors append a final newline; keep the stored body's convention.
		updated = *text
		if !strings.HasSuffix(e.row.Body, "\n") {
			updated = strings.TrimSuffix(updated, "\n")
		}
	} else {
		if len(parse.Text(*text).Todos) > 0 {
			return nil, errs.Inputf("TODO lines cannot be added or removed via 'entry edit'; " +
				"use 'dayledger todo edit' or 'dayledger add'")
		}
		updated = renderEntryBody(*text, e.rows)
	}
	if updated == e.row.Body {
		return nil, nil
	}
	return &updated, nil
}

func (s *Store) refreshEntryTags(id int64, body string) error {
	if err := s.exec("DELETE FROM entry_tags WHERE entry_id = ?", id); err != nil {
		return err
	}
	return s.setTags("entry_tags", "entry_id", id, parse.Tags(body))
}

// refreshSnapshot re-renders the TODO lines in the stored body from the todos.
func (s *Store) refreshSnapshot(entryID int64) error {
	row, err := s.Entry(entryID, true)
	if err != nil {
		return err
	}
	rows, err := s.EntryTodos(entryID)
	if err != nil {
		return err
	}
	body := EditableBody(row.Body, rows)
	if err := s.exec("UPDATE entries SET body = ? WHERE id = ?", body, entryID); err != nil {
		return err
	}
	return s.refreshEntryTags(entryID, body)
}

func (e editing) checkBase() error {
	if e.edit.EditorBase == nil {
		return nil
	}
	shown, err := EditorBody(e.cfg, e.row.Body, e.rows)
	if err == nil && shown != *e.edit.EditorBase {
		return errs.New(errs.Conflict, "%s", "Entry #"+strconv.FormatInt(e.row.ID, 10)+" changed while the editor was open")
	}
	return err
}

// writeEntry stores the changed columns.
func (s *Store) writeEntry(row Entry, at entryTime, body, subject *string) (bool, error) {
	f := filter{}
	if at.createdAt != row.CreatedAt {
		f.add("created_at = ?", at.createdAt)
	}
	if at.tz != row.TZ {
		f.add("tz = ?", at.tz)
	}
	if at.localDate != row.LocalDate {
		f.add("local_date = ?", at.localDate)
	}
	if body != nil {
		f.add("body = ?", *body)
	}
	if subject != nil {
		f.add("subject = ?", null(*subject))
	}
	if len(f.clauses) == 0 {
		return false, nil
	}
	return true, s.exec("UPDATE entries SET "+strings.Join(f.clauses, ", ")+" WHERE id = ?", append(f.args, row.ID)...)
}

func (s *Store) startEditing(cfg config.Config, id int64, edit EntryEdit) (editing, error) {
	if edit.Notes == nil {
		edit.Notes = new([]string)
	}
	if edit.Dated == nil {
		edit.Dated = Dated{}
	}
	if edit.Now.IsZero() {
		edit.Now = clock.Now()
	}
	e := editing{cfg: cfg, edit: edit}
	var err error
	if e.row, err = s.Entry(id, false); err != nil {
		return e, err
	}
	if e.rows, err = s.EntryTodos(id); err != nil {
		return e, err
	}
	return e, e.checkBase()
}

// editEntry is EditEntry inside a transaction the caller has opened.
func (s *Store) editEntry(cfg config.Config, id int64, edit EntryEdit) (Edited, error) {
	e, err := s.startEditing(cfg, id, edit)
	if err != nil {
		return Edited{}, err
	}
	at, err := e.time()
	if err != nil {
		return Edited{}, err
	}
	if len(e.rows) > 0 && at.localDate != e.row.LocalDate {
		return Edited{}, errs.Inputf("Cannot change entry local date while it has todos (todo IDs encode the entry date)")
	}
	text := e.edit.Text
	var lines linesResult
	if e.edit.EditorBase != nil && text != nil && pytext.Strip(*text) != "" {
		date, err := cfg.ParseISODate(at.localDate)
		if err != nil {
			return Edited{}, err
		}
		if lines, err = s.applyTodoLines(e, *text, date); err != nil {
			return Edited{}, err
		}
		text = &lines.body
		// New todos are rendered and checked like the stored ones.
		if e.rows, err = s.EntryTodos(id); err != nil {
			return Edited{}, err
		}
	}
	return s.finishEdit(e, at, text, lines)
}

func (s *Store) finishEdit(e editing, at entryTime, text *string, lines linesResult) (Edited, error) {
	body, err := e.body(text)
	if err != nil {
		return Edited{}, err
	}
	subject, err := s.newSubject(e)
	if err != nil {
		return Edited{}, err
	}
	written, err := s.writeEntry(e.row, at, body, subject)
	if err != nil || (!written && !lines.changed) {
		return Edited{}, err
	}
	// Canonical todo text on the TODO lines, without the field tokens.
	if err := s.refreshSnapshot(e.row.ID); err != nil {
		return Edited{}, err
	}
	out := Edited{Changed: true}
	out.Closed, err = s.applyStatusLines(e.cfg, newClosings(text, e.row.Body), newBlockers(text, e.row.Body))
	if err != nil {
		return Edited{}, err
	}
	for _, id := range lines.saved {
		row, err := s.Todo(id, false)
		if err != nil {
			return Edited{}, err
		}
		out.Todos = append(out.Todos, row)
	}
	return out, nil
}

// newSubject is the subject to write, nil where the edit leaves it as it is.
func (s *Store) newSubject(e editing) (*string, error) {
	if e.edit.Subject == nil {
		return nil, nil
	}
	subject, err := s.subjectFor(*e.edit.Subject)
	if err != nil || subject == e.row.Subject {
		return nil, err
	}
	return &subject, nil
}

// EditEntry updates an entry's text, time or zone, and the todos its lines create,
// change or close.
func (s *Store) EditEntry(cfg config.Config, id int64, edit EntryEdit) (out Edited, err error) {
	err = s.write("entry edit #"+strconv.FormatInt(id, 10), func() error {
		out, err = s.editEntry(cfg, id, edit)
		return err
	})
	return out, err
}
