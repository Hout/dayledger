package store_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/todos"
)

var (
	now      = time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	today, _ = civil.Parse("2026-12-28")
)

func date(text string) civil.Date {
	day, _ := civil.Parse(text)
	return day
}

func must[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fails(t *testing.T, err error, kind errs.Kind, message string) {
	t.Helper()
	if err == nil || !errs.Is(err, kind) || !strings.Contains(err.Error(), message) {
		t.Errorf("error = %v, want kind %d with %q", err, kind, message)
	}
}

type journal struct {
	*store.Store
	cfg config.Config
	t   *testing.T
}

func open(t *testing.T) journal {
	t.Helper()
	cfg := config.Default(t.TempDir())
	s := must(store.Connect(filepath.Join(cfg.DataDir, "dayledger.db")))(t)
	t.Cleanup(func() { _ = s.Close() })
	ok(t, s.Init())
	return journal{s, cfg, t}
}

func (j journal) add(text string) store.Added {
	j.t.Helper()
	return must(j.AddEntry(j.cfg, parse.Text(text), now, today, nil))(j.t)
}

func (j journal) todo(id string) store.Todo {
	j.t.Helper()
	return must(j.Todo(id, false))(j.t)
}

func (j journal) entry(id int64) store.Entry {
	j.t.Helper()
	return must(j.Entry(id, true))(j.t)
}

func (j journal) edit(id string, edit store.TodoEdit) error {
	edit.Now, edit.Today = now, today
	_, _, err := j.EditTodo(j.cfg, id, edit)
	return err
}

func text(s string) *string { return &s }

func ids(rows []store.Todo) []string {
	var out []string
	for _, row := range rows {
		out = append(out, row.ID)
	}
	return out
}

func TestAddAndList(t *testing.T) {
	j := open(t)
	added := j.add("Bus #Bus Café\nTODO: call #car prio:high due:2026-12-30\nTODO[261228-7]: seven\nTODO: eight")
	if got := ids(added.Todos); !slices.Equal(got, []string{"261228-8", "261228-7", "261228-9"}) {
		t.Errorf("ids = %v", got)
	}
	first := added.Todos[0]
	if first.Text != "call #car" || first.Due != "2026-12-30" || first.Scheduled != "2026-12-30" || first.Priority != "high" {
		t.Errorf("todo = %+v", first)
	}
	j.add("plain")
	for match, want := range map[string]int{"CAFÉ": 1, "call": 1, "%": 0, "plain": 1} {
		m := must(store.NewMatch(&match, nil, nil, false))(t)
		if got := must(j.ListEntries(store.EntryQuery{Match: m}))(t); len(got) != want {
			t.Errorf("search %q: %d", match, len(got))
		}
	}
	m := must(store.NewMatch(nil, []string{"#BUS", "bus"}, []string{"none"}, false))(t)
	if got := must(j.ListEntries(store.EntryQuery{Match: m, On: today, After: "2026-01-01T00:00:00Z", Before: "2027-01-01T00:00:00Z"}))(t); len(got) != 1 {
		t.Error(got)
	}
	untagged := must(store.NewMatch(nil, nil, nil, true))(t)
	if got := must(j.EntryTimes(store.EntryQuery{Match: untagged, After: "2026-01-01T00:00:00Z", Before: "2027-01-01T00:00:00Z"}))(t); len(got) != 1 {
		t.Error(got)
	}
	_, err := store.NewMatch(nil, []string{"a"}, nil, true)
	fails(t, err, errs.Input, "untagged")
	tags := must(j.AllTags())(t)
	if len(tags) != 2 || tags[0].Count != 1 {
		t.Error(tags)
	}
	list := must(j.ListTodos(store.TodoQuery{Status: "open", Priority: "high", DueBefore: date("2027-01-01"), DueAfter: today, Match: must(store.NewMatch(text("car"), nil, nil, false))(t)}))(t)
	if len(list) != 1 {
		t.Error(list)
	}
	if got := must(j.ListTodos(store.TodoQuery{NoDue: true, Limit: 1}))(t); len(got) != 1 {
		t.Error(got)
	}
	if got := must(j.ListTodos(store.TodoQuery{Overdue: true, Today: date("2027-01-01")}))(t); len(got) != 1 {
		t.Error(got)
	}
	if got := must(j.ListTodos(store.TodoQuery{Slipped: true, Today: date("2027-01-01")}))(t); len(got) != 2 {
		t.Error(ids(got))
	}
	_, err = j.ListTodos(store.TodoQuery{Overdue: true})
	fails(t, err, errs.Input, "requires today")
	_, err = j.ListTodos(store.TodoQuery{Slipped: true})
	fails(t, err, errs.Input, "requires today")
	if got := must(j.TodosPlanned(today, date("2027-01-10"), store.Match{}))(t); len(got) != 3 {
		t.Error(ids(got))
	}
	export := must(j.ExportMarkdown(j.cfg))(t)
	if !strings.Contains(export, "| 261228-8 | open | 2026-12-30 |") || !strings.HasPrefix(export, "# 2026-12-28\n\n## #1 ") {
		t.Error(export)
	}
}

func TestAddRejects(t *testing.T) {
	j := open(t)
	j.add("TODO: one")
	for body, message := range map[string]string{
		"TODO[261228-1]: again":                  "already exists",
		"TODO[261228-2]: a\nTODO[261228-2]: b":   "Duplicate",
		"TODO[261227-2]: a":                      "does not match",
		"TODO: due:fri":                          "no text",
		"TODO: a prio:x":                         "Invalid priority",
		"TODO: a due:x":                          "Invalid due:x",
		"TODO: a plan:x":                         "Invalid plan:x",
		"TODO: a due:today plan:tomorrow":        "after due date",
		"TODO: a due:today due:today":            "twice",
		"BLOCKED[261228-1]":                      "needs a reason",
		"DONE[261228-1]\nBLOCKED[261228-1]: why": "two status lines",
		"DONE[261228-1]\nCLOSE[261228-1]":        "closed twice",
	} {
		_, err := j.AddEntry(j.cfg, parse.Text(body), now, today, nil)
		fails(t, err, errs.Input, message)
	}
	_, err := j.AddEntry(j.cfg, parse.Text("DONE[261228-9]"), now, today, nil)
	fails(t, err, errs.NotFound, "261228-9")
	if got := must(j.ListEntries(store.EntryQuery{}))(t); len(got) != 1 {
		t.Error("a refused entry was stored")
	}
}

func TestTodoEdits(t *testing.T) {
	j := open(t)
	j.add("TODO: one #a\nTODO: two due:2026-12-30")
	ok(t, j.edit("261228-1", store.TodoEdit{Priority: "low", Text: text(" one #b "), Note: text("n")}))
	if got := j.entry(1).Body; !strings.Contains(got, "TODO[261228-1]: one #b") {
		t.Error(got)
	}
	ok(t, j.edit("261228-1", store.TodoEdit{Block: text("waiting")}))
	if since := must(j.BlockedSince("261228-1"))(t); since == "" {
		t.Error("no block date")
	}
	if got := must(j.ListTodos(store.TodoQuery{Blocked: true}))(t); len(got) != 1 || got[0].BlockedSince == "" {
		t.Error(got)
	}
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "done", Note: text("finished\nwell")}))
	if got := j.entry(2).Body; got != "DONE[261228-1]: finished well" {
		t.Error(got)
	}
	if got := must(j.ListTodos(store.TodoQuery{Completed: true, CompletedAfter: "2026-01-01T00:00:00Z", CompletedBefore: "2027-01-01T00:00:00Z"}))(t); len(got) != 1 || got[0].CompletedAt == "" {
		t.Error(got)
	}
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "open"}))

	shift := must(todos.NewShift("1w", 1))(t)
	ok(t, j.edit("261228-2", store.TodoEdit{Due: store.DateChange{Shift: shift}, Plan: store.DateChange{Shift: shift}}))
	if got := j.todo("261228-2"); got.Due != "2027-01-06" || got.Scheduled != "2027-01-06" {
		t.Error(got)
	}
	ok(t, j.edit("261228-2", store.TodoEdit{Due: store.DateChange{Auto: true}, Plan: store.DateChange{Auto: true}}))
	if got := j.todo("261228-2"); got.Due != "" || got.Scheduled != "2026-12-30" {
		t.Error(got)
	}
	ok(t, j.edit("261228-2", store.TodoEdit{Plan: store.DateChange{None: true}}))
	fails(t, j.edit("261228-2", store.TodoEdit{Plan: store.DateChange{Shift: shift}}), errs.Input, "no planned or due date")
	fails(t, j.edit("261228-2", store.TodoEdit{Due: store.DateChange{Shift: shift}}), errs.Input, "no due date")
	for message, edit := range map[string]store.TodoEdit{
		"cannot be empty":  {Text: text(" ")},
		"single line":      {Text: text("a\nb")},
		"at once":          {Block: text("x"), Unblock: true},
		"needs a reason":   {Block: text(" ")},
		"must be a single": {Block: text("a\nb")},
		"is not open":      {Block: text("x"), Status: "done"},
		"Note cannot":      {Note: text(" ")},
		"after due date":   {Due: store.DateChange{Day: today}, Plan: store.DateChange{Day: today + 1}},
	} {
		fails(t, j.edit("261228-2", edit), errs.Input, message)
	}
	fails(t, j.edit("261228-2", store.TodoEdit{BaseText: text("other")}), errs.Conflict, "changed since")
	events := must(j.History("261228-1"))(t)
	if len(events) < 8 || events[0].Action != "created" {
		t.Error(events)
	}
	_, err := j.History("x")
	fails(t, err, errs.NotFound, "No todo 'x'")
}

