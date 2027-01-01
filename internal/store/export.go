package store

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/Hout/dayledger/internal/config"
)

func dateCell(cfg config.Config, date string) string {
	if date == "" {
		return "-"
	}
	return cfg.FmtISODate(date)
}

var (
	cellText   = strings.NewReplacer("|", `\|`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)
	cellReason = strings.NewReplacer("|", `\|`)
)

func todoTable(cfg config.Config, rows []Todo) []string {
	lines := []string{
		"Todos:",
		"",
		"| ID | Status | Due | Plan | Priority | Text |",
		"| --- | --- | --- | --- | --- | --- |",
	}
	for _, todo := range rows {
		status := todo.Status
		if todo.Blocked != "" {
			status += " (blocked: " + cellReason.Replace(todo.Blocked) + ")"
		}
		cells := []string{
			todo.ID, status, dateCell(cfg, todo.Due), dateCell(cfg, todo.Scheduled), todo.Priority,
			cellText.Replace(todo.Text),
		}
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
	}
	return append(lines, "")
}

// ExportMarkdown renders entries and todo metadata as a one-way Markdown backup.
func (s *Store) ExportMarkdown(cfg config.Config) (string, error) {
	entries, err := s.entries("WHERE e.deleted_at IS NULL ORDER BY e.local_date, e.created_at, e.id")
	if err != nil || len(entries) == 0 {
		return "", err
	}
	var out []string
	current := ""
	for _, entry := range entries {
		if entry.LocalDate != current {
			if current != "" {
				out = append(out, "")
			}
			current = entry.LocalDate
			out = append(out, "# "+current, "")
		}
		head := "## #" + strconv.FormatInt(entry.ID, 10) + " " + cfg.FmtDatetime(config.ParseUTC(entry.CreatedAt))
		if entry.Subject != "" {
			head += " - " + entry.Subject
		}
		out = append(out, head, "", entry.Body, "")
		rows, err := s.EntryTodos(entry.ID)
		if err != nil {
			return "", err
		}
		if len(rows) > 0 {
			out = append(out, todoTable(cfg, rows)...)
		}
	}
	return strings.TrimRightFunc(strings.Join(out, "\n"), unicode.IsSpace) + "\n", nil
}
