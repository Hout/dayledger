package store

import (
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

// DateChange is what to do with a due or planned date. The zero value leaves it.
type DateChange struct {
	// Exactly one of these is set for a change.
	None  bool
	Auto  bool
	Day   civil.Date
	Shift *todos.Shift
}

func (c DateChange) set() bool { return c.None || c.Auto || c.Day != 0 || c.Shift != nil }

// TodoEdit is a change to a todo; empty strings and nil leave a field.
type TodoEdit struct {
	Status   string
	Due      DateChange
	Plan     DateChange
	Priority string
	Text     *string
	Note     *string
	// Block is the reason to block with; Unblock clears it.
	Block   *string
	Unblock bool
	// BaseText refuses the edit if the text changed since it was read.
	BaseText *string
	Now      time.Time
	Today    civil.Date
	// Notes collects warnings about dates.
	Notes    *[]string
	planNote string
}

type event struct {
	action   string
	old, new any
	note     any
}

// change collects what one edit does to a row.
type change struct {
	columns []string
	values  []any
	events  []event
}

func (c *change) set(column, action, old, updated string, note any) {
	c.columns = append(c.columns, column+" = ?")
	c.values = append(c.values, null(updated))
	c.events = append(c.events, event{action, null(old), null(updated), note})
}

func textChange(text *string, row Todo) (string, bool, error) {
	if text == nil {
		return "", false, nil
	}
	stripped := pytext.Strip(*text)
	switch {
	case stripped == "":
		return "", false, errs.Inputf("Todo text cannot be empty")
	case len(pytext.SplitLines(stripped)) > 1:
		return "", false, errs.Inputf("Todo text must be a single line")
	}
	return stripped, stripped != row.Text, nil
}

// blocked changes the blocked reason; status is the one the todo will have, and
// leaving 'open' always unblocks.
func (c *change) blocked(row Todo, status string, block *string, unblock bool) error {
	old := row.Blocked
	if block == nil {
		if old != "" && (unblock || status != "open") {
			c.set("blocked", "unblocked", old, "", nil)
		}
		return nil
	}
	reason := pytext.Strip(*block)
	switch {
	case unblock:
		return errs.Inputf("Cannot block and unblock at once")
	case reason == "":
		return errs.Inputf("A blocked todo needs a reason")
	case len(pytext.SplitLines(reason)) > 1:
		return errs.Inputf("The blocked reason must be a single line")
	case status != "open":
		return errs.Invalid("Todo " + row.ID + " is not open")
	}
	if reason != old {
		c.set("blocked", "blocked", old, reason, nil)
	}
	return nil
}

func (c *change) fields(row Todo, edit TodoEdit) error {
	status := row.Status
	if edit.Status != "" && edit.Status != row.Status {
		status = edit.Status
		c.set("status", "status", row.Status, status, nil)
	}
	if err := c.blocked(row, status, edit.Block, edit.Unblock); err != nil {
		return err
	}
	if edit.Priority != "" && edit.Priority != row.Priority {
		c.set("priority", "priority", row.Priority, edit.Priority, nil)
	}
	text, changed, err := textChange(edit.Text, row)
	if changed {
		c.set("text", "text", row.Text, text, nil)
	}
	return err
}

// shiftStart is the date a shift of due or plan counts from.
func shiftStart(cfg config.Config, row Todo, key string) (civil.Date, error) {
	stored, missing := row.Due, "no due date"
	if key == "plan" {
		stored, missing = row.Scheduled, "no planned or due date"
		if stored == "" {
			stored = row.Due
		}
	}
	if stored == "" {
		return 0, errs.Invalid("Todo " + row.ID + " has " + missing + " to move; give a date instead")
	}
	return cfg.ParseISODate(stored)
}

// resolveShift turns a shift into a date, from the dates the todo has now.
func resolveShift(
	cfg config.Config, row Todo, key string, c DateChange, today civil.Date, notes *[]string,
) (DateChange, error) {
	if c.Shift == nil {
		return c, nil
	}
	start, err := shiftStart(cfg, row, key)
	if err != nil {
		return c, err
	}
	day, warned, err := c.Shift.Apply(key, start, today, cfg)
	*notes = append(*notes, warned...)
	return DateChange{Day: day}, err
}

// entryDate is the local date of the entry holding a todo.
func (s *Store) entryDate(cfg config.Config, row Todo) (civil.Date, error) {
	text, err := s.text("SELECT local_date FROM entries WHERE id = ?", row.EntryID)
	if err != nil {
		return 0, err
	}
	return cfg.ParseISODate(text)
}

func (s *Store) newDue(cfg config.Config, row Todo, c DateChange, today civil.Date) (string, any, error) {
	switch {
	case c.None:
		return "", nil, nil
	case c.Auto:
		entry, err := s.entryDate(cfg, row)
		if err != nil {
			return "", nil, err
		}
		day, err := todos.DefaultDue(max(entry, today), cfg)
		return day.String(), "auto", err
	}
	return c.Day.String(), nil, nil
}

func (s *Store) newPlan(cfg config.Config, row Todo, c DateChange, due string, today civil.Date) (string, error) {
	switch {
	case c.None:
		return "", nil
	case c.Auto:
		var deadline civil.Date
		if due != "" {
			var err error
			if deadline, err = cfg.ParseISODate(due); err != nil {
				return "", err
			}
		}
		entry, err := s.entryDate(cfg, row)
		if err != nil {
			return "", err
		}
		day, err := todos.DefaultPlan(max(entry, today), cfg, deadline)
		return day.String(), err
	}
	return c.Day.String(), nil
}

// dates adds the changes of due and planned date.
func (s *Store) dates(c *change, cfg config.Config, row Todo, due, plan DateChange, planNote string, today civil.Date) error {
	newDue, scheduled, changed := row.Due, row.Scheduled, false
	if due.set() {
		value, note, err := s.newDue(cfg, row, due, today)
		if err != nil {
			return err
		}
		if value != row.Due {
			newDue, changed = value, true
			c.set("due", "due", row.Due, value, note)
		}
	}
	if plan.set() {
		value, err := s.newPlan(cfg, row, plan, newDue, today)
		if err != nil {
			return err
		}
		if value != row.Scheduled {
			scheduled, changed = value, true
			note := null(planNote)
			if note == nil && plan.Auto {
				note = "auto"
			}
			c.set("scheduled", "scheduled", row.Scheduled, value, note)
		}
	}
	if !changed {
		return nil
	}
	return todos.CheckPlan(scheduled, newDue)
}

func (c *change) note(note *string) error {
	if note == nil {
		return nil
	}
	text := pytext.Strip(*note)
	if text == "" {
		return errs.Inputf("Note cannot be empty")
	}
	c.events = append(c.events, event{action: "note", note: text})
	return nil
}

// plan computes what an edit does, without writing.
func (s *Store) planEdit(cfg config.Config, row Todo, edit TodoEdit) (change, error) {
	var c change
	if err := c.fields(row, edit); err != nil {
		return c, err
	}
	today := edit.Today
	if today == 0 {
		today = civil.Of(edit.Now.In(cfg.Zone))
	}
	var warned []string
	due, err := resolveShift(cfg, row, "due", edit.Due, today, &warned)
	if err != nil {
		return c, err
	}
	plan, err := resolveShift(cfg, row, "plan", edit.Plan, today, &warned)
	if err != nil {
		return c, err
	}
	if edit.Notes != nil {
		*edit.Notes = append(*edit.Notes, named(row.ID, warned)...)
	}
	return c, s.dates(&c, cfg, row, due, plan, edit.planNote, today)
}

func (s *Store) writeTodo(row Todo, c change) error {
	if len(c.columns) == 0 {
		return nil
	}
	err := s.exec("UPDATE todos SET "+strings.Join(c.columns, ", ")+" WHERE id = ?", append(c.values, row.ID)...)
	if err != nil {
		return err
	}
	for i, column := range c.columns {
		if column != "text = ?" {
			continue
		}
		if err := s.exec("DELETE FROM todo_tags WHERE todo_id = ?", row.ID); err != nil {
			return err
		}
		text, _ := c.values[i].(string)
		if err := s.setTags("todo_tags", "todo_id", row.ID, parse.Tags(text)); err != nil {
			return err
		}
		return s.refreshSnapshot(row.EntryID)
	}
	return nil
}

// applyTodoEdit is EditTodo inside a transaction the caller has opened.
func (s *Store) applyTodoEdit(cfg config.Config, id string, edit TodoEdit) (bool, error) {
	row, err := s.Todo(id, false)
	if err != nil {
		return false, err
	}
	if edit.BaseText != nil && row.Text != *edit.BaseText {
		return false, errs.New(errs.Conflict, "%s", "Todo "+id+" changed since it was read")
	}
	if edit.Now.IsZero() {
		edit.Now = clock.Now()
	}
	c, err := s.planEdit(cfg, row, edit)
	if err != nil {
		return false, err
	}
	if err := s.writeTodo(row, c); err != nil {
		return false, err
	}
	if err := c.note(edit.Note); err != nil {
		return false, err
	}
	at := config.UTCISO(edit.Now)
	for _, e := range c.events {
		err := s.exec("INSERT INTO todo_events (todo_id, at, action, old_value, new_value, note) "+
			"VALUES (?, ?, ?, ?, ?, ?)", id, at, e.action, e.old, e.new, e.note)
		if err != nil {
			return false, err
		}
	}
	return len(c.events) > 0, nil
}

// closingKeyword is the line that records each closed status.
var closingKeyword = map[string]string{"done": "DONE", "cancelled": "CANCELLED"}

// EditTodo applies updates and appends history events. Completing or cancelling a
// todo also writes a DONE or CANCELLED entry, whose ID is returned. Closing lines
// typed in an entry do not come through here, as that entry records them.
func (s *Store) EditTodo(cfg config.Config, id string, edit TodoEdit) (changed bool, logged int64, err error) {
	if edit.Now.IsZero() {
		edit.Now = clock.Now()
	}
	err = s.write("todo edit "+id, func() error {
		keyword := closingKeyword[edit.Status]
		if keyword != "" {
			row, err := s.Todo(id, false)
			if err != nil {
				return err
			}
			if row.Status == edit.Status {
				keyword = ""
			}
		}
		if changed, err = s.applyTodoEdit(cfg, id, edit); err != nil {
			return err
		}
		if keyword != "" {
			logged, err = s.insertClosingEntry(cfg, keyword, id, edit.Note, edit.Now)
		}
		return err
	})
	return changed, logged, err
}

// insertClosingEntry writes the entry a typed closing line would make, with the note
// or else the todo text; the status is already set.
func (s *Store) insertClosingEntry(cfg config.Config, keyword, id string, note *string, now time.Time) (int64, error) {
	row, err := s.Todo(id, false)
	if err != nil {
		return 0, err
	}
	// Without a note the title tells which todo it was.
	text := oneLine(row.Text)
	if note != nil {
		if given := oneLine(*note); given != "" {
			text = given
		}
	}
	body := keyword + "[" + id + "]"
	if text != "" {
		body += ": " + text
	}
	entryID, err := s.insertBody(config.UTCISO(now), cfg.TZName, civil.Of(now.In(cfg.Zone)).String(), body, "")
	if err != nil {
		return 0, err
	}
	return entryID, s.setTags("entry_tags", "entry_id", entryID, parse.Tags(body))
}