func TestResolveAndMentions(t *testing.T) {
	j := open(t)
	j.add("TODO: one")
	j.add("about 261228-1, not 1261228-1\nTODO: follow up 261228-1\nTODO: x 261228-10")
	for query, want := range map[string]string{" 261228-1 ": "261228-1", "261228-2": "261228-2"} {
		if got := must(j.ResolveTodoID(query))(t); got != want {
			t.Error(got)
		}
	}
	for query, kind := range map[string]errs.Kind{"": errs.Input, "261228": errs.Ambiguous, "9": errs.NotFound} {
		_, err := j.ResolveTodoID(query)
		fails(t, err, kind, "")
	}
	mentions := must(j.TodoMentions("261228-1"))(t)
	var kinds []string
	for _, m := range mentions {
		kinds = append(kinds, m.Kind)
	}
	if !slices.Equal(kinds, []string{"origin", "entry", "todo"}) {
		t.Error(kinds)
	}
	must(j.DeleteEntry(1))(t)
	_, err := j.ResolveTodoID("261228-1")
	fails(t, err, errs.NotFound, "No todo matching")
}

func TestDeleteRestore(t *testing.T) {
	j := open(t)
	j.add("TODO: one")
	if hidden := must(j.DeleteEntry(1))(t); hidden != 1 {
		t.Error(hidden)
	}
	_, err := j.DeleteEntry(1)
	fails(t, err, errs.NotFound, "No entry #1")
	if got := must(j.DeletedEntries(0))(t); len(got) != 1 || got[0].DeletedAt == "" {
		t.Error(got)
	}
	if shown := must(j.RestoreEntry(1))(t); shown != 1 {
		t.Error(shown)
	}
	_, err = j.RestoreEntry(1)
	fails(t, err, errs.Input, "is not deleted")
	_, err = j.Entry(0, false)
	fails(t, err, errs.NotFound, "No entry #0")
}

