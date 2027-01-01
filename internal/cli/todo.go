package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/todos"
	"github.com/Hout/dayledger/internal/views"
)

func (j journal) findTodos(_ *cobra.Command, args []string) error {
	filter, err := store.NewMatch(&args[0], nil, nil, false)
	if err != nil {
		return err
	}
	rows, err := j.store.ListTodos(store.TodoQuery{Match: filter})
	for _, row := range rows {
		j.echo(j.formatTodo(row))
	}
	return err
}

func (j journal) showTodoFields(row store.Todo, since string) {
	j.echo("id:       " + row.ID)
	j.echo("entry:    #" + strconv.FormatInt(row.EntryID, 10))
	j.echo("text:     " + row.Text)
	j.echo("status:   " + row.Status)
	if since != "" {
		day := civil.Of(config.ParseUTC(since).In(j.cfg.Zone))
		j.echo("blocked:  since " + j.cfg.FmtDate(day) + ": " + row.Blocked)
	}
	j.echo("due:      " + j.dateOr(row.Due))
	j.echo("plan:     " + j.dateOr(row.Scheduled))
	j.echo("priority: " + row.Priority)
	j.echo("created:  " + j.datetime(row.CreatedAt))
	tags := hashTags(parse.Tags(row.Text))
	if tags == "" {
		tags = "-"
	}
	j.echo("tags:     " + tags)
}

func (j journal) showMentions(mentions []store.Mention) {
	origin, others := mentions[0], mentions[1:]
	j.echo("entry text (#" + strconv.FormatInt(origin.Entry.ID, 10) + "):")
	for _, line := range pytext.SplitLines(strings.TrimRight(origin.Text, "\n")) {
		j.echo("  " + line)
	}
	if len(others) == 0 {
		return
	}
	j.echo("mentioned in:")
	for _, item := range others {
		if item.Kind == "todo" {
			j.echo("  " + j.datetime(item.Todo.CreatedAt) + "  todo " + item.Todo.ID + " (" + item.Todo.Status + ")  " + item.Text)
		} else {
			j.echo("  " + j.datetime(item.Entry.CreatedAt) + "  #" + strconv.FormatInt(item.Entry.ID, 10) + "  " + pytext.Strip(item.Text))
		}
	}
}

type shownTodo struct {
	views.Todo
	Mentions []views.Mention `json:"mentions"`
}

func (j journal) showTodo(cmd *cobra.Command, id string) error {
	row, err := j.store.Todo(id, false)
	if err != nil {
		return err
	}
	since, err := j.store.BlockedSince(id)
	if err != nil {
		return err
	}
	mentions, err := j.store.TodoMentions(id)
	if err != nil {
		return err
	}
	if !flagSet(cmd, "json") {
		j.showTodoFields(row, since)
		j.showMentions(mentions)
		return nil
	}
	view := shownTodo{views.NewTodo(row), []views.Mention{}}
	for _, item := range mentions {
		view.Mentions = append(view.Mentions, views.NewMention(item))
	}
	return j.emitJSON(view)
}

func (j journal) showHistory(_ *cobra.Command, id string) error {
	events, err := j.store.History(id)
	for _, event := range events {
		parts := []string{j.datetime(event.At), event.Action}
		if event.OldValue != nil || event.NewValue != nil {
			parts = append(parts, orDash(event.OldValue)+" -> "+orDash(event.NewValue))
		}
		if event.Note != nil && *event.Note != "" {
			parts = append(parts, "("+*event.Note+")")
		}
		j.echo(strings.Join(parts, "  "))
	}
	return err
}

func orDash(value *string) string {
	if value == nil || *value == "" {
		return "-"
	}
	return *value
}

// parseDay reads a date option that also takes the words of a due: token, counted
// from today.
func (j journal) parseDay(key, text string, notes *[]string) (civil.Date, error) {
	today := j.today()
	day, err := j.cfg.ParseDate(text, today)
	if err == nil {
		return day, nil
	}
	word := strings.Join(pytext.Fields(text), "-")
	if !errs.Is(err, errs.Input) || pytext.Lower(word) == "none" {
		return 0, err
	}
	day, warned, err := todos.ResolveDay(key, word, today, j.cfg)
	*notes = append(*notes, warned...)
	return day, err
}

// parseChange reads --due or --plan; a nil value leaves the date.
func (j journal) parseChange(key string, value *string, notes *[]string) (store.DateChange, error) {
	var change store.DateChange
	if value == nil {
		return change, nil
	}
	var err error
	switch text := *value; {
	case text == "auto":
		change.Auto = true
	case text == "none":
		change.None = true
	case strings.HasPrefix(text, "+") || strings.HasPrefix(text, "-"):
		sign := 1
		if text[0] == '-' {
			sign = -1
		}
		change.Shift, err = todos.NewShift(strings.Join(pytext.Fields(text[1:]), "-"), sign)
	default:
		change.Day, err = j.parseDay(key, text, notes)
	}
	return change, err
}

// todoEdit is the edit the options of 'todo edit' ask for.
func (j journal) todoEdit(cmd *cobra.Command, typed *[]string) (store.TodoEdit, error) {
	edit := store.TodoEdit{
		Status: option(cmd, "status"), Priority: option(cmd, "priority"), Text: given(cmd, "text"),
		Note: given(cmd, "note"), Block: given(cmd, "blocked"), Unblock: flagSet(cmd, "unblock"),
		Today: j.today(),
	}
	var err error
	if edit.Due, err = j.parseChange("due", given(cmd, "due"), typed); err != nil {
		return edit, err
	}
	edit.Plan, err = j.parseChange("plan", given(cmd, "plan"), typed)
	return edit, err
}

