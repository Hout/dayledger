package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/views"
	"github.com/Hout/dayledger/internal/watch"
)

const watchPoll = time.Second

// ttySize asks the terminal for its size; tests replace it.
var ttySize = term.GetSize

// homeRelative is the journal folder as shown in the watch header, with the home
// folder as ~.
func homeRelative(path string) string {
	full := pathy.Absolute(pathy.ExpandUser(path))
	home, err := os.UserHomeDir()
	if err != nil {
		return full
	}
	if full == home {
		return "~"
	}
	if rest, found := strings.CutPrefix(full, home+string(filepath.Separator)); found {
		return pathy.Join("~", rest)
	}
	return full
}

// wrapTodo is a todo line wrapped to width, continuation lines indented to the
// text after the ID.
func (j journal) wrapTodo(row store.Todo, width int) []string {
	line := views.Clean(j.formatTodo(row))
	hang := utf8.RuneCountInString("[" + row.ID + "] ")
	wrapped := watch.Wrap(line, max(width, 2+hang+10), "  ", strings.Repeat(" ", 2+hang))
	if len(wrapped) == 0 {
		return []string{"  "}
	}
	for i, part := range wrapped {
		wrapped[i] = strings.TrimRightFunc(part, unicode.IsSpace)
	}
	return wrapped
}

// screenLine is a line of the watch screen; todo marks the first line of a todo.
type screenLine struct {
	text string
	todo bool
}

// watchLines is the watch screen, cut to height lines with a note on what was left
// out. With a width, long todos wrap there instead of being clipped.
func (j journal) watchLines(rows []store.Todo, today civil.Date, now time.Time, height, width int) []string {
	shown := []screenLine{{text: j.cfg.FmtDate(today) + " " + now.Format("15:04") + " · " +
		strconv.Itoa(len(rows)) + " open · " + homeRelative(j.cfg.DataDir)}}
	for _, group := range views.GroupOpen(rows, today) {
		if len(group.Rows) == 0 {
			continue
		}
		shown = append(shown, screenLine{}, screenLine{text: group.Title + ":"})
		for _, row := range group.Rows {
			if width == 0 {
				shown = append(shown, screenLine{"  " + j.formatTodo(row), true})
				continue
			}
			for i, part := range j.wrapTodo(row, width) {
				shown = append(shown, screenLine{part, i == 0})
			}
		}
	}
	// The last line stays empty, so that drawing never scrolls the screen.
	room := max(height-1, 3)
	if len(shown) > room {
		left := 0
		for _, line := range shown[room-1:] {
			if line.todo {
				left++
			}
		}
		shown = append(shown[:room-1], screenLine{text: "… " + strconv.Itoa(left) + " more"})
	}
	out := make([]string, len(shown))
	for i, line := range shown {
		out[i] = views.Clean(line.text)
	}
	return out
}

// terminalSize is the size of the terminal behind stream. COLUMNS and LINES only
// fill in what it cannot tell, so that they never hide a resize.
func terminalSize(stream any) (width, height int) {
	if file, ok := stream.(*os.File); ok {
		if w, h, err := ttySize(int(file.Fd())); err == nil {
			width, height = w, h
		}
	}
	if width <= 0 {
		width = sizeFromEnv("COLUMNS", 80)
	}
	if height <= 0 {
		height = sizeFromEnv("LINES", 24)
	}
	return width, height
}

func sizeFromEnv(name string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return fallback
}

// screen is the watch screen, reading through the feed.
func (j journal) screen(cmd *cobra.Command, feed *store.Feed) watch.Screen {
	return watch.Screen{
		Version: feed.Version,
		Today:   j.today,
		Size:    func() (int, int) { return terminalSize(j.out.to) },
		Lines: func(today civil.Date, width, height int) ([]string, error) {
			current := j
			current.store = feed.Store
			if err := feed.Store.CheckSchema(); err != nil {
				return nil, err
			}
			q, err := current.todoQuery(cmd, "open", today)
			if err != nil {
				return nil, err
			}
			rows, err := feed.Store.ListTodos(q)
			if err != nil {
				return nil, err
			}
			if !flagSet(cmd, "wrap") {
				width = 0
			}
			return current.watchLines(rows, today, clock.Now().In(j.cfg.Zone), height, width), nil
		},
	}
}

func (j journal) watchTodos(cmd *cobra.Command) error {
	// Bad options fail here, before the screen is taken over.
	if _, err := j.todoQuery(cmd, "open", j.today()); err != nil {
		return err
	}
	feed, err := store.NewFeed(j.store.Path)
	if err != nil {
		return err
	}
	defer func() { _ = feed.Close() }()
	// Closing the terminal or a plain kill ends the watch like Ctrl-C.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return watch.Run(ctx, j.screen(cmd, feed), j.out, watchPoll)
}