func TestEntryEdits(t *testing.T) {
	j := open(t)
	j.add("prose\nTODO: keep due:2026-12-30\nTODO: second")
	edit := func(e store.EntryEdit) (store.Edited, error) {
		e.Now, e.Today = now, today
		return j.EditEntry(j.cfg, 1, e)
	}
	got := must(edit(store.EntryEdit{Text: text("new #tag")}))(t)
	if !got.Changed || j.entry(1).Body != "new #tag\nTODO[261228-1]: keep\nTODO[261228-2]: second" {
		t.Errorf("%q", j.entry(1).Body)
	}
	if got := must(edit(store.EntryEdit{Text: text("new #tag")}))(t); got.Changed {
		t.Error("unchanged text changed something")
	}
	_, err := edit(store.EntryEdit{Text: text("TODO: x")})
	fails(t, err, errs.Input, "cannot be added")
	_, err = edit(store.EntryEdit{Text: text(" ")})
	fails(t, err, errs.Input, "cannot be empty")
	_, err = edit(store.EntryEdit{At: text("2026-12-29 10:00")})
	fails(t, err, errs.Input, "local date")
	must(edit(store.EntryEdit{At: text("2026-12-28 10:00"), TZ: text("Asia/Tokyo")}))(t)
	if row := j.entry(1); row.CreatedAt != "2026-12-28T01:00:00Z" || row.TZ != "Asia/Tokyo" {
		t.Error(row)
	}

	base := func() string {
		return must(store.EditorBody(j.cfg, j.entry(1).Body, must(j.EntryTodos(1))(t)))(t)
	}
	stale := base()
	if !strings.Contains(stale, "keep due:2026-12-30 plan:2026-12-30") {
		t.Error(stale)
	}
	changed := strings.Replace(stale, "due:2026-12-30 plan:2026-12-30", "prio:HIGH", 1) + "\nTODO: third"
	got = must(edit(store.EntryEdit{Text: &changed, EditorBase: &stale}))(t)
	if first := j.todo("261228-1"); first.Due != "" || first.Scheduled != "" || first.Priority != "high" || len(got.Todos) != 2 {
		t.Errorf("%+v %v", first, got.Todos)
	}
	_, err = edit(store.EntryEdit{Text: &changed, EditorBase: &stale})
	fails(t, err, errs.Conflict, "changed while")

	current := base()
	lines := strings.Split(current, "\n")
	without := strings.Join(slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return strings.Contains(l, "261228-2") }), "\n")
	_, err = edit(store.EntryEdit{Text: &without, EditorBase: &current})
	fails(t, err, errs.Input, "is missing")
	for message, body := range map[string]string{
		"duplicate todo ID": current + "\nTODO[261228-2]: again",
		"not in this entry": current + "\nTODO[261228-9]: other",
		"has no text":       strings.Replace(current, "second", "due:today", 1),
		"Invalid priority":  strings.Replace(current, "second", "second prio:x", 1),
	} {
		_, err = edit(store.EntryEdit{Text: &body, EditorBase: &current})
		fails(t, err, errs.Input, message)
	}
	unnamed := strings.Replace(current, "TODO[261228-2]:", "TODO:", 1)
	must(edit(store.EntryEdit{Text: &unnamed, EditorBase: &current}))(t)
	current = base()
	closed := without + "\nCANCELLED[261228-2]: no"
	got = must(edit(store.EntryEdit{Text: &closed, EditorBase: &current}))(t)
	if j.todo("261228-2").Status != "cancelled" || len(got.Closed) != 1 {
		t.Error(got)
	}
}

