package web_test

import (
	"strings"
	"testing"
)

// next is the ID of the action the page would offer; 0 for none.
func (h *harness) next(direction string) int {
	h.t.Helper()
	action, _ := h.get("/api/v1/history").data(h.t)[direction].(map[string]any)
	id, _ := action["id"].(float64)
	return int(id)
}

func (h *harness) step(direction string, expected int) response {
	h.t.Helper()
	return h.post("/api/v1/"+direction, map[string]any{"expected": expected})
}

func TestUndoAndRedo(t *testing.T) {
	h := start(t)
	if h.next("undo") != 0 || h.next("redo") != 0 {
		t.Fatal("a new journal has history")
	}
	h.add("first")
	h.add("second")
	shown := h.next("undo")
	h.add("third, since the page looked")

	got := h.step("undo", shown)
	if got.status != 409 || !strings.Contains(h.dayText(), "third") {
		t.Fatalf("stale undo: %d %s", got.status, got.body)
	}
	got = h.step("undo", h.next("undo"))
	action, _ := got.data(t)["action"].(map[string]any)
	if got.status != 200 || action["label"] != "add" || strings.Contains(h.dayText(), "third") {
		t.Fatalf("undo: %d %s", got.status, got.body)
	}
	if h.next("undo") != shown {
		t.Errorf("next undo = %d, want %d", h.next("undo"), shown)
	}
	got = h.step("redo", h.next("redo"))
	if got.status != 200 || !strings.Contains(h.dayText(), "third") {
		t.Errorf("redo: %d %s", got.status, got.body)
	}
	if got := h.step("redo", shown); got.status != 409 {
		t.Errorf("nothing to redo: %d %s", got.status, got.body)
	}
}

func TestUndoRefusesBadRequests(t *testing.T) {
	h := start(t)
	h.add("first")
	for name, body := range map[string]any{
		"no action":     map[string]any{},
		"unknown field": map[string]any{"expected": 1, "all": true},
	} {
		if got := h.post("/api/v1/undo", body); got.status != 400 {
			t.Errorf("%s: %d %s", name, got.status, got.body)
		}
	}
	if !strings.Contains(h.dayText(), "first") {
		t.Error("a bad request undid something")
	}
}
