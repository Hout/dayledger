package day_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/day"
)

func TestSubjectHeaders(t *testing.T) {
	text := "# 2026-12-28\n\n## Subject A\n\n### 09:15 #1\nx\n\n## Big  picture\n\n### 10:00\ny\n\n## 11:00 #3\nz\n"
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
	for _, bad := range []string{"## 09:15 #tag", "## 09:15 #1 Subject A", "## 09:15 #12abc", "## 09:15 \x1b", "## #1", "## 10:00 Garage", "### 09:15 x"} {
		_, err := day.Parse("# 2026-12-28\n\n"+bad+"\nx\n", today)
		if err == nil || !strings.Contains(err.Error(), "damaged header") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// A body line that looks like a header keeps its escape.
	escaped := "# 2026-12-28\n\n## 09:15 #1\n\\## Subject\n"
	sections, err = day.Parse(escaped, today)
	if err != nil || sections[0].Body != "## Subject" || day.Render(sections, today) != escaped {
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
	base := "# 2026-12-28\n\n## Home\n\n### 09:15 #1\none\n"
	mine := "# 2026-12-28\n\n## Work\n\n### 09:15 #1\none\n"
	current := "# 2026-12-28\n\n## Home\n\n### 09:15 #1\none\ntwo\n"
	merged, err := day.Merge(base, mine, current, today, false)
	if err != nil || merged != "# 2026-12-28\n\n## Work\n\n### 09:15 #1\none\ntwo\n" {
		t.Errorf("merged = %q, %v", merged, err)
	}
	// A subject changed on both sides to different values clashes.
	theirs := "# 2026-12-28\n\n## Play\n\n### 09:15 #1\none\n"
	if _, err := day.Merge(base, mine, theirs, today, false); err == nil {
		t.Error("no conflict")
	}
	found, err := day.Conflicts(base, mine, theirs, today)
	if err != nil || len(found) != 1 || found[0].EntryID != 1 {
		t.Errorf("conflicts = %+v, %v", found, err)
	}
}

func TestHeadingRules(t *testing.T) {
	text := "# 2026-12-28\n\n## Empty\n\n## Home\n\n### 09:00 #1\na\n\n## 10:00 #2\nb\n\n### 11:00 #3\nc\n\n## home\n\n### 12:00 #4\nd\n"
	sections, err := day.Parse(text, today)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range sections {
		got = append(got, s.Time+"/"+s.Subject)
	}
	// An empty heading is dropped; a "##" entry ends its group, so #3 has none.
	if want := []string{"09:00/Home", "10:00/", "11:00/", "12:00/home"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sections = %q", got)
	}
	// Rendering writes "###" only under a heading, and one heading per run.
	want := "# 2026-12-28\n\n## Home\n\n### 09:00 #1\na\n\n## 10:00 #2\nb\n\n## 11:00 #3\nc\n\n## home\n\n### 12:00 #4\nd\n"
	if got := day.Render(sections, today); got != want {
		t.Errorf("render = %q", got)
	}
	// Grouping joins the two headings, ignoring case.
	grouped := day.Render(day.Group(sections), today)
	if strings.Count(strings.ToLower(grouped), "## home") != 1 {
		t.Errorf("grouped = %q", grouped)
	}
}
