package store

import (
	"cmp"
	"strconv"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/todos"
)

// planItems are the open, visible todos with a planned or due date.
func (s *Store) planItems(cfg config.Config) ([]todos.Item, error) {
	rows, err := s.todos("JOIN entries e ON e.id = t.entry_id WHERE e.deleted_at IS NULL " +
		"AND t.status = 'open' AND COALESCE(t.scheduled, t.due) IS NOT NULL")
	if err != nil {
		return nil, err
	}
	items := make([]todos.Item, 0, len(rows))
	for _, row := range rows {
		item := todos.Item{ID: row.ID, Priority: row.Priority}
		day := row.Scheduled
		if day == "" {
			day = row.Due
		}
		if item.Day, err = cfg.ParseISODate(day); err != nil {
			return nil, err
		}
		if row.Due != "" {
			if item.Due, err = cfg.ParseISODate(row.Due); err != nil {
				return nil, err
			}
		}
		items = append(items, item)
	}
	return items, nil
}

// WorkdayLoads counts open todos per planned or due day, earlier days as today.
func (s *Store) WorkdayLoads(cfg config.Config, today civil.Date) (map[civil.Date]int, error) {
	items, err := s.planItems(cfg)
	load := map[civil.Date]int{}
	for _, item := range items {
		load[max(item.Day, today)]++
	}
	return load, err
}

// DayCount is the number of open todos on a day.
type DayCount struct {
	Day   civil.Date
	Count int
}

// OverloadedDays are the workdays from today on with more open todos than
// max_per_workday. A todo counts on its planned day, else its due date; earlier
// days count as today.
func (s *Store) OverloadedDays(cfg config.Config, today civil.Date) ([]DayCount, error) {
	if cfg.MaxPerWorkday == 0 {
		return nil, nil
	}
	type row struct {
		day   string
		count int
	}
	rows, err := query(s, func(scan func(...any) error) (row, error) {
		var r row
		err := scan(&r.day, &r.count)
		return r, err
	}, "SELECT MAX(COALESCE(t.scheduled, t.due), ?) AS day, COUNT(*) AS count "+
		"FROM todos t JOIN entries e ON e.id = t.entry_id "+
		"WHERE e.deleted_at IS NULL AND t.status = 'open' AND COALESCE(t.scheduled, t.due) IS NOT NULL "+
		"GROUP BY day HAVING count > ? ORDER BY day", today.String(), cfg.MaxPerWorkday)
	if err != nil {
		return nil, err
	}
	var days []DayCount
	for _, r := range rows {
		day, err := cfg.ParseISODate(r.day)
		if err != nil {
			return nil, err
		}
		if cfg.IsWorkingDay(day) {
			days = append(days, DayCount{day, r.count})
		}
	}
	return days, nil
}

// OverloadNotes warns about the days that were given open todos in rows and now hold
// more than max_per_workday.
func (s *Store) OverloadNotes(cfg config.Config, today civil.Date, rows []Todo) ([]string, error) {
	days := map[civil.Date]bool{}
	for _, row := range rows {
		planned := row.Scheduled
		if planned == "" {
			planned = row.Due
		}
		if day, ok := civil.Parse(planned); ok && row.Status == "open" {
			days[max(day, today)] = true
		}
	}
	over, err := s.OverloadedDays(cfg, today)
	var notes []string
	for _, item := range over {
		if days[item.Day] {
			notes = append(notes, cfg.FmtDate(item.Day)+" has "+strconv.Itoa(item.Count)+
				" open todos (max "+strconv.Itoa(cfg.MaxPerWorkday)+"); run 'dayledger plan'")
		}
	}
	return notes, err
}

// RescheduleOptions steer the planner.
type RescheduleOptions struct {
	Keep       map[string]bool
	Unfinished bool
	// Apply writes the moves in the transaction that computed them.
	Apply bool
	// Check may refuse the plan before it is written.
	Check func(todos.Plan) error
}

