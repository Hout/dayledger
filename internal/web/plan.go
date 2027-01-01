package web

import (
	"net/http"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/todos"
)

func (s *Server) planRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/plan", s.api(s.plan))
	mux.Handle("POST /api/v1/backup", s.api(s.backup))
}

type planRequest struct {
	// Apply writes the moves; without it the plan is only shown.
	Apply      bool     `json:"apply"`
	Unfinished bool     `json:"unfinished"`
	Keep       []string `json:"keep"`
}

type planMove struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

type planConflict struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Due  string `json:"due"`
}

type planLoad struct {
	Day    string `json:"day"`
	Before int    `json:"before"`
	After  int    `json:"after"`
	Limit  int    `json:"limit"`
}

type planAnswer struct {
	Applied   bool           `json:"applied"`
	Loads     []planLoad     `json:"loads"`
	Moves     []planMove     `json:"moves"`
	Conflicts []planConflict `json:"conflicts"`
}

// plan proposes how to spread the todos over workdays with room, and with apply
// writes the moves.
func (s *Server) plan(r *http.Request) (any, error) {
	var req planRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	cfg := s.opts.Cfg
	out := planAnswer{Applied: req.Apply, Loads: []planLoad{}, Moves: []planMove{}, Conflicts: []planConflict{}}
	err := s.database(func(st *store.Store) error {
		keep := map[string]bool{}
		for _, item := range req.Keep {
			id, err := st.ResolveTodoID(item)
			if err != nil {
				return err
			}
			keep[id] = true
		}
		plan, err := st.Reschedule(cfg, s.today(), store.RescheduleOptions{Keep: keep, Unfinished: req.Unfinished, Apply: req.Apply})
		if err != nil {
			return err
		}
		return describe(st, cfg, plan, &out)
	})
	return out, err
}

// describe fills the answer with the plan; days are ISO.
func describe(st *store.Store, cfg config.Config, plan todos.Plan, out *planAnswer) error {
	for _, load := range todos.ChangedDays(plan, cfg) {
		out.Loads = append(out.Loads, planLoad{load.Day.String(), load.Before, load.After, load.Limit})
	}
	for _, move := range plan.Moves {
		row, err := st.Todo(move.ID, false)
		if err != nil {
			return err
		}
		out.Moves = append(out.Moves, planMove{move.ID, row.Text, move.Old.String(), move.New.String()})
	}
	for _, conflict := range plan.Conflicts {
		row, err := st.Todo(conflict.ID, false)
		if err != nil {
			return err
		}
		out.Conflicts = append(out.Conflicts, planConflict{conflict.ID, row.Text, row.Due})
	}
	return nil
}

// backup copies the database to the default backup place; the page cannot pick a path.
func (s *Server) backup(*http.Request) (any, error) {
	target := store.DefaultBackupPath(s.opts.Cfg, clock.Now())
	if pathy.Exists(target) {
		return nil, errs.Inputf("Backup path exists: %s; try again in a second", target)
	}
	var written string
	err := s.database(func(st *store.Store) (err error) {
		written, err = st.Backup(target, false)
		return err
	})
	return map[string]string{"path": written}, err
}
