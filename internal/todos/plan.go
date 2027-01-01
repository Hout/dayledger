package todos

import (
	"cmp"
	"slices"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
)

var priorityRank = map[string]int{"high": 0, "normal": 1, "low": 2}

// Item is an open todo as the planner sees it; Day is scheduled, else due.
type Item struct {
	ID       string
	Day      civil.Date
	Due      civil.Date
	Priority string
}

// Move takes a todo from one planned day to another.
type Move struct {
	ID       string
	Old, New civil.Date
}

// Conflict is an excess todo with no free workday up to its due date.
type Conflict struct {
	ID  string
	Day civil.Date
}

// Plan is what the planner proposes, with the load per day.
type Plan struct {
	Moves     []Move
	Conflicts []Conflict
	Before    map[civil.Date]int
	After     map[civil.Date]int
}

// FreeWorkday is the first workday after the given one with room, no later than
// due; zero if there is none.
func FreeWorkday(after, due civil.Date, load map[civil.Date]int, cfg config.Config) (civil.Date, error) {
	last := due
	if last == 0 {
		last = civil.Max
	}
	for day := after; day < last; {
		next, err := AddWorkingDays(day, 1, cfg.IsWorkingDay)
		if err != nil {
			return 0, err
		}
		day = next
		if due != 0 && day > due {
			break
		}
		if cfg.MaxPerWorkday == 0 || load[day] < cfg.MaxPerWorkday {
			return day, nil
		}
	}
	return 0, nil
}

type planner struct {
	today      civil.Date
	cfg        config.Config
	keep       map[string]bool
	unfinished bool
}

func truth(value bool) int {
	if value {
		return 1
	}
	return 0
}

// ranked orders a day's todos by who stays: pinned, due by then, high priority,
// planned longest ago.
func (p planner) ranked(day civil.Date, items []Item) []Item {
	ranked := slices.Clone(items)
	later := func(item Item) int { return truth(item.Due == 0 || item.Due > day) }
	slices.SortStableFunc(ranked, func(a, b Item) int {
		return cmp.Or(
			truth(!p.keep[a.ID])-truth(!p.keep[b.ID]),
			later(a)-later(b),
			priorityRank[a.Priority]-priorityRank[b.Priority],
			cmp.Compare(a.Day, b.Day),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return ranked
}

// overdue are the todos of today that were planned before it.
func (p planner) overdue(day civil.Date, items []Item) []Item {
	if day != p.today {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(items), func(item Item) bool { return item.Day >= p.today })
}

// excess are the todos of one day that should leave it.
func (p planner) excess(day civil.Date, items []Item) []Item {
	limit := p.cfg.MaxPerWorkday
	var leaving []Item
	switch {
	case p.unfinished && day == p.today:
		leaving = slices.Clone(items)
	case limit == 0:
	case !p.cfg.IsWorkingDay(day):
		// No limit on days off, but nothing overdue waits for one.
		leaving = p.overdue(day, items)
	default:
		leaving = p.ranked(day, items)
		leaving = leaving[min(limit, len(leaving)):]
	}
	return slices.DeleteFunc(leaving, func(item Item) bool { return p.keep[item.ID] })
}

type leaver struct {
	day  civil.Date
	item Item
}

// MakePlan moves excess todos forward to free workdays; never past due, never
// pushing others out. Past days count as today. unfinished empties today.
func MakePlan(items []Item, today civil.Date, cfg config.Config, keep map[string]bool, unfinished bool) (Plan, error) {
	p := planner{today, cfg, keep, unfinished}
	days := map[civil.Date][]Item{}
	var order []civil.Date
	for _, item := range items {
		day := max(item.Day, today)
		if _, seen := days[day]; !seen {
			order = append(order, day)
		}
		days[day] = append(days[day], item)
	}
	plan := Plan{Before: map[civil.Date]int{}, After: map[civil.Date]int{}}
	var leaving []leaver
	for _, day := range order {
		plan.Before[day], plan.After[day] = len(days[day]), len(days[day])
		for _, item := range p.excess(day, days[day]) {
			leaving = append(leaving, leaver{day, item})
		}
	}
	// Nearest deadlines choose first.
	deadline := func(item Item) civil.Date { return cmp.Or(item.Due, civil.Max) }
	slices.SortStableFunc(leaving, func(a, b leaver) int {
		return cmp.Or(
			cmp.Compare(deadline(a.item), deadline(b.item)),
			cmp.Compare(a.item.Day, b.item.Day),
			priorityRank[a.item.Priority]-priorityRank[b.item.Priority],
			cmp.Compare(a.item.ID, b.item.ID),
		)
	})
	for _, l := range leaving {
		target, err := FreeWorkday(l.day, l.item.Due, plan.After, cfg)
		if err != nil {
			return plan, err
		}
		if target == 0 {
			plan.Conflicts = append(plan.Conflicts, Conflict{l.item.ID, l.day})
			continue
		}
		plan.After[l.day]--
		plan.After[target]++
		plan.Moves = append(plan.Moves, Move{l.item.ID, l.item.Day, target})
	}
	return plan, nil
}

// DayLoad is the load of a day before and after a plan; Limit is 0 without one.
type DayLoad struct {
	Day           civil.Date
	Before, After int
	Limit         int
}

// ChangedDays are the days that are over the limit or change.
func ChangedDays(plan Plan, cfg config.Config) []DayLoad {
	var days []civil.Date
	for day := range plan.Before {
		days = append(days, day)
	}
	for day := range plan.After {
		days = append(days, day)
	}
	slices.Sort(days)
	var rows []DayLoad
	for _, day := range slices.Compact(days) {
		old, updated := plan.Before[day], plan.After[day]
		limit := 0
		if cfg.IsWorkingDay(day) {
			limit = cfg.MaxPerWorkday
		}
		if old != updated || (limit > 0 && old > limit) {
			rows = append(rows, DayLoad{day, old, updated, limit})
		}
	}
	return rows
}
