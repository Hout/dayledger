//go:build !snapshot

// Package clock is the only source of the current time.
package clock

import "time"

// Now is the current instant; a variable so that tests can move the clock.
var Now = time.Now