func TestBlockerLinesInEdits(t *testing.T) {
	j := open(t)
	j.add("TODO: one")
	j.add("x")
	set := func(body, reason string) {
		t.Helper()
		current := j.entry(2).Body
		_, err := j.EditEntry(j.cfg, 2, store.EntryEdit{Text: &body, EditorBase: &current, Now: now, Today: today})
		ok(t, err)
		if got := j.todo("261228-1").Blocked; got != reason {
			t.Errorf("after %q: %q, want %q", body, got, reason)
		}
	}
	set("BLOCKED[261228-1]: a", "a")
	set("BLOCKED[261228-1]: b", "b")
	set("BLOCKED[261228-1]: b\nUNBLOCKED[261228-1]", "")
	set("BLOCKED[261228-1]: c\nUNBLOCKED[261228-1]", "")
	set("BLOCKED[261228-1]: c\nUNBLOCKED[261228-1]: note", "")
}

func TestPlanAndPostpone(t *testing.T) {
	j := open(t)
	j.cfg.MaxPerWorkday = 1
	j.add("TODO: a\nTODO: b\nTODO: c due:2026-12-30")
	over := must(j.OverloadedDays(j.cfg, today))(t)
	if len(over) != 1 || over[0].Count != 3 {
		t.Error(over)
	}
	if load := must(j.WorkdayLoads(j.cfg, today))(t); load[date("2026-12-30")] != 3 {
		t.Error(load)
	}
	plan := must(j.Reschedule(j.cfg, today, store.RescheduleOptions{}))(t)
	if len(plan.Moves) != 2 || j.todo("261228-1").Scheduled != "2026-12-30" {
		t.Error(plan.Moves)
	}
	refuse := errs.Inputf("no")
	_, err := j.Reschedule(j.cfg, today, store.RescheduleOptions{Apply: true, Check: func(todos.Plan) error { return refuse }})
	if !errors.Is(err, refuse) {
		t.Error(err)
	}
	must(j.Reschedule(j.cfg, today, store.RescheduleOptions{Apply: true}))(t)
	if j.todo("261228-1").Scheduled == "2026-12-30" {
		t.Error("not moved")
	}
	old, to, err := j.PostponeTodo(j.cfg, "261228-2", store.Postpone{Today: today})
	ok(t, err)
	if to <= old {
		t.Error(old, to)
	}
	var notes []string
	_, _, err = j.PostponeTodo(j.cfg, "261228-2", store.Postpone{Today: today, By: must(todos.NewShift("1d", -1))(t), Notes: &notes})
	ok(t, err)
	_, _, err = j.PostponeTodo(j.cfg, "261228-2", store.Postpone{Today: today, To: date("2027-02-01")})
	ok(t, err)
	_, _, err = j.PostponeTodo(j.cfg, "261228-2", store.Postpone{Today: today, To: today - 1})
	fails(t, err, errs.Input, "past date")
	_, _, err = j.PostponeTodo(j.cfg, "261228-3", store.Postpone{Today: today})
	fails(t, err, errs.Input, "No free workday")
	ok(t, j.edit("261228-3", store.TodoEdit{Status: "done"}))
	_, _, err = j.PostponeTodo(j.cfg, "261228-3", store.Postpone{Today: today})
	fails(t, err, errs.Input, "is not open")
	j.cfg.MaxPerWorkday = 0
	if got := must(j.OverloadedDays(j.cfg, today))(t); got != nil {
		t.Error(got)
	}
}

