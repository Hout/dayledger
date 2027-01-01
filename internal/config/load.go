package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/strftime"
)

var weekdayNames = map[string]int{
	"mon": 0, "tue": 1, "wed": 2, "thu": 3, "fri": 4, "sat": 5, "sun": 6,
}

func readFile(path string) (map[string]any, error) {
	raw := map[string]any{}
	// A path below a file does not exist either.
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return raw, nil
	}
	content, err := os.ReadFile(path)
	if err == nil {
		_, err = toml.Decode(string(content), &raw)
	}
	if err != nil {
		return nil, errs.Wrap(err, errs.Config, "Cannot read config %s: %v", path, err)
	}
	return raw, nil
}

// Load reads config.toml from the journal directory, or configPath if given.
func Load(dataDir, configPath string) (Config, error) {
	c := Default(dataDir)
	path := pathy.Join(dataDir, "config.toml")
	if configPath != "" {
		path = pathy.ExpandUser(configPath)
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return c, errs.Configf("%s", "Config file not found: "+path)
		}
	}
	raw, err := readFile(path)
	if err != nil {
		return c, err
	}
	format, todos, err := sections(raw)
	if err != nil {
		return c, err
	}
	for _, key := range unknownKeys(raw, format, todos) {
		c.Warnings = append(c.Warnings, "unknown config key "+key+" ignored in "+path)
	}
	c.DateFormat = text(format, "date", c.DateFormat)
	c.DatetimeFormat = text(format, "datetime", c.DatetimeFormat)
	if err := validateFormats(c.DateFormat, c.DatetimeFormat); err != nil {
		return c, err
	}
	if err := c.loadTodos(todos); err != nil {
		return c, err
	}
	return c.WithZone(text(format, "timezone", "local"))
}

func (c *Config) loadTodos(todos map[string]any) error {
	c.DefaultPriority = text(todos, "default_priority", c.DefaultPriority)
	if c.DefaultPriority != "low" && c.DefaultPriority != "normal" && c.DefaultPriority != "high" {
		return errs.Configf("todos.default_priority must be low, normal, or high")
	}
	// A slice, so that the same file always reports the same key.
	for _, setting := range []struct {
		key    string
		target *int
	}{
		{"default_due_working_days", &c.DueDays},
		{"default_plan_working_days", &c.PlanDays},
		{"max_per_workday", &c.MaxPerWorkday},
	} {
		if err := count(todos, setting.key, setting.target); err != nil {
			return err
		}
	}
	if err := c.loadWorkingDays(todos); err != nil {
		return err
	}
	if value, ok := todos["done_entry"]; ok {
		done, isBool := value.(bool)
		if !isBool {
			return errs.Configf("todos.done_entry must be true or false")
		}
		c.DoneEntry = done
	}
	return c.loadHolidays(todos)
}

func sections(raw map[string]any) (format, todos map[string]any, err error) {
	section := func(name string) (map[string]any, bool) {
		value, present := raw[name]
		if !present {
			return nil, true
		}
		table, ok := value.(map[string]any)
		return table, ok
	}
	format, formatOK := section("format")
	todos, todosOK := section("todos")
	if !formatOK || !todosOK {
		return nil, nil, errs.Configf("Config sections [format] and [todos] must be tables")
	}
	return format, todos, nil
}

// knownKeys are the keys of each section.
var knownKeys = map[string][]string{
	"format": {"date", "datetime", "timezone"},
	"todos": {
		"default_priority", "default_due_working_days", "default_plan_working_days",
		"max_per_workday", "done_entry", "working_days", "holidays",
	},
}

