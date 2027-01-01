package store

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/day"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
)

// daySections are the entries from first to last as sections, oldest first and
// grouped by subject within a day, with times in each entry's zone.
func (s *Store) daySections(cfg config.Config, first, last civil.Date) ([]day.Section, error) {
	rows, err := s.entries("WHERE e.local_date BETWEEN ? AND ? AND e.deleted_at IS NULL "+
		"ORDER BY e.local_date, e.created_at, e.id", first.String(), last.String())
	if err != nil {
		return nil, err
	}
	var sections []day.Section
	for _, row := range rows {
		zoned, err := cfg.WithZone(row.TZ)
		if err != nil {
			return nil, err
		}
		todoRows, err := s.EntryTodos(row.ID)
		if err != nil {
			return nil, err
		}
		body, err := EditorBody(cfg, row.Body, todoRows)
		if err != nil {
			return nil, err
		}
		on, err := cfg.ParseISODate(row.LocalDate)
		if err != nil {
			return nil, err
		}
		sections = append(sections, day.Section{
			Time:    config.ParseUTC(row.CreatedAt).In(zoned.Zone).Format("15:04"),
			EntryID: row.ID,
			Subject: row.Subject,
			Body:    day.TrimBlankLines(body),
			Day:     on,
		})
	}
	return day.Group(sections), nil
}

// DayText is the editable text of a day, up to last (zero for that day only);
// SaveDay takes it back as base.
func (s *Store) DayText(cfg config.Config, date, last civil.Date) (text string, err error) {
	err = s.Snapshot(func() error {
		sections, err := s.daySections(cfg, date, max(date, last))
		text = day.Render(sections, date)
		return err
	})
	return text, err
}

// DayResult says what saving a day text touched.
type DayResult struct {
	Added, Updated, Deleted []int64
	Todos, Closed           []Todo
	Notes                   []string
}

// DaySave is an edited day text to apply.
type DaySave struct {
	// Day is the first day the text holds, Last the last one (zero for Day).
	Day, Last civil.Date
	Text      string
	// Base is the DayText the edit started from.
	Base string
	Now  time.Time
	// Delete names the entries that may be soft-deleted.
	Delete map[int64]bool
	// Adoptable are entries a section without #ID may stand for.
	Adoptable map[int64]bool
	// Dated keeps the day each TODO line was first saved, so text sent again after
	// midnight keeps its dates; a successful save adds to it.
	Dated Dated
}

// inSection says which section an input error is in.
func inSection(section day.Section, err error) error {
	var expected *errs.Error
	var deletions *errs.DeletionsNeeded
	input := errors.As(err, &deletions) ||
		(errors.As(err, &expected) && (expected.Kind == errs.Input || expected.Kind == errs.Conflict))
	if !input {
		return err
	}
	where := "Entry #" + strconv.FormatInt(section.EntryID, 10)
	if !section.HasID() {
		where = "Section at line " + strconv.Itoa(section.Line)
	}
	return errs.Wrap(err, errs.Input, "%s", where+": "+err.Error())
}

// saving is one day text being applied.
type saving struct {
	cfg    config.Config
	d      DaySave
	stored map[int64]day.Section
	dated  Dated
	result DayResult
}

func padTime(text string) string {
	if len(text) < 5 {
		return strings.Repeat("0", 5-len(text)) + text
	}
	return text
}

func (s *Store) addSection(save *saving, section day.Section) (Added, error) {
	cfg, d := save.cfg, save.d
	// Text without a header means now, whichever date heading it is under.
	today := civil.Of(d.Now.In(cfg.Zone))
	when := d.Now
	switch {
	case section.Time != "":
		var err error
		if when, err = cfg.ParseDatetime(section.Day.String()+"T"+padTime(section.Time), 0); err != nil {
			return Added{}, err
		}
	case d.Day > today || today > d.Last:
		return Added{}, errs.Inputf("Put a '## HH:MM' header above text for a day other than today")
	}
	parsed := parse.Text(section.Body)
	parsed.Subject = section.Subject
	for _, todo := range parsed.Todos {
		if todo.ID != "" {
			return Added{}, errs.Invalid("Todo " + todo.ID + " is not in this entry; write 'TODO:' for a new one")
		}
	}
	return s.insertEntry(parsed, adding{cfg, when, today, save.dated, &save.result.Notes})
}

