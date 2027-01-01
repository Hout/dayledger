package cli

import (
	"errors"
	"io"
	"os"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/editor"
	"github.com/Hout/dayledger/internal/errs"
)

func (a *app) readStdin() (string, error) {
	content, err := io.ReadAll(a.in)
	if err == nil && !utf8.Valid(content) {
		return "", errs.Inputf("Stdin is not valid UTF-8")
	}
	if err != nil {
		return "", err
	}
	text := editor.UniversalNewlines(string(content))
	return text, requireText(text, "Stdin")
}

// pipedStdin reads stdin unless it is a terminal.
func (a *app) pipedStdin() (string, error) {
	if isTerminal(a.in) {
		return "", nil
	}
	return a.readStdin()
}

// streams are what an editor gets: the real ones, where the program has them.
func (a *app) streams() editor.Streams {
	return editor.Streams{In: a.in, Out: a.out.shared(), Err: a.err.shared()}
}

func tempText(prefix, text string) (string, error) {
	handle, err := os.CreateTemp("", prefix+"*.md")
	if err != nil {
		return "", err
	}
	_, err = handle.WriteString(text)
	if closed := handle.Close(); err == nil {
		err = closed
	}
	return handle.Name(), err
}

// editText lets the user change initial in their editor. A nil command uses the
// configured editor.
func (a *app) editText(initial string, command []string) (string, error) {
	if command == nil {
		var err error
		if command, err = editor.Command(""); err != nil {
			return "", err
		}
	}
	path, err := tempText("journal-", initial)
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	if err := editor.Run(command, path, a.streams()); err != nil {
		return "", err
	}
	content, err := os.ReadFile(path)
	switch {
	case err != nil:
		return "", errs.Inputf("%s", "Cannot read editor file "+path+": "+err.Error())
	case !utf8.Valid(content):
		keep = true
		return "", errs.Inputf("%s", "Editor file is not valid UTF-8; your text was kept in "+path)
	}
	text := editor.UniversalNewlines(string(content))
	if requireText(text, "") != nil {
		keep = true
		return "", errs.Inputf("%s", "Editor file contains a NUL character; your text was kept in "+path)
	}
	return text, nil
}

// keepText saves editor text (if any) to a temp file when err is a failure.
func keepText(text *string, err error) error {
	var expected *errs.Error
	var deletions *errs.DeletionsNeeded
	if text == nil || err == nil || (!errors.As(err, &expected) && !errors.As(err, &deletions)) {
		return err
	}
	saved, failed := tempText("journal-rejected-", *text)
	if failed != nil {
		return errors.Join(err, failed)
	}
	kind := errs.Input
	if expected != nil {
		kind = expected.Kind
	}
	return errs.Wrap(err, kind, "%s", err.Error()+"; your text was saved to "+saved)
}
