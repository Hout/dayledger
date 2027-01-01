package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/store"
)

type run struct {
	code     int
	out, err string
}

// setup isolates the trust list, zone and working directory.
func setup(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("TZ", "Europe/Amsterdam")
	for _, name := range []string{"DAYLEDGER_DIR", "DAYLEDGER_EDITOR", "VISUAL", "EDITOR", "COLUMNS", "LINES"} {
		t.Setenv(name, "")
	}
	t.Chdir(dir)
	return dir
}

func invoke(stdin string, args ...string) run {
	var out, errOut bytes.Buffer
	code := Main(args, strings.NewReader(stdin), &out, &errOut)
	return run{code, out.String(), errOut.String()}
}

// want runs a command and checks its exit code and that its output holds each
// expected text.
func want(t *testing.T, code int, expected []string, args ...string) run {
	t.Helper()
	got := invoke("", args...)
	check(t, got, code, expected, args)
	return got
}

func check(t *testing.T, got run, code int, expected, args []string) {
	t.Helper()
	if got.code != code {
		t.Errorf("%q exited %d, want %d\n%s%s", args, got.code, code, got.out, got.err)
	}
	for _, text := range expected {
		if !strings.Contains(got.out+got.err, text) {
			t.Errorf("%q lacks %q:\n%s%s", args, text, got.out, got.err)
		}
	}
}

func say(texts ...string) []string { return texts }

func editorScript(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DAYLEDGER_EDITOR", "sh "+path)
}

func today() string { return civil.Of(time.Now()).String() }

func TestAddListSearch(t *testing.T) {
	setup(t)
	want(t, 0, say("creating new journal", "#1 ", "[", "Europe/Amsterdam"), "add", "bus #Bus\nTODO: call #car\n  TODO: indented")
	check(t, invoke("piped\r\nlines\r\n", "add"), 0, say("#2 "), nil)
	check(t, invoke("from stdin", "add", "--text", "-"), 0, say("#3 "), nil)
	want(t, 0, say("#4 "), "add", "- TODO: bulleted")
	want(t, 0, say("#5 2026-12-01 09:00"), "add", "--tz", "Asia/Tokyo", "--at", "2026-12-01 09:00", "tokyo")
	want(t, 0, say("piped\nlines", "bus #Bus"), "list")
	want(t, 0, say("showing the newest 1"), "list", "--limit", "1", "--compact")
	want(t, 0, say("bus"), "search", "BUS", "--tag", "#car", "--from", "2026-01-01", "--to", "2099-01-01")
	out := want(t, 0, say(`"tags":["bus","car"]`), "list", "--tag", "bus", "--json").out
	var entries []map[string]any
	if err := json.Unmarshal([]byte(out), &entries); err != nil || len(entries) != 1 {
		t.Error(out, err)
	}
	want(t, 0, say("bus  (1)", "car  (1)"), "tags")
	want(t, 0, say("tokyo"), "list", "--date", "2026-12-01", "--untagged", "--not-tag", "x")
	for message, args := range map[string][]string{
		"one of":                {"add", "a", "--editor"},
		"text is required":      {"add", " "},
		"not valid UTF-8":       {"add", "\xff"},
		"Argument '--text'":     {"add", "--text", "\xff"},
		"Argument '--from'":     {"list", "--from", "\xff"},
		"Unknown IANA":          {"add", "--tz", "No/Where", "x"},
		"Invalid datetime":      {"add", "--at", "never", "x"},
		"--limit must":          {"list", "--limit", "-1"},
		"cannot be used":        {"list", "--json", "--oneline"},
		"Invalid date 'x'":      {"list", "--date", "x"},
		"untagged cannot":       {"list", "--untagged", "--tag", "a"},
		"Invalid date 'y'":      {"list", "--to", "y"},
		"Invalid date 'z'":      {"list", "--from", "z"},
		"Config file not found": {"--config", "none.toml", "list"},
		"Argument 'query'":      {"search", "\xff"},
	} {
		want(t, 1, say("error: ", message), args...)
	}
	check(t, invoke("\xff", "add"), 1, say("Stdin is not valid UTF-8"), nil)
	check(t, invoke("a\x00", "add"), 1, say("Stdin contains a NUL"), nil)
	for _, args := range [][]string{
		{}, {"nope"}, {"list", "--nope"}, {"list", "--limit", "x"}, {"todo"}, {"tag", "x"},
		{"list", "--dir", "."}, {"search"}, {"entry", "show", "x"}, {"entry", "show"},
		{"todos", "--status", "x"}, {"todo", "advance", "1"},
	} {
		want(t, 2, say("error: "), args...)
	}
	want(t, 0, say("Usage:", "plan"), "--help")
}

