package errs

import (
	"errors"
	"fmt"
	"testing"
)

func TestKinds(t *testing.T) {
	cause := errors.New("why")
	err := fmt.Errorf("x: %w", Wrap(cause, NotFound, "no %d", 3))
	if !Is(err, NotFound) || Is(err, Input) || !errors.Is(err, cause) {
		t.Errorf("Is on %v", err)
	}
	for kind, code := range map[Kind]int{Input: 1, Config: 1, Conflict: 1, NotFound: 2, Ambiguous: 2, Database: 3} {
		if got := New(kind, "x").ExitCode(); got != code {
			t.Errorf("kind %d exits %d", kind, got)
		}
	}
	for _, e := range []error{Inputf("a"), Configf("b"), NotFoundf("c"), Databasef("d")} {
		if e.Error() == "" {
			t.Error("empty")
		}
	}
	deletions := &DeletionsNeeded{IDs: []int64{1, 2}}
	if deletions.Error() != "Removed or emptied: #1, #2" || !Is(deletions, Input) {
		t.Error(deletions)
	}
}
