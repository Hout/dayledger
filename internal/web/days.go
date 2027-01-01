package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/day"
	"github.com/Hout/dayledger/internal/dayedit"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/store"
)

// keptSaves is how many answers to saves are remembered, to answer a repeated one.
const keptSaves = 64

// dayState is what the server remembers of one day's document. The editor keeps
// the entries added from the page, so that a save sent again is not added twice.
type dayState struct {
	mu     sync.Mutex
	editor *dayedit.Editor
	keys   map[string]any
	order  []string
}

func (s *Server) dayState(date civil.Date) *dayState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.days[date]
	if !ok {
		state = &dayState{
			editor: dayedit.New(nil, s.opts.Cfg, date, dayedit.UI{}),
			keys:   map[string]any{},
		}
		s.days[date] = state
	}
	return state
}

func (d *dayState) remember(key string, answer any) {
	if key == "" {
		return
	}
	if _, known := d.keys[key]; !known {
		d.order = append(d.order, key)
	}
	d.keys[key] = answer
	for len(d.order) > keptSaves {
		delete(d.keys, d.order[0])
		d.order = d.order[1:]
	}
}

func (s *Server) dayRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/days/{date}", s.api(s.showDay))
	mux.Handle("PUT /api/v1/days/{date}/draft", s.api(s.keepDraft))
	mux.Handle("POST /api/v1/days/{date}/sync", s.api(s.syncDay))
	mux.Handle("POST /api/v1/days/{date}/save", s.api(s.saveDay))
}

// dateOf reads the day of a request: an ISO date, or "today".
func (s *Server) dateOf(r *http.Request) (civil.Date, error) {
	name := r.PathValue("date")
	if name == "today" {
		return s.today(), nil
	}
	date, ok := civil.Parse(name)
	if !ok {
		return 0, errs.Inputf("Invalid date %s; use YYYY-MM-DD or today", strconv.Quote(name))
	}
	return date, nil
}

// requireText refuses what no entry can hold.
func requireText(name, text string) error {
	if !utf8.ValidString(text) {
		return errs.Inputf("%s is not valid UTF-8", name)
	}
	if strings.ContainsRune(text, 0) {
		return errs.Inputf("%s contains a NUL character", name)
	}
	return nil
}

// draft is text that was typed but not saved, with the stored text it started from.
type draft struct {
	Base string `json:"base"`
	Text string `json:"text"`
}

func (s *Server) draftPath(date civil.Date) string {
	return pathy.Join(s.opts.Cfg.DataDir, "days", "."+date.String()+".web")
}

// readDraft is the unsaved text of a day; nil without any.
func (s *Server) readDraft(date civil.Date) *draft {
	content, err := os.ReadFile(s.draftPath(date))
	if err != nil {
		return nil
	}
	var found draft
	if json.Unmarshal(content, &found) != nil || !utf8.ValidString(found.Text) || !utf8.ValidString(found.Base) {
		return nil
	}
	return &found
}

func (s *Server) dropDraft(date civil.Date) {
	_ = os.Remove(s.draftPath(date))
}

// writeDraft replaces the draft by a private file, so that a reader never sees half of it.
func (s *Server) writeDraft(date civil.Date, found draft) error {
	dir := pathy.Join(s.opts.Cfg.DataDir, "days")
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return errs.Invalid("Cannot write " + dir + ": " + err.Error())
	}
	content, err := json.Marshal(found)
	if err != nil {
		return err
	}
	// CreateTemp makes a file readable by its owner only.
	handle, err := os.CreateTemp(dir, ".draft-*")
	if err == nil {
		_, err = handle.Write(content)
		if closed := handle.Close(); err == nil {
			err = closed
		}
		if err == nil {
			err = os.Rename(handle.Name(), s.draftPath(date))
		}
		if err != nil {
			_ = os.Remove(handle.Name())
		}
	}
	if err != nil {
		return errs.Invalid("Cannot write the draft: " + err.Error())
	}
	return nil
}

type dayView struct {
	Date  string `json:"date"`
	Text  string `json:"text"`
	Draft *draft `json:"draft"`
	Stamp string `json:"stamp"`
}

// storedText is the day text as stored now.
func (d *dayState) storedText(s *Server) (text string, err error) {
	err = s.database(func(st *store.Store) error {
		text, err = d.editor.Using(st, dayedit.UI{}).Text()
		return err
	})
	return text, err
}

