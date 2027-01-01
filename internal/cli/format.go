package cli

import (
	"strconv"
	"strings"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
)

func (j journal) today() civil.Date { return civil.Of(clock.Now().In(j.cfg.Zone)) }

func (j journal) datetime(stored string) string { return j.cfg.FmtDatetime(config.ParseUTC(stored)) }

func (j journal) dateOr(stored string) string {
	if stored == "" {
		return "-"
	}
	return j.cfg.FmtISODate(stored)
}

func hashTags(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return "#" + strings.Join(tags, " #")
}

// formatBlocked is a todo from the blocked list, with the age of its block.
func (j journal) formatBlocked(row store.Todo) string {
	since := civil.Of(config.ParseUTC(row.BlockedSince).In(j.cfg.Zone))
	days := max(int(j.today()-since), 0)
	return "[" + row.ID + "] " + row.Text + "  blocked " + strconv.Itoa(days) + "d: " + row.Blocked
}

func (j journal) formatTodo(row store.Todo) string {
	line := "[" + row.ID + "] " + row.Text + "  due " + j.dateOr(row.Due)
	if row.Scheduled != "" {
		line += "  plan " + j.cfg.FmtISODate(row.Scheduled)
	}
	line += "  " + row.Priority + "  " + row.Status
	if tags := hashTags(parse.Tags(row.Text)); tags != "" {
		line += "  " + tags
	}
	if row.Blocked != "" {
		line += "  blocked: " + row.Blocked
	}
	return line
}

func (j journal) echoTodos(groups ...[]store.Todo) {
	for _, rows := range groups {
		for _, row := range rows {
			j.echo("  " + j.formatTodo(row))
		}
	}
}

// reread reads todos again: the save may have changed them.
func (j journal) reread(rows []store.Todo, includeDeleted bool) ([]store.Todo, error) {
	out := make([]store.Todo, 0, len(rows))
	for _, row := range rows {
		current, err := j.store.Todo(row.ID, includeDeleted)
		if err != nil {
			return nil, err
		}
		out = append(out, current)
	}
	return out, nil
}

// warnOverload warns about full workdays that one of these todos is now on.
func (j journal) warnOverload(rows []store.Todo) error {
	today := j.today()
	days := map[civil.Date]bool{}
	for _, row := range rows {
		planned := row.Scheduled
		if planned == "" {
			planned = row.Due
		}
		if day, ok := civil.Parse(planned); ok && row.Status == "open" {
			days[max(day, today)] = true
		}
	}
	over, err := j.store.OverloadedDays(j.cfg, today)
	for _, item := range over {
		if days[item.Day] {
			j.warn("warning: " + j.cfg.FmtDate(item.Day) + " has " + strconv.Itoa(item.Count) +
				" open todos (max " + strconv.Itoa(j.cfg.MaxPerWorkday) + "); run 'dayledger plan'")
		}
	}
	return err
}

func (a *app) warnDates(notes []string) {
	for _, note := range notes {
		a.warn("warning: " + note)
	}
}

func (a *app) warnIgnored(text, before string) {
	for _, line := range parse.Ignored(text, before) {
		a.warn(parse.IgnoredWarning(line))
	}
}