func named(id string, notes []string) []string {
	out := make([]string, len(notes))
	for i, note := range notes {
		out[i] = id + " " + note
	}
	return out
}

func (j journal) editTodo(cmd *cobra.Command, id string) error {
	before, err := j.store.Todo(id, false)
	if err != nil {
		return err
	}
	// Shift warnings already name their todo.
	var typed, shifted []string
	edit, err := j.todoEdit(cmd, &typed)
	if err != nil {
		return err
	}
	edit.Notes = &shifted
	changed, logged, err := j.store.EditTodo(j.cfg, id, edit)
	if err != nil {
		return err
	}
	outcome := "no changes"
	if changed {
		outcome = "updated"
	}
	if logged != 0 {
		outcome += " (logged as #" + strconv.FormatInt(logged, 10) + ")"
	}
	j.echo("[" + id + "] " + outcome)
	j.warnDates(append(named(id, typed), shifted...))
	after, err := j.store.Todo(id, false)
	if err != nil {
		return err
	}
	if before.Status != after.Status || before.Due != after.Due || before.Scheduled != after.Scheduled {
		return j.warnOverload([]store.Todo{after})
	}
	return nil
}

// postponeRequest reads the options of postpone and advance.
func (j journal) postponeRequest(cmd *cobra.Command, typed *[]string) (store.Postpone, error) {
	var request store.Postpone
	var err error
	switch {
	case cmd.Name() == "advance":
		request.By, err = todos.NewShift(option(cmd, "by"), -1)
	case option(cmd, "by") != "":
		request.By, err = todos.NewShift(option(cmd, "by"), 1)
	case option(cmd, "to") != "":
		request.To, err = j.parseDay("plan", option(cmd, "to"), typed)
	}
	request.Today = j.today()
	return request, err
}

// moveTodo is postpone and advance.
func (j journal) moveTodo(cmd *cobra.Command, id string) error {
	var typed, shifted []string
	request, err := j.postponeRequest(cmd, &typed)
	if err != nil {
		return err
	}
	request.Notes = &shifted
	old, to, err := j.store.PostponeTodo(j.cfg, id, request)
	if err != nil {
		return err
	}
	line := "[" + id + "] planned " + j.cfg.FmtDate(to)
	if old != 0 {
		line += " (was " + j.cfg.FmtDate(old) + ")"
	}
	j.echo(line)
	j.warnDates(append(named(id, typed), shifted...))
	row, err := j.store.Todo(id, false)
	if err != nil {
		return err
	}
	return j.warnOverload([]store.Todo{row})
}

// onTodo is a command on one todo, named by ID or prefix.
func (a *app) onTodo(use, short string, run func(journal, *cobra.Command, string) error) *cobra.Command {
	return a.journalCommand(use+" id", short, cobra.ExactArgs(1), []string{"id"},
		func(j journal, cmd *cobra.Command, args []string) error {
			id, err := j.store.ResolveTodoID(args[0])
			if err != nil {
				return err
			}
			return run(j, cmd, id)
		})
}

func (a *app) todoEditCommand() *cobra.Command {
	cmd := a.onTodo("edit", "Update status, due date, priority, text, or note", journal.editTodo)
	choiceFlag(cmd, "status", "Status", statuses...)
	const dates = "Date, today, tomorrow, mon..sun, 2w, +1w or -1w (shift), 'auto', or 'none'"
	cmd.Flags().String("due", "", dates)
	cmd.Flags().String("plan", "", dates)
	choiceFlag(cmd, "priority", "Priority", priorities...)
	cmd.Flags().String("text", "", "Replace todo text")
	cmd.Flags().String("note", "", "Append a history note")
	cmd.Flags().String("blocked", "", "Mark the todo blocked, with a reason")
	cmd.Flags().Bool("unblock", false, "Clear the blocked state")
	cmd.MarkFlagsMutuallyExclusive("blocked", "unblock")
	return cmd
}

func (a *app) todoCommand() *cobra.Command {
	find := a.journalCommand("find query", "Find todos by text or tag", cobra.ExactArgs(1), []string{"query"},
		func(j journal, cmd *cobra.Command, args []string) error { return j.findTodos(cmd, args) })
	show := a.onTodo("show", "Show one todo", journal.showTodo)
	show.Flags().Bool("json", false, "Output JSON")
	history := a.onTodo("history", "Show todo change history", journal.showHistory)
	later := a.onTodo("postpone", "Plan a todo on a later day", journal.moveTodo)
	later.Flags().String("to", "", "Date, today, tomorrow, mon..sun or 2w (default: next with room)")
	later.Flags().String("by", "", "Move its planned (else due) date on by 3d, 2w, 1m...")
	later.MarkFlagsMutuallyExclusive("to", "by")
	sooner := a.onTodo("advance", "Plan a todo on an earlier day", journal.moveTodo)
	sooner.Flags().String("by", "", "Move its planned (else due) date back")
	_ = sooner.MarkFlagRequired("by")
	return group("todo", "Inspect or update a todo", find, show, a.todoEditCommand(), history, later, sooner)
}
