package cli

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/views"
)

func tagFilters(cmd *cobra.Command) {
	cmd.Flags().StringArray("tag", nil, "Has this tag (repeat to require several)")
	cmd.Flags().StringArray("not-tag", nil, "Lacks this tag (repeatable)")
	cmd.Flags().Bool("untagged", false, "Has no tags")
}

func match(cmd *cobra.Command, text *string) (store.Match, error) {
	return store.NewMatch(text, list(cmd, "tag"), list(cmd, "not-tag"), flagSet(cmd, "untagged"))
}

func jsonOnelineConflict(cmd *cobra.Command) error {
	if flagSet(cmd, "json") && isOneline(cmd) {
		return errs.Inputf("--json and --oneline cannot be used together")
	}
	return nil
}

// limitFlag adds --limit; rowLimit reads it.
func limitFlag(cmd *cobra.Command) { cmd.Flags().Var(&number{20}, "limit", "Max entries (0 = all)") }

// rowLimit is --limit, where 0 = all becomes the largest number.
func rowLimit(cmd *cobra.Command) (int64, error) {
	limit, _ := strconv.ParseInt(cmd.Flags().Lookup("limit").Value.String(), 10, 64)
	switch {
	case limit < 0:
		return 0, errs.Inputf("--limit must be >= 0")
	case limit == 0:
		return math.MaxInt64, nil
	}
	return limit, nil
}

// optionDay reads a date option; zero when it is empty.
func (j journal) optionDay(cmd *cobra.Command, name string) (civil.Date, error) {
	if text := option(cmd, name); text != "" {
		return j.cfg.ParseDate(text, j.today())
	}
	return 0, nil
}

// bounds are the UTC bounds of the --from and --to days.
func (j journal) bounds(cmd *cobra.Command) (after, before string, err error) {
	start, err := j.optionDay(cmd, "from")
	if err != nil {
		return "", "", err
	}
	end, err := j.optionDay(cmd, "to")
	if err != nil {
		return "", "", err
	}
	if start != 0 {
		after, _ = j.cfg.DayBounds(start)
	}
	if end != 0 {
		_, before = j.cfg.DayBounds(end)
	}
	return after, before, nil
}

// newest fetches up to --limit entries, and says when there are more.
func (j journal) newest(cmd *cobra.Command, fetch func(int64) ([]store.Entry, error)) ([]store.Entry, error) {
	limit, err := rowLimit(cmd)
	if err != nil {
		return nil, err
	}
	more := limit
	if limit < math.MaxInt64 {
		more++
	}
	rows, err := fetch(more)
	if int64(len(rows)) > limit {
		rows = rows[:limit]
		j.warn("showing the newest " + strconv.FormatInt(limit, 10) + "; --limit 0 shows all")
	}
	return rows, err
}

func (j journal) entryView(entry store.Entry) (views.Entry, error) {
	rows, err := j.store.EntryTodos(entry.ID)
	return views.NewEntry(entry, rows), err
}

func (j journal) printEntries(cmd *cobra.Command, entries []store.Entry) error {
	if flagSet(cmd, "json") {
		out := []views.Entry{}
		for _, entry := range entries {
			view, err := j.entryView(entry)
			if err != nil {
				return err
			}
			out = append(out, view)
		}
		return j.emitJSON(out)
	}
	for _, entry := range entries {
		head := "#" + strconv.FormatInt(entry.ID, 10) + " " + j.datetime(entry.CreatedAt)
		if entry.DeletedAt != "" {
			head += " (deleted " + j.datetime(entry.DeletedAt) + ")"
		}
		if isOneline(cmd) {
			first := ""
			if lines := pytext.SplitLines(entry.Body); len(lines) > 0 {
				first = lines[0]
			}
			j.echo(strings.TrimRightFunc(head+" "+first, unicode.IsSpace))
		} else {
			j.echo(head)
			j.echo(entry.Body)
			j.echo("")
		}
	}
	return nil
}

func (j journal) listEntries(cmd *cobra.Command, args []string) error {
	if err := jsonOnelineConflict(cmd); err != nil {
		return err
	}
	if _, err := rowLimit(cmd); err != nil {
		return err
	}
	on, err := j.optionDay(cmd, "date")
	if err != nil {
		return err
	}
	after, before, err := j.bounds(cmd)
	if err != nil {
		return err
	}
	var text *string
	if len(args) > 0 {
		text = &args[0]
	}
	filter, err := match(cmd, text)
	if err != nil {
		return err
	}
	entries, err := j.newest(cmd, func(limit int64) ([]store.Entry, error) {
		return j.store.ListEntries(store.EntryQuery{On: on, After: after, Before: before, Match: filter, Limit: limit})
	})
	if err != nil {
		return err
	}
	return j.printEntries(cmd, entries)
}

func (a *app) listCommand(name, help string) *cobra.Command {
	use, count, names := name, cobra.NoArgs, []string(nil)
	if name == "search" {
		use, count, names = name+" query", cobra.ExactArgs(1), []string{"query"}
	}
	cmd := a.journalCommand(use, help, count, names,
		func(j journal, cmd *cobra.Command, args []string) error { return j.listEntries(cmd, args) })
	cmd.Flags().String("date", "", "Entry local date (or YYYY-MM-DD)")
	cmd.Flags().String("from", "", "First local date (or YYYY-MM-DD)")
	cmd.Flags().String("to", "", "Last local date (or YYYY-MM-DD)")
	tagFilters(cmd)
	limitFlag(cmd)
	cmd.Flags().Bool("json", false, "Output JSON")
	oneline(cmd, "One line per entry")
	return cmd
}
