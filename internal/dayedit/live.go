package dayedit

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/day"
	"github.com/Hout/dayledger/internal/editor"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/store"
)

const (
	pollEvery = 200 * time.Millisecond
	// A file is read once it stays the same this long, so half-written saves are
	// skipped.
	settle = 100 * time.Millisecond
	// How many earlier versions of a day file a stale save can still start from.
	keepVersions = 50
)

// The first line of a live file names the version an editor's text was loaded from.
var marker = regexp.MustCompile(`(?m)^<!-- journal rev ([0-9]{1,9})\b.*-->[ \t]*$`)

// file is a text read from disk; found is false when there is none.
type file struct {
	text  string
	found bool
}

func read(path string) (file, error) {
	content, err := os.ReadFile(path) //nolint:gosec // files in the journal
	if errors.Is(err, fs.ErrNotExist) {
		return file{}, nil
	}
	if err == nil && !utf8.Valid(content) {
		err = errors.New("not valid UTF-8")
	}
	if err != nil {
		return file{}, errs.Inputf("%s", "Cannot read "+path+": "+err.Error())
	}
	text := editor.UniversalNewlines(string(content))
	if strings.ContainsRune(text, 0) {
		return file{}, errs.Inputf("%s", path+" contains a NUL character")
	}
	return file{text, true}, nil
}

// write replaces path with a private file holding text.
func write(path, text string) error {
	handle, err := os.CreateTemp(pathy.Parent(path), ".day-*")
	if err == nil {
		_, err = handle.WriteString(text)
		if closed := handle.Close(); err == nil {
			err = closed
		}
		if err == nil {
			err = os.Rename(handle.Name(), path)
		}
	}
	if err != nil {
		return errs.Inputf("%s", "Cannot write "+path+": "+err.Error())
	}
	return nil
}

func marked(rev int, text string) string {
	return "<!-- journal rev " + strconv.Itoa(rev) + ": keep this line -->\n" + text
}

// unmarked is a file's content split from its version line.
type unmarked struct {
	// rev is the version the file names, -1 without a line.
	rev int
	// body is the text without that line, blanked with the line emptied, which
	// keeps the line numbers of the file for messages.
	body, blanked string
}

func unmark(content string) unmarked {
	found := marker.FindStringSubmatchIndex(content)
	if found == nil {
		return unmarked{-1, content, content}
	}
	before, after := content[:found[0]], content[found[1]:]
	rev, _ := strconv.Atoi(content[found[2]:found[3]])
	return unmarked{rev, before + strings.TrimPrefix(after, "\n"), before + after}
}

// base is what a .base file holds: the versions written to a day file.
type base struct {
	Rev      int            `json:"rev"`
	Versions map[int]string `json:"versions"`
}

// loadVersions reads a .base file; earlier releases stored one plain text.
func loadVersions(raw file) base {
	out := base{Versions: map[int]string{}}
	switch {
	case !raw.found:
	case !strings.HasPrefix(raw.text, "{"):
		out.Rev, out.Versions[1] = 1, raw.text
	default:
		var data base
		if json.Unmarshal([]byte(raw.text), &data) == nil && data.Versions != nil {
			return data
		}
	}
	return out
}

// Live is the day's file while an editor has it open: every save is applied.
// Outside changes are written to the file too. An editor with unsaved typing does
// not reload, so each written version is kept and a save is merged from the one its
// first line names.
type Live struct {
	editor         *Editor
	Path, basePath string
	// versions are the stored texts the file was brought in step with; also kept
	// on disk, so a leftover file can be merged with what changed since.
	versions map[int]string
	rev      int
	// seen is the file content last handled, stored the last one known to hold
	// nothing unsaved.
	seen, stored file
	feed         *store.Feed
	checked      string
}

// NewLive prepares the day file of an editor.
func NewLive(e *Editor) *Live {
	dir := pathy.Join(e.Cfg.DataDir, "days")
	return &Live{
		editor:   e,
		Path:     pathy.Join(dir, e.Day.String()+".md"),
		basePath: pathy.Join(dir, "."+e.Day.String()+".base"),
		versions: map[int]string{},
	}
}

func (l *Live) keep() error {
	var revs []int
	for rev := range l.versions {
		revs = append(revs, rev)
	}
	slices.Sort(revs)
	for _, rev := range revs[:max(len(revs)-keepVersions, 0)] {
		delete(l.versions, rev)
	}
	content, err := json.Marshal(base{l.rev, l.versions})
	if err != nil {
		return err
	}
	return write(l.basePath, string(content))
}

// show writes the newest version to the file.
func (l *Live) show() error {
	content := marked(l.rev, l.versions[l.rev])
	if err := write(l.Path, content); err != nil {
		return err
	}
	l.seen, l.stored = file{content, true}, file{content, true}
	return nil
}

// Open creates the file from the database, or takes up a leftover one.
func (l *Live) Open() error {
	if err := os.Mkdir(pathy.Parent(l.Path), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return errs.Inputf("%s", "Cannot write "+l.Path+": "+err.Error())
	}
	feed, err := store.NewFeed(l.editor.Store.Path)
	if err != nil {
		return err
	}
	l.feed, l.editor.Store = feed, feed.Store
	if err := l.open(); err != nil {
		_ = feed.Close()
		return err
	}
	return nil
}

