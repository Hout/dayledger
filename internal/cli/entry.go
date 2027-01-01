package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/store"
)

func (j journal) showEntry(cmd *cobra.Command, id int64) error {
	row, err := j.store.Entry(id, false)
	if err != nil {
		return err
	}
	rows, err := j.store.EntryTodos(id)
	if err != nil {
		return err
	}
	if flagSet(cmd, "json") {
		view, err := j.entryView(row)
		if err != nil {
			return err
		}
		return j.emitJSON(view)
	}
	j.echo("id:         #" + strconv.FormatInt(row.ID, 10))
	j.echo("created:    " + j.datetime(row.CreatedAt))
	j.echo("tz:         " + row.TZ)
	if row.Subject != "" {
		j.echo("subject:    " + row.Subject)
	}
	j.echo("local_date: " + j.cfg.FmtISODate(row.LocalDate))
	tags := hashTags(parse.Tags(row.Body))
	if tags == "" {
		tags = "-"
	}
	j.echo("tags:       " + tags)
	if len(rows) > 0 {
		j.echo("todos:")
		j.echoTodos(rows)
	}
	j.echo("body:")
	j.echo(strings.TrimRight(row.Body, "\n"))
	return nil
}

// newText is the text an entry gets: from an editor, with the text that started
// from, or else without a draft and base. A nil text leaves it as it is.
type newText struct {
	text, base *string
	typed      *draft
}

func (j journal) editorText(id int64) (newText, error) {
	row, err := j.store.Entry(id, false)
	if err != nil {
		return newText{}, err
	}
	rows, err := j.store.EntryTodos(id)
	if err != nil {
		return newText{}, err
	}
	shown, err := store.EditorBody(j.cfg, row.Body, rows)
	if err != nil {
		return newText{}, err
	}
	initial := shown
	if !strings.HasSuffix(initial, "\n") {
		initial += "\n"
	}
	edited, err := j.editText(initial, nil)
	if err != nil {
		return newText{}, err
	}
	return newText{&edited.text, &shown, edited}, nil
}

func (j journal) entryEditText(cmd *cobra.Command, id int64) (newText, error) {
	text, editing := given(cmd, "text"), flagSet(cmd, "editor")
	switch {
	case text != nil && editing:
		return newText{}, errs.Inputf("Use either --text or --editor, not both")
	case editing:
		return j.editorText(id)
	case text == nil:
		return newText{}, nil
	}
	if *text == "-" {
		read, err := j.readStdin()
		if err != nil {
			return newText{}, err
		}
		text = &read
	}
	if pytext.Strip(*text) == "" {
		return newText{}, errs.Inputf("Entry text is required")
	}
	return newText{text: text}, nil
}

func (j journal) editEntry(cmd *cobra.Command, id int64) error {
	at, zone, subject := given(cmd, "at"), given(cmd, "tz"), given(cmd, "subject")
	if given(cmd, "text") == nil && at == nil && zone == nil && subject == nil && !flagSet(cmd, "editor") {
		return errs.Inputf("Give --text, --at, --tz, --subject, or --editor")
	}
	changed, err := j.entryEditText(cmd, id)
	if err != nil {
		return err
	}
	before := ""
	if changed.text != nil {
		row, err := j.store.Entry(id, false)
		if err != nil {
			return changed.typed.settle(err)
		}
		before = row.Body
	}
	var notes []string
	edited, err := j.store.EditEntry(j.cfg, id, store.EntryEdit{
		Text: changed.text, At: at, TZ: zone, Subject: subject, EditorBase: changed.base, Today: j.today(), Notes: &notes,
	})
	if err := changed.typed.settle(err); err != nil {
		return err
	}
	return j.reportEdit(id, edited, changed.text, before, notes)
}

func (j journal) reportEdit(id int64, edited store.Edited, text *string, before string, notes []string) error {
	outcome := "no changes"
	if edited.Changed {
		outcome = "updated"
	}
	j.echo("#" + strconv.FormatInt(id, 10) + " " + outcome)
	if text != nil {
		j.warnIgnored(*text, before)
	}
	j.warnDates(notes)
	j.echoTodos(edited.Todos, edited.Closed)
	rows, err := j.reread(edited.Todos, false)
	if err != nil {
		return err
	}
	return j.warnOverload(rows)
}

func todoCount(count int, state string) string {
	if count == 0 {
		return ""
	}
	return " (" + plural(count, "todo", "todos") + " " + state + ")"
}

func (j journal) deleteEntry(_ *cobra.Command, id int64) error {
	hidden, err := j.store.DeleteEntry(id)
	if err == nil {
		j.echo("#" + strconv.FormatInt(id, 10) + " deleted" + todoCount(hidden, "hidden"))
	}
	return err
}

func (j journal) restoreEntry(_ *cobra.Command, id int64) error {
	shown, err := j.store.RestoreEntry(id)
	if err == nil {
		j.echo("#" + strconv.FormatInt(id, 10) + " restored" + todoCount(shown, "visible"))
	}
	return err
}

func (j journal) deletedEntries(cmd *cobra.Command) error {
	if err := jsonOnelineConflict(cmd); err != nil {
		return err
	}
	rows, err := j.newest(cmd, j.store.DeletedEntries)
	if err != nil {
		return err
	}
	return j.printEntries(cmd, rows)
}

// onEntry is a command on one entry, named by its number.
func (a *app) onEntry(use, short string, run func(journal, *cobra.Command, int64) error) *cobra.Command {
	var id int64
	cmd := a.journalCommand(use+" id", short, cobra.ExactArgs(1), nil,
		func(j journal, cmd *cobra.Command, _ []string) error { return run(j, cmd, id) })
	// Checked while parsing, so that a bad number is a usage error.
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(1)(cmd, args); err != nil {
			return err
		}
		var err error
		id, err = integer(a.release(args[0]))
		return err
	}
	return cmd
}

func (a *app) entryCommand() *cobra.Command {
	show := a.onEntry("show", "Show one entry", journal.showEntry)
	show.Flags().Bool("json", false, "Output JSON")
	edit := a.onEntry("edit", "Update entry prose, timestamp, zone, or subject", journal.editEntry)
	edit.Flags().String("text", "", "Replace prose ('-' reads stdin); TODO lines preserved")
	edit.Flags().BoolP("editor", "e", false, "Edit text and TODO lines in $EDITOR")
	edit.Flags().String("at", "", "Explicit timestamp (ISO 8601 or configured format)")
	edit.Flags().String("tz", "", "IANA timezone for this entry")
	edit.Flags().String("subject", "", "Subject of the entry ('' removes it)")
	remove := a.onEntry("delete", "Delete an entry (soft delete)", journal.deleteEntry)
	restore := a.onEntry("restore", "Restore a soft-deleted entry", journal.restoreEntry)
	deleted := a.journalCommand("deleted", "List soft-deleted entries", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error { return j.deletedEntries(cmd) })
	limitFlag(deleted)
	deleted.Flags().Bool("json", false, "Output JSON")
	oneline(deleted, "One line per entry")
	return group("entry", "Inspect, update, or delete an entry", show, edit, remove, restore, deleted)
}
