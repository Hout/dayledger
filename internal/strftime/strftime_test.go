package strftime_test

import (
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/golden"
	"github.com/Hout/dayledger/internal/strftime"
)

const iso = "2006-01-02T15:04:05.999999"

func TestLikePython(t *testing.T) {
	type formatCase struct{ Format, Moment, Out, Text, Parsed string }
	for _, c := range golden.Load[formatCase](t, "formats") {
		moment, err := time.Parse(iso, c.Moment)
		if err != nil {
			t.Fatal(err)
		}
		if got := strftime.Format(moment, c.Format); got != c.Out {
			t.Errorf("Format(%s, %q) = %q, want %q", c.Moment, c.Format, got, c.Out)
		}
		got := ""
		if parsed, err := strftime.Parse(c.Text, c.Format); err == nil {
			got = parsed.Format(iso)
		}
		if got != c.Parsed {
			t.Errorf("Parse(%q, %q) = %q, want %q", c.Text, c.Format, got, c.Parsed)
		}
	}
}

func TestUnsupportedDirectives(t *testing.T) {
	for _, format := range []string{"%Q", "%P", "%s", "%5Y", "%Ey", "%^a", "%", "%-a"} {
		if strftime.Validate(format) == nil {
			t.Errorf("Validate(%q) passed", format)
		}
		if got := strftime.Format(time.Now(), format); got != format {
			t.Errorf("Format with %q = %q", format, got)
		}
	}
}