func (s *Server) showDay(r *http.Request) (any, error) {
	date, err := s.dateOf(r)
	if err != nil {
		return nil, err
	}
	state := s.dayState(date)
	state.mu.Lock()
	defer state.mu.Unlock()
	text, err := state.storedText(s)
	if err != nil {
		return nil, err
	}
	found := s.readDraft(date)
	if found != nil && found.Text == text {
		// Typed, saved and then left behind: nothing is unsaved.
		s.dropDraft(date)
		found = nil
	}
	return dayView{date.String(), text, found, s.hub.current()}, nil
}

type draftRequest struct {
	Text string `json:"text"`
	Base string `json:"base"`
}

func (s *Server) keepDraft(r *http.Request) (any, error) {
	date, err := s.dateOf(r)
	if err != nil {
		return nil, err
	}
	var req draftRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := cmp.Or(requireText("text", req.Text), requireText("base", req.Base)); err != nil {
		return nil, err
	}
	state := s.dayState(date)
	state.mu.Lock()
	defer state.mu.Unlock()
	if req.Text == req.Base {
		s.dropDraft(date)
		return map[string]bool{"kept": false}, nil
	}
	return map[string]bool{"kept": true}, s.writeDraft(date, draft{req.Base, req.Text})
}

// conflictView is a section that was changed in the page and elsewhere.
type conflictView struct {
	ID     int64  `json:"id"`
	Theirs string `json:"theirs"`
	Mine   string `json:"mine"`
}

func conflictViews(found []day.Conflict) []conflictView {
	out := make([]conflictView, len(found))
	for i, c := range found {
		out[i] = conflictView{c.EntryID, c.Theirs, c.Mine}
	}
	return out
}

type syncRequest struct {
	Text string `json:"text"`
	Base string `json:"base"`
	// Mine keeps my text where both sides changed a section.
	Mine bool `json:"mine"`
	// Take names entries whose stored version replaces mine.
	Take []int64 `json:"take"`
	// Recovered: the text is a draft kept from an earlier visit.
	Recovered bool `json:"recovered"`
}

type syncView struct {
	Text string `json:"text"`
	Base string `json:"base"`
}

// takeStored replaces the sections of mine named in take by the stored ones; a
// section that is gone from the store goes too.
func takeStored(mine, current string, take []int64, date civil.Date) (string, error) {
	have, err := day.Parse(mine, date)
	if err != nil {
		return "", err
	}
	stored, err := day.Parse(current, date)
	if err != nil {
		return "", err
	}
	var out []day.Section
	for _, section := range have {
		if !section.HasID() || !slices.Contains(take, section.EntryID) {
			out = append(out, section)
			continue
		}
		if at := slices.IndexFunc(stored, func(s day.Section) bool { return s.EntryID == section.EntryID }); at >= 0 {
			out = append(out, stored[at])
		}
	}
	return day.Render(out, date), nil
}

// syncDay brings changes made elsewhere into text typed here, writing nothing.
func (s *Server) syncDay(r *http.Request) (any, error) {
	date, err := s.dateOf(r)
	if err != nil {
		return nil, err
	}
	var req syncRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := cmp.Or(requireText("text", req.Text), requireText("base", req.Base)); err != nil {
		return nil, err
	}
	state := s.dayState(date)
	state.mu.Lock()
	defer state.mu.Unlock()
	var out syncView
	err = s.database(func(st *store.Store) error {
		editor := state.editor.Using(st, dayedit.UI{})
		current, err := editor.Text()
		if err != nil {
			return err
		}
		if req.Recovered {
			// A save that was lost on the way may have stored sections of this text.
			if req.Text, req.Base, err = editor.Noted(req.Text, req.Base); err != nil {
				return err
			}
		}
		out, err = merged(req, current, date)
		return err
	})
	return out, err
}

// merged is my text with what changed elsewhere since base, which is current.
func merged(req syncRequest, current string, date civil.Date) (syncView, error) {
	switch {
	case req.Text == req.Base || req.Text == current:
		return syncView{current, current}, nil
	case req.Base == current && len(req.Take) == 0:
		return syncView{req.Text, current}, nil
	}
	mine := req.Text
	if len(req.Take) > 0 {
		var err error
		if mine, err = takeStored(mine, current, req.Take, date); err != nil {
			return syncView{}, err
		}
	}
	text, err := day.Merge(req.Base, mine, current, date, req.Mine)
	if errs.Is(err, errs.Conflict) {
		found, failed := day.Conflicts(req.Base, mine, current, date)
		if failed != nil {
			return syncView{}, failed
		}
		return syncView{}, &question{"conflict", err.Error(), conflictViews(found)}
	}
	if err == nil && req.Mine {
		text, err = day.AsNew(text, req.Base, current, date)
	}
	return syncView{text, current}, err
}

