//go:build parity

package parity

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

// The reference Monday, shortly after noon in Amsterdam.
const defaultNow = "2026-12-28T12:00:00+01:00"

// step is one command of a scenario.
type step struct {
	args  []string
	stdin string
	now   string
	env   []string
	// editor is a shell script that gets the file to edit as $1.
	editor string
	// files are written below the work directory before the command runs.
	files map[string]string
	// usage: a command-line usage error, where only the exit code must match.
	usage bool
	// loose: stderr quotes a library's wording, so only its first words must match.
	loose bool
}

type scenario struct {
	name  string
	steps []step
	// sql is a script that makes data/dayledger.db before the first step.
	sql string
}

func cmd(args ...string) step { return step{args: args} }

type runner struct {
	command []string
	work    string
}

type result struct {
	code           int
	stdout, stderr string
}

func (r runner) run(t *testing.T, s step) result {
	t.Helper()
	for name, content := range s.files {
		path := filepath.Join(r.work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := s.now
	if now == "" {
		now = defaultNow
	}
	command := exec.Command(r.command[0], append(slices.Clone(r.command[1:]), s.args...)...)
	command.Dir = r.work
	command.Stdin = strings.NewReader(s.stdin)
	command.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + r.work,
		"XDG_STATE_HOME=" + filepath.Join(r.work, "state"),
		"TMPDIR=" + filepath.Join(r.work, "tmp"),
		"TZ=Europe/Amsterdam",
		"LANG=C.UTF-8",
		"DAYLEDGER_NOW=" + now,
		"DAYLEDGER_BIN=" + filepath.Join(r.work, "dayledger"),
	}
	if s.editor != "" {
		script := filepath.Join(r.work, "editor.sh")
		if err := os.WriteFile(script, []byte(s.editor), 0o600); err != nil {
			t.Fatal(err)
		}
		command.Env = append(command.Env, "DAYLEDGER_EDITOR=sh "+script)
	}
	command.Env = append(command.Env, s.env...)
	var out, errOut bytes.Buffer
	command.Stdout, command.Stderr = &out, &errOut
	err := command.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return result{command.ProcessState.ExitCode(), r.normal(out.String()), r.normal(errOut.String())}
}

var tempName = regexp.MustCompile(`(journal-rejected-|journal-|\.backup-|\.export-)[A-Za-z0-9_]+\.md`)

// normal removes what legitimately differs between two runs or implementations.
func (r runner) normal(text string) string {
	text = strings.ReplaceAll(text, r.work, "$WORK")
	text = tempName.ReplaceAllString(text, "${1}X.md")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		var compact bytes.Buffer
		if (strings.HasPrefix(line, "{") || strings.HasPrefix(line, "[")) &&
			json.Compact(&compact, []byte(line)) == nil {
			lines[i] = compact.String()
		}
	}
	return strings.Join(lines, "\n")
}

