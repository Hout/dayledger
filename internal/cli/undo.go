package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/store"
)

type actionView struct {
	Label   string   `json:"label"`
	At      string   `json:"at"`
	Undone  bool     `json:"undone"`
	Entries []int64  `json:"entries"`
	Todos   []string `json:"todos"`
}

func viewAction(a store.Action) actionView {
	return actionView{a.Label, a.At, a.Undone, append([]int64{}, a.Entries...), append([]string{}, a.Todos...)}
}

func (j journal) actionLine(a store.Action) string {
	var names []string
	for _, id := range a.Entries {
		names = append(names, "#"+strconv.FormatInt(id, 10))
	}
	names = append(names, a.Todos...)
	return j.datetime(a.At) + "  " + a.Label + "  (" + strings.Join(names, ", ") + ")"
}

func (j journal) listActions(cmd *cobra.Command) error {
	actions, err := j.store.Actions()
	if err != nil {
		return err
	}
	if flagSet(cmd, "json") {
		views := make([]actionView, len(actions))
		for i, a := range actions {
			views[i] = viewAction(a)
		}
		return j.emitJSON(views)
	}
	if len(actions) == 0 {
		j.echo("nothing to undo")
	}
	for _, a := range actions {
		mark := "  "
		if a.Undone {
			mark = "undone  "
		}
		j.echo(mark + j.actionLine(a))
	}
	return nil
}

// step runs undo or redo; done and would say what it did or would do.
func (j journal) step(cmd *cobra.Command, run func(bool) (store.Action, error), done, would string) error {
	dryRun := flagSet(cmd, "dry-run")
	action, err := run(dryRun)
	if err != nil {
		return err
	}
	if flagSet(cmd, "json") {
		// The state after this command, which a dry run does not change.
		if !dryRun {
			action.Undone = !action.Undone
		}
		return j.emitJSON(viewAction(action))
	}
	verb := done
	if dryRun {
		verb = would
	}
	j.echo(verb + ": " + j.actionLine(action))
	return nil
}

func stepFlags(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().Bool("dry-run", false, "Show what would change")
	cmd.Flags().Bool("json", false, "Output JSON")
	return cmd
}

func (a *app) undoCommand() *cobra.Command {
	cmd := a.journalCommand("undo", "Restore the journal to before the last change", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error {
			if flagSet(cmd, "list") {
				return j.listActions(cmd)
			}
			return j.step(cmd, j.store.Undo, "undid", "would undo")
		})
	cmd.Flags().Bool("list", false, "List what can be undone and redone")
	return stepFlags(cmd)
}

func (a *app) redoCommand() *cobra.Command {
	return stepFlags(a.journalCommand("redo", "Apply the last undone change again", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error {
			return j.step(cmd, j.store.Redo, "redid", "would redo")
		}))
}