func TestSaveDay(t *testing.T) {
	j := open(t)
	j.add("first\nTODO: one")
	dated := store.Dated{}
	base := must(j.DayText(j.cfg, today, 0))(t)
	save := func(body string, extra store.DaySave) (store.DayResult, error) {
		extra.Day, extra.Text, extra.Now, extra.Dated = today, body, now, dated
		if extra.Base == "" {
			extra.Base = base
		}
		return j.SaveDay(j.cfg, extra)
	}
	edited := strings.Replace(base, "first", "changed", 1) + "\n## 13:00\nsecond\nTODO: two due:tomorrow\n"
	result, err := save(edited, store.DaySave{})
	ok(t, err)
	if !slices.Equal(result.Added, []int64{2}) || !slices.Equal(result.Updated, []int64{1}) || len(result.Todos) != 1 {
		t.Errorf("%+v", result)
	}
	_, err = save(edited, store.DaySave{})
	fails(t, err, errs.Conflict, "changed elsewhere")
	base = must(j.DayText(j.cfg, today, 0))(t)

	for message, body := range map[string]string{
		"Section at line":         base + "\n## 14:00\nTODO: x due:x\n",
		"this day has no entry":   base + "\n## 14:00 #9\nx\n",
		"is not in this file":     base + "\n# 2026-12-30\n\n## 14:00\nx\n",
		"write 'TODO:'":           base + "\n## 14:00\nTODO[261228-5]: x\n",
		"cannot move":             strings.Replace(base, "# 2026-12-28\n", "# 2026-12-28\n\n# 2026-12-29\n", 1),
		"Entry #1: The TODO line": strings.Replace(base, "TODO[261228-1]: one plan:2026-12-30\n", "", 1),
		"Invalid datetime":        base + "\n## 99:00\nx\n",
	} {
		_, err := save(body, store.DaySave{Last: today + 1})
		if message == "cannot move" {
			fails(t, err, errs.Input, message)
			continue
		}
		if err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%q: %v", message, err)
		}
	}
	// Removing a section needs confirmation.
	gone := base[:strings.Index(base, "## 13:00")]
	_, err = save(gone, store.DaySave{})
	var deletions *errs.DeletionsNeeded
	if !errors.As(err, &deletions) || !slices.Equal(deletions.IDs, []int64{2}) {
		t.Fatal(err)
	}
	result, err = save(gone, store.DaySave{Delete: map[int64]bool{2: true}})
	ok(t, err)
	if !slices.Equal(result.Deleted, []int64{2}) {
		t.Error(result)
	}
	base = must(j.DayText(j.cfg, today, 0))(t)
	result, err = save("headerless\n\n"+base, store.DaySave{})
	ok(t, err)
	if len(result.Added) != 1 {
		t.Error(result)
	}
	past := store.DaySave{Day: today - 1, Text: "text", Base: must(j.DayText(j.cfg, today-1, 0))(t), Now: now}
	_, err = j.SaveDay(j.cfg, past)
	fails(t, err, errs.Input, "header above text")
}