// state describes the journal and backups left behind: files, modes and database rows.
func (r runner) state(t *testing.T) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(r.work, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(r.work, path)
		if err != nil {
			return err
		}
		if name == "tmp" || name == "editor.sh" || name == "dayledger" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if name == "." || strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&out, "%s %v\n", name, info.Mode())
		switch {
		case entry.IsDir():
		case strings.HasSuffix(name, ".db"):
			out.WriteString(dump(t, path))
		default:
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out.WriteString(r.normal(string(content)) + "\n")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

var dumped = []string{
	"PRAGMA user_version",
	"PRAGMA journal_mode",
	"SELECT type, name, sql FROM sqlite_master ORDER BY type, name",
	"SELECT * FROM entries ORDER BY id",
	"SELECT * FROM entry_tags ORDER BY entry_id, tag",
	"SELECT * FROM todos ORDER BY id",
	"SELECT * FROM todo_tags ORDER BY todo_id, tag",
	"SELECT * FROM todo_events ORDER BY id",
	"SELECT seq, kind, entity_id, op, fields FROM change_log ORDER BY seq",
	"SELECT one, length(epoch), pruned_through FROM change_meta",
}

var spaces = regexp.MustCompile(`\s+`)

func dump(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var out strings.Builder
	for _, query := range dumped {
		out.WriteString("> " + query + "\n")
		rows, err := db.Query(query)
		if err != nil {
			fmt.Fprintf(&out, "%v\n", err)
			continue
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			for i, value := range values {
				if text, ok := value.(string); ok && columns[i] == "sql" {
					// Schema text differs only in layout.
					values[i] = spaces.ReplaceAllString(text, " ")
				}
			}
			fmt.Fprintf(&out, "%q\n", fmt.Sprint(values...))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
	}
	return out.String()
}

// implementation returns the command for "python" or "go".
func implementation(t *testing.T, name string) []string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if name == "python" {
		return []string{
			filepath.Join(root, "legacy", ".venv", "bin", "python"),
			filepath.Join(root, "internal", "parity", "pyclock.py"),
		}
	}
	binary := filepath.Join(t.TempDir(), "dayledger")
	build := exec.Command("go", "build", "-tags", "parity", "-o", binary, "./cmd/dayledger")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	return []string{binary}
}

func newRunner(t *testing.T, command []string) runner {
	t.Helper()
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(work, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Editor scripts call the implementation under test by this name.
	script := "#!/bin/sh\nexec " + strings.Join(command, " ") + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(work, "dayledger"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return runner{command, work}
}

// seed makes a journal holding the database that the script builds.
func (r runner) seed(t *testing.T, script string) {
	t.Helper()
	content, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.work, "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "dayledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(string(content)); err != nil {
		t.Fatal(err)
	}
}

func firstWords(text string) string {
	words := strings.Fields(text)
	return strings.Join(words[:min(len(words), 3)], " ")
}

func TestParity(t *testing.T) {
	candidate := os.Getenv("PARITY_CANDIDATE")
	if candidate == "" {
		candidate = "go"
	}
	reference, other := implementation(t, "python"), implementation(t, candidate)
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			want, got := newRunner(t, reference), newRunner(t, other)
			if sc.sql != "" {
				want.seed(t, sc.sql)
				got.seed(t, sc.sql)
			}
			for i, s := range sc.steps {
				a, b := want.run(t, s), got.run(t, s)
				if s.usage {
					a.stdout, a.stderr, b.stdout, b.stderr = "", "", "", ""
				}
				if s.loose {
					a.stderr, b.stderr = firstWords(a.stderr), firstWords(b.stderr)
				}
				if a != b {
					t.Fatalf("step %d %q differs\n--- python: exit %d\n%s%s\n--- %s: exit %d\n%s%s",
						i+1, s.args, a.code, a.stdout, a.stderr, candidate, b.code, b.stdout, b.stderr)
				}
			}
			if a, b := want.state(t), got.state(t); a != b {
				t.Fatalf("stored state differs\n%s", firstDifference(a, b))
			}
		})
	}
}

func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return fmt.Sprintf("line %d\n--- python: %s\n--- other:  %s", i+1, x[i], y[i])
		}
	}
	return fmt.Sprintf("python has %d lines, other %d", len(x), len(y))
}

// TestSharedDatabase has both versions write one journal at the same time.
func TestSharedDatabase(t *testing.T) {
	python, goBinary := implementation(t, "python"), implementation(t, "go")
	journal := newRunner(t, python)
	other := runner{goBinary, journal.work}
	journal.run(t, cmd("add", "first"))
	const each = 8
	var wg sync.WaitGroup
	for i := range 2 * each {
		writer := journal
		if i%2 == 1 {
			writer = other
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := writer.run(t, cmd("--dir", "data", "add", "TODO: shared #x")); got.code != 0 {
				t.Errorf("%q exited %d: %s", writer.command[0], got.code, got.stderr)
			}
		}()
	}
	wg.Wait()
	a, b := journal.run(t, cmd("--dir", "data", "todos", "--json")), other.run(t, cmd("--dir", "data", "todos", "--json"))
	if a.stdout != b.stdout || strings.Count(a.stdout, `"status"`) != 2*each {
		t.Errorf("python sees\n%s\ngo sees\n%s", a.stdout, b.stdout)
	}
}

// TestLeftoverAcrossVersions has Go take up a day file that Python left behind.
func TestLeftoverAcrossVersions(t *testing.T) {
	python := newRunner(t, implementation(t, "python"))
	other := runner{implementation(t, "go"), python.work}
	python.run(t, cmd("add", "--at", "2026-12-28 09:15", "café"))
	bad := step{args: []string{"--dir", "data", "day", "--live"}, editor: "sleep 0.6\nprintf '\\n## 99:00\\nbad\\n' >> \"$1\"\nsleep 0.6\n"}
	if got := python.run(t, bad); got.code != 1 {
		t.Fatal(got)
	}
	got := other.run(t, step{args: []string{"--dir", "data", "day", "--live"}, editor: "true"})
	if got.code != 1 || !strings.Contains(got.stderr, "has unsaved text") || strings.Contains(got.stderr, "unknown what") {
		t.Errorf("exit %d: %s", got.code, got.stderr)
	}
}