func TestTodosAndPlan(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "TODO: one #a\nTODO: two\nTODO: three due:2099-01-05 prio:high")
	id := want(t, 0, say("one #a"), "todos", "--oneline").out
	prefix := time.Now().Format("060102")
	one, two := prefix+"-1", prefix+"-2"
	if !strings.Contains(id, one) {
		t.Fatal(id)
	}
	want(t, 0, say("["+one+"] updated"), "todo", "edit", one, "--priority", "low", "--due", "2099-02-02", "--plan", "tomorrow", "--text", "one #b", "--note", "n")
	want(t, 0, say("no changes"), "todo", "edit", one, "--priority", "low")
	want(t, 0, say("updated"), "todo", "edit", one, "--due", "+1w", "--plan", "+1w")
	want(t, 0, say("updated"), "todo", "edit", one, "--due", "none", "--plan", "auto")
	want(t, 0, say("updated"), "todo", "edit", one, "--blocked", "parts")
	want(t, 0, say("blocked 0d: parts"), "todos", "--blocked")
	want(t, 0, say(`"blocked_since":"`), "todos", "--blocked", "--json")
	want(t, 0, say("blocked:  since", "tags:     #b", "entry text (#1):"), "todo", "show", one)
	want(t, 0, say(`"mentions":[{"kind":"origin"`), "todo", "show", one, "--json")
	want(t, 0, nil, "add", "ask about "+one+"\nTODO: follow "+one)
	want(t, 0, say("mentioned in:", "about", "(open)"), "todo", "show", one)
	want(t, 0, say("logged as #", "updated"), "todo", "edit", one, "--status", "done")
	want(t, 0, say(`"completed_at":"`), "todos", "--completed", "--json", "--from", today(), "--to", today())
	want(t, 0, say("one #b"), "todos", "--completed")
	want(t, 0, say("created", "status  open -> done", "(n)"), "todo", "history", one)
	want(t, 0, say("two"), "todo", "find", "two")
	want(t, 0, say("three"), "todos", "--priority", "high", "--due-after", today(), "--due-before", "2099-12-31", "--search", "three", "--status", "open")
	want(t, 0, say("two"), "todos", "--no-due", "--json")
	want(t, 0, nil, "todos", "--overdue")
	want(t, 0, say("] planned ", "(was "), "todo", "postpone", two)
	want(t, 0, say("] planned "), "todo", "postpone", two, "--to", "2099-03-03")
	want(t, 0, say("] planned "), "todo", "postpone", two, "--by", "1w")
	want(t, 0, say("] planned "), "todo", "advance", two, "--by", "1d")
	for message, args := range map[string][]string{
		"Invalid shift":                 {"todo", "postpone", two, "--by", "x"},
		"Invalid plan:x":                {"todo", "postpone", two, "--to", "x"},
		"Invalid due:x":                 {"todo", "edit", two, "--due", "x"},
		"Invalid plan:y":                {"todo", "edit", two, "--plan", "y"},
		"Invalid date 'none'":           {"todo", "postpone", two, "--to", "none"},
		"need --completed":              {"todos", "--from", today()},
		"done todos only":               {"todos", "--completed", "--status", "open"},
		"cannot be combined":            {"todos", "--completed", "--blocked"},
		"--wrap needs":                  {"todos", "--wrap"},
		"needs a terminal":              {"todos", "--watch"},
		"--watch cannot":                {"todos", "--watch", "--json"},
		"--watch lists open todos;":     {"todos", "--watch", "--blocked"},
		"--watch lists open todos only": {"todos", "--watch", "--status", "done"},
		"Invalid date":                  {"todos", "--due-before", "q"},
		"Invalid date 'r'":              {"todos", "--due-after", "r"},
	} {
		want(t, 1, say(message), args...)
	}
	want(t, 2, nil, "todo", "show", "999999-9")
	want(t, 2, say("Ambiguous"), "todo", "history", prefix)

	if err := os.WriteFile("data/config.toml", []byte("[todos]\nmax_per_workday = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, 0, say("has ", "open todos (max 1)"), "add", "TODO: a\nTODO: b due:tomorrow")
	want(t, 0, say("moves:", "dry run", "/1 -> "), "plan")
	want(t, 0, say("dry run"), "plan", "--keep", two, "--unfinished")
	want(t, 0, nil, "plan", "--apply", "--unfinished")
	want(t, 2, nil, "plan", "--keep", "zzz")
}

func TestEntries(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "prose #a\nTODO: keep")
	want(t, 0, say("id:         #1", "tags:       #a", "todos:", "body:"), "entry", "show", "1")
	want(t, 0, say(`"local_date"`), "entry", "show", "1", "--json")
	want(t, 0, say("#1 updated"), "entry", "edit", "1", "--text", "new\n  TODO: not one")
	want(t, 0, say("#1 no changes"), "entry", "edit", "1", "--tz", "Europe/Amsterdam")
	check(t, invoke("via stdin\n", "entry", "edit", "1", "--text", "-"), 0, say("updated"), nil)
	editorScript(t, `printf 'TODO: added due:today\n' >> "$1"`)
	want(t, 0, say("updated", "added"), "entry", "edit", "1", "-e")
	want(t, 0, say("#2 "), "add", "-e")
	editorScript(t, `printf 'TODO: x prio:no\n' > "$1"`)
	got := want(t, 1, say("Invalid priority", "your text was saved to "), "add", "-e")
	saved := strings.TrimSpace(got.err[strings.Index(got.err, "saved to ")+9:])
	if content, err := os.ReadFile(saved); err != nil || string(content) != "TODO: x prio:no\n" {
		t.Error(saved, err)
	}
	_ = os.Remove(saved)
	want(t, 1, say("is missing", "your text was saved to "), "entry", "edit", "1", "-e")
	for script, message := range map[string]string{
		"exit 3":                "Editor exited with status 3",
		"kill -9 $$":            "Editor exited with status -9",
		`printf '\377' > "$1"`:  "not valid UTF-8; your text was kept in",
		`printf 'a\000' > "$1"`: "contains a NUL character",
		`rm "$1"`:               "Cannot read editor file",
	} {
		editorScript(t, script)
		want(t, 1, say(message), "add", "-e")
	}
	for command, message := range map[string]string{
		"no-such-editor": "Editor not found",
		"'open":          "No closing quotation",
		"a\\":            "No escaped character",
		"  ":             "No editor configured",
		"/":              "Cannot run editor",
	} {
		t.Setenv("DAYLEDGER_EDITOR", command)
		want(t, 1, say(message), "add", "-e")
	}
	want(t, 0, say("#1 deleted (2 todos hidden)"), "entry", "delete", "1")
	want(t, 0, say("(deleted "), "entry", "deleted")
	want(t, 0, say(`"deleted_at":"`), "entry", "deleted", "--json")
	want(t, 0, say("#1 restored (2 todos visible)"), "entry", "restore", "1")
	want(t, 1, say("is not deleted"), "entry", "restore", "1")
	want(t, 2, say("No entry #99"), "entry", "delete", "99")
	for message, args := range map[string][]string{
		"Give --text":      {"entry", "edit", "1"},
		"not both":         {"entry", "edit", "1", "--text", "x", "-e"},
		"text is required": {"entry", "edit", "1", "--text", " "},
		"Invalid datetime": {"entry", "edit", "1", "--at", ""},
		"cannot be used":   {"entry", "deleted", "--json", "--compact"},
	} {
		want(t, 1, say(message), args...)
	}
}

