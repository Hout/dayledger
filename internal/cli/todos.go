package cli

import (
	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/views"
)

// todoQuery reads the filters of the todos command.
func (j journal) todoQuery(cmd *cobra.Command, status string, today civil.Date) (store.TodoQuery, error) {
	q := store.TodoQuery{
		Status: status, Priority: option(cmd, "priority"), Overdue: flagSet(cmd, "overdue"),
		NoDue: flagSet(cmd, "no-due"), Completed: flagSet(cmd, "completed"), Blocked: flagSet(cmd, "blocked"),
		Today: today,
	}
	var err error
	if q.CompletedAfter, q.CompletedBefore, err = j.bounds(cmd); err != nil {
		return q, err
	}
	if q.Match, err = match(cmd, given(cmd, "search")); err != nil {
		return q, err
	}
	if q.DueBefore, err = j.optionDay(cmd, "due-before"); err != nil {
		return q, err
	}
	q.DueAfter, err = j.optionDay(cmd, "due-after")
	return q, err
}

// completedTodo and blockedTodo add the date the list is ordered by.
type completedTodo struct {
	views.Todo
	CompletedAt *string `json:"completed_at"`
}

type blockedTodo struct {
	views.Todo
	BlockedSince *string `json:"blocked_since"`
}

func (j journal) printTodos(cmd *cobra.Command, rows []store.Todo) error {
	completed, blocked := flagSet(cmd, "completed"), flagSet(cmd, "blocked")
	if flagSet(cmd, "json") {
		out := []any{}
		for _, row := range rows {
			view := views.NewTodo(row)
			switch {
			case completed:
				out = append(out, completedTodo{view, views.Null(row.CompletedAt)})
			case blocked:
				out = append(out, blockedTodo{view, views.Null(row.BlockedSince)})
			default:
				out = append(out, view)
			}
		}
		return j.emitJSON(out)
	}
	for _, row := range rows {
		when := ""
		if completed {
			when = j.datetime(row.CompletedAt) + "  "
		}
		if blocked {
			j.echo(when + j.formatBlocked(row))
		} else {
			j.echo(when + j.formatTodo(row))
		}
	}
	return nil
}

func checkTodos(cmd *cobra.Command, status string) error {
	completed := flagSet(cmd, "completed")
	switch {
	case !completed && (option(cmd, "from") != "" || option(cmd, "to") != ""):
		return errs.Inputf("--from and --to need --completed")
	case completed && status != "" && status != "done":
		return errs.Inputf("--completed lists done todos only")
	case completed && flagSet(cmd, "blocked"):
		return errs.Inputf("--blocked cannot be combined with --completed")
	}
	return nil
}

func (j journal) listTodos(cmd *cobra.Command) error {
	status := option(cmd, "status")
	if err := jsonOnelineConflict(cmd); err != nil {
		return err
	}
	if flagSet(cmd, "wrap") && !flagSet(cmd, "watch") {
		return errs.Inputf("--wrap needs --watch")
	}
	if flagSet(cmd, "watch") {
		if err := j.checkWatch(cmd, status); err != nil {
			return err
		}
	}
	if err := checkTodos(cmd, status); err != nil {
		return err
	}
	if flagSet(cmd, "watch") {
		return j.watchTodos(cmd)
	}
	q, err := j.todoQuery(cmd, status, j.today())
	if err != nil {
		return err
	}
	rows, err := j.store.ListTodos(q)
	if err != nil {
		return err
	}
	return j.printTodos(cmd, rows)
}

func (j journal) checkWatch(cmd *cobra.Command, status string) error {
	switch {
	case flagSet(cmd, "json") || isOneline(cmd):
		return errs.Inputf("--watch cannot be combined with --json or --oneline")
	case flagSet(cmd, "completed") || flagSet(cmd, "blocked"):
		return errs.Inputf("--watch lists open todos; not with --completed or --blocked")
	case status != "" && status != "open":
		return errs.Inputf("--watch lists open todos only")
	case !j.outTTY:
		return errs.Inputf("--watch needs a terminal")
	}
	return nil
}

func (a *app) todosCommand() *cobra.Command {
	cmd := a.journalCommand("todos", "List todos", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error { return j.listTodos(cmd) })
	choiceFlag(cmd, "status", "Status", statuses...)
	cmd.Flags().String("search", "", "Text in the todo or its tags")
	tagFilters(cmd)
	choiceFlag(cmd, "priority", "Priority", priorities...)
	cmd.Flags().String("due-before", "", "Due strictly before date (or YYYY-MM-DD)")
	cmd.Flags().String("due-after", "", "Due strictly after date (or YYYY-MM-DD)")
	cmd.Flags().Bool("overdue", false, "Open todos past due")
	cmd.Flags().Bool("no-due", false, "Todos without a due date")
	cmd.Flags().Bool("blocked", false, "Blocked todos, longest blocked first")
	cmd.Flags().Bool("completed", false, "Done todos, latest completion first")
	cmd.Flags().String("from", "", "With --completed: completed on or after date")
	cmd.Flags().String("to", "", "With --completed: completed on or before date")
	cmd.Flags().Bool("json", false, "Output JSON")
	oneline(cmd, "One line per todo")
	cmd.Flags().Bool("watch", false, "Full-screen list of open todos, redrawn when the journal changes")
	cmd.Flags().Bool("wrap", false, "With --watch: wrap long todos, indented to the text after the ID")
	return cmd
}
