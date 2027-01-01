package web_test

import (
	"fmt"
	"testing"

	"github.com/Hout/dayledger/internal/store"
)

func ids(t *testing.T, got response) []float64 {
	t.Helper()
	var out []float64
	list, _ := got.data(t)["entries"].([]any)
	for _, item := range list {
		entry, _ := item.(map[string]any)
		id, _ := entry["id"].(float64)
		out = append(out, id)
	}
	return out
}

func TestSearchEntries(t *testing.T) {
	h := start(t)
	h.add("alpha #work")
	h.add("beta #home")
	h.add("gamma #work #home")
	for query, want := range map[string]int{
		"":                      3,
		"?q=beta":               1,
		"?tag=work":             2,
		"?tag=work&tag=home":    1,
		"?tag=%23WORK":          2,
		"?untagged=1":           0,
		"?date=2027-01-01":      3,
		"?date=2026-12-31":      0,
		"?limit=2":              2,
		"?q=a&tag=home&limit=5": 2,
	} {
		got := h.get("/api/v1/entries" + query)
		if n := len(ids(t, got)); got.status != 200 || n != want {
			t.Errorf("%q: status %d, %d entries, want %d: %s", query, got.status, n, want, got.body)
		}
	}
	first := h.get("/api/v1/entries?limit=2")
	if list := ids(t, first); list[0] != 3 || first.data(t)["more"] != true {
		t.Errorf("newest first with more: %v %s", list, first.body)
	}
	for _, query := range []string{"?limit=0", "?limit=999", "?limit=x", "?date=soon", "?bogus=1", "?untagged=1&tag=work", "?deleted=1&q=a"} {
		if got := h.get("/api/v1/entries" + query); got.status != 400 {
			t.Errorf("%q: status %d", query, got.status)
		}
	}
}

func TestRestoreEntry(t *testing.T) {
	h := start(t)
	h.add("keep")
	h.add("drop\nTODO: lost one")
	h.outside(func(s *store.Store) {
		if _, err := s.DeleteEntry(2); err != nil {
			t.Fatal(err)
		}
	})
	if got := ids(t, h.get("/api/v1/entries?deleted=1&limit=5")); len(got) != 1 || got[0] != 2 {
		t.Fatalf("deleted = %v", got)
	}
	if got := ids(t, h.get("/api/v1/entries")); len(got) != 1 {
		t.Errorf("deleted entry is searchable: %v", got)
	}
	got := h.post("/api/v1/entries/2/restore", nil)
	if got.status != 200 || got.data(t)["todos_shown"] != float64(1) {
		t.Fatalf("restore: status %d: %s", got.status, got.body)
	}
	if n := len(ids(t, h.get("/api/v1/entries"))); n != 2 {
		t.Errorf("after restore %d entries", n)
	}
	for path, want := range map[string]int{"2": 400, "9": 404, "x": 404, "0": 404} {
		if got := h.post(fmt.Sprintf("/api/v1/entries/%s/restore", path), nil); got.status != want {
			t.Errorf("restore %s: status %d, want %d", path, got.status, want)
		}
	}
}
