package store

import (
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
)

// blockerLine is a new BLOCKED or UNBLOCKED line, with the line it rewords, if any.
type blockerLine struct {
	line parse.Blocker
	old  *parse.Blocker
}

// rewordsStaleReason: rewording a line acts only while its old reason is current.
func (s *Store) rewordsStaleReason(line parse.Blocker, old parse.Blocker) (bool, error) {
	if !line.Blocked {
		return true, nil
	}
	found, err := values[string](s, "SELECT coalesce(t.blocked, '') FROM todos t JOIN entries e "+
		"ON e.id = t.entry_id WHERE t.id = ? AND e.deleted_at IS NULL", line.ID)
	return len(found) == 0 || found[0] != old.Note, err
}

func (s *Store) applyClosings(cfg config.Config, closings []parse.Closing, seen map[string]bool) ([]string, error) {
	var acted []string
	for _, item := range closings {
		if seen[item.ID] {
			return nil, errs.Invalid("Todo " + item.ID + " is closed twice in one entry")
		}
		seen[item.ID] = true
		edit := TodoEdit{Status: item.Status, Note: optional(item.Note)}
		if _, err := s.applyTodoEdit(cfg, item.ID, edit); err != nil {
			return nil, err
		}
		acted = append(acted, item.ID)
	}
	return acted, nil
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// applyBlocker applies one line; acted is false when it is left alone.
func (s *Store) applyBlocker(cfg config.Config, item blockerLine, seen map[string]bool) (acted bool, err error) {
	line := item.line
	if line.Blocked && line.Note == "" {
		return false, errs.Invalid("BLOCKED[" + line.ID + "] needs a reason: BLOCKED[" + line.ID + "]: why")
	}
	if item.old != nil {
		stale, err := s.rewordsStaleReason(line, *item.old)
		if err != nil || stale {
			return false, err
		}
	}
	if seen[line.ID] {
		return false, errs.Invalid("Todo " + line.ID + " has two status lines in one entry")
	}
	seen[line.ID] = true
	edit := TodoEdit{Unblock: true, Note: optional(line.Note)}
	if line.Blocked {
		edit = TodoEdit{Block: &line.Note}
	}
	_, err = s.applyTodoEdit(cfg, line.ID, edit)
	return err == nil, err
}

// applyStatusLines applies closing and blocker lines in the caller's transaction
// and returns the todos they name.
func (s *Store) applyStatusLines(cfg config.Config, closings []parse.Closing, blockers []blockerLine) ([]Todo, error) {
	seen := map[string]bool{}
	acted, err := s.applyClosings(cfg, closings, seen)
	if err != nil {
		return nil, err
	}
	for _, item := range blockers {
		applied, err := s.applyBlocker(cfg, item, seen)
		if err != nil {
			return nil, err
		}
		if applied {
			acted = append(acted, item.line.ID)
		}
	}
	var rows []Todo
	for _, id := range acted {
		row, err := s.Todo(id, false)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}
