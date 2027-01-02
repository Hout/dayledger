package web_test

import (
	"strings"
	"testing"

	"github.com/Hout/dayledger/internal/store"
)

func TestUndoUnderUnsavedText(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\n## 09:00\nCall\nTODO: Book\n", empty, nil).data(t)["text"].(string)
	h.outside(func(s *store.Store) { _, err := s.Undo(false); ok(t, err) })
	mine := strings.Replace(first, "Call", "Call about brakes", 1)
	if got := h.save(mine, first, nil); got.status != 409 || got.failure(t) != "conflict" {
		t.Fatalf("status %d: %s", got.status, got.body)
	}

	// Keeping my text adds it anew, from either question.
	synced := h.post("/api/v1/days/today/sync", map[string]any{"text": mine, "base": first, "mine": true}).data(t)
	text, _ := synced["text"].(string)
	if strings.Contains(text, "#1") || strings.Contains(text, "TODO[") || !strings.Contains(text, "about brakes") {
		t.Errorf("sync: %q", text)
	}
	got := h.save(mine, first, map[string]any{"replace": true})
	stored := h.dayText()
	if got.status != 200 || !strings.Contains(stored, "## 09:00 #2") || !strings.Contains(stored, "TODO[270101-2]: Book") {
		t.Errorf("status %d: %s\n%s", got.status, got.body, stored)
	}
}