func TestTagsExportBackup(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "a #bus\nTODO: ride #bus")
	want(t, 0, nil, "add", "b #tram")
	want(t, 0, nil, "entry", "delete", "2")
	want(t, 0, say("would rename #bus -> #x: 1 entry, 1 todo"), "tag", "rename", "bus", "x", "--dry-run")
	want(t, 0, say("renamed #bus -> #tram", "backup: "), "tag", "rename", "bus", "tram", "--merge")
	want(t, 0, say("(including 1 deleted entry)"), "tag", "rename", "tram", "z")
	want(t, 1, say("Invalid tag name"), "tag", "rename", "a b", "c")
	want(t, 1, say("Invalid tag name"), "tag", "rename", "a", "c d")
	want(t, 2, say("No tag #q"), "tag", "rename", "q", "r")
	want(t, 0, say("# ", "| ID | Status |"), "export")
	want(t, 0, nil, "export", "--out", "sub/out.md")
	if info, err := os.Stat("sub/out.md"); err != nil || info.Mode().Perm() != 0o600 {
		t.Error(err)
	}
	want(t, 1, say("Cannot write"), "export", "--out", "sub/out.md/x")
	want(t, 1, say("Cannot write"), "export", "--out", "sub")
	want(t, 0, say("backups/journal-"), "backup", "--force")
	want(t, 0, say("copy.db"), "backup", "copy.db")
	want(t, 1, say("exists"), "backup", "copy.db")
	want(t, 0, nil, "backup", "copy.db", "--force")
}