// leftover is what an earlier session left behind.
type leftover struct {
	file file
	base base
	unmarked
	// editedFrom is the version the file was edited from, if known.
	editedFrom file
}

func (l *Live) leftover() (leftover, error) {
	var out leftover
	var err error
	if out.file, err = read(l.Path); err != nil {
		return out, err
	}
	raw, err := read(l.basePath)
	if err != nil {
		return out, err
	}
	out.base = loadVersions(raw)
	out.unmarked = unmark(out.file.text)
	rev := out.rev
	if rev < 0 {
		rev = out.base.Rev
	}
	out.editedFrom.text, out.editedFrom.found = out.base.Versions[rev]
	return out, nil
}

func (l leftover) edited() bool { return !l.editedFrom.found || l.body != l.editedFrom.text }

// resume takes up the unsaved text of a leftover file.
func (l *Live) resume(left leftover, current string) error {
	if !left.editedFrom.found {
		l.rev = max(left.rev, 0)
		if l.rev == 0 {
			l.rev = 1
		}
		l.versions = map[int]string{l.rev: current}
	} else {
		l.rev, l.versions = left.base.Rev, left.base.Versions
	}
	if err := l.keep(); err != nil {
		return err
	}
	l.Sync()
	return nil
}

// settleLeftover asks about unsaved text in a leftover file; done is true when it
// was saved, else current is the text to start from.
func (l *Live) settleLeftover(left leftover) (done bool, current string, err error) {
	current, err = l.editor.Text()
	// A file still equal to its base has nothing of its own, however old it is.
	if err != nil || !left.file.found || left.body == current || !left.edited() {
		return false, current, err
	}
	done, err = l.offer(left, current)
	if done || err != nil {
		return done, current, err
	}
	current, err = l.editor.Text()
	return false, current, err
}

// offer asks what to do with unsaved text; done is true when it was saved.
func (l *Live) offer(left leftover, current string) (done bool, err error) {
	ui := l.editor.UI
	if !left.editedFrom.found {
		ui.Say(l.Path + ": unknown what it was edited from; saving it overwrites changes made since")
	}
	if ui.Confirm(l.Path + " has unsaved text. Save it?") {
		return true, l.resume(left, current)
	}
	if !ui.Confirm("Discard it?") {
		return false, errs.Inputf("%s", l.Path+" has unsaved text; move it away or answer above")
	}
	l.editor.until = 0
	return false, nil
}

func (l *Live) open() error {
	l.mentionOthers()
	left, err := l.leftover()
	if err != nil {
		return err
	}
	if left.file.found && left.edited() {
		l.editor.reach([]string{left.body, left.editedFrom.text})
	}
	done, current, err := l.settleLeftover(left)
	if done || err != nil {
		return err
	}
	// Numbering goes on, so a tab still showing the discarded file is not taken for new.
	l.rev = left.base.Rev + 1
	l.versions = map[int]string{l.rev: current}
	if err := l.keep(); err != nil {
		return err
	}
	return l.show()
}

func (l *Live) unsaved(path string, date civil.Date) bool {
	raw, err := read(pathy.Join(pathy.Parent(path), "."+date.String()+".base"))
	if err != nil {
		return true
	}
	content, err := read(path)
	if err != nil {
		return true
	}
	versions, found := loadVersions(raw), unmark(content.text)
	rev := found.rev
	if rev < 0 {
		rev = versions.Rev
	}
	stored, known := versions.Versions[rev]
	return !known || found.body != stored
}

// mentionOthers points out files of other days; they may hold text for a later day.
func (l *Live) mentionOthers() {
	// Not a glob: the journal's own path may hold pattern characters.
	dir := pathy.Parent(l.Path)
	files, _ := os.ReadDir(dir)
	for _, file := range files {
		name, isDay := strings.CutSuffix(file.Name(), ".md")
		date, ok := civil.Parse(name)
		path := pathy.Join(dir, file.Name())
		if !isDay || !ok || path == l.Path || !l.unsaved(path, date) {
			continue
		}
		l.editor.UI.Say(path + " has text that may be unsaved; see 'dayledger day " +
			l.editor.Cfg.FmtDate(date) + " --live'")
	}
}

func (l *Live) settled() (file, error) {
	first, err := read(l.Path)
	if err != nil {
		return first, err
	}
	time.Sleep(settle)
	second, err := read(l.Path)
	if err != nil || second != first {
		return file{}, err
	}
	return first, nil
}

// Sync applies a new save, or shows what changed elsewhere.
func (l *Live) Sync() {
	if err := l.sync(); err != nil {
		l.editor.UI.Say("not saved: " + err.Error())
	}
}

func (l *Live) sync() error {
	version, err := l.feed.Version()
	if err != nil {
		return err
	}
	l.editor.Store = l.feed.Store
	content, err := l.settled()
	switch {
	case err != nil || !content.found:
		return err
	case content != l.seen:
		l.seen = content
		return l.save(content.text)
	case content == l.stored && version != l.checked:
		// Set first, so a failure is reported once per change.
		l.checked = version
		if err := l.refresh(); err != nil {
			l.editor.UI.Say("cannot show outside changes: " + err.Error())
		}
	}
	return nil
}

