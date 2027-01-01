// Package web serves the journal to a browser on this machine: the day as one
// live document, the open todos beside it, and planning. Requests never hold a
// connection between them; each opens its own, as every command does.
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/store"
)

// Host is the only address the server listens on.
const Host = "127.0.0.1"

// maxBody is the largest request body.
const maxBody = 1 << 20

// Options say what to serve.
type Options struct {
	// Path is the database file.
	Path string
	Cfg  config.Config
	// Port 0 picks a free one.
	Port int
	// Token is the secret the page sends; empty makes a new one.
	Token string
	// Poll is how often the database is looked at; zero is a quarter second.
	Poll time.Duration
	// Wait is the longest a request for changes is held; zero is 25 seconds.
	Wait time.Duration
}

// Server is the journal's web server.
type Server struct {
	opts     Options
	token    string
	listener net.Listener
	http     *http.Server
	hub      *hub
	mu       sync.Mutex
	days     map[civil.Date]*dayState
}

// New starts listening; Serve answers the requests.
func New(opts Options) (*Server, error) {
	if opts.Port < 0 || opts.Port > 65535 {
		return nil, errs.Inputf("--port must be between 0 and 65535")
	}
	if opts.Poll == 0 {
		opts.Poll = 250 * time.Millisecond
	}
	if opts.Wait == 0 {
		opts.Wait = 25 * time.Second
	}
	token := opts.Token
	if token == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		token = base64.RawURLEncoding.EncodeToString(raw)
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(Host, strconv.Itoa(opts.Port)))
	if err != nil {
		return nil, errs.Invalid("Cannot listen on " + net.JoinHostPort(Host, strconv.Itoa(opts.Port)) + ": " + err.Error())
	}
	s := &Server{opts: opts, token: token, listener: listener, days: map[civil.Date]*dayState{}}
	s.http = &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      opts.Wait + 30*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	return s, nil
}

// Addr is the host and port in use.
func (s *Server) Addr() string { return s.listener.Addr().String() }

// URL is the address to open; the token stays in the fragment, which the browser
// does not send.
func (s *Server) URL() string { return "http://" + s.Addr() + "/#token=" + s.token }

// Serve answers requests until ctx ends.
func (s *Server) Serve(ctx context.Context) error {
	s.hub = newHub(s.opts, s.today)
	done := make(chan error, 1)
	go func() { done <- s.http.Serve(s.listener) }()
	select {
	case err := <-done:
		s.hub.close()
		return err
	case <-ctx.Done():
	}
	// Waiting requests end first, or Shutdown would wait for them.
	s.hub.close()
	stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.http.Shutdown(stop)
	if serveErr := <-done; err == nil && !errors.Is(serveErr, http.ErrServerClosed) {
		err = serveErr
	}
	return err
}

func (s *Server) today() civil.Date { return civil.Of(clock.Now().In(s.opts.Cfg.Zone)) }

// database runs fn with a connection of its own.
func (s *Server) database(fn func(*store.Store) error) error {
	// Connect would create a missing database.
	if !fileExists(s.opts.Path) {
		return errs.Databasef("Database file is missing: %s", s.opts.Path)
	}
	st, err := store.Connect(s.opts.Path)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if err := st.CheckSchema(); err != nil {
		return err
	}
	return fn(st)
}

// guard refuses what is not the page: another host name, a request from another
// site, a missing token.
func (s *Server) guard(next http.Handler) http.Handler {
	cross := http.NewCrossOriginProtection()
	want := []byte("Bearer " + s.token)
	host := s.Addr()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		// A page from another name that points at this machine (DNS rebinding) is
		// same-origin for its own browser, so the name is checked too.
		if r.Host != host {
			fail(w, errs.New(errs.Input, "Unexpected Host header"), http.StatusForbidden, "forbidden")
			return
		}
		if isAPI(r) {
			given := []byte(r.Header.Get("Authorization"))
			if subtle.ConstantTimeCompare(given, want) != 1 {
				fail(w, errs.New(errs.Input, "Missing or wrong token"), http.StatusUnauthorized, "unauthorized")
				return
			}
			if err := cross.Check(r); err != nil {
				fail(w, errs.New(errs.Input, "Unexpected origin"), http.StatusForbidden, "forbidden")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		next.ServeHTTP(w, r)
	})
}

func isAPI(r *http.Request) bool { return len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" }

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; "+
		"frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/meta", s.api(s.meta))
	mux.Handle("GET /api/v1/changes", s.api(s.changes))
	s.dayRoutes(mux)
	s.boardRoutes(mux)
	s.planRoutes(mux)
	s.entryRoutes(mux)
	mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fail(w, errs.NotFoundf("%s", "No such route"), http.StatusNotFound, "not_found")
	}))
	mux.Handle("/", s.static())
	return s.guard(mux)
}

// meta is what the page needs to show dates and limits.
func (s *Server) meta(*http.Request) (any, error) {
	cfg := s.opts.Cfg
	return map[string]any{
		"today":           s.today().String(),
		"zone":            cfg.TZName,
		"max_per_workday": cfg.MaxPerWorkday,
		"done_entry":      cfg.DoneEntry,
		"wait_seconds":    int(s.opts.Wait / time.Second),
	}, nil
}

func (s *Server) changes(r *http.Request) (any, error) {
	for name := range r.URL.Query() {
		if name != "since" {
			return nil, errs.Inputf("Unknown query parameter %s", name)
		}
	}
	stamp := s.hub.wait(r.Context(), r.URL.Query().Get("since"), s.opts.Wait)
	return map[string]string{"stamp": stamp}, nil
}

// String names the server for logs and tests.
func (s *Server) String() string { return fmt.Sprintf("web server on %s", s.Addr()) }
