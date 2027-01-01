package day_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/day"
)

func TestSubjectHeaders(t *testing.T) {
	text := "# 2026-12-28\n\n## 09:15 #1 Subject A\nx\n\n## 10:00 Big  picture\ny\n\n## 11:00 #3\nz\n"
	sections, err := day.Parse(text, today)
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]string
	for _, s := range sections {
		got = append(got, [3]string{s.Time, s.Subject, s.Body})
	}
	want := [][3]string{{"09:15", "Subject A", "x"}, {"10:00", "Big  picture", "y"}, {"11:00", "", "z"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sections = %q", got)
	}
	if again := day.Render(sections, today); again != text {
		t.Errorf("render = %q", again)
	}
	// Text after the time that is no subject stays a damaged header.
	for _, bad := range []string{"## 09:15 #tag", "## 09:15 #1 #2", "## 09:15 #12abc", "## 09:15 \x1b"} {
		_, err := day.Parse("# 2026-12-28\n\n"+bad+"\nx\n", today)
		if err == nil || !strings.Contains(err.Error(), "damaged header") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// A body line that looks like a header keeps its escape.
	escaped := "# 2026-12-28\n\n## 09:15 #1\n\\## 10:00 Subject\n"
	sections, err = day.Parse(escaped, today)
	if err != nil || sections[0].Body != "## 10:00 Subject" || day.Render(sections, today) != escaped {
		t.Errorf("%v %+v", err, sections)
	}
}

func TestGroup(t *testing.T) {
	section := func(d int, id int64, subject string) day.Section {
		return day.Section{Day: today + civil.Date(d), EntryID: id, Subject: subject, Time: "09:00"}
	}
	in := []day.Section{
		{Day: today, EntryID: day.NoID, Body: "headerless"},
		section(0, 1, "B"), section(0, 2, ""), section(0, 3, "a"), section(0, 4, "b"), section(0, 5, "A"),
		section(1, 6, "A"), section(1, 7, ""),
	}
	var got []int64
	for _, s := range day.Group(in) {
		got = append(got, s.EntryID)
	}
	// Without subject first, then by first appearance; days keep their order.
	if want := []int64{day.NoID, 2, 1, 4, 3, 5, 7, 6}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestMergeSubject(t *testing.T) {
	base := "# 2026-12-28\n\n## 09:15 #1 Home\none\n"
	mine := "# 2026-12-28\n\n## 09:15 #1 Work\none\n"
	current := "# 2026-12-28\n\n## 09:15 #1 Home\none\ntwo\n"
	merged, err := day.Merge(base, mine, current, today, false)
	if err != nil || merged != "# 2026-12-28\n\n## 09:15 #1 Work\none\ntwo\n" {
		t.Errorf("merged = %q, %v", merged, err)
	}
	// A subject changed on both sides to different values clashes.
	theirs := "# 2026-12-28\n\n## 09:15 #1 Play\none\n"
	if _, err := day.Merge(base, mine, theirs, today, false); err == nil {
		t.Error("no conflict")
	}
	found, err := day.Conflicts(base, mine, theirs, today)
	if err != nil || len(found) != 1 || found[0].EntryID != 1 {
		t.Errorf("conflicts = %+v, %v", found, err)
	}
}