func (l *Live) refresh() error {
	current, err := l.editor.Text()
	if err != nil || current == l.versions[l.rev] {
		return err
	}
	l.rev++
	l.versions[l.rev] = current
	if err := l.keep(); err != nil {
		return err
	}
	if err := l.show(); err != nil {
		return err
	}
	l.editor.UI.Say("changed elsewhere; the day file is updated")
	return nil
}

// adopted is text with the IDs that stored has for entries this session added.
func (l *Live) adopted(text, stored string) (string, error) {
	date := l.editor.Day
	named, err := day.Parse(stored, date)
	if err != nil {
		return "", err
	}
	sections, err := day.Parse(text, date)
	if err != nil {
		return "", err
	}
	adopted := store.AdoptIDs(sections, named, l.editor.added)
	if slices.Equal(adopted, sections) {
		return text, nil
	}
	return day.Render(adopted, date), nil
}

// loaded is the version a saved file was edited from.
func (l *Live) loaded(rev int) (int, error) {
	// With one version there is nothing to mistake it for.
	if rev < 0 && len(l.versions) == 1 {
		rev = l.rev
	}
	if _, known := l.versions[rev]; known {
		return rev, nil
	}
	line := pytext.Strip(marked(l.rev, ""))
	return 0, errs.Inputf("%s", "the line at the top of the file is gone or changed, so journal cannot tell "+
		"which changes your tab has seen.\nPress undo in the editor until the line is back, then save.\n"+
		"If your tab already shows every change, type this as the first line: "+line)
}

// record notes the versions that exist after a save from the version named.
func (l *Live) record(named int, body, result, newest string, outside bool) error {
	switch {
	case !outside:
		l.versions[l.rev] = result
	case result != newest || named == l.rev:
		// A tab that does not reload goes on from the text it just saved.
		adopted, err := l.adopted(body, result)
		if err != nil {
			return err
		}
		l.versions[named] = adopted
		l.rev++
		l.versions[l.rev] = result
	}
	return l.keep()
}

func (l *Live) save(content string) error {
	found := unmark(content)
	named, err := l.loaded(found.rev)
	if err != nil {
		return err
	}
	from, text := l.versions[named], found.blanked
	if named != l.rev {
		if text, err = l.adopted(text, from); err != nil {
			return err
		}
	}
	newest := l.versions[l.rev]
	outside, err := l.changedSince(named)
	if err != nil {
		return err
	}
	result, err := l.editor.Apply(text, from)
	if err != nil {
		return err
	}
	if err := l.record(named, found.body, result, newest, outside); err != nil {
		return err
	}
	return l.rewrite(content, named, found.body == result)
}

// changedSince reports whether the stored text moved on from the version named.
func (l *Live) changedSince(named int) (bool, error) {
	if named != l.rev {
		return true, nil
	}
	current, err := l.editor.Text()
	return current != l.versions[l.rev], err
}

// rewrite shows the newest version after content was saved, unless the file holds
// exactly that already.
func (l *Live) rewrite(content string, named int, same bool) error {
	// A newer save is applied next; rewriting now would lose it.
	now, err := read(l.Path)
	if err != nil || now != (file{content, true}) {
		return err
	}
	if same && named == l.rev {
		l.stored = file{content, true}
		return nil
	}
	return l.show()
}

// Run starts the editor on the file and applies its saves until it exits or ctx
// is done.
func (l *Live) Run(ctx context.Context, command []string, streams editor.Streams) error {
	process := editor.Prepare(command, l.Path, streams)
	if err := process.Start(); err != nil {
		return errs.Inputf("%s", "Cannot run editor "+command[0]+": "+err.Error())
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = process.Wait()
	}()
	for {
		select {
		case <-ctx.Done():
			l.Sync()
			return nil
		case <-exited:
			l.Sync()
			return nil
		case <-time.After(pollEvery):
			l.Sync()
		}
	}
}

func (l *Live) remove() (bool, error) {
	content, err := read(l.Path)
	if err != nil {
		return false, err
	}
	if content.found {
		found := unmark(content.text)
		rev := found.rev
		if rev < 0 {
			rev = l.rev
		}
		if stored, known := l.versions[rev]; !known || found.body != stored {
			current, err := l.editor.Text()
			if err != nil || found.body != current {
				return false, err
			}
		}
		if err := os.Remove(l.Path); err != nil {
			return false, err
		}
	}
	if err := os.Remove(l.basePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return true, nil
}

// Close removes the file if everything in it is stored; else it keeps it and says
// where. It reports whether all was stored.
func (l *Live) Close() bool {
	defer func() { _ = l.feed.Close() }()
	removed, err := l.remove()
	if err != nil {
		l.editor.UI.Say("cannot check the day file: " + err.Error())
	}
	if !removed {
		l.editor.UI.Say("unsaved text kept in " + l.Path)
	}
	return removed
}
