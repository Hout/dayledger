//go:build snapshot

// Package clock is the only source of the current time.
package clock

import (
	"os"
	"time"
)

// Now is the instant in DAYLEDGER_NOW, so that snapshot runs are repeatable.
// Only test builds have this; release builds always use the real clock.
var Now = func() time.Time {
	if fixed, err := time.Parse(time.RFC3339, os.Getenv("DAYLEDGER_NOW")); err == nil {
		return fixed
	}
	return time.Now()
}