func TestTrustAndDirectories(t *testing.T) {
	dir := setup(t)
	if err := os.MkdirAll("data", 0o700); err != nil {
		t.Fatal(err)
	}
	want(t, 1, say("Untrusted journal"), "list")
	want(t, 0, say("trusted "+dir), "trust")
	want(t, 0, nil, "trust")
	want(t, 0, nil, "list")
	want(t, 0, nil, "--dir", "a/b/journal", "add", "x")
	if content, err := os.ReadFile("a/b/journal/.gitignore"); err != nil || string(content) != "*\n" {
		t.Error(err)
	}
	t.Setenv("DAYLEDGER_DIR", "a/b/journal")
	want(t, 0, say("x"), "list")
	t.Setenv("DAYLEDGER_DIR", "")
	want(t, 2, say("No journal at none"), "--dir", "none", "trust")
	if err := os.WriteFile("file", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, 1, say("Cannot create journal directory"), "--dir", "file", "list")
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "file"))
	want(t, 1, say("trust list"), "list")
	// A named journal works without the trust list.
	want(t, 0, nil, "--dir", "other", "list")
}

func TestDay(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "one")
	editorScript(t, "true")
	want(t, 0, say("no changes"), "day")
	editorScript(t, `printf '\n## 08:00\nTODO: new\n  TODO: indented\n' >> "$1"`)
	want(t, 0, say("added #2", "new", "indented line is plain text"), "day", today())
	editorScript(t, `printf '# `+today()+`\n' > "$1"`)
	want(t, 1, say("deleting was not confirmed", "your text was saved to "), "day")
	want(t, 1, say("Invalid date"), "day", "zz")
	editorScript(t, `sed 's/^one$/two/' "$1" > "$1.n"; mv "$1.n" "$1"`)
	want(t, 0, say("updated #1"), "day")
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, syscall.EPIPE }

func TestClosedPipe(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "x")
	if code := Main([]string{"list"}, strings.NewReader(""), brokenPipe{}, io.Discard); code != 1 {
		t.Error(code)
	}
}

func TestWatchLines(t *testing.T) {
	setup(t)
	t.Setenv("HOME", filepath.Dir(mustGetwd(t)))
	want(t, 0, nil, "add", "TODO: a rather long todo that has to wrap somewhere along the line due:today\nTODO: later\nTODO: stuck\nTODO: late")
	prefix := time.Now().Format("060102")
	want(t, 0, nil, "todo", "edit", prefix+"-3", "--blocked", "x")
	a := &app{out: &output{to: io.Discard}, err: &output{to: io.Discard}}
	dir := "data"
	a.dir = &dir
	j, err := a.open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j.store.Close() }()
	rows, err := j.store.ListTodos(store.TodoQuery{Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	rows[3].Due = "2000-01-01"
	full := strings.Join(j.watchLines(rows, j.today(), time.Now(), 40, 40), "\n")
	for _, text := range []string{"4 open", "overdue:", "blocked:", "today:", "later:"} {
		if !strings.Contains(full, text) {
			t.Error(full)
		}
	}
	cut := j.watchLines(rows, j.today(), time.Now(), 6, 0)
	if len(cut) != 5 || !strings.HasSuffix(cut[4], "more") {
		t.Errorf("%q", cut)
	}
	j.cfg.DataDir = "data"
	if header := j.watchLines(nil, j.today(), time.Now(), 9, 0)[0]; !strings.Contains(header, "~/") {
		t.Error(header)
	}
	if homeRelative(os.Getenv("HOME")) != "~" || homeRelative("/elsewhere") != "/elsewhere" {
		t.Error("home")
	}
	t.Setenv("COLUMNS", "33")
	t.Setenv("LINES", "7")
	if w, h := terminalSize(nil); w != 33 || h != 7 {
		t.Error(w, h)
	}
}

func TestTerminalSizePrefersTheTerminal(t *testing.T) {
	setup(t)
	t.Setenv("COLUMNS", "33")
	t.Setenv("LINES", "7")
	old := ttySize
	t.Cleanup(func() { ttySize = old })
	ttySize = func(int) (int, int, error) { return 100, 40, nil }
	if w, h := terminalSize(os.Stdout); w != 100 || h != 40 {
		t.Error(w, h)
	}
	// An unknown dimension still comes from the environment.
	ttySize = func(int) (int, int, error) { return 100, 0, nil }
	if w, h := terminalSize(os.Stdout); w != 100 || h != 7 {
		t.Error(w, h)
	}
}

func TestNumbersRejectUnderscores(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "one")
	for _, args := range [][]string{
		{"entry", "delete", "0_1"}, {"entry", "show", "_1_"}, {"list", "--limit", "1_0"},
	} {
		want(t, 2, say("invalid int value"), args...)
	}
	want(t, 0, say("one"), "entry", "show", " 1 ")
}

