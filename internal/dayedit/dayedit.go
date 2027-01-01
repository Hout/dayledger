// Package dayedit saves an edited day text, and keeps a live file in step with the
// database.
package dayedit

import (
	"errors"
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
	// until is a later day the text reaches, taken from a leftover file.
	until civil.Date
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
	last := max(e.Day, e.until)
	if e.Follows {
		last = max(last, civil.Of(now.In(e.Cfg.Zone)))
	}
	return last
}

// reach holds the later days named in a leftover file, up to today.
func (e *Editor) reach(texts []string) {
	now := today(e.Cfg)
	e.until = 0
	for _, text := range texts {
		if named := day.Latest(text); named != 0 && named <= now {
			e.until = max(e.until, named)
		}
	}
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
			if !e.UI.Confirm(deletions.Error() + ". Delete?") {
				return result, errs.Inputf("%s", deletions.Error()+"; deleting was not confirmed")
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

// Apply saves text edited from base and returns the day text as now stored.
func (e *Editor) Apply(text, base string) (string, error) {
	typed := parse.Ignored(text, base)
	result, err := e.save(text, base)
	if err != nil {
		return "", err
	}
	for _, id := range result.Added {
		e.added[id] = true
	}
	if err := e.UI.Report(result); err != nil {
		return "", err
	}
	for _, line := range typed {
		e.UI.Say(parse.IgnoredWarning(line))
	}
	for _, note := range result.Notes {
		e.UI.Say("warning: " + note)
	}
	return e.Text()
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
	for _, conflict := range conflicts {
		e.UI.Say(diff(conflict))
	}
	if !e.UI.Confirm(err.Error() + ". Replace it with your text?") {
		return "", err
	}
	return day.Merge(base, mine, current, e.Day, true)
}

func diff(conflict day.Conflict) string {
	return strings.Join(difflib.Unified(
		pytext.SplitLines(conflict.Theirs), pytext.SplitLines(conflict.Mine), "stored now", "your text"), "\n")
}
