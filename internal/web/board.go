package web

import (
	"net/http"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/todos"
	"github.com/Hout/dayledger/internal/views"
)

func (s *Server) boardRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/board", s.api(s.board))
	mux.Handle("PATCH /api/v1/todos/{id}", s.api(s.changeTodo))
}

// boardTodo adds the day whose text holds the todo.
type boardTodo struct {
	views.Todo
	LocalDate string `json:"local_date"`
}

type boardGroup struct {
	Title string      `json:"title"`
	Todos []boardTodo `json:"todos"`
}

type boardView struct {
	Today  string       `json:"today"`
	Groups []boardGroup `json:"groups"`
	Stamp  string       `json:"stamp"`
}

// board is the open todos, grouped the way `todos --watch` shows them.
func (s *Server) board(*http.Request) (any, error) {
	today := s.today()
	stamp := s.hub.current()
	out := boardView{Today: today.String(), Groups: []boardGroup{}, Stamp: stamp}
	err := s.database(func(st *store.Store) error {
		rows, err := st.ListTodos(store.TodoQuery{Status: "open", Today: today})
		if err != nil {
			return err
		}
		for _, group := range views.GroupOpen(rows, today) {
			shown := boardGroup{Title: group.Title, Todos: []boardTodo{}}
			for _, row := range group.Rows {
				shown.Todos = append(shown.Todos, boardTodo{views.NewTodo(row), row.LocalDate})
			}
			out.Groups = append(out.Groups, shown)
		}
		return nil
	})
	return out, err
}

type postponeRequest struct {
	// By moves the planned day by a span such as 1w; negative spans go back.
	By string `json:"by"`
	// To is a day; with neither, the next day with room.
	To string `json:"to"`
}

type todoChange struct {
	// Status is open, done or cancelled.
	Status   string           `json:"status"`
	Postpone *postponeRequest `json:"postpone"`
	// Expected is the planned day (else the due day) the page showed, "" for none.
	Expected *string `json:"expected"`
}

type todoAnswer struct {
	Todo     views.Todo `json:"todo"`
	Messages []string   `json:"messages"`
}

// changeTodo completes, cancels, reopens or moves one todo.
func (s *Server) changeTodo(r *http.Request) (any, error) {
	id := r.PathValue("id")
	var req todoChange
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if (req.Status == "") == (req.Postpone == nil) {
		return nil, errs.Inputf("give either status or postpone")
	}
	if req.Status != "" && !validStatus(req.Status) {
		return nil, errs.Inputf("status must be open, done or cancelled")
	}
	today := s.today()
	cfg := s.opts.Cfg
	var out todoAnswer
	err := s.database(func(st *store.Store) error {
		var notes []string
		if err := apply(st, cfg, id, req, today, &notes); err != nil {
			return err
		}
		row, err := st.Todo(id, false)
		if err != nil {
			return err
		}
		warned, err := st.OverloadNotes(cfg, today, []store.Todo{row})
		out = todoAnswer{views.NewTodo(row), append(notes, warned...)}
		return err
	})
	return out, err
}

// apply makes the change a request asks for.
func apply(st *store.Store, cfg config.Config, id string, req todoChange, today civil.Date, notes *[]string) error {
	if req.Postpone == nil {
		_, _, err := st.EditTodo(cfg, id, store.TodoEdit{Status: req.Status, Today: today, Notes: notes})
		return err
	}
	move := store.Postpone{Today: today, Notes: notes, Expected: req.Expected}
	switch {
	case req.Postpone.By != "":
		by, err := todos.NewShift(req.Postpone.By, 1)
		if err != nil {
			return err
		}
		move.By = by
	case req.Postpone.To != "":
		to, err := cfg.ParseDate(req.Postpone.To, today)
		if err != nil {
			return err
		}
		move.To = to
	}
	_, _, err := st.PostponeTodo(cfg, id, move)
	return err
}

func validStatus(status string) bool {
	return status == "open" || status == "done" || status == "cancelled"
}
