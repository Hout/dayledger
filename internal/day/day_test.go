package day_test

import (
	"reflect"
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/day"
	"github.com/Hout/dayledger/internal/golden"
)

var today, _ = civil.Parse("2026-12-28")

type conflict struct {
	EntryID int64  `json:"entry_id"`
	Theirs  string `json:"theirs"`
	Mine    string `json:"mine"`
}

func outcome(text string, err error) golden.Outcome[string] {
	if err != nil {
		return golden.Outcome[string]{Error: err.Error()}
	}
	return golden.Outcome[string]{OK: text}
}

func TestMergeLikePython(t *testing.T) {
	type mergeCase struct {
		Base, Mine, Current string
		Conflicts           golden.Outcome[[]conflict]
		Merged, Preferred   golden.Outcome[string]
	}
	for i, c := range golden.Load[mergeCase](t, "merges") {
		found, err := day.Conflicts(c.Base, c.Mine, c.Current, today)
		var got golden.Outcome[[]conflict]
		if err != nil {
			got.Error = err.Error()
		} else {
			got.OK = []conflict{}
			for _, item := range found {
				got.OK = append(got.OK, conflict(item))
			}
		}
		if !reflect.DeepEqual(got, c.Conflicts) {
			t.Fatalf("case %d conflicts = %+v, want %+v\n%q\n%q\n%q", i, got, c.Conflicts, c.Base, c.Mine, c.Current)
		}
		for preferred, want := range map[bool]golden.Outcome[string]{false: c.Merged, true: c.Preferred} {
			if got := outcome(day.Merge(c.Base, c.Mine, c.Current, today, preferred)); got != want {
				t.Fatalf("case %d merge(%v) = %+v, want %+v\n%q\n%q\n%q", i, preferred, got, want, c.Base, c.Mine, c.Current)
			}
		}
	}
}

func TestSectionsLikePython(t *testing.T) {
	type section struct {
		Time    string `json:"time"`
		EntryID int64  `json:"entry_id"`
		Body    string `json:"body"`
		Line    int    `json:"line"`
		Day     string `json:"day"`
	}
	type parsed struct {
		Sections []section
		Rendered string
	}
	type sectionCase struct {
		Text, Latest, Error string
		OK                  parsed
	}
	for _, c := range golden.Load[sectionCase](t, "sections") {
		if got := day.Latest(c.Text).String(); got != c.Latest {
			t.Errorf("Latest(%q) = %q, want %q", c.Text, got, c.Latest)
		}
		sections, err := day.Parse(c.Text, today)
		if err != nil {
			if err.Error() != c.Error {
				t.Errorf("Parse(%q): %v, want %q", c.Text, err, c.Error)
			}
			continue
		}
		got := parsed{[]section{}, day.Render(sections, today)}
		for _, s := range sections {
			got.Sections = append(got.Sections, section{s.Time, s.EntryID, s.Body, s.Line, s.Day.String()})
		}
		if c.Error != "" || !reflect.DeepEqual(got, c.OK) {
			t.Errorf("Parse(%q) = %+v, want %+v %q", c.Text, got, c.OK, c.Error)
		}
	}
}
