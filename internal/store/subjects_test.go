package store_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
)

func (j journal) addSubject(subject, text string) int64 {
	j.t.Helper()
	entry := parse.Text(text)
	entry.Subject = subject
	return must(j.AddEntry(j.cfg, entry, now, today, nil))(j.t).EntryID
}

var entryLine = regexp.MustCompile(`^##+ [0-9]{1,2}:[0-9]{2}(?: (#[0-9]+))?$`)

// order is the entries of a day text as "#ID Subject", the subject being the
// heading an entry is under.
func order(text string) []string {
	var out []string
	subject := ""
	for _, line := range strings.Split(text, "\n") {
		if found := entryLine.FindStringSubmatch(line); found != nil {
			if strings.HasPrefix(line, "## ") {
				subject = ""
			}
			out = append(out, strings.TrimSpace(found[1]+" "+subject))
		} else if name, ok := strings.CutPrefix(line, "## "); ok {
			subject = name
		}
	}
	return out
}

func TestSubjectsGroupTheDay(t *testing.T) {
	j := open(t)
	j.addSubject("Subject A", "one")
	j.addSubject("", "two")
	j.addSubject("Subject B", "three")
	// The first spelling wins.
	j.addSubject("  subject a ", "four")
	if got := j.entry(4).Subject; got != "Subject A" {
		t.Errorf("subject = %q", got)
	}
	text := must(j.DayText(j.cfg, today, 0))(t)
	want := []string{"#2", "#1 Subject A", "#4 Subject A", "#3 Subject B"}
	if got := order(text); !slices.Equal(got, want) {
		t.Errorf("order = %q\n%s", got, text)
	}
	got := must(j.ListEntries(store.EntryQuery{Subject: "SUBJECT a"}))(t)
	if len(got) != 2 || got[0].ID != 4 {
		t.Errorf("filter: %+v", got)
	}
	subjects := must(j.Subjects())(t)
	if len(subjects) != 2 || subjects[0].Subject != "Subject A" || subjects[0].Count != 2 {
		t.Errorf("subjects = %+v", subjects)
	}
}

func TestSubjectInDayText(t *testing.T) {
	j := open(t)
	j.addSubject("Subject A", "one")
	j.addSubject("", "two")
	base := must(j.DayText(j.cfg, today, 0))(t)
	save := func(text string) {
		t.Helper()
		_, err := j.SaveDay(j.cfg, store.DaySave{Day: today, Text: text, Base: base, Now: now})
		ok(t, err)
		base = must(j.DayText(j.cfg, today, 0))(t)
	}
	j.roundTrip("set in day text", func() {
		save(strings.Replace(base, "## 11:00 #2\n", "## subject a\n\n### 11:00 #2\n", 1))
	})
	if got := order(base); !slices.Equal(got, []string{"#1 Subject A", "#2 Subject A"}) {
		t.Errorf("order = %q", got)
	}
	// A new section takes a subject, and one that loses it is without.
	save(strings.Replace(base, "## Subject A\n\n### 11:00 #1\none\n\n", "## 11:00 #1\none\n\n## Subject A\n\n", 1) + "\n## Subject C\n\n### 13:00\nthree\n")
	if got := order(base); !slices.Equal(got, []string{"#1", "#2 Subject A", "#3 Subject C"}) {
		t.Errorf("order = %q", got)
	}
	if got := j.entry(3).Subject; got != "Subject C" {
		t.Errorf("new entry subject = %q", got)
	}
	if got := j.entry(1).Subject; got != "" {
		t.Errorf("removed subject = %q", got)
	}
}

func TestSubjectEdit(t *testing.T) {
	j := open(t)
	id := j.addSubject("", "one")
	set := func(subject string) error {
		_, err := j.EditEntry(j.cfg, id, store.EntryEdit{Subject: &subject, Now: now, Today: today})
		return err
	}
	j.roundTrip("set", func() { ok(t, set("Home")) })
	ok(t, set("Home"))
	j.roundTrip("clear", func() { ok(t, set("")) })
	for _, bad := range []string{"#12", "a\nb", "a\x1bb", strings.Repeat("x", parse.MaxSubject+1)} {
		fails(t, set(bad), errs.Input, "ubject")
	}
}
