package store

import (
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
)

// TagCount is a tag and the number of entries that mention it.
type TagCount struct {
	Tag   string
	Count int
}

// AllTags counts distinct entries that mention a tag, in prose or any todo.
func (s *Store) AllTags() ([]TagCount, error) {
	return query(s, func(scan func(...any) error) (TagCount, error) {
		var t TagCount
		err := scan(&t.Tag, &t.Count)
		return t, err
	}, `SELECT tag, COUNT(*) AS count FROM (
		SELECT et.tag, et.entry_id FROM entry_tags et JOIN entries e ON e.id = et.entry_id
			WHERE e.deleted_at IS NULL
		UNION
		SELECT tt.tag, t.entry_id FROM todo_tags tt JOIN todos t ON t.id = tt.todo_id
			JOIN entries e ON e.id = t.entry_id WHERE e.deleted_at IS NULL
	) GROUP BY tag ORDER BY count DESC, tag`)
}

// TagRename is what renaming a tag changes. Merges: the new tag already existed.
type TagRename struct {
	Entries        int  `json:"entries"`
	Todos          int  `json:"todos"`
	DeletedEntries int  `json:"deleted_entries"`
	Merges         bool `json:"merges"`
}

// renamedText renames a tag in text; it refuses to gain or lose any other tag.
func renamedText(text, old, updated, where string) (string, error) {
	renamed := parse.RenameTag(text, old, updated)
	expected := map[string]bool{}
	for _, tag := range parse.Tags(text) {
		if tag == old {
			tag = updated
		}
		expected[tag] = true
	}
	found := map[string]bool{}
	for _, tag := range parse.Tags(renamed) {
		found[tag] = true
	}
	if !maps.Equal(found, expected) {
		return "", errs.Invalid("Renaming #" + old + " would change other tags in " + where + "; edit it first")
	}
	return renamed, nil
}

func (s *Store) tagExists(tag string) (bool, error) {
	return s.exists("SELECT 1 FROM entry_tags WHERE tag = ? UNION ALL SELECT 1 FROM todo_tags WHERE tag = ? LIMIT 1", tag, tag)
}

func (s *Store) writeTodoRename(row Todo, text, at string) error {
	if err := s.exec("UPDATE todos SET text = ? WHERE id = ?", text, row.ID); err != nil {
		return err
	}
	if err := s.exec("DELETE FROM todo_tags WHERE todo_id = ?", row.ID); err != nil {
		return err
	}
	if err := s.setTags("todo_tags", "todo_id", row.ID, parse.Tags(text)); err != nil {
		return err
	}
	return s.exec("INSERT INTO todo_events (todo_id, at, action, old_value, new_value) VALUES (?, ?, 'text', ?, ?)",
		row.ID, at, row.Text, text)
}

type rewrite struct {
	todo Todo
	text string
}

// rename holds every change of a tag rename, all checked before anything is
// written, so that a dry run finds refusals.
type rename struct {
	todos, reasons []rewrite
	entries        []Entry
	bodies         []string
}

func (r *rename) planTodos(s *Store, old, updated string) error {
	rows, err := s.todos("JOIN todo_tags tt ON tt.todo_id = t.id WHERE tt.tag = ? ORDER BY t.id", old)
	if err != nil {
		return err
	}
	for _, row := range rows {
		text, err := renamedText(row.Text, old, updated, "todo "+row.ID)
		if err != nil {
			return err
		}
		r.todos = append(r.todos, rewrite{row, text})
	}
	// Blocked reasons are not in the tag tables.
	blocked, err := s.todos("WHERE t.blocked IS NOT NULL ORDER BY t.id")
	if err != nil {
		return err
	}
	for _, row := range blocked {
		if slices.Contains(parse.Tags(row.Blocked), old) {
			text, err := renamedText(row.Blocked, old, updated, "todo "+row.ID)
			if err != nil {
				return err
			}
			r.reasons = append(r.reasons, rewrite{row, text})
		}
	}
	return nil
}

