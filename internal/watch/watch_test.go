package watch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/golden"
)

func TestWrapLikePython(t *testing.T) {
	type wrapCase struct {
		Text        string
		Width, Hang int
		Lines       []string
	}
	for _, c := range golden.Load[wrapCase](t, "wraps") {
		got := Wrap(c.Text, c.Width, "  ", strings.Repeat(" ", c.Hang))
		if !slices.Equal(got, c.Lines) {
			t.Errorf("Wrap(%q, %d, %d) = %q, want %q", c.Text, c.Width, c.Hang, got, c.Lines)
		}
	}
}

func TestRunDrawsOnChange(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	versions := []string{"a", "a", "b", "b"}
	polls, drawn := 0, 0
	var out strings.Builder
	screen := Screen{
		Version: func() (string, error) {
			if polls++; polls == len(versions) {
				cancel()
			}
			return versions[polls-1], nil
		},
		Today: func() civil.Date { return 1 },
		Size:  func() (int, int) { return 80, 24 },
		Lines: func(civil.Date, int, int) ([]string, error) { drawn++; return []string{"x", "y"}, nil },
	}
	if err := Run(ctx, screen, &out, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if drawn != 2 || !strings.HasPrefix(out.String(), enter) || !strings.HasSuffix(out.String(), leave) ||
		!strings.Contains(out.String(), "x"+clearLine+"\ny") {
		t.Errorf("drawn %d: %q", drawn, out.String())
	}
}

func TestRunLeavesTheScreenOnError(t *testing.T) {
	broken := errors.New("broken")
	for _, screen := range []Screen{
		{Version: func() (string, error) { return "", broken }},
		{
			Version: func() (string, error) { return "a", nil },
			Today:   func() civil.Date { return 1 },
			Size:    func() (int, int) { return 1, 1 },
			Lines:   func(civil.Date, int, int) ([]string, error) { return nil, broken },
		},
	} {
		var out strings.Builder
		err := Run(context.Background(), screen, &out, time.Millisecond)
		if !errors.Is(err, broken) || !strings.HasSuffix(out.String(), leave) {
			t.Error(err, out.String())
		}
	}
}