// unknownKeys are the keys and sections nothing reads, such as typos, sorted.
func unknownKeys(raw, format, todos map[string]any) []string {
	var unknown []string
	for name := range raw {
		if _, ok := knownKeys[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	for name, table := range map[string]map[string]any{"format": format, "todos": todos} {
		for key := range table {
			if !slices.Contains(knownKeys[name], key) {
				unknown = append(unknown, name+"."+key)
			}
		}
	}
	slices.Sort(unknown)
	return unknown
}

func text(table map[string]any, key, fallback string) string {
	value, ok := table[key]
	if !ok {
		return fallback
	}
	return fmt.Sprint(value)
}

// Directives whose value depends on the year, so they need one in the format.
var yearBound = regexp.MustCompile(`%[-_0^#]*\d*[EO]?[jUWV]`)

func validateFormats(date, datetime string) error {
	formats := [][2]string{{"format.date", date}, {"format.datetime", datetime}}
	for _, f := range formats {
		if strings.Contains(f[1], "%Z") || strings.Contains(f[1], "%z") {
			return errs.Configf("%s", f[0]+" must not contain %Z or %z; zone is appended automatically")
		}
	}
	for _, f := range formats {
		if err := strftime.Validate(f[1]); err != nil {
			return errs.Configf("%s", "Invalid strftime directive: "+err.Error())
		}
	}
	for _, f := range formats {
		if !strftime.HasYear(f[1]) && yearBound.MatchString(strings.ReplaceAll(f[1], "%%", "")) {
			return errs.Configf("%s",
				f[0]+" without a year must not contain %j, %U, %W or %V; they need the year")
		}
	}
	return nil
}

func count(table map[string]any, key string, target *int) error {
	value, ok := table[key]
	if !ok {
		return nil
	}
	number, isInt := value.(int64)
	if !isInt {
		return errs.Configf("%s", "todos."+key+" must be an integer")
	}
	if number < 0 {
		return errs.Configf("%s", "todos."+key+" must be >= 0")
	}
	*target = int(min(number, 1<<31))
	return nil
}

func list(value any) ([]any, bool) {
	switch items := value.(type) {
	case []any:
		return items, true
	case []map[string]any:
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out, true
	}
	return nil, false
}

func (c *Config) loadWorkingDays(todos map[string]any) error {
	value, present := todos["working_days"]
	if !present {
		return nil
	}
	items, ok := list(value)
	if !ok || len(items) == 0 {
		return errs.Configf("todos.working_days must be a non-empty list of weekdays")
	}
	c.WorkingDays = [7]bool{}
	for _, item := range items {
		day, known := weekdayNames[pytext.Lower(pytext.Strip(fmt.Sprint(item)))]
		if !known {
			return errs.Configf("%s", "Invalid weekday "+repr(item)+"; use mon..sun")
		}
		c.WorkingDays[day] = true
	}
	return nil
}

func repr(value any) string {
	if s, ok := value.(string); ok {
		return pytext.Repr(s)
	}
	return fmt.Sprint(value)
}

var holiday = regexp.MustCompile(`^(\d{4}-)?(\d\d)-(\d\d)$`)

// holidayText is how a TOML value reads: a date as YYYY-MM-DD.
func holidayText(item any) string {
	t, ok := item.(time.Time)
	if !ok {
		return fmt.Sprint(item)
	}
	if t.Location().String() == "date-local" {
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04:05")
}

// loadHolidays takes TOML dates or "YYYY-MM-DD" for one day, "MM-DD" for every year.
func (c *Config) loadHolidays(todos map[string]any) error {
	value, present := todos["holidays"]
	if !present {
		return nil
	}
	items, ok := list(value)
	if !ok {
		return errs.Configf("todos.holidays must be a list of dates")
	}
	for _, item := range items {
		written := holidayText(item)
		if !c.addHoliday(written) {
			return errs.Configf("%s",
				"Invalid todos.holidays date "+pytext.Repr(written)+"; use YYYY-MM-DD or MM-DD")
		}
	}
	return nil
}

func (c *Config) addHoliday(written string) bool {
	found := holiday.FindStringSubmatch(written)
	if found == nil {
		return false
	}
	if found[1] != "" {
		day, ok := civil.Parse(written)
		c.Holidays[day] = ok
		return ok
	}
	// A leap year allows 02-29.
	day, ok := civil.Parse("2000-" + written)
	if ok {
		c.Yearly[day.String()[5:]] = true
	}
	return ok
}
