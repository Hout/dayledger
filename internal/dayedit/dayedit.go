// Package dayedit saves an edited day text: for `day` and for the browser page.
package dayedit

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/day"
	"github.com/Hout/dayledger/internal/difflib"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/store"
)

// UI is how a day editor talks to the user.
type UI struct {
	// Report shows what a save did.
	Report func(store.DayResult) error
	// Say prints a message.
	Say func(string)
	// Confirm asks a yes/no question; false when nobody can answer.
	Confirm func(string) bool
	// Deletions, when set, decides whether the entries whose section is gone may be
	// deleted, instead of Confirm.
	Deletions func(ids []int64) bool
	// Replace, when set, decides whether my text replaces the sections that were
	// changed here and elsewhere, instead of Confirm.
	Replace func([]day.Conflict) bool
}

// Editor saves the text of one day.
type Editor struct {
	Store *store.Store
	Cfg   config.Config
	Day   civil.Date
	UI    UI
	// added are the entries added from this editor; a save from before a reload
	// lacks their #ID.
	added map[int64]bool
	// dated is when each TODO line was first saved.
	dated store.Dated
	// Follows: opened on today, so the text follows into the days that pass while
	// it is open.
	Follows bool
}

func today(cfg config.Config) civil.Date { return civil.Of(clock.Now().In(cfg.Zone)) }

// New prepares to edit a day.
func New(s *store.Store, cfg config.Config, date civil.Date, ui UI) *Editor {
	return &Editor{
		Store: s, Cfg: cfg, Day: date, UI: ui,
		added: map[int64]bool{}, dated: store.Dated{}, Follows: date == today(cfg),
	}
}

func (e *Editor) lastDay(now time.Time) civil.Date {
	last := e.Day
	if e.Follows {
		last = max(last, civil.Of(now.In(e.Cfg.Zone)))
	}
	return last
}

// Using is this editor working through another connection and user interface. It
// shares what the editor remembers about its session, so that each request of a
// server can have its own connection. Calls must not overlap.
func (e *Editor) Using(s *store.Store, ui UI) *Editor {
	other := *e
	other.Store, other.UI = s, ui
	return &other
}

// Text is the day text as stored.
func (e *Editor) Text() (string, error) {
	return e.Store.DayText(e.Cfg, e.Day, e.lastDay(clock.Now()))
}

// save applies text once, asking about deletions and merging changes made
// elsewhere.
func (e *Editor) save(text, base string) (store.DayResult, error) {
	var confirmed map[int64]bool
	for {
		now := clock.Now().In(e.Cfg.Zone)
		result, err := e.Store.SaveDay(e.Cfg, store.DaySave{
			Day: e.Day, Last: e.lastDay(now), Text: text, Base: base, Now: now,
			Delete: confirmed, Adoptable: e.added, Dated: e.dated,
		})
		var deletions *errs.DeletionsNeeded
		switch {
		case errors.As(err, &deletions):
			if !e.mayDelete(deletions) {
				return result, errs.Invalid(deletions.Error() + "; deleting was not confirmed")
			}
			confirmed = map[int64]bool{}
			for _, id := range deletions.IDs {
				confirmed[id] = true
			}
		case errs.Is(err, errs.Conflict):
			current, failed := e.Text()
			if failed != nil || current == base {
				return result, errors.Join(failed, err)
			}
			if text, err = e.merge(base, text, current); err != nil {
				return result, err
			}
			base = current
		default:
			return result, err
		}
	}
}

// Apply saves text edited from base and returns the day text as now stored. A
// failure after the text was stored is an errs.Stored.
func (e *Editor) Apply(text, base string) (string, error) {
	typed := parse.Ignored(text, base)
	result, err := e.save(text, base)
	if err != nil {
		return "", err
	}
	for _, id := range result.Added {
		e.added[id] = true
	}
	reported := e.UI.Report(result)
	for _, line := range typed {
		e.UI.Say(parse.IgnoredWarning(line))
	}
	for _, note := range result.Notes {
		e.UI.Say("warning: " + note)
	}
	current, err := e.Text()
	if err = errors.Join(reported, err); err != nil {
		return "", &errs.Stored{Cause: err}
	}
	return current, nil
}

// Noted gives the sections of text that are stored already the IDs they got, and
// adds them to from, the version text was edited from.
func (e *Editor) Noted(text, from string) (newText, newFrom string, err error) {
	current, err := e.Text()
	if err != nil {
		return "", "", err
	}
	date := e.Day
	var parsed [3][]day.Section
	for i, item := range []string{text, from, current} {
		if parsed[i], err = day.Parse(item, date); err != nil {
			return "", "", err
		}
	}
	known := map[int64]bool{}
	for _, section := range slices.Concat(parsed[0], parsed[1]) {
		known[section.EntryID] = true
	}
	gone := slices.DeleteFunc(parsed[2], func(s day.Section) bool { return known[s.EntryID] })
	named, typed := store.StoredSections(parsed[0], gone)
	if len(typed) == 0 {
		return text, from, nil
	}
	return day.Render(named, date), day.Render(append(parsed[1], typed...), date), nil
}

func (e *Editor) merge(base, mine, current string) (string, error) {
	merged, err := day.Merge(base, mine, current, e.Day, false)
	if !errs.Is(err, errs.Conflict) {
		return merged, err
	}
	conflicts, failed := day.Conflicts(base, mine, current, e.Day)
	if failed != nil {
		return "", failed
	}
	if !e.mayReplace(conflicts, err) {
		return "", err
	}
	merged, err = day.Merge(base, mine, current, e.Day, true)
	if err != nil {
		return "", err
	}
	return day.AsNew(merged, base, current, e.Day)
}

func (e *Editor) mayDelete(deletions *errs.DeletionsNeeded) bool {
	if e.UI.Deletions != nil {
		return e.UI.Deletions(deletions.IDs)
	}
	return e.UI.Confirm(deletions.Error() + ". Delete?")
}

func (e *Editor) mayReplace(conflicts []day.Conflict, clash error) bool {
	if e.UI.Replace != nil {
		return e.UI.Replace(conflicts)
	}
	for _, conflict := range conflicts {
		e.UI.Say(diff(conflict))
	}
	return e.UI.Confirm(clash.Error() + ". Replace it with your text?")
}

func diff(conflict day.Conflict) string {
	return strings.Join(difflib.Unified(
		pytext.SplitLines(conflict.Theirs), pytext.SplitLines(conflict.Mine), "stored now", "your text"), "\n")
}
