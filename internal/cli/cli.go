// Package cli is the command-line interface.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/views"
)

// output remembers the first write failure, so that a closed pipe is reported.
type output struct {
	// An editor may write here while the program does.
	lock sync.Mutex
	to   io.Writer
	err  error
}

func (o *output) Write(p []byte) (int, error) {
	o.lock.Lock()
	defer o.lock.Unlock()
	if o.err != nil {
		return 0, o.err
	}
	n, err := o.to.Write(p)
	o.err = err
	return n, err
}

func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

// shared is the stream an editor gets: the file itself where there is one, else
// the guarded writer.
func (o *output) shared() io.Writer {
	if file, ok := o.to.(*os.File); ok {
		return file
	}
	return o
}

// app is one run of the program.
type app struct {
	in       io.Reader
	out, err *output
	// terminals
	outTTY bool
	// dir and config are nil unless given.
	dir, config *string
	// held are arguments that start with "-" but are text, by placeholder.
	held map[string]string
	code int
	// typed gets the line being read for a question; nil when none is.
	typed chan string
	// interrupted: Ctrl-C was the answer to a question.
	interrupted bool
}

// echo prints human-readable output; use it for everything that is not JSON or
// export.
func (a *app) echo(text string) { _, _ = fmt.Fprintln(a.out, views.Clean(text)) }

// warn is echo on stderr.
func (a *app) warn(text string) { _, _ = fmt.Fprintln(a.err, views.Clean(text)) }

func (a *app) emitJSON(value any) error {
	text, err := views.JSON(value)
	if err == nil {
		_, _ = fmt.Fprintln(a.out, text)
	}
	return err
}

// isText reports whether an argument starting with "-" is text rather than an
// option, as when it holds a space: "- TODO: call".
func isText(arg string) bool {
	if !strings.HasPrefix(arg, "-") || !strings.Contains(arg, " ") {
		return false
	}
	name, _, assigned := strings.Cut(arg, "=")
	return !assigned || !strings.HasPrefix(name, "--") || strings.Contains(name, " ")
}

// hold replaces such arguments by placeholders that the parser takes as text.
func (a *app) hold(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = arg
		if isText(arg) {
			out[i] = fmt.Sprintf("\x00%d", i)
			a.held[out[i]] = arg
		}
	}
	return out
}

func (a *app) release(value string) string {
	if original, ok := a.held[value]; ok {
		return original
	}
	return value
}

// Python names these arguments differently from the options.
var argumentNames = map[string]string{"from": "from_date", "to": "to_date", "editor-cmd": "editor_cmd"}

func argumentName(cmd *cobra.Command, flag *pflag.Flag) string {
	switch {
	case flag.Name == "text" && cmd.Name() == "add":
		return "text_opt"
	case flag.Name == "to" && cmd.Name() == "postpone":
		return "to"
	}
	if name, ok := argumentNames[flag.Name]; ok {
		return name
	}
	return strings.ReplaceAll(flag.Name, "-", "_")
}

func requireText(value, source string) error {
	if !utf8.ValidString(value) {
		return errs.Inputf("%s", source+" is not valid UTF-8")
	}
	if strings.ContainsRune(value, 0) {
		return errs.Inputf("%s", source+" contains a NUL character")
	}
	return nil
}

// Options whose value is a file name, which need not be UTF-8.
var pathOptions = map[string]bool{"dir": true, "config": true, "out": true}

// arguments restores held arguments and rejects undecodable ones.
func (a *app) arguments(cmd *cobra.Command, args []string, positional []string) error {
	var failed error
	cmd.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Value.Type() != "string" {
			return
		}
		value := a.release(flag.Value.String())
		if err := flag.Value.Set(value); err != nil && failed == nil {
			failed = err
		}
		if !pathOptions[flag.Name] && failed == nil {
			failed = requireText(value, "Argument "+pytext.Repr(argumentName(cmd, flag)))
		}
	})
	for i := range args {
		args[i] = a.release(args[i])
		if i < len(positional) && positional[i] != "" && failed == nil {
			failed = requireText(args[i], "Argument "+pytext.Repr(positional[i]))
		}
	}
	return failed
}

// command is a leaf command. names are its positional arguments, "" for paths.
func (a *app) command(use, short string, count cobra.PositionalArgs, names []string, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{
		Use: use, Short: short, Args: count,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.arguments(cmd, args, names); err != nil {
				return a.fail(err)
			}
			return a.fail(run(cmd, args))
		},
	}
}

// fail reports an expected failure; what remains is a usage error.
func (a *app) fail(err error) error {
	switch {
	case err == nil || errors.Is(err, syscall.EPIPE):
		return nil
	case errors.Is(err, errUnsaved):
		a.code = 1
		return nil
	}
	var expected *errs.Error
	var deletions *errs.DeletionsNeeded
	var usage *usageError
	switch {
	case errors.As(err, &usage):
		return err
	case errors.As(err, &expected):
		a.code = expected.ExitCode()
	case errors.As(err, &deletions):
		a.code = 1
	default:
		a.code = 1
	}
	a.warn("error: " + err.Error())
	return nil
}

type usageError struct{ message string }

func (e *usageError) Error() string { return e.message }

// group is a command that only holds subcommands.
func group(use, short string, children ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &usageError{"invalid choice: " + pytext.Repr(args[0])}
			}
			return &usageError{"a command is required"}
		},
	}
	cmd.AddCommand(children...)
	return cmd
}

func (a *app) root() *cobra.Command {
	root := group("dayledger", "Local-first CLI journal with timestamps, tags, and todos.")
	root.SilenceErrors, root.SilenceUsage = true, true
	// --dir and --config go before the command.
	root.TraverseChildren = true
	root.Flags().String("dir", "", "Journal data directory (default ./data)")
	root.Flags().String("config", "", "Config file (default <dir>/config.toml)")
	root.PersistentPreRun = func(*cobra.Command, []string) {
		for name, target := range map[string]**string{"dir": &a.dir, "config": &a.config} {
			if flag := root.Flags().Lookup(name); flag.Changed {
				value := a.release(flag.Value.String())
				*target = &value
			}
		}
	}
	root.AddCommand(a.addCommand(), a.listCommand("list", "List entries"),
		a.listCommand("search", "Full-text search in entries and todos"), a.dayCommand(),
		a.tagsCommand(), a.tagCommand(), a.todosCommand(), a.todoCommand(), a.planCommand(),
		a.entryCommand(), a.exportCommand(), a.backupCommand(), a.trustCommand())
	return root
}

// exitCode is the status of a finished command. Output that could not be written
// is a failure too, reported here unless the command did so.
func (a *app) exitCode() int {
	switch {
	case errors.Is(a.out.err, syscall.EPIPE):
		return 1
	case a.out.err != nil && a.code == 0:
		a.warn("error: Cannot write output: " + a.out.err.Error())
		return 1
	}
	return a.code
}

// Main runs one command and returns the process exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{
		in: stdin, out: &output{to: stdout}, err: &output{to: stderr},
		outTTY: isTerminal(stdout), held: map[string]string{},
	}
	root := a.root()
	root.SetArgs(a.hold(args))
	root.SetIn(stdin)
	root.SetOut(a.out)
	root.SetErr(a.err)
	if found, err := root.ExecuteC(); err != nil {
		a.warn(found.UseLine())
		a.warn(found.CommandPath() + ": error: " + err.Error())
		return 2
	}
	return a.exitCode()
}
