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

// draft is text from an editor. Its file stays until the text is stored, so that
// the text survives when the program is stopped before that.
type draft struct{ text, path string }

func (d *draft) discard() { _ = os.Remove(d.path) }

// settle ends a save: it removes the file if the text was stored, and else names it
// in the error. A nil draft is text from elsewhere.
func (d *draft) settle(err error) error {
	switch {
	case d == nil:
		return err
	case err == nil || errs.IsStored(err):
		d.discard()
		return err
	}
	kind := errs.Input
	var expected *errs.Error
	if errors.As(err, &expected) {
		kind = expected.Kind
	}
	return errs.Wrap(err, kind, "%s", err.Error()+"; your text was saved to "+d.path)
}

// editText lets the user change initial in their editor. A nil command uses the
// configured editor. The caller settles or discards the draft.
func (a *app) editText(initial string, command []string) (*draft, error) {
	if command == nil {
		var err error
		if command, err = editor.Command(""); err != nil {
			return nil, err
		}
	}
	path, err := tempText("journal-", initial)
	if err != nil {
		return nil, err
	}
	d := &draft{path: path}
	if err := editor.Run(command, path, a.streams()); err != nil {
		d.discard()
		return nil, err
	}
	content, err := os.ReadFile(path)
	switch {
	case err != nil:
		return nil, errs.Invalid("Cannot read editor file " + path + ": " + err.Error())
	case !utf8.Valid(content):
		return nil, errs.Invalid("Editor file is not valid UTF-8; your text was kept in " + path)
	}
	d.text = editor.UniversalNewlines(string(content))
	if requireText(d.text, "") != nil {
		return nil, errs.Invalid("Editor file contains a NUL character; your text was kept in " + path)
	}
	return d, nil
}
