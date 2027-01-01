package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"slices"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/dayedit"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/store"
)

// Editors in the terminal, where --live messages and questions would garble the
// screen.
var terminalEditors = []string{"vi", "vim", "view", "nvim", "nano"}

// openGroup is open todos under one heading.
type openGroup struct {
	title string
	rows  []store.Todo
}

// groupOpen splits open todos into overdue, blocked, due or planned up to today,
// and later; each once.
func groupOpen(rows []store.Todo, today civil.Date) []openGroup {
	groups := []openGroup{{title: "overdue"}, {title: "blocked"}, {title: "today"}, {title: "later"}}
	now := today.String()
	due := func(date string) bool { return date != "" && date <= now }
	for _, row := range rows {
		at := 3
		switch {
		case row.Due != "" && row.Due < now:
			at = 0
		case row.Blocked != "":
			at = 1
		case due(row.Due) || due(row.Scheduled):
			at = 2
		}
		groups[at].rows = append(groups[at].rows, row)
	}
	return groups
}

// printDue lists the open todos that are overdue, blocked, or due or planned up to
// today; each once.
func (j journal) printDue() error {
	rows, err := j.store.ListTodos(store.TodoQuery{Status: "open"})
	for _, group := range groupOpen(rows, j.today())[:3] {
		if len(group.rows) > 0 {
			j.echo(group.title + ":")
			j.echoTodos(group.rows)
		}
	}
	return err
}

// errUnsaved makes the program fail after it said why.
var errUnsaved = errors.New("unsaved")

func (j journal) liveDay(session *dayedit.Editor, command []string) error {
	name := filepath.Base(command[0])
	if slices.Contains(terminalEditors, name) {
		return errs.Inputf("%s", "--live needs an editor that reloads changed files, not "+name+
			"; set $DAYLEDGER_EDITOR, or run without --live")
	}
	live := dayedit.NewLive(session)
	// Ctrl-C ends the session, after a last look at the file.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// Ctrl-C at a question about a leftover file answers the ones after it too.
	ask := session.UI.Confirm
	session.UI.Confirm = func(question string) bool { return !j.interrupted && ask(question) }
	if err := live.Open(); err != nil {
		return err
	}
	session.UI.Confirm = ask
	err := func() error {
		if j.interrupted {
			return nil
		}
		if session.Follows {
			current := j
			current.store = session.Store
			if err := current.printDue(); err != nil {
				return err
			}
		}
		return live.Run(ctx, command, j.streams())
	}()
	stored := live.Close()
	if err == nil && !stored {
		err = errUnsaved
	}
	return err
}