func (s *Store) editSection(save *saving, section day.Section) (Edited, error) {
	stored := save.stored[section.EntryID]
	at := padTime(section.Time)
	edit := EntryEdit{Now: save.d.Now, Dated: save.dated, Notes: &save.result.Notes}
	if section.Body != stored.Body {
		edit.Text = &section.Body
	}
	if at != stored.Time {
		moment := section.Day.String() + "T" + at
		edit.At = &moment
	}
	if section.Subject != stored.Subject {
		edit.Subject = &section.Subject
	}
	if edit.Text == nil && edit.At == nil && edit.Subject == nil {
		return Edited{}, nil
	}
	row, err := s.Entry(section.EntryID, false)
	if err != nil {
		return Edited{}, err
	}
	rows, err := s.EntryTodos(section.EntryID)
	if err != nil {
		return Edited{}, err
	}
	base, err := EditorBody(save.cfg, row.Body, rows)
	if err != nil {
		return Edited{}, err
	}
	edit.EditorBase = &base
	return s.editEntry(save.cfg, section.EntryID, edit)
}

// bare is a section body without todo IDs and field tokens, to recognise stale text.
// Text with a repeated token stays whole.
func bare(body string) string {
	lines := pytext.SplitLines(body)
	for i, line := range lines {
		if found, ok := parse.MatchTodo(line); ok {
			text := pytext.Strip(found.Text)
			if fields, err := parse.SplitFields(text); err == nil {
				text = fields.Text
			}
			lines[i] = "TODO: " + text
		}
	}
	return strings.Join(lines, "\n")
}

// alike reports whether a section without ID may be the old one.
func alike(section, old day.Section) bool {
	// Text without a header may have been stored on a later day than its heading.
	if section.Time != "" && section.Day != old.Day {
		return false
	}
	if section.Time != "" && padTime(section.Time) == old.Time {
		return true
	}
	return section.Body != "" && strings.HasPrefix(bare(section.Body), bare(old.Body))
}

// only is the one of the gone sections that section can be, and it alone.
func only(section day.Section, gone, unnamed []day.Section) (day.Section, bool) {
	var matches []day.Section
	for _, old := range gone {
		if alike(section, old) {
			matches = append(matches, old)
		}
	}
	if len(matches) != 1 {
		return section, false
	}
	count := 0
	for _, other := range unnamed {
		if alike(other, matches[0]) {
			count++
		}
	}
	return matches[0], count == 1
}

// unclaimed are the sections without ID, and the adoptable entries no section names.
func unclaimed(sections, stored []day.Section, adoptable map[int64]bool) (unnamed, gone []day.Section) {
	named := map[int64]bool{}
	for _, s := range sections {
		if s.HasID() {
			named[s.EntryID] = true
		} else {
			unnamed = append(unnamed, s)
		}
	}
	for _, s := range stored {
		if s.HasID() && adoptable[s.EntryID] && !named[s.EntryID] {
			gone = append(gone, s)
		}
	}
	return unnamed, gone
}

// AdoptIDs gives a section that lost its #ID that of the one entry it can only be:
// an editor that saves before reloading the file sends new entries again without
// IDs. stored are the sections as saved, adoptable the entries that may be taken.
func AdoptIDs(sections, stored []day.Section, adoptable map[int64]bool) []day.Section {
	unnamed, gone := unclaimed(sections, stored, adoptable)
	result := slices.Clone(sections)
	for i, section := range sections {
		if section.HasID() {
			continue
		}
		if old, found := only(section, gone, unnamed); found {
			result[i].EntryID, result[i].Day = old.EntryID, old.Day
			if result[i].Time == "" {
				result[i].Time = old.Time
			}
		}
	}
	return result
}

// typedAs is the start of a section's text that was stored as old, if it was: all
// of old's text, and its time if the section has one.
func typedAs(section, old day.Section) (typed string, ok bool) {
	if section.Time != "" && (section.Day != old.Day || padTime(section.Time) != old.Time) {
		return "", false
	}
	mine, stored := pytext.SplitLines(bare(section.Body)), pytext.SplitLines(bare(old.Body))
	if len(stored) == 0 || len(mine) < len(stored) || !slices.Equal(mine[:len(stored)], stored) {
		return "", false
	}
	return strings.Join(pytext.SplitLines(section.Body)[:len(stored)], "\n"), true
}

// StoredSections finds the sections without #ID that were stored before by a save
// whose outcome was not noted. It returns the sections with the IDs filled in, and
// the text of each of them as it was then. gone are the entries they can be. Only
// text that holds all of the entry's text matches, so nothing stored is replaced.
func StoredSections(sections, gone []day.Section) (named, typed []day.Section) {
	named = slices.Clone(sections)
	taken := map[int64]bool{}
	// Exact matches first, so longer text does not take the entry of its equal.
	for _, whole := range []bool{true, false} {
		for i, section := range named {
			if section.HasID() {
				continue
			}
			for _, old := range gone {
				body, ok := typedAs(section, old)
				if !ok || taken[old.EntryID] || (whole && body != section.Body) {
					continue
				}
				taken[old.EntryID] = true
				section.EntryID, section.Day = old.EntryID, old.Day
				if section.Time == "" {
					section.Time = old.Time
				}
				named[i] = section
				section.Body = body
				typed = append(typed, section)
				break
			}
		}
	}
	return named, typed
}

