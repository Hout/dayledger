package day_test

import (
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/day"
)

// Keeping text whose entry was removed elsewhere, such as by undo, adds it anew:
// the old IDs are gone for good.
func TestMergeKeepsRemovedAsNew(t *testing.T) {
	date, _ := civil.Parse("2026-12-28")
	base := "# 2026-12-28\n\n## 09:00 #1\nCall\nTODO[261228-1]: Book plan:2026-12-30\n"
	mine := "# 2026-12-28\n\n## 09:00 #1\nCall about brakes\n- TODO[261228-1]: Book plan:2026-12-30\n"
	gone := "# 2026-12-28\n"
	merged, err := day.Merge(base, mine, gone, date, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := day.AsNew(merged, base, gone, date)
	want := "# 2026-12-28\n\n## 09:00\nCall about brakes\n- TODO: Book plan:2026-12-30\n"
	if err != nil || got != want {
		t.Errorf("AsNew = %q, %v; want %q", got, err, want)
	}
}

// Status lines name todos that are gone too: kept as text, they must not act.
func TestAsNewDropsStatusIDs(t *testing.T) {
	date, _ := civil.Parse("2026-12-28")
	base := "# 2026-12-28\n\n## 09:00 #1\nTODO[261228-1]: Book\nDONE[261228-1]: booked\n- BLOCKED[261228-2]: wait\nunblocked[261228-2]\n"
	gone := "# 2026-12-28\n"
	got, err := day.AsNew(base, base, gone, date)
	want := "# 2026-12-28\n\n## 09:00\nTODO: Book\nDONE: booked\n- BLOCKED: wait\nunblocked\n"
	if err != nil || got != want {
		t.Errorf("AsNew = %q, %v; want %q", got, err, want)
	}
}