func TestRepeatedTokensStayLiteral(t *testing.T) {
	j := open(t)
	j.add("TODO: a")
	text := "a due:fri due:mon"
	_, _, err := j.EditTodo(j.cfg, "261228-1", store.TodoEdit{Text: &text, Now: now})
	ok(t, err)
	base := must(j.DayText(j.cfg, today, 0))(t)
	if !strings.Contains(base, "TODO[261228-1]: "+text+"\n") {
		t.Fatal(base)
	}
	must(j.SaveDay(j.cfg, store.DaySave{Day: today, Text: base + "more\n", Base: base, Now: now}))(t)
	if got := j.todo("261228-1").Text; got != text {
		t.Errorf("text = %q", got)
	}
}

func TestAdoptIDs(t *testing.T) {
	j := open(t)
	j.add("alpha\nTODO: one")
	base := must(j.DayText(j.cfg, today, 0))(t)
	stale := "# 2026-12-28\n\n## 12:00\nalpha\nTODO: one\nmore\n"
	result, err := j.SaveDay(j.cfg, store.DaySave{Day: today, Text: stale, Base: base, Now: now, Adoptable: map[int64]bool{1: true}})
	if err == nil && len(result.Added) != 0 {
		t.Error("added instead of adopted")
	}
}

func TestRenameAndBackup(t *testing.T) {
	j := open(t)
	j.add("a #bus\nTODO: ride #bus\nTODO: wait")
	ok(t, j.edit("261228-2", store.TodoEdit{Block: text("for the #bus")}))
	j.add("b #tram")
	must(j.DeleteEntry(2))(t)
	_, err := j.RenameTags("bus", "bus", false, false)
	fails(t, err, errs.Input, "the same")
	_, err = j.RenameTags("nope", "x", false, false)
	fails(t, err, errs.NotFound, "No tag #nope")
	_, err = j.RenameTags("bus", "tram", false, false)
	fails(t, err, errs.Input, "--merge")
	result, backup, err := j.RenameTagsWithBackup(j.cfg, "bus", "tram", true, now)
	ok(t, err)
	if result != (store.TagRename{Entries: 1, Todos: 2, Merges: true}) || filepath.Base(backup) != "journal-20261228-110000.db" {
		t.Error(result, backup)
	}
	if got := j.todo("261228-2").Blocked; got != "for the #tram" {
		t.Error(got)
	}
	_, second, err := j.RenameTagsWithBackup(j.cfg, "tram", "bus", false, now)
	ok(t, err)
	if filepath.Base(second) != "journal-20261228-110000-2.db" {
		t.Error(second)
	}
	info := must(os.Stat(backup))(t)
	if info.Mode().Perm() != 0o600 {
		t.Error(info.Mode())
	}
	_, err = j.Backup(backup, false)
	fails(t, err, errs.Input, "exists")
	must(j.Backup(backup, true))(t)
	_, err = j.Backup(j.Path, true)
	fails(t, err, errs.Input, "live journal")
	note := filepath.Join(j.cfg.DataDir, "note.txt")
	ok(t, os.WriteFile(note, []byte("text"), 0o600))
	_, err = j.Backup(note, true)
	fails(t, err, errs.Database, "not a database")
	_, err = j.Backup(j.cfg.DataDir, true)
	fails(t, err, errs.Input, "not a regular file")
	ok(t, os.WriteFile(note+"-wal", []byte("x"), 0o600))
	_, err = j.Backup(note, true)
	fails(t, err, errs.Input, "leftover log")
	_, err = j.Backup(filepath.Join(note, "x.db"), false)
	fails(t, err, errs.Input, "Cannot write")
}