type saveRequest struct {
	Text string `json:"text"`
	Base string `json:"base"`
	// Delete names the entries whose removal the page confirmed.
	Delete []int64 `json:"delete"`
	// Replace lets my text replace the sections that were changed elsewhere too.
	Replace bool `json:"replace"`
}

type saveView struct {
	// Text is the day as stored, with the IDs the save gave.
	Text     string   `json:"text"`
	Added    []int64  `json:"added"`
	Updated  []int64  `json:"updated"`
	Deleted  []int64  `json:"deleted"`
	Messages []string `json:"messages"`
}

// saver is one save being applied: the answers it was given, and what it found.
type saver struct {
	s        *Server
	st       *store.Store
	req      saveRequest
	result   store.DayResult
	asked    *question
	messages []string
}

// name gives the sections that an earlier save of this text stored their IDs, when
// the page saves from a version that is no longer the stored one: the answer to
// that save may have been lost, and the text sent again must not add them twice.
func (v *saver) name(editor *dayedit.Editor) error {
	current, err := editor.Text()
	if err != nil || v.req.Base == current {
		return err
	}
	v.req.Text, v.req.Base, err = editor.Noted(v.req.Text, v.req.Base)
	return err
}

func (v *saver) ui() dayedit.UI {
	return dayedit.UI{
		Report:  v.report,
		Say:     func(text string) { v.messages = append(v.messages, text) },
		Confirm: func(string) bool { return false },
		Deletions: func(ids []int64) bool {
			if !slices.ContainsFunc(ids, func(id int64) bool { return !slices.Contains(v.req.Delete, id) }) {
				return true
			}
			names := make([]string, len(ids))
			for i, id := range ids {
				names[i] = "#" + strconv.FormatInt(id, 10)
			}
			v.asked = &question{"confirm_delete", "Removed or emptied: " + strings.Join(names, ", "), ids}
			return false
		},
		Replace: func(found []day.Conflict) bool {
			if v.req.Replace {
				return true
			}
			v.asked = &question{"conflict", "Changed here and elsewhere", conflictViews(found)}
			return false
		},
	}
}

// report adds the warnings about full workdays that the save caused.
func (v *saver) report(result store.DayResult) error {
	v.result = result
	rows := make([]store.Todo, 0, len(result.Todos))
	for _, row := range result.Todos {
		current, err := v.st.Todo(row.ID, true)
		if err != nil {
			return err
		}
		rows = append(rows, current)
	}
	notes, err := v.st.OverloadNotes(v.s.opts.Cfg, v.s.today(), rows)
	for _, note := range notes {
		v.messages = append(v.messages, "warning: "+note)
	}
	return err
}

func (s *Server) saveDay(r *http.Request) (any, error) {
	date, err := s.dateOf(r)
	if err != nil {
		return nil, err
	}
	var req saveRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := cmp.Or(requireText("text", req.Text), requireText("base", req.Base)); err != nil {
		return nil, err
	}
	key := r.Header.Get("Idempotency-Key")
	state := s.dayState(date)
	state.mu.Lock()
	defer state.mu.Unlock()
	if answer, repeated := state.keys[key]; repeated && key != "" {
		return answer, nil
	}
	var answer saveView
	err = s.database(func(st *store.Store) error {
		work := &saver{s: s, st: st, req: req}
		editor := state.editor.Using(st, work.ui())
		if err := work.name(editor); err != nil {
			return err
		}
		text, err := editor.Apply(work.req.Text, work.req.Base)
		if work.asked != nil {
			return work.asked
		}
		if errs.IsStored(err) {
			// Stored, so the page must hear of it; only the report failed.
			work.messages = append(work.messages, err.Error())
			text, err = state.editor.Using(st, dayedit.UI{}).Text()
		}
		if err != nil {
			return err
		}
		answer = saveView{
			text, ids(work.result.Added), ids(work.result.Updated), ids(work.result.Deleted),
			append([]string{}, work.messages...),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	state.remember(key, answer)
	s.dropDraftIfStored(date, answer.Text)
	return answer, nil
}

// dropDraftIfStored removes the draft once the stored text is what it holds.
func (s *Server) dropDraftIfStored(date civil.Date, stored string) {
	if found := s.readDraft(date); found != nil && found.Text == stored {
		s.dropDraft(date)
	}
}

func ids(list []int64) []int64 {
	if list == nil {
		return []int64{}
	}
	return list
}