// checkPlace refuses a date the file does not hold, and an entry moved to another
// date.
func (save *saving) checkPlace(section day.Section) error {
	cfg := save.cfg
	line := "Line " + strconv.Itoa(section.Line) + ": "
	if section.Day < save.d.Day || section.Day > save.d.Last {
		return errs.Invalid(line + cfg.FmtDate(section.Day) + " is not in this file; open that day with 'dayledger day'")
	}
	if !section.HasID() {
		return nil
	}
	id := "#" + strconv.FormatInt(section.EntryID, 10)
	old, ok := save.stored[section.EntryID]
	if !ok {
		return errs.Invalid(line + "this day has no entry " + id)
	}
	if old.Day != section.Day {
		return errs.Invalid("Entry " + id + " is on " + cfg.FmtDate(old.Day) +
			" and cannot move to another date here; use 'dayledger entry edit --at'")
	}
	return nil
}

func (s *Store) saveSection(save *saving, section day.Section) error {
	if !section.HasID() {
		added, err := s.addSection(save, section)
		if err != nil {
			return err
		}
		save.result.Added = append(save.result.Added, added.EntryID)
		save.result.Todos = append(save.result.Todos, added.Todos...)
		save.result.Closed = append(save.result.Closed, added.Closed...)
		return nil
	}
	edited, err := s.editSection(save, section)
	if err != nil {
		return err
	}
	if edited.Changed {
		save.result.Updated = append(save.result.Updated, section.EntryID)
	}
	save.result.Todos = append(save.result.Todos, edited.Todos...)
	save.result.Closed = append(save.result.Closed, edited.Closed...)
	return nil
}

// prepare checks the text against what is stored; it returns the sections to save.
func (s *Store) prepare(save *saving, sections []day.Section) ([]day.Section, error) {
	cfg, d := save.cfg, save.d
	rows, err := s.daySections(cfg, d.Day, d.Last)
	if err != nil {
		return nil, err
	}
	if day.Render(rows, d.Day) != d.Base {
		return nil, errs.New(errs.Conflict, "%s", "The entries of "+cfg.FmtDate(d.Day)+" changed elsewhere")
	}
	for _, row := range rows {
		save.stored[row.EntryID] = row
	}
	sections = AdoptIDs(sections, rows, d.Adoptable)
	kept := map[int64]bool{}
	for _, section := range sections {
		if err := save.checkPlace(section); err != nil {
			return nil, err
		}
		if section.Body != "" {
			kept[section.EntryID] = true
		}
	}
	return sections, save.removed(rows, kept)
}

// removed records the entries whose section is gone or emptied, and requires that
// all of them were confirmed.
func (save *saving) removed(rows []day.Section, kept map[int64]bool) error {
	unconfirmed := false
	for _, row := range rows {
		if !kept[row.EntryID] {
			save.result.Deleted = append(save.result.Deleted, row.EntryID)
			unconfirmed = unconfirmed || !save.d.Delete[row.EntryID]
		}
	}
	if unconfirmed {
		return &errs.DeletionsNeeded{IDs: save.result.Deleted}
	}
	return nil
}

func (s *Store) applyDay(save *saving, sections []day.Section) error {
	sections, err := s.prepare(save, sections)
	if err != nil {
		return err
	}
	for _, section := range sections {
		if section.Body == "" {
			continue
		}
		if err := s.saveSection(save, section); err != nil {
			return inSection(section, err)
		}
	}
	for _, id := range save.result.Deleted {
		if _, err := s.deleteEntry(id); err != nil {
			return err
		}
	}
	return nil
}

// SaveDay applies an edited day text in one transaction. Entries whose section is
// gone or emptied are soft-deleted, but only those named in Delete.
func (s *Store) SaveDay(cfg config.Config, d DaySave) (DayResult, error) {
	sections, err := day.Parse(d.Text, d.Day)
	if err != nil {
		return DayResult{}, err
	}
	d.Last = max(d.Last, d.Day)
	save := &saving{cfg: cfg, d: d, stored: map[int64]day.Section{}, dated: Dated{}}
	for key, value := range d.Dated {
		save.dated[key] = value
	}
	if err := s.write("day "+d.Day.String(), func() error { return s.applyDay(save, sections) }); err != nil {
		return DayResult{}, err
	}
	if d.Dated != nil {
		for key, value := range save.dated {
			d.Dated[key] = value
		}
	}
	return save.result, nil
}
