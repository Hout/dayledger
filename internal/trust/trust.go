// Package trust records which journals found by directory search the user has
// agreed to use.
package trust

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/pytext"
)

func file() string {
	base := os.Getenv("XDG_STATE_HOME")
	// The XDG spec says to ignore relative values.
	if !filepath.IsAbs(base) {
		home, _ := os.UserHomeDir()
		base = pathy.Join(home, ".local", "state")
	}
	return pathy.Join(base, "dayledger", "trusted")
}

// quote writes a path as Python's json.dumps does, which existing trust lists
// hold. It also keeps a newline in a path from adding more lines.
func quote(path string) string {
	var out strings.Builder
	out.WriteByte('"')
	short := map[rune]string{'"': `\"`, '\\': `\\`, '\n': `\n`, '\r': `\r`, '\t': `\t`, '\b': `\b`, '\f': `\f`}
	for i := 0; i < len(path); {
		r, size := utf8.DecodeRuneInString(path[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// Python keeps an undecodable byte as a lone surrogate.
			fmt.Fprintf(&out, `\udc%02x`, path[i])
		case short[r] != "":
			out.WriteString(short[r])
		case r >= 0x20 && r <= 0x7e:
			out.WriteRune(r)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
		i += size
	}
	out.WriteByte('"')
	return out.String()
}

func entry(dataDir string) string { return quote(pathy.Resolve(dataDir)) }

// IsTrusted reports whether the journal is on the list.
func IsTrusted(dataDir string) (bool, error) {
	content, err := os.ReadFile(file())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err == nil && !utf8.Valid(content) {
		err = errors.New("not valid UTF-8")
	}
	if err != nil {
		return false, errs.Invalid("Cannot read trust list " + file() + ": " + err.Error())
	}
	return slices.Contains(pytext.SplitLines(string(content)), entry(dataDir)), nil
}

// Add puts a journal on the list.
func Add(dataDir string) error {
	trusted, err := IsTrusted(dataDir)
	if err != nil || trusted {
		return err
	}
	path := file()
	if err := appendLine(path, entry(dataDir)); err != nil {
		return errs.Invalid("Cannot write trust list " + path + ": " + err.Error())
	}
	return nil
}

// appendLine adds one line at a time, which keeps concurrent first runs from
// losing entries.
func appendLine(path, line string) error {
	if err := pathy.MkdirPrivate(pathy.Parent(path)); err != nil {
		return err
	}
	handle, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = handle.WriteString(line + "\n")
	if closed := handle.Close(); err == nil {
		err = closed
	}
	return err
}
