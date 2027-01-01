package pytext_test

import (
	"slices"
	"testing"

	"github.com/Hout/dayledger/internal/golden"
	"github.com/Hout/dayledger/internal/pytext"
)

func TestLikePython(t *testing.T) {
	type textCase struct {
		Text, Strip, Lower, Casefold, Repr string
		Lines                              []string
	}
	for _, c := range golden.Load[textCase](t, "text") {
		if got := pytext.SplitLines(c.Text); !slices.Equal(got, c.Lines) {
			t.Errorf("SplitLines(%q) = %q, want %q", c.Text, got, c.Lines)
		}
		for name, pair := range map[string][2]string{
			"Strip":    {pytext.Strip(c.Text), c.Strip},
			"Lower":    {pytext.Lower(c.Text), c.Lower},
			"Casefold": {pytext.Casefold(c.Text), c.Casefold},
			"Repr":     {pytext.Repr(c.Text), c.Repr},
		} {
			if pair[0] != pair[1] {
				t.Errorf("%s(%q) = %q, want %q", name, c.Text, pair[0], pair[1])
			}
		}
	}
}
