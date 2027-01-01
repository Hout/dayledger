package config

import "github.com/Hout/dayledger/internal/civil"

// PeriodBounds are the first and last day of the period holding day; weeks start
// on Monday.
func PeriodBounds(period string, day civil.Date) (start, end civil.Date) {
	switch period {
	case "week":
		start = day - civil.Date(day.Weekday())
		return start, min(start+6, civil.Max)
	case "month":
		year, month := day.Year(), day.Month()
		start, _ = civil.New(year, month, 1)
		end, _ = civil.New(year, month, civil.DaysIn(year, month))
		return start, end
	}
	return day, day
}

// AdjacentPeriods are the first days of the periods before and after; zero past
// the calendar's ends.
func AdjacentPeriods(period string, day civil.Date) (before, after civil.Date) {
	start, end := PeriodBounds(period, day)
	if start > civil.Min {
		before, _ = PeriodBounds(period, start-1)
	}
	if end < civil.Max {
		after = end + 1
	}
	return before, after
}