// Reschedule proposes moves and, with Apply, writes them.
func (s *Store) Reschedule(cfg config.Config, today civil.Date, o RescheduleOptions) (plan todos.Plan, err error) {
	propose := func() error {
		items, err := s.planItems(cfg)
		if err != nil {
			return err
		}
		plan, err = todos.MakePlan(items, today, cfg, o.Keep, o.Unfinished)
		return err
	}
	if !o.Apply {
		return plan, propose()
	}
	err = s.write("plan --apply", func() error {
		if err := propose(); err != nil {
			return err
		}
		if o.Check != nil {
			if err := o.Check(plan); err != nil {
				return err
			}
		}
		for _, move := range plan.Moves {
			edit := TodoEdit{Plan: DateChange{Day: move.New}, planNote: "rescheduled"}
			if _, err := s.applyTodoEdit(cfg, move.ID, edit); err != nil {
				return err
			}
		}
		return nil
	})
	return plan, err
}

// Postpone is a request to move the plan of an open todo: by a shift, on to a
// date, else to the next workday with room.
type Postpone struct {
	Today civil.Date
	To    civil.Date
	By    *todos.Shift
	Notes *[]string
	// Expected is the planned day (else the due day) the caller saw, "" for none;
	// the move is refused if it changed since. Nil does not check.
	Expected *string
}

func (s *Store) nextFree(cfg config.Config, row Todo, old, today civil.Date) (civil.Date, error) {
	start := max(old, today)
	var due civil.Date
	if row.Due != "" {
		var err error
		if due, err = cfg.ParseISODate(row.Due); err != nil {
			return 0, err
		}
	}
	items, err := s.planItems(cfg)
	if err != nil {
		return 0, err
	}
	load := map[civil.Date]int{}
	for _, item := range items {
		load[item.Day]++
	}
	to, err := todos.FreeWorkday(start, due, load, cfg)
	if err == nil && to == 0 {
		err = errs.Invalid("No free workday after " + cfg.FmtDate(start) + " up to the due date of " +
			row.ID + "; change --due or use --to")
	}
	return to, err
}

func (s *Store) target(cfg config.Config, row Todo, old civil.Date, p Postpone) (civil.Date, error) {
	switch {
	case p.By != nil:
		start, err := shiftStart(cfg, row, "plan")
		if err != nil {
			return 0, err
		}
		to, warned, err := p.By.Apply("plan", start, p.Today, cfg)
		if p.Notes != nil {
			*p.Notes = append(*p.Notes, named(row.ID, warned)...)
		}
		return to, err
	case p.To == 0:
		return s.nextFree(cfg, row, old, p.Today)
	case p.To < p.Today:
		return 0, errs.Invalid("Cannot postpone to a past date: " + cfg.FmtDate(p.To))
	}
	return p.To, nil
}

// PostponeTodo moves a todo's planned day and returns the old planned or due date
// (zero without one) and the new planned date.
func (s *Store) PostponeTodo(cfg config.Config, id string, p Postpone) (old, to civil.Date, err error) {
	err = s.write("postpone "+id, func() error {
		row, err := s.Todo(id, false)
		if err != nil {
			return err
		}
		if row.Status != "open" {
			return errs.Invalid("Todo " + id + " is not open")
		}
		stored := row.Scheduled
		if stored == "" {
			stored = row.Due
		}
		if p.Expected != nil && *p.Expected != stored {
			return errs.New(errs.Conflict, "Todo %s changed: its day is now %s", id, cmp.Or(stored, "none"))
		}
		if stored != "" {
			if old, err = cfg.ParseISODate(stored); err != nil {
				return err
			}
		}
		if to, err = s.target(cfg, row, old, p); err != nil {
			return err
		}
		note := "postponed"
		if p.By != nil && p.By.Sign < 0 {
			note = "advanced"
		}
		_, err = s.applyTodoEdit(cfg, id, TodoEdit{Plan: DateChange{Day: to}, planNote: note})
		return err
	})
	return old, to, err
}
