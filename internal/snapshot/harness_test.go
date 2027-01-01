//go:build unix

package snapshot

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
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
}

type scenario struct {
	name  string
	steps []step
	// sql is a script that makes data/dayledger.db before the first step.
	sql string
}

func cmd(args ...string) step { return step{args: args} }

type runner struct {
	binary string
	work   string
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
	command := exec.Command(r.binary, s.args...)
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

// normal removes what legitimately differs between two runs.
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
		dumpRows(t, db, query, &out)
	}
	return out.String()
}

// build compiles the program with the clock that DAYLEDGER_NOW fixes.
func build(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "dayledger")
	command := exec.Command("go", "build", "-tags", "snapshot", "-o", binary, "./cmd/dayledger")
	command.Dir = root
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	return binary
}

func newRunner(t *testing.T, binary string) runner {
	t.Helper()
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(work, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Editor scripts call the implementation under test by this name.
	script := "#!/bin/sh\nexec " + binary + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(work, "dayledger"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return runner{binary, work}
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

var update = flag.Bool("update", false, "rewrite the recorded snapshots")

// transcript runs a scenario and describes everything it printed and stored.
func transcript(t *testing.T, binary string, sc scenario) string {
	t.Helper()
	r := newRunner(t, binary)
	if sc.sql != "" {
		r.seed(t, sc.sql)
	}
	var out strings.Builder
	for i, s := range sc.steps {
		got := r.run(t, s)
		fmt.Fprintf(&out, "=== step %d %q: exit %d\n--- stdout\n%s\n--- stderr\n%s\n",
			i+1, s.args, got.code, got.stdout, got.stderr)
	}
	out.WriteString("=== stored\n" + r.state(t))
	return out.String()
}

func TestSnapshots(t *testing.T) {
	// File modes are part of the snapshot.
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
	binary := build(t)
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			got := transcript(t, binary, sc)
			path := filepath.Join("testdata", sc.name+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("differs from %s (rewrite with -update)\n%s", path, firstDifference(string(want), got))
			}
		})
	}
}

func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return fmt.Sprintf("line %d\n--- want: %s\n--- got:  %s", i+1, x[i], y[i])
		}
	}
	return fmt.Sprintf("want %d lines, got %d", len(x), len(y))
}

func dumpRows(t *testing.T, db *sql.DB, query string, out *strings.Builder) {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		fmt.Fprintf(out, "%v\n", err)
		return
	}
	defer func() { _ = rows.Close() }()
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
		fmt.Fprintf(out, "%q\n", fmt.Sprint(values...))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
