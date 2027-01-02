package parse_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Hout/dayledger/internal/golden"
	"github.com/Hout/dayledger/internal/parse"
)

type todo struct {
	Line int    `json:"line_index"`
	ID   string `json:"id"`
	Text string `json:"text"`
}

type entryCase struct {
	Text, Annotated, Renamed string
	Tags, Ignored            []string
	Todos                    []todo
	Closings                 []parse.Closing
	Blockers                 []parse.Blocker
	Fields                   []golden.Outcome[[]string]
}

func check(t *testing.T, text, name string, got, want any) {
	t.Helper()
	// An empty list and a missing one are the same.
	a, b := reflect.ValueOf(got), reflect.ValueOf(want)
	if a.Kind() == reflect.Slice && a.Len() == 0 && b.Len() == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s of %q = %#v, want %#v", name, text, got, want)
	}
}

func TestLikePython(t *testing.T) {
	for _, c := range golden.Load[entryCase](t, "entries") {
		entry := parse.Text(c.Text)
		var todos []todo
		assigned, texts := map[int]string{}, map[int]string{}
		for n, item := range entry.Todos {
			todos = append(todos, todo(item))
			assigned[item.Line] = "261228-" + string(rune('7'+n))
			if n == 0 {
				texts[item.Line] = "new"
			}
			var got golden.Outcome[[]string]
			if f, err := parse.SplitFields(item.Text); err != nil {
				got.Error = err.Error()
			} else {
				got.OK = []string{f.Text, f.Due, f.Priority, f.Plan}
			}
			check(t, item.Text, "SplitFields", got, c.Fields[n])
		}
		check(t, c.Text, "tags", entry.Tags, c.Tags)
		check(t, c.Text, "todos", todos, c.Todos)
		check(t, c.Text, "closings", entry.Closings, c.Closings)
		check(t, c.Text, "blockers", entry.Blockers, c.Blockers)
		check(t, c.Text, "ignored", parse.Ignored(c.Text, ""), c.Ignored)
		check(t, c.Text, "annotated", parse.Annotate(c.Text, assigned, texts), c.Annotated)
		check(t, c.Text, "renamed", parse.RenameTag(c.Text, "car", "bus"), c.Renamed)
	}
}

func TestNames(t *testing.T) {
	if tag, err := parse.NormalizeTag("#Café"); err != nil || tag != "café" {
		t.Errorf("NormalizeTag = %q, %v", tag, err)
	}
	if _, err := parse.NormalizeTag("a b"); err == nil {
		t.Error("a name with a space passed")
	}
	if got := parse.Ignored("  TODO: a\n  TODO: a", "  TODO: a"); !slices.Equal(got, []string{"TODO: a"}) {
		t.Errorf("Ignored = %q", got)
	}
	if parse.IgnoredWarning("x") == "" {
		t.Error("no warning")
	}
}

func TestIDsTakeASCIIDigitsOnly(t *testing.T) {
	text := "TODO[261228-1١]: a\nDONE[２６１２２８-1]\nBLOCKED[261228-١]: b"
	entry := parse.Text(text)
	if len(entry.Todos)+len(entry.Closings)+len(entry.Blockers) != 0 {
		t.Errorf("Text(%q) = %#v, want plain text", text, entry)
	}
}

func TestSubjectsRefuseLineSeparators(t *testing.T) {
	// Python splits lines at these too, so a heading would break in two.
	for _, name := range []string{"Home\u2028office", "Home\u2029office", "Home\noffice", "Home\u0085office"} {
		if _, err := parse.NormalizeSubject(name); err == nil {
			t.Errorf("NormalizeSubject(%q) accepted a line break", name)
		}
	}
	if got, err := parse.NormalizeSubject(" Home office "); err != nil || got != "Home office" {
		t.Errorf("NormalizeSubject = %q, %v", got, err)
	}
}
