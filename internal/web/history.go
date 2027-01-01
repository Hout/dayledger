package web

import (
	"net/http"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/store"
)

func (s *Server) historyRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/history", s.api(s.history))
	mux.Handle("POST /api/v1/undo", s.api(s.step(false)))
	mux.Handle("POST /api/v1/redo", s.api(s.step(true)))
}

type actionView struct {
	ID      int64    `json:"id"`
	Label   string   `json:"label"`
	Entries []int64  `json:"entries"`
	Todos   []string `json:"todos"`
}

func viewAction(a *store.Action) *actionView {
	if a == nil {
		return nil
	}
	return &actionView{a.ID, a.Label, ids(a.Entries), append([]string{}, a.Todos...)}
}

type historyView struct {
	Undo *actionView `json:"undo"`
	Redo *actionView `json:"redo"`
}

// history is what undo and redo would do now.
func (s *Server) history(*http.Request) (any, error) {
	var out historyView
	err := s.database(func(st *store.Store) error {
		undo, redo, err := st.Next()
		out = historyView{viewAction(undo), viewAction(redo)}
		return err
	})
	return out, err
}

type stepRequest struct {
	// Expected is the ID of the action the page showed.
	Expected int64 `json:"expected"`
}

// step undoes, or with redo redoes, the action the page showed.
func (s *Server) step(redo bool) apiFunc {
	return func(r *http.Request) (any, error) {
		var req stepRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Expected <= 0 {
			return nil, errs.Inputf("expected must name an action")
		}
		var out map[string]*actionView
		err := s.database(func(st *store.Store) error {
			action, err := st.Step(redo, req.Expected)
			out = map[string]*actionView{"action": viewAction(&action)}
			return err
		})
		return out, err
	}
}
