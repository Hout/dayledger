// Package civil holds calendar dates without a time or zone.
package civil

import (
	"fmt"
	"time"
)

// Date is a day in the proleptic Gregorian calendar, counted from 1 (0001-01-01).
// The zero value means "no date".
type Date int

const (
	// Min is 0001-01-01.
	Min Date = 1
	// Max is 9999-12-31.
	Max Date = 3652059

	secondsPerDay = 24 * 60 * 60
)

// Unix time of 0001-01-01 00:00 UTC.
var epoch = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

// New returns the date, or false if there is no such day.
func New(year int, month time.Month, day int) (Date, bool) {
	if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 || day > DaysIn(year, month) {
		return 0, false
	}
	return Of(time.Date(year, month, day, 0, 0, 0, 0, time.UTC)), true
}

// Of is the date a time shows in its own zone.
func Of(t time.Time) Date {
	year, month, day := t.Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix()
	return Date((midnight-epoch)/secondsPerDay) + 1
}

// DaysIn is the length of a month.
func DaysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Time is midnight UTC on this date.
func (d Date) Time() time.Time {
	return time.Unix(epoch+int64(d-1)*secondsPerDay, 0).UTC()
}

// Valid reports whether d is between Min and Max.
func (d Date) Valid() bool { return d >= Min && d <= Max }

// Weekday counts from 0 (Monday) to 6 (Sunday).
func (d Date) Weekday() int { return int(d-1) % 7 }

// Year of the date.
func (d Date) Year() int { return d.Time().Year() }

// Month of the date.
func (d Date) Month() time.Month { return d.Time().Month() }

// Day of the month.
func (d Date) Day() int { return d.Time().Day() }

// String is the ISO form, YYYY-MM-DD, or "" for no date.
func (d Date) String() string {
	if d == 0 {
		return ""
	}
	year, month, day := d.Time().Date()
	return fmt.Sprintf("%04d-%02d-%02d", year, int(month), day)
}

// Parse reads exactly YYYY-MM-DD.
func Parse(text string) (Date, bool) {
	if len(text) != 10 || text[4] != '-' || text[7] != '-' {
		return 0, false
	}
	var parts [3]int
	for i, field := range []string{text[:4], text[5:7], text[8:]} {
		for _, c := range []byte(field) {
			if c < '0' || c > '9' {
				return 0, false
			}
			parts[i] = parts[i]*10 + int(c-'0')
		}
	}
	return New(parts[0], time.Month(parts[1]), parts[2])
}
