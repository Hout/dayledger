package web

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/views"
)

const (
	defaultEntryLimit = 50
	maxEntryLimit     = 200
)

func (s *Server) entryRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/entries", s.api(s.searchEntries))
	mux.Handle("POST /api/v1/entries/{id}/restore", s.api(s.restoreEntry))
}

type entriesAnswer struct {
	Entries []views.Entry `json:"entries"`
	// More is true when there are older matches than shown.
	More bool `json:"more"`
}

// entryParams reads the search: q (text), tag (repeatable, all must match),
// untagged, date (ISO day), limit, and deleted to list soft-deleted entries.
func entryParams(query url.Values) (q store.EntryQuery, deleted bool, limit int64, err error) {
	for name := range query {
		switch name {
		case "q", "tag", "untagged", "date", "limit", "deleted":
		default:
			return q, false, 0, errs.Inputf("Unknown query parameter %s", name)
		}
	}
	limit = defaultEntryLimit
	if text := query.Get("limit"); text != "" {
		limit, err = strconv.ParseInt(text, 10, 64)
		if err != nil || limit < 1 || limit > maxEntryLimit {
			return q, false, 0, errs.Inputf("limit must be 1 to %d", maxEntryLimit)
		}
	}
	var text *string
	if query.Has("q") {
		value := query.Get("q")
		text = &value
	}
	if q.Match, err = store.NewMatch(text, query["tag"], nil, query.Get("untagged") == "1"); err != nil {
		return q, false, 0, err
	}
	if day := query.Get("date"); day != "" {
		var ok bool
		if q.On, ok = civil.Parse(day); !ok {
			return q, false, 0, errs.Inputf("date must be YYYY-MM-DD")
		}
	}
	return q, query.Get("deleted") == "1", limit, nil
}

// searchEntries lists entries, newest first; deleted=1 lists the soft-deleted
// ones, most recently deleted first, and takes no other filter.
func (s *Server) searchEntries(r *http.Request) (any, error) {
	q, deleted, limit, err := entryParams(r.URL.Query())
	if err != nil {
		return nil, err
	}
	if deleted && len(r.URL.Query()) > 1+b2i(r.URL.Query().Has("limit")) {
		return nil, errs.Inputf("deleted takes no other filter than limit")
	}
	out := entriesAnswer{Entries: []views.Entry{}}
	err = s.database(func(st *store.Store) error {
		var rows []store.Entry
		var err error
		if deleted {
			rows, err = st.DeletedEntries(limit + 1)
		} else {
			q.Limit = limit + 1
			rows, err = st.ListEntries(q)
		}
		if err != nil {
			return err
		}
		if int64(len(rows)) > limit {
			rows, out.More = rows[:limit], true
		}
		for _, row := range rows {
			out.Entries = append(out.Entries, views.NewEntry(row, nil))
		}
		return nil
	})
	return out, err
}

func b2i(yes bool) int {
	if yes {
		return 1
	}
	return 0
}

// restoreEntry makes a deleted entry and its todos visible again.
func (s *Server) restoreEntry(r *http.Request) (any, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return nil, errs.NotFoundf("No entry %s", r.PathValue("id"))
	}
	var shown int
	err = s.database(func(st *store.Store) (err error) {
		shown, err = st.RestoreEntry(id)
		return err
	})
	return map[string]any{"id": id, "todos_shown": shown}, err
}