func (r *rename) planEntries(s *Store, old, updated string) error {
	ids, err := values[int64](s, "SELECT entry_id FROM entry_tags WHERE tag = ?", old)
	if err != nil {
		return err
	}
	for _, item := range r.todos {
		ids = append(ids, item.todo.EntryID)
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		entry, err := s.Entry(id, true)
		if err != nil {
			return err
		}
		body, err := renamedText(entry.Body, old, updated, "entry #"+strconv.FormatInt(entry.ID, 10))
		if err != nil {
			return err
		}
		r.entries = append(r.entries, entry)
		r.bodies = append(r.bodies, body)
	}
	return nil
}

func (r *rename) result(merges bool) TagRename {
	touched := map[string]bool{}
	for _, item := range slices.Concat(r.todos, r.reasons) {
		touched[item.todo.ID] = true
	}
	deleted := 0
	for _, entry := range r.entries {
		if entry.DeletedAt != "" {
			deleted++
		}
	}
	return TagRename{len(r.entries), len(touched), deleted, merges}
}

func (s *Store) writeRename(r rename, at string) error {
	for _, item := range r.todos {
		if err := s.writeTodoRename(item.todo, item.text, at); err != nil {
			return err
		}
	}
	for _, item := range r.reasons {
		if err := s.exec("UPDATE todos SET blocked = ? WHERE id = ?", item.text, item.todo.ID); err != nil {
			return err
		}
		err := s.exec("INSERT INTO todo_events (todo_id, at, action, old_value, new_value) "+
			"VALUES (?, ?, 'blocked', ?, ?)", item.todo.ID, at, item.todo.Blocked, item.text)
		if err != nil {
			return err
		}
	}
	for i, entry := range r.entries {
		if err := s.exec("UPDATE entries SET body = ? WHERE id = ?", r.bodies[i], entry.ID); err != nil {
			return err
		}
		if err := s.refreshSnapshot(entry.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) checkRename(old, updated string, merge bool) (merges bool, err error) {
	found, err := s.tagExists(old)
	if err != nil {
		return false, err
	}
	if !found {
		return false, errs.NotFoundf("%s", "No tag #"+old)
	}
	merges, err = s.tagExists(updated)
	if err == nil && merges && !merge {
		err = errs.Invalid("Tag #" + updated + " already exists; use --merge to combine them")
	}
	return merges, err
}

// RenameTags renames a tag everywhere, soft-deleted entries included, in one
// transaction. old and updated are normalized names.
func (s *Store) RenameTags(old, updated string, merge, dryRun bool) (result TagRename, err error) {
	if old == updated {
		return result, errs.Inputf("The old and new tag are the same")
	}
	err = s.write("tag rename #"+old+" #"+updated, func() error {
		merges, err := s.checkRename(old, updated, merge)
		if err != nil {
			return err
		}
		var r rename
		if err := r.planTodos(s, old, updated); err != nil {
			return err
		}
		if err := r.planEntries(s, old, updated); err != nil {
			return err
		}
		result = r.result(merges)
		if dryRun {
			return nil
		}
		return s.writeRename(r, config.UTCISO(clock.Now()))
	})
	return result, err
}

// RenameTagsWithBackup backs up first, since a merge cannot be undone by renaming
// back.
func (s *Store) RenameTagsWithBackup(
	cfg config.Config, old, updated string, merge bool, now time.Time,
) (TagRename, string, error) {
	// The dry run rejects bad requests before a backup is written.
	if _, err := s.RenameTags(old, updated, merge, true); err != nil {
		return TagRename{}, "", err
	}
	backup, err := s.Backup(unusedPath(DefaultBackupPath(cfg, now)), false)
	if err != nil {
		return TagRename{}, "", err
	}
	result, err := s.RenameTags(old, updated, merge, false)
	return result, backup, err
}
