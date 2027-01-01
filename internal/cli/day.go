package cli

import (
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/dayedit"
	"github.com/Hout/dayledger/internal/editor"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/store"
)

// readLine reads up to a newline, a byte at a time so as to take nothing more.
func readLine(in io.Reader) string {
	var line []byte
	next := make([]byte, 1)
	for {
		if n, err := in.Read(next); n == 0 || err != nil || next[0] == '\n' {
			return string(line)
		}
		line = append(line, next[0])
	}
}

// answer waits for a typed line; Ctrl-C ends the wait with "". A read cannot be
// stopped, so one that was left waiting serves the next question.
func (a *app) answer() string {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	if a.typed == nil {
		typed := make(chan string, 1)
		go func() { typed <- readLine(a.in) }()
		a.typed = typed
	}
	select {
	case line := <-a.typed:
		a.typed = nil
		return line
	case <-interrupt:
		a.interrupted = true
		return ""
	}
}

// confirm asks a yes/no question; without a terminal, or on Ctrl-C, the answer is no.
func (a *app) confirm(question string) bool {
	if !isTerminal(a.in) {
		return false
	}
	a.warn(question + " [y/N]")
	answer := pytext.Lower(pytext.Strip(a.answer()))
	return answer == "y" || answer == "yes"
}

func (j journal) reportDay(result store.DayResult) error {
	var parts []string
	for _, change := range []struct {
		verb string
		ids  []int64
	}{{"added", result.Added}, {"updated", result.Updated}, {"deleted", result.Deleted}} {
		if len(change.ids) == 0 {
			continue
		}
		names := make([]string, len(change.ids))
		for i, id := range change.ids {
			names[i] = "#" + strconv.FormatInt(id, 10)
		}
		parts = append(parts, change.verb+" "+strings.Join(names, ", "))
	}
	if len(parts) == 0 {
		parts = []string{"no changes"}
	}
	j.echo(strings.Join(parts, "; "))
	j.echoTodos(result.Todos, result.Closed)
	rows, err := j.reread(result.Todos, true)
	if err != nil {
		return err
	}
	return j.warnOverload(rows)
}

// dayEditor prepares to edit a day; reports use the editor's own store, which a
// live session replaces when the database file is replaced.
func (j journal) dayEditor(cmd *cobra.Command, args []string) (*dayedit.Editor, []string, error) {
	today := j.today()
	date := today
	var err error
	if len(args) > 0 && args[0] != "" {
		if date, err = j.cfg.ParseDate(args[0], today); err != nil {
			return nil, nil, err
		}
	}
	command, err := editor.Command(option(cmd, "editor-cmd"))
	if err != nil {
		return nil, nil, err
	}
	var session *dayedit.Editor
	session = dayedit.New(j.store, j.cfg, date, dayedit.UI{
		Report: func(result store.DayResult) error {
			current := j
			current.store = session.Store
			return current.reportDay(result)
		},
		Say:     j.warn,
		Confirm: j.confirm,
	})
	return session, command, nil
}

func (j journal) editDay(cmd *cobra.Command, args []string) error {
	session, command, err := j.dayEditor(cmd, args)
	if err != nil {
		return err
	}
	if flagSet(cmd, "live") {
		return j.liveDay(session, command)
	}
	base, err := session.Text()
	if err != nil {
		return err
	}
	text, err := j.editText(base, command)
	if err != nil {
		return err
	}
	if text == base {
		j.echo("no changes")
		return nil
	}
	_, err = session.Apply(text, base)
	return keepText(&text, err)
}

func (a *app) dayCommand() *cobra.Command {
	cmd := a.journalCommand("day [date]", "Edit one day's entries and todos as one text", cobra.MaximumNArgs(1),
		[]string{"date"}, func(j journal, cmd *cobra.Command, args []string) error { return j.editDay(cmd, args) })
	cmd.Flags().Bool("live", false, "Apply every save and show new IDs in the editor")
	cmd.Flags().String("editor-cmd", "", "Editor command for this run")
	return cmd
}
