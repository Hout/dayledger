package store

import (
	"path/filepath"
	"testing"
)

func TestIsLockedReadsTheResultCode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks.db")
	var stores [2]*Store
	for i := range stores {
		s, err := open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		stores[i] = s
	}
	if err := stores[0].exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if err := stores[1].exec("BEGIN IMMEDIATE"); !isLocked(err) {
		t.Error("busy database:", err)
	}
	// The message holds the word, but the database is not locked.
	if err := stores[1].exec("SELECT * FROM locked"); err == nil || isLocked(err) {
		t.Error("missing table:", err)
	}
}