func TestChangesAndFeed(t *testing.T) {
	j := open(t)
	start := must(j.Current())(t)
	stamp := must(j.Stamp())(t)
	feed := must(store.NewFeed(j.Path))(t)
	defer func() { ok(t, feed.Close()) }()
	before := must(feed.Version())(t)
	j.add("TODO: one")
	if after := must(feed.Version())(t); after == before {
		t.Error("version did not move")
	}
	latest, changes, all, err := j.Poll(start)
	ok(t, err)
	if all || len(changes) != 2 || latest.Seq != 2 || must(j.Stamp())(t) == stamp {
		t.Error(latest, changes, all)
	}
	ok(t, j.edit("261228-1", store.TodoEdit{Priority: "low"}))
	_, changes, _, err = j.Poll(latest)
	ok(t, err)
	if len(changes) != 1 || !slices.Equal(changes[0].Fields, []string{"priority"}) {
		t.Error(changes)
	}
	_, _, all, err = j.Poll(store.Cursor{Epoch: "other"})
	ok(t, err)
	if !all {
		t.Error("a foreign cursor was accepted")
	}
	// A replaced database file is followed.
	backup := must(j.Backup(filepath.Join(j.cfg.DataDir, "copy.db"), false))(t)
	replaced := must(feed.Version())(t)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		ok(t, os.Rename(j.Path+suffix, j.Path+".old"+suffix))
	}
	if got := must(feed.Version())(t); got != replaced || pathy.Exists(j.Path) {
		t.Error("a missing file was created or counted as replaced")
	}
	ok(t, os.Rename(backup, j.Path))
	if got := must(feed.Version())(t); got == replaced {
		t.Error("replacement not seen")
	}
	if current := must(feed.Store.Current())(t); current.Epoch == start.Epoch {
		t.Error("a copy kept the epoch")
	}
}

func TestMigrations(t *testing.T) {
	fresh := open(t)
	for _, name := range []string{"v1", "v2"} {
		script := must(os.ReadFile(filepath.Join("testdata", name+".sql")))(t)
		dir := t.TempDir()
		path := filepath.Join(dir, "dayledger.db")
		raw := must(sql.Open("sqlite", path))(t)
		must(raw.Exec(string(script)))(t)
		ok(t, raw.Close())
		s := must(store.Connect(path))(t)
		ok(t, s.Init())
		ok(t, s.CheckSchema())
		j := journal{s, fresh.cfg, t}
		ok(t, j.edit("261228-1", store.TodoEdit{Block: text("x")}))
		j.undo()
		backups := must(filepath.Glob(filepath.Join(dir, "backups", "dayledger-pre-v7-*.db")))(t)
		if len(backups) != 1 {
			t.Error(backups)
		}
		ok(t, s.Close())
	}
}

func TestSchemaVersions(t *testing.T) {
	j := open(t)
	raw := must(sql.Open("sqlite", j.Path))(t)
	must(raw.Exec("PRAGMA user_version = 99"))(t)
	ok(t, raw.Close())
	fails(t, j.Init(), errs.Database, "newer than supported")
	_, err := j.AddEntry(j.cfg, parse.Text("x"), now, today, nil)
	fails(t, err, errs.Database, "does not match")
	fails(t, j.Snapshot(func() error { return nil }), errs.Database, "does not match")
	junk := filepath.Join(t.TempDir(), "junk.db")
	ok(t, os.WriteFile(junk, []byte(strings.Repeat("junk", 100)), 0o600))
	_, err = store.Connect(junk)
	fails(t, err, errs.Database, "")
}

