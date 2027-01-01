package web_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/web"
)

func TestPlanShowsThenApplies(t *testing.T) {
	h := start(t, func(o *web.Options) { o.Cfg.MaxPerWorkday = 1 })
	h.add("TODO: one plan:2027-01-04\nTODO: two plan:2027-01-04\nTODO: three plan:2027-01-04")

	moves := func(got response) []any {
		list, _ := got.data(t)["moves"].([]any)
		return list
	}
	dry := h.post("/api/v1/plan", map[string]any{})
	if dry.status != 200 || len(moves(dry)) == 0 || dry.data(t)["applied"] != false {
		t.Fatalf("dry run: status %d: %s", dry.status, dry.body)
	}
	if !strings.Contains(string(dry.body), `"text":"`) {
		t.Errorf("moves carry no text: %s", dry.body)
	}
	todo := h.get("/api/v1/board")
	if !strings.Contains(string(todo.body), `"scheduled":"2027-01-04"`) {
		t.Fatalf("dry run changed the plan: %s", todo.body)
	}

	done := h.post("/api/v1/plan", map[string]any{"apply": true, "keep": []string{"270101-2"}})
	if done.status != 200 || done.data(t)["applied"] != true || len(moves(done)) == 0 {
		t.Fatalf("apply: status %d: %s", done.status, done.body)
	}
	if again := h.post("/api/v1/plan", map[string]any{"apply": true}); len(moves(again)) != 0 {
		t.Errorf("second apply still moves: %s", again.body)
	}
	if got := h.post("/api/v1/plan", map[string]any{"keep": []string{"999999-1"}}); got.status != 404 {
		t.Errorf("unknown keep: status %d", got.status)
	}
	if got := h.post("/api/v1/plan", map[string]any{"bogus": 1}); got.status != 400 {
		t.Errorf("unknown field: status %d", got.status)
	}
}

func TestPlanReportsConflicts(t *testing.T) {
	h := start(t, func(o *web.Options) { o.Cfg.MaxPerWorkday = 1 })
	h.add("TODO: a due:2027-01-04 plan:2027-01-04\nTODO: b due:2027-01-04 plan:2027-01-04")
	got := h.post("/api/v1/plan", map[string]any{})
	list, _ := got.data(t)["conflicts"].([]any)
	if got.status != 200 || len(list) != 1 {
		t.Errorf("status %d: %s", got.status, got.body)
	}
}

func TestBackupWritesToTheDefaultPlace(t *testing.T) {
	h := start(t)
	h.add("seed")
	got := h.post("/api/v1/backup", nil)
	path, _ := got.data(t)["path"].(string)
	if got.status != 200 || path == "" {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("backup %s: %v %v", path, info, err)
	}
	if again := h.post("/api/v1/backup", nil); again.status != 400 {
		t.Errorf("same second: status %d: %s", again.status, again.body)
	}
}