func TestUnknownConfigKeyWarnsOnStderr(t *testing.T) {
	setup(t)
	if err := os.WriteFile("c.toml", []byte("[todos]\nmax_per_workdays = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := want(t, 0, nil, "--config", "c.toml", "list", "--json")
	if !strings.Contains(got.err, "warning: unknown config key todos.max_per_workdays") || strings.Contains(got.out, "warning") {
		t.Errorf("%q %q", got.out, got.err)
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

// moveClock sets the clock and returns a function that sets it again.
func moveClock(t *testing.T, text string) func(string) {
	t.Helper()
	original := clock.Now
	t.Cleanup(func() { clock.Now = original })
	set := func(text string) {
		at, err := time.Parse(time.RFC3339, text)
		if err != nil {
			t.Error(err)
		}
		clock.Now = func() time.Time { return at }
	}
	set(text)
	return set
}

// reading runs a function before the first read.
type reading struct {
	io.Reader
	before func()
}

func (r *reading) Read(p []byte) (int, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.Reader.Read(p)
}

func TestAddCountsFromTheDayOfSaving(t *testing.T) {
	setup(t)
	for _, at := range []string{"", "2026-12-28 12:00"} {
		set := moveClock(t, "2026-12-28T23:58:00+01:00")
		in := &reading{strings.NewReader("TODO: call due:tomorrow plan:today"), func() { set("2026-12-29T00:05:00+01:00") }}
		var out, errOut bytes.Buffer
		code := Main([]string{"add", "--at", at}, in, &out, &errOut)
		check(t, run{code, out.String(), errOut.String()}, 0, say("due 2026-12-30  plan 2026-12-29"), []string{"add", at})
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestFailedOutput(t *testing.T) {
	setup(t)
	want(t, 0, nil, "add", "x")
	for _, args := range [][]string{{"list"}, {"list", "--json"}, {"export"}, {"--help"}} {
		var errOut bytes.Buffer
		code := Main(args, strings.NewReader(""), fullDisk{}, &errOut)
		if code != 1 || strings.Count(errOut.String(), "no space left") != 1 {
			t.Errorf("%q exited %d: %s", args, code, errOut.String())
		}
	}
}

func TestInterruptedAnswer(t *testing.T) {
	// Keeps the signal from ending the test before the prompt listens for it.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, os.Interrupt)
	defer signal.Stop(guard)
	in, typed := io.Pipe()
	a := &app{in: in}
	answered := make(chan string)
	go func() { answered <- a.answer() }()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	limit := time.After(5 * time.Second)
	for waiting := true; waiting; {
		select {
		case got := <-answered:
			if got != "" || !a.interrupted {
				t.Errorf("answer = %q, interrupted = %v", got, a.interrupted)
			}
			waiting = false
		case <-time.After(20 * time.Millisecond):
			if err := self.Signal(os.Interrupt); err != nil {
				t.Skip(err)
			}
		case <-limit:
			t.Fatal("the prompt ignores an interrupt")
		}
	}
	// What is typed next still answers the next question.
	go func() { _, _ = io.WriteString(typed, "yes\n") }()
	if got := a.answer(); got != "yes" {
		t.Errorf("next answer = %q", got)
	}
}

func TestEditorFileIsKeptUntilTheTextIsStored(t *testing.T) {
	dir := setup(t)
	temp := filepath.Join(dir, "temp")
	if err := os.Mkdir(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", temp)
	left := func() []string {
		files, _ := filepath.Glob(filepath.Join(temp, "journal-*"))
		return files
	}
	editorScript(t, `printf 'typed\n' >> "$1"; echo "$1" > used`)
	for _, args := range [][]string{{"add", "-e"}, {"entry", "edit", "1", "-e"}, {"day"}} {
		want(t, 0, nil, args...)
		if files := left(); len(files) != 0 {
			t.Error(args, "left", files)
		}
	}
	editorScript(t, `printf 'TODO: x prio:no\n' >> "$1"; echo "$1" > used`)
	for _, args := range [][]string{{"add", "-e"}, {"entry", "edit", "1", "-e"}, {"day"}} {
		got := want(t, 1, say("your text was saved to "), args...)
		used, err := os.ReadFile("used")
		if err != nil {
			t.Fatal(err)
		}
		path := strings.TrimSpace(string(used))
		// The same file, so there is no moment without one.
		if files := left(); len(files) != 1 || files[0] != path || !strings.Contains(got.err, path) {
			t.Error(args, "kept", files, "want", path)
		}
		_ = os.Remove(path)
	}
}
