package web_test

import (
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/web"
)

func groups(t *testing.T, h *harness) map[string][]string {
	t.Helper()
	got := h.get("/api/v1/board")
	if got.status != 200 {
		t.Fatalf("board: status %d: %s", got.status, got.body)
	}
	out := map[string][]string{}
	list, _ := got.data(t)["groups"].([]any)
	for _, item := range list {
		group, _ := item.(map[string]any)
		title, _ := group["title"].(string)
		out[title] = []string{}
		rows, _ := group["todos"].([]any)
		for _, row := range rows {
			todo, _ := row.(map[string]any)
			id, _ := todo["id"].(string)
			out[title] = append(out[title], id)
		}
	}
	return out
}

func TestBoardGroupsOpenTodos(t *testing.T) {
	h := start(t)
	if got := groups(t, h); len(got) != 4 || len(got["today"]) != 0 {
		t.Fatalf("empty board = %v", got)
	}
	h.add("TODO: later one due:2027-02-01\nTODO: today one due:2027-01-01\nTODO: late one due:2026-12-30\nTODO: stuck one\nBLOCKED[270101-4]: waiting")
	got := groups(t, h)
	if len(got["later"]) != 1 || len(got["today"]) != 1 || len(got["overdue"]) != 1 || len(got["blocked"]) != 1 {
		t.Errorf("board = %v", got)
	}
}

func TestBoardNamesTheDayOfATodo(t *testing.T) {
	h := start(t)
	h.outside(func(s *store.Store) {
		today, _ := civil.Parse("2027-01-01")
		_, err := s.AddEntry(h.cfg, parse.Text("TODO: old one"), noon.AddDate(0, 0, -4), today, nil)
		ok(t, err)
	})
	if got := h.get("/api/v1/board"); !strings.Contains(string(got.body), `"local_date":"2026-12-28"`) {
		t.Errorf("no day of the entry: %s", got.body)
	}
}

func TestChangeTodoStatus(t *testing.T) {
	h := start(t)
	h.add("TODO: finish me due:2027-01-08")
	got := h.send("PATCH", "/api/v1/todos/270101-1", map[string]any{"status": "done"}, nil)
	todo, _ := got.data(t)["todo"].(map[string]any)
	if got.status != 200 || todo["status"] != "done" {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	if left := groups(t, h); len(left["later"])+len(left["today"]) != 0 {
		t.Errorf("a done todo is still open: %v", left)
	}
	if !strings.Contains(h.dayText(), "DONE[270101-1]: finish me") {
		t.Errorf("no DONE entry in the day:\n%s", h.dayText())
	}
	got = h.send("PATCH", "/api/v1/todos/270101-1", map[string]any{"status": "open"}, nil)
	if todo, _ = got.data(t)["todo"].(map[string]any); got.status != 200 || todo["status"] != "open" {
		t.Errorf("reopen: status %d: %s", got.status, got.body)
	}
}

func TestChangeTodoPostpone(t *testing.T) {
	h := start(t)
	h.add("TODO: move me due:2027-01-15 plan:2027-01-05")
	move := func(body map[string]any) response {
		return h.send("PATCH", "/api/v1/todos/270101-1", map[string]any{"postpone": body}, nil)
	}
	planned := func(got response) any {
		todo, _ := got.data(t)["todo"].(map[string]any)
		return todo["scheduled"]
	}
	if got := move(map[string]any{"by": "1w"}); got.status != 200 || planned(got) != "2027-01-12" {
		t.Fatalf("by: status %d: %s", got.status, got.body)
	}
	if got := move(map[string]any{"to": "2027-01-06"}); got.status != 200 || planned(got) != "2027-01-06" {
		t.Errorf("to: status %d: %s", got.status, got.body)
	}
	if got := move(map[string]any{}); got.status != 200 || planned(got) == "2027-01-06" {
		t.Errorf("next free: status %d: %s", got.status, got.body)
	}
	if got := move(map[string]any{"by": "soon"}); got.status != 400 {
		t.Errorf("bad span: status %d", got.status)
	}
	if got := move(map[string]any{"to": "2020-01-01"}); got.status != 400 {
		t.Errorf("past day: status %d", got.status)
	}
	if got := move(map[string]any{"to": "not a day"}); got.status != 400 {
		t.Errorf("bad day: status %d", got.status)
	}

	// A page that showed an older day is told so, and nothing moves.
	stale := h.send("PATCH", "/api/v1/todos/270101-1", map[string]any{"postpone": map[string]any{"by": "1w"}, "expected": "2027-01-05"}, nil)
	if stale.status != 409 || stale.failure(t) != "conflict" {
		t.Errorf("stale: status %d: %s", stale.status, stale.body)
	}
}

func TestChangeTodoRefusals(t *testing.T) {
	h := start(t, func(o *web.Options) { o.Cfg.MaxPerWorkday = 1 })
	h.add("TODO: one plan:2027-01-04\nTODO: two plan:2027-01-05")
	for name, test := range map[string]struct {
		id   string
		body any
		want int
	}{
		"unknown todo":  {"270101-9", map[string]any{"status": "done"}, 404},
		"no change":     {"270101-1", map[string]any{}, 400},
		"both":          {"270101-1", map[string]any{"status": "done", "postpone": map[string]any{}}, 400},
		"bad status":    {"270101-1", map[string]any{"status": "later"}, 400},
		"unknown field": {"270101-1", map[string]any{"text": "x"}, 400},
		"postpone gone": {"270101-9", map[string]any{"postpone": map[string]any{"by": "1d"}}, 404},
		"not a todo id": {"x", map[string]any{"status": "done"}, 404},
	} {
		if got := h.send("PATCH", "/api/v1/todos/"+test.id, test.body, nil); got.status != test.want {
			t.Errorf("%s: status %d, want %d: %s", name, got.status, test.want, got.body)
		}
	}
	// Moving onto a full day warns.
	got := h.send("PATCH", "/api/v1/todos/270101-2", map[string]any{"postpone": map[string]any{"to": "2027-01-04"}}, nil)
	if messages := strings.Join(messagesOf(got.data(t)), "\n"); got.status != 200 || !strings.Contains(messages, "max 1") {
		t.Errorf("status %d, messages %q", got.status, messages)
	}
}
