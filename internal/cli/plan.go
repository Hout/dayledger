package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/todos"
)

// printLoads shows the load before and after, for days that are over the limit or
// change.
func (j journal) printLoads(plan todos.Plan) {
	for _, row := range todos.ChangedDays(plan, j.cfg) {
		suffix := ""
		if row.Limit > 0 {
			suffix = "/" + strconv.Itoa(row.Limit)
		}
		j.echo(j.cfg.FmtDate(row.Day) + "  " + strconv.Itoa(row.Before) + suffix + " -> " +
			strconv.Itoa(row.After) + suffix)
	}
}

func (j journal) printMoves(plan todos.Plan) error {
	if len(plan.Moves) == 0 {
		j.echo("nothing to move")
		return nil
	}
	j.echo("moves:")
	for _, move := range plan.Moves {
		row, err := j.store.Todo(move.ID, false)
		if err != nil {
			return err
		}
		j.echo("  " + move.ID + "  " + j.cfg.FmtDate(move.Old) + " -> " + j.cfg.FmtDate(move.New) + "  " + row.Text)
	}
	return nil
}

func (j journal) printConflicts(plan todos.Plan) error {
	if len(plan.Conflicts) == 0 {
		return nil
	}
	j.echo("conflicts (no free workday up to the due date):")
	for _, conflict := range plan.Conflicts {
		row, err := j.store.Todo(conflict.ID, false)
		if err != nil {
			return err
		}
		j.echo("  " + conflict.ID + "  due " + j.dateOr(row.Due) + "  " + row.Text)
	}
	return nil
}

func (j journal) plan(cmd *cobra.Command) error {
	keep := map[string]bool{}
	for _, item := range list(cmd, "keep") {
		id, err := j.store.ResolveTodoID(item)
		if err != nil {
			return err
		}
		keep[id] = true
	}
	apply := flagSet(cmd, "apply")
	plan, err := j.store.Reschedule(j.cfg, j.today(), store.RescheduleOptions{
		Keep: keep, Unfinished: flagSet(cmd, "unfinished"), Apply: apply,
	})
	if err != nil {
		return err
	}
	j.printLoads(plan)
	if err := j.printMoves(plan); err != nil {
		return err
	}
	if err := j.printConflicts(plan); err != nil {
		return err
	}
	if len(plan.Moves) > 0 && !apply {
		j.echo("dry run; add --apply to write these moves")
	}
	return nil
}

func (a *app) planCommand() *cobra.Command {
	cmd := a.journalCommand("plan", "Spread todos over workdays that have room", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error { return j.plan(cmd) })
	cmd.Flags().Bool("apply", false, "Write the moves")
	cmd.Flags().Bool("unfinished", false, "Move everything left for today or earlier")
	cmd.Flags().StringArray("keep", nil, "Leave this todo `ID` (repeatable)")
	return cmd
}
