package web

import (
	"strconv"
	"testing"
)

func TestOldAnswersAreForgotten(t *testing.T) {
	state := &dayState{keys: map[string]any{}}
	state.remember("", "no key, nothing kept")
	for i := 0; i < keptSaves+10; i++ {
		state.remember("k"+strconv.Itoa(i), i)
	}
	state.remember("k70", "again")
	if len(state.keys) != keptSaves || len(state.order) != keptSaves {
		t.Fatalf("kept %d answers and %d keys, want %d", len(state.keys), len(state.order), keptSaves)
	}
	if _, found := state.keys["k0"]; found {
		t.Error("the oldest answer was kept")
	}
	if state.keys["k70"] != "again" || state.keys["k73"] != 73 {
		t.Errorf("keys = %v", state.keys)
	}
}
