// Package editor finds and runs the user's editor.
package editor

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pytext"
)

// Streams are the standard streams an editor gets.
type Streams struct {
	In       io.Reader
	Out, Err io.Writer
}

var errNoQuote = errors.New("No closing quotation") //nolint:revive,staticcheck // the message users know

type splitter struct {
	words  []string
	word   strings.Builder
	open   bool
	quote  rune
	escape bool
}

func (s *splitter) put(r rune) {
	s.word.WriteRune(r)
	s.open = true
}

func (s *splitter) end() {
	if s.open {
		s.words = append(s.words, s.word.String())
		s.word.Reset()
		s.open = false
	}
}

func (s *splitter) quoted(r rune) {
	switch {
	case r == s.quote:
		s.quote = 0
	case r == '\\' && s.quote == '"':
		s.escape = true
	default:
		s.put(r)
	}
}

func (s *splitter) plain(r rune) {
	switch r {
	case '\'', '"':
		s.quote, s.open = r, true
	case '\\':
		s.escape = true
	case ' ', '\t', '\r', '\n':
		s.end()
	default:
		s.put(r)
	}
}

// Split splits a command line as a POSIX shell quotes it.
func Split(command string) ([]string, error) {
	var s splitter
	for _, r := range command {
		switch {
		case s.escape:
			// Inside double quotes only a quote or backslash is escaped.
			if s.quote == '"' && r != '"' && r != '\\' {
				s.put('\\')
			}
			s.put(r)
			s.escape = false
		case s.quote != 0:
			s.quoted(r)
		default:
			s.plain(r)
		}
	}
	switch {
	case s.quote != 0:
		return nil, errNoQuote
	case s.escape:
		return nil, errors.New("No escaped character") //nolint:revive,staticcheck // the message users know
	}
	s.end()
	return s.words, nil
}

// Command is the editor to run: override, else from the environment, else vi.
func Command(override string) ([]string, error) {
	command := override
	for _, name := range []string{"DAYLEDGER_EDITOR", "VISUAL", "EDITOR"} {
		if command == "" {
			command = os.Getenv(name)
		}
	}
	if command == "" {
		command = "vi"
	}
	words, err := Split(command)
	if err != nil {
		return nil, errs.Inputf("%s", "Invalid editor command "+pytext.Repr(command)+": "+err.Error())
	}
	if len(words) == 0 {
		return nil, errs.Inputf("No editor configured; set $DAYLEDGER_EDITOR, $VISUAL or $EDITOR")
	}
	// These return at once unless told to wait for the file to be closed.
	name := filepath.Base(words[0])
	if (name == "code" || name == "codium") && !slices.Contains(words, "--wait") && !slices.Contains(words, "-w") {
		words = append(words, "--wait")
	}
	return words, nil
}

// Prepare makes the process that edits path.
func Prepare(command []string, path string, streams Streams) *exec.Cmd {
	process := exec.Command(command[0], append(slices.Clone(command[1:]), path)...) //nolint:gosec // the user's editor
	process.Stdin, process.Stdout, process.Stderr = streams.In, streams.Out, streams.Err
	return process
}

// Run edits path and waits for the editor to exit.
func Run(command []string, path string, streams Streams) error {
	err := Prepare(command, path, streams).Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit):
		status := exit.ExitCode()
		if state, ok := exit.Sys().(syscall.WaitStatus); ok && state.Signaled() {
			status = -int(state.Signal())
		}
		return errs.Inputf("%s", "Editor exited with status "+strconv.Itoa(status))
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist):
		return errs.Inputf("%s", "Editor not found: "+command[0])
	}
	return errs.Inputf("%s", "Cannot run editor "+command[0]+": "+err.Error())
}

// UniversalNewlines turns CRLF and CR into LF, as Python's text files do.
func UniversalNewlines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}