func TestConcurrentWriters(t *testing.T) {
	j := open(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := store.Connect(j.Path)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = s.Close() }()
			if _, err := s.AddEntry(j.cfg, parse.Text("TODO: x"), now, today, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	rows := must(j.ListTodos(store.TodoQuery{}))(t)
	if len(rows) != 8 {
		t.Error(ids(rows))
	}
}

func TestOddPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b?c#d%20")
	ok(t, os.Mkdir(dir, 0o700))
	path := filepath.Join(dir, "dayledger.db")
	s := must(store.Connect(path))(t)
	ok(t, s.Init())
	ok(t, s.Close())
	info := must(os.Stat(path))(t)
	if info.Size() == 0 || info.Mode().Perm() != 0o600 {
		t.Error(info.Size(), info.Mode())
	}
}

func TestReadsWhileAnotherWrites(t *testing.T) {
	j := open(t)
	j.add("stored")
	writer := must(sql.Open("sqlite", j.Path))(t)
	defer func() { _ = writer.Close() }()
	writer.SetMaxOpenConns(1)
	must(writer.Exec("BEGIN IMMEDIATE"))(t)

	s := must(store.Connect(j.Path))(t)
	defer func() { _ = s.Close() }()
	ok(t, s.Init())
	if got := must(s.DayText(j.cfg, today, 0))(t); !strings.Contains(got, "stored") {
		t.Error(got)
	}
}

func TestCancelledEntry(t *testing.T) {
	j := open(t)
	j.add("TODO: Book MOT\nTODO: two")
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "cancelled"}))
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "cancelled"}))
	ok(t, j.edit("261228-2", store.TodoEdit{Status: "cancelled", Note: text("sold the car")}))
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "done"}))
	var got []string
	for id := int64(2); id <= 4; id++ {
		got = append(got, j.entry(id).Body)
	}
	want := "CANCELLED[261228-1]: Book MOT|CANCELLED[261228-2]: sold the car|DONE[261228-1]: Book MOT"
	if strings.Join(got, "|") != want {
		t.Error(got)
	}
	if all := must(j.ListEntries(store.EntryQuery{}))(t); len(all) != 4 {
		t.Error("cancelling twice wrote twice:", all)
	}
}

func TestDoneEntryTitle(t *testing.T) {
	j := open(t)
	j.add("TODO: Book MOT #car")
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "done"}))
	if got := j.entry(2).Body; got != "DONE[261228-1]: Book MOT #car" {
		t.Error(got)
	}
	if got := must(j.ListEntries(store.EntryQuery{Match: store.Match{Tags: []string{"car"}}}))(t); len(got) != 2 {
		t.Error("title tag not on the DONE entry", got)
	}
	for _, event := range must(j.History("261228-1"))(t) {
		if event.Action == "note" {
			t.Error("the title became a note", event)
		}
	}
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "open"}))
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "done", Text: text("Book APK")}))
	if got := j.entry(3).Body; got != "DONE[261228-1]: Book APK" {
		t.Error("new title not used:", got)
	}
	ok(t, j.edit("261228-1", store.TodoEdit{Text: text("renamed")}))
	if got := j.entry(3).Body; got != "DONE[261228-1]: Book APK" {
		t.Error("DONE line changed:", got)
	}

	// Saving the generated entry again does not close the reopened todo.
	ok(t, j.edit("261228-1", store.TodoEdit{Status: "open"}))
	body := j.entry(3).Body
	shown := must(store.EditorBody(j.cfg, body, nil))(t)
	changed := body + "\nmore"
	must(j.EditEntry(j.cfg, 3, store.EntryEdit{Text: &changed, EditorBase: &shown, Now: now, Today: today}))(t)
	if got := j.todo("261228-1"); got.Status != "open" {
		t.Error("the DONE line acted again:", got.Status)
	}
}
