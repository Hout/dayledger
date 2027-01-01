// Package watch is a full-screen list that redraws when the journal changes.
package watch

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/Hout/dayledger/internal/civil"
)

const (
	// Alternate screen, no line wrap (the terminal clips long lines), cursor hidden.
	enter     = "\x1b[?1049h\x1b[?7l\x1b[?25l"
	leave     = "\x1b[?25h\x1b[?7h\x1b[?1049l"
	home      = "\x1b[H"
	clearLine = "\x1b[K"
	// Clear everything below the cursor.
	clearBelow = "\x1b[J"
)

// Screen is what decides when to draw, and what.
type Screen struct {
	// Version changes when the journal does.
	Version func() (string, error)
	Today   func() civil.Date
	Size    func() (width, height int)
	// Lines must return text that is safe to print.
	Lines func(today civil.Date, width, height int) ([]string, error)
}

type state struct {
	version       string
	today         civil.Date
	width, height int
}

// Run draws the screen now and whenever the version, the day or the size changes,
// until ctx is done. The version is read before the query, so a commit in between
// draws once more instead of being missed.
func Run(ctx context.Context, screen Screen, out io.Writer, poll time.Duration) error {
	if _, err := io.WriteString(out, enter); err != nil {
		return err
	}
	defer func() { _, _ = io.WriteString(out, leave) }()
	var last *state
	for ctx.Err() == nil {
		version, err := screen.Version()
		if err != nil {
			return err
		}
		now := state{version: version, today: screen.Today()}
		now.width, now.height = screen.Size()
		if last == nil || *last != now {
			last = &now
			lines, err := screen.Lines(now.today, now.width, now.height)
			if err != nil {
				return err
			}
			_, err = io.WriteString(out, home+strings.Join(lines, clearLine+"\n")+clearLine+clearBelow)
			if err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
	return nil
}
