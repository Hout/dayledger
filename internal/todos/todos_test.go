package todos_test

import (
	"reflect"
	"testing"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/golden"
	"github.com/Hout/dayledger/internal/todos"
)

func date(text string) civil.Date {
	day, _ := civil.Parse(text)
	return day
}

func TestDatesLikePython(t *testing.T) {
	type dateCase struct {
		Format, Today, Value, Note string
		Resolved                   golden.Outcome[[]any]
	}
	for _, c := range golden.Load[dateCase](t, "dates") {
		cfg := config.Default("")
		cfg.DateFormat = c.Format
		cfg.Holidays[date("2027-01-04")] = true
		cfg.Yearly["01-01"] = true
		today := date(c.Today)
		var got golden.Outcome[[]any]
		found, notes, err := todos.ResolveDay("due", c.Value, today, cfg)
		if err != nil {
			got.Error = err.Error()
		} else {
			listed := []any{}
			for _, note := range notes {
				listed = append(listed, note)
			}
			got.OK = []any{found.String(), listed}
		}
		// Python fails with a traceback or its own message past the last day.
		if today.Year() < 9999 && !reflect.DeepEqual(got, c.Resolved) {
			t.Errorf("%s %s ResolveDay(%q) = %+v, want %+v", c.Format, c.Today, c.Value, got, c.Resolved)
		}
		if note := todos.SpacedDateNote("x plan: "+c.Value+" #t", today, cfg); today.Year() < 9999 && note != c.Note {
			t.Errorf("%s %s SpacedDateNote(%q) = %q, want %q", c.Format, c.Today, c.Value, note, c.Note)
		}
	}
}

func TestPlansLikePython(t *testing.T) {
	type planCase struct {
		Limit      int
		Today      string
		Items      [][]string
		Keep       []string
		Unfinished bool
		Moves      [][]string
		Conflicts  [][]string
		Changed    [][]any
	}
	for i, c := range golden.Load[planCase](t, "plans") {
		cfg := config.Default("")
		cfg.MaxPerWorkday = c.Limit
		cfg.Holidays[date("2026-12-31")] = true
		var items []todos.Item
		for _, item := range c.Items {
			items = append(items, todos.Item{ID: item[0], Day: date(item[1]), Due: date(item[2]), Priority: item[3]})
		}
		keep := map[string]bool{}
		for _, id := range c.Keep {
			keep[id] = true
		}
		plan, err := todos.MakePlan(items, date(c.Today), cfg, keep, c.Unfinished)
		if err != nil {
			t.Fatal(err)
		}
		moves, conflicts, changed := [][]string{}, [][]string{}, [][]any{}
		for _, m := range plan.Moves {
			moves = append(moves, []string{m.ID, m.Old.String(), m.New.String()})
		}
		for _, x := range plan.Conflicts {
			conflicts = append(conflicts, []string{x.ID, x.Day.String()})
		}
		for _, d := range todos.ChangedDays(plan, cfg) {
			changed = append(changed, []any{d.Day.String(), float64(d.Before), float64(d.After), float64(d.Limit)})
		}
		if !reflect.DeepEqual(moves, c.Moves) || !reflect.DeepEqual(conflicts, c.Conflicts) ||
			!reflect.DeepEqual(changed, c.Changed) {
			t.Errorf("case %d: %v %v %v, want %v %v %v", i, moves, conflicts, changed, c.Moves, c.Conflicts, c.Changed)
		}
	}
}

func TestShiftAndIDs(t *testing.T) {
	cfg := config.Default("")
	today := date("2026-12-28")
	for _, c := range []struct {
		span string
		sign int
		want string
	}{{"1w", 1, "2027-01-11"}, {"3-workdays", -1, "2026-12-30"}, {"2d", -1, "2027-01-02"}} {
		shift, err := todos.NewShift(c.span, c.sign)
		if err != nil {
			t.Fatal(err)
		}
		day, _, err := shift.Apply("plan", date("2027-01-04"), today, cfg)
		if err != nil || day.String() != c.want {
			t.Errorf("shift %s %d = %s, %v, want %s", c.span, c.sign, day, err, c.want)
		}
	}
	if _, err := todos.NewShift("soon", 1); err == nil {
		t.Error("bad shift passed")
	}
	back, _ := todos.NewShift("1y", -1)
	if _, _, err := back.Apply("plan", date("2027-01-04"), today, cfg); err == nil {
		t.Error("shift into the past passed")
	}
	if err := todos.ValidateExplicitID("261228-1", "261228"); err != nil {
		t.Error(err)
	}
	for _, id := range []string{"261228-0", "261227-1", "261228-1000000"} {
		if todos.ValidateExplicitID(id, "261228") == nil {
			t.Errorf("%s passed", id)
		}
	}
	if todos.CheckPlan("2026-12-30", "2026-12-29") == nil {
		t.Error("plan after due passed")
	}
	if got := todos.CreatedValue("open", "", "low", "2026-12-30"); got !=
		"status=open due=none priority=low scheduled=2026-12-30" {
		t.Error(got)
	}
}

// Python read these ISO forms too; only documented forms are dates now.
func TestCompactISODatesAreRejected(t *testing.T) {
	cfg := config.Default("")
	for _, value := range []string{"20261228", "2026-W53-1", "20261228T0915"} {
		if _, _, err := todos.ResolveDay("due", value, date("2026-12-28"), cfg); err == nil {
			t.Errorf("%s passed", value)
		}
	}
}

func TestDefaults(t *testing.T) {
	cfg := config.Default("")
	monday := date("2026-12-28")
	if due, err := todos.DefaultDue(monday, cfg); err != nil || due != 0 {
		t.Error(due, err)
	}
	cfg.DueDays = 1
	due, _ := todos.DefaultDue(monday, cfg)
	plan, err := todos.DefaultPlan(monday, cfg, due)
	if err != nil || due.String() != "2026-12-29" || plan != due {
		t.Error(due, plan, err)
	}
	cfg.PlanDays = 0
	if plan, _ := todos.DefaultPlan(monday, cfg, due); plan != 0 {
		t.Error(plan)
	}
	if _, err := todos.AddWorkingDays(civil.Max, 1, cfg.IsWorkingDay); err == nil {
		t.Error("past the last day")
	}
	for value, note := range map[string]string{"1m": "22nd", "2m": "has no day"} {
		start := date("2027-01-31")
		if value == "1m" {
			start = date("2027-01-22")
		}
		_, notes, err := todos.ResolveDay("due", value, start, cfg)
		if err != nil {
			t.Error(value, note, notes, err)
		}
	}
}
