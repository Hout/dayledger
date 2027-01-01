package web_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/web"
)

func removeDatabase(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

const empty = "# 2027-01-01\n"

func ints(t *testing.T, value any) []float64 {
	t.Helper()
	list, _ := value.([]any)
	out := []float64{}
	for _, item := range list {
		number, _ := item.(float64)
		out = append(out, number)
	}
	return out
}

func (h *harness) save(text, base string, more map[string]any) response {
	h.t.Helper()
	body := map[string]any{"text": text, "base": base}
	for name, value := range more {
		body[name] = value
	}
	return h.post("/api/v1/days/today/save", body)
}

func TestEmptyDay(t *testing.T) {
	h := start(t)
	view := h.get("/api/v1/days/today").data(t)
	if view["text"] != empty || view["draft"] != nil || view["date"] != "2027-01-01" || view["stamp"] == "" {
		t.Errorf("view = %v", view)
	}
	if got := h.get("/api/v1/days/2027-01-01"); got.data(t)["text"] != empty {
		t.Errorf("by date: %v", got.data(t))
	}
}

func TestSaveAddsEntriesAndGivesIDs(t *testing.T) {
	h := start(t)
	got := h.save(empty+"\nStand-up. #work\nTODO: Call the garage #car due:fri\n", empty, nil)
	if got.status != 200 {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	saved := got.data(t)
	text, _ := saved["text"].(string)
	for _, want := range []string{"## 10:00 #1", "Stand-up. #work", "TODO[270101-1]: Call the garage #car", "due:2027-01-08"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if added := ints(t, saved["added"]); len(added) != 1 || added[0] != 1 {
		t.Errorf("added = %v", saved["added"])
	}
	if h.dayText() != text {
		t.Errorf("the stored text differs from the answer:\n%s\n%s", h.dayText(), text)
	}

	// A second entry at an explicit time, typed under the IDs that came back.
	more := text + "\n## 14:30\nTook the #bus.\n"
	got = h.save(more, text, nil)
	second, _ := got.data(t)["text"].(string)
	if !strings.Contains(second, "## 14:30 #2") || len(ints(t, got.data(t)["updated"])) != 0 {
		t.Errorf("second save = %d:\n%s", got.status, second)
	}
}

func TestSaveWarnsAboutAFullDay(t *testing.T) {
	h := start(t, func(o *web.Options) { o.Cfg.MaxPerWorkday = 1 })
	got := h.save(empty+"\nTODO: one plan:2027-01-04\nTODO: two plan:2027-01-04\n", empty, nil)
	messages := strings.Join(messagesOf(got.data(t)), "\n")
	if got.status != 200 || !strings.Contains(messages, "warning: 2027-01-04 has 2 open todos (max 1)") {
		t.Errorf("%d: %q", got.status, messages)
	}
	quiet := start(t)
	got = quiet.save(empty+"\nTODO: one plan:2027-01-04\n", empty, nil)
	if messages := messagesOf(got.data(t)); len(messages) != 0 {
		t.Errorf("messages = %q", messages)
	}
}

func messagesOf(data map[string]any) []string {
	var out []string
	list, _ := data["messages"].([]any)
	for _, item := range list {
		text, _ := item.(string)
		out = append(out, text)
	}
	return out
}

func TestSaveRejectsBadText(t *testing.T) {
	h := start(t)
	for name, text := range map[string]string{
		"NUL": "# 2027-01-01\n\nbad\x00\n", "a time that is none": "# 2027-01-01\n\n## 25:99\nx\n",
	} {
		if got := h.save(text, empty, nil); got.status != 400 || got.failure(t) != "input" {
			t.Errorf("%s: status %d: %s", name, got.status, got.body)
		}
	}
	if got := h.post("/api/v1/days/today/save", map[string]any{"text": "a", "base": "b\x00"}); got.status != 400 {
		t.Errorf("NUL in base: status %d", got.status)
	}
	// A section with a header and no text is not an entry.
	got := h.save("# 2027-01-01\n\n## 09:00\n\n", empty, nil)
	if got.status != 200 || len(ints(t, got.data(t)["added"])) != 0 {
		t.Errorf("empty section: status %d: %s", got.status, got.body)
	}
}

func TestDeletionNeedsAnAnswer(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\nkeep me\n", empty, nil).data(t)["text"].(string)

	gone := empty
	got := h.save(gone, first, nil)
	if got.status != 409 || got.failure(t) != "confirm_delete" {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	details, _ := got.data(t)["error"].(map[string]any)["details"].([]any)
	if len(details) != 1 || details[0] != float64(1) {
		t.Errorf("details = %v", details)
	}
	if h.dayText() != first {
		t.Errorf("a question stored something:\n%s", h.dayText())
	}

	// An answer about another entry does not help.
	if got := h.save(gone, first, map[string]any{"delete": []int{7}}); got.status != 409 {
		t.Errorf("answer for another entry: status %d", got.status)
	}
	got = h.save(gone, first, map[string]any{"delete": []int{1}})
	if got.status != 200 || len(ints(t, got.data(t)["deleted"])) != 1 || h.dayText() != empty {
		t.Errorf("status %d: %s\n%s", got.status, got.body, h.dayText())
	}
}

func TestSaveMergesChangesFromElsewhere(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\n## 09:00\nfirst\n", empty, nil).data(t)["text"].(string)
	h.add("added by another command")

	// The page never saw the second entry and edits the first.
	mine := strings.Replace(first, "first", "first, and more", 1)
	got := h.save(mine, first, nil)
	text, _ := got.data(t)["text"].(string)
	if got.status != 200 || !strings.Contains(text, "first, and more") || !strings.Contains(text, "added by another command") {
		t.Errorf("status %d:\n%s", got.status, got.body)
	}
}

func TestConflictNeedsAnAnswer(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\n## 09:00\nthe original line\n", empty, nil).data(t)["text"].(string)
	h.outside(func(s *store.Store) {
		_, err := s.EditEntry(h.cfg, 1, store.EntryEdit{Text: ptr("changed by the command line")})
		ok(t, err)
	})

	mine := strings.Replace(first, "the original line", "changed in the page", 1)
	got := h.save(mine, first, nil)
	if got.status != 409 || got.failure(t) != "conflict" {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	found, _ := got.data(t)["error"].(map[string]any)["details"].([]any)
	entry, _ := found[0].(map[string]any)
	if entry["id"] != float64(1) || !strings.Contains(entry["theirs"].(string), "command line") ||
		!strings.Contains(entry["mine"].(string), "in the page") {
		t.Errorf("details = %v", found)
	}
	if !strings.Contains(h.dayText(), "command line") {
		t.Error("a question replaced the stored text")
	}

	got = h.save(mine, first, map[string]any{"replace": true})
	if got.status != 200 || !strings.Contains(h.dayText(), "changed in the page") {
		t.Errorf("status %d: %s\n%s", got.status, got.body, h.dayText())
	}
}

func ptr(text string) *string { return &text }

func TestSaveSentAgainWithTheSameKey(t *testing.T) {
	h := start(t)
	header := map[string]string{"Idempotency-Key": "one"}
	body := map[string]any{"text": empty + "\nonce only\n", "base": empty}
	first := h.send("POST", "/api/v1/days/today/save", body, header)
	again := h.send("POST", "/api/v1/days/today/save", body, header)
	if first.status != 200 || string(first.body) != string(again.body) {
		t.Errorf("answers differ:\n%s\n%s", first.body, again.body)
	}
	if strings.Count(h.dayText(), "once only") != 1 {
		t.Errorf("the entry was stored twice:\n%s", h.dayText())
	}
	// Without the key, the stale base is recognised: its section is stored already.
	other := h.send("POST", "/api/v1/days/today/save", body, map[string]string{"Idempotency-Key": "two"})
	if other.status != 200 || strings.Count(h.dayText(), "once only") != 1 {
		t.Errorf("a save with another key: status %d\n%s", other.status, h.dayText())
	}
}

func TestSyncBringsInOutsideChanges(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\n## 09:00\nfirst\n", empty, nil).data(t)["text"].(string)

	// Nothing elsewhere: my text stays as it is.
	mine := first + "\n## 11:00\ntyped, not saved\n"
	got := h.post("/api/v1/days/today/sync", map[string]any{"text": mine, "base": first}).data(t)
	if got["text"] != mine || got["base"] != first {
		t.Errorf("without outside changes: %v", got)
	}

	// Nothing typed: the stored text is taken.
	h.add("from the command line")
	stored := h.dayText()
	got = h.post("/api/v1/days/today/sync", map[string]any{"text": first, "base": first}).data(t)
	if got["text"] != stored || got["base"] != stored {
		t.Errorf("nothing typed: %v", got)
	}

	// Both: the merge has both, and the base moves to what is stored.
	got = h.post("/api/v1/days/today/sync", map[string]any{"text": mine, "base": first}).data(t)
	merged, _ := got["text"].(string)
	if !strings.Contains(merged, "typed, not saved") || !strings.Contains(merged, "from the command line") || got["base"] != stored {
		t.Errorf("both sides: %v", got)
	}
	if h.dayText() != stored {
		t.Error("a sync changed the journal")
	}
}

func TestSyncConflictAndItsAnswers(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\n## 09:00\nthe original line\n", empty, nil).data(t)["text"].(string)
	h.outside(func(s *store.Store) {
		_, err := s.EditEntry(h.cfg, 1, store.EntryEdit{Text: ptr("from elsewhere")})
		ok(t, err)
	})
	stored := h.dayText()
	mine := strings.Replace(first, "the original line", "from the page", 1)
	request := func(more map[string]any) response {
		body := map[string]any{"text": mine, "base": first}
		for name, value := range more {
			body[name] = value
		}
		return h.post("/api/v1/days/today/sync", body)
	}

	if got := request(nil); got.status != 409 || got.failure(t) != "conflict" {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	kept := request(map[string]any{"mine": true}).data(t)
	if !strings.Contains(kept["text"].(string), "from the page") || kept["base"] != stored {
		t.Errorf("keep mine: %v", kept)
	}
	taken := request(map[string]any{"take": []int{1}}).data(t)
	if !strings.Contains(taken["text"].(string), "from elsewhere") || strings.Contains(taken["text"].(string), "from the page") {
		t.Errorf("take theirs: %v", taken)
	}
	// Taking the stored version of an entry that is gone drops my section.
	h.outside(func(s *store.Store) { _, err := s.DeleteEntry(1); ok(t, err) })
	dropped := request(map[string]any{"take": []int{1}}).data(t)
	if strings.Contains(dropped["text"].(string), "from the page") {
		t.Errorf("take of a deleted entry: %v", dropped)
	}
}

func TestSyncNamesSectionsStoredByALostSave(t *testing.T) {
	h := start(t)
	typed := empty + "\n## 09:00\nstored, but the answer got lost\n"
	h.save(typed, empty, nil)

	// The page comes back with its draft, which still lacks the ID.
	got := h.post("/api/v1/days/today/sync", map[string]any{"text": typed, "base": empty, "recovered": true}).data(t)
	text, _ := got["text"].(string)
	if strings.Count(text, "stored, but the answer got lost") != 1 || !strings.Contains(text, "## 09:00 #1") {
		t.Errorf("recovered draft:\n%s", text)
	}
}

func TestDraftIsKeptAndDropped(t *testing.T) {
	h := start(t)
	file := filepath.Join(h.cfg.DataDir, "days", ".2027-01-01.web")

	got := h.send("PUT", "/api/v1/days/today/draft", map[string]any{"text": empty + "\nhalf a thought", "base": empty}, nil)
	if got.status != 200 || got.data(t)["kept"] != true {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	info, err := os.Stat(file)
	ok(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("draft mode = %v", info.Mode().Perm())
	}
	if dir, err := os.Stat(filepath.Dir(file)); err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("days folder: %v %v", dir, err)
	}

	view := h.get("/api/v1/days/today").data(t)
	draft, _ := view["draft"].(map[string]any)
	if draft["text"] != empty+"\nhalf a thought" || draft["base"] != empty {
		t.Errorf("draft = %v", view["draft"])
	}

	// Text that equals the base is nothing to keep.
	got = h.send("PUT", "/api/v1/days/today/draft", map[string]any{"text": empty, "base": empty}, nil)
	if _, err := os.Stat(file); got.data(t)["kept"] != false || !os.IsNotExist(err) {
		t.Errorf("draft of unchanged text: %v %v", got.data(t), err)
	}

	// A draft that was stored meanwhile is not offered, and goes.
	h.send("PUT", "/api/v1/days/today/draft", map[string]any{"text": empty + "\nstored since\n", "base": empty}, nil)
	h.save(empty+"\nstored since\n", empty, nil)
	stored, _ := h.get("/api/v1/days/today").data(t)["text"].(string)
	h.send("PUT", "/api/v1/days/today/draft", map[string]any{"text": stored, "base": empty}, nil)
	if view := h.get("/api/v1/days/today").data(t); view["draft"] != nil {
		t.Errorf("a stored draft was offered: %v", view["draft"])
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("the stored draft was kept")
	}

	if got := h.send("PUT", "/api/v1/days/today/draft", map[string]any{"text": "a\x00", "base": ""}, nil); got.status != 400 {
		t.Errorf("NUL in a draft: status %d", got.status)
	}
	if got := h.send("PUT", "/api/v1/days/today/draft", map[string]any{"text": "a", "base": "b\x00"}, nil); got.status != 400 {
		t.Errorf("NUL in its base: status %d", got.status)
	}
}

func TestBrokenDraftIsIgnored(t *testing.T) {
	h := start(t)
	ok(t, os.MkdirAll(filepath.Join(h.cfg.DataDir, "days"), 0o700))
	file := filepath.Join(h.cfg.DataDir, "days", ".2027-01-01.web")
	ok(t, os.WriteFile(file, []byte("{not json"), 0o600))
	if view := h.get("/api/v1/days/today").data(t); view["draft"] != nil {
		t.Errorf("draft = %v", view["draft"])
	}
	ok(t, os.WriteFile(file, []byte("{\"text\":\"\\ud800\",\"base\":\"\"}"), 0o600))
	h.get("/api/v1/days/today")
}

func TestPastDayNeedsHeaders(t *testing.T) {
	h := start(t)
	got := h.post("/api/v1/days/2026-12-28/save", map[string]any{"text": "# 2026-12-28\n\nno header\n", "base": "# 2026-12-28\n"})
	if got.status != 400 {
		t.Errorf("headerless text on a past day: status %d: %s", got.status, got.body)
	}
	got = h.post("/api/v1/days/2026-12-28/save", map[string]any{"text": "# 2026-12-28\n\n## 08:15\nBackfilled.\n", "base": "# 2026-12-28\n"})
	if got.status != 200 || !strings.Contains(got.data(t)["text"].(string), "## 08:15 #1") {
		t.Errorf("status %d: %s", got.status, got.body)
	}
}

func TestTextFollowsPastMidnight(t *testing.T) {
	h := start(t)
	first, _ := h.save(empty+"\n## 09:00\nbefore midnight\n", empty, nil).data(t)["text"].(string)
	h.advance(24 * time.Hour)
	view, _ := h.get("/api/v1/days/2027-01-01").data(t)["text"].(string)
	if !strings.Contains(view, "# 2027-01-01") || view != first {
		// Nothing is on the new day yet, so the text still holds one day.
		t.Errorf("text = %q", view)
	}
	next := first + "\n# 2027-01-02\n\n## 00:10\nafter midnight\n"
	got := h.save(next, first, nil)
	if got.status != 200 || !strings.Contains(got.data(t)["text"].(string), "# 2027-01-02") {
		t.Errorf("status %d: %s", got.status, got.body)
	}
}
