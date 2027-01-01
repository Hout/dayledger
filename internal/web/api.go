package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/views"
)

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// reply is a result with its own status; a plain result is 200.
type reply struct {
	status int
	body   any
}

// apiFunc answers a request with a value to encode, or an error.
type apiFunc func(*http.Request) (any, error)

// question is an answer the page must give before a save goes on; nothing was
// stored.
type question struct {
	code    string
	message string
	details any
}

func (q *question) Error() string { return q.message }

type failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// api turns a handler into an http.Handler that speaks JSON.
func (s *Server) api(fn apiFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value, err := fn(r)
		if err != nil {
			respondError(w, err)
			return
		}
		status := http.StatusOK
		if wrapped, ok := value.(reply); ok {
			status, value = wrapped.status, wrapped.body
		}
		respondJSON(w, status, value)
	})
}

func respondJSON(w http.ResponseWriter, status int, value any) {
	text, err := views.JSON(value)
	if err != nil {
		fail(w, errors.New("cannot encode the answer"), http.StatusInternalServerError, "internal")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text+"\n")
}

// fail answers with an error body; err.Error() is shown, so internal causes must
// not reach it.
func fail(w http.ResponseWriter, err error, status int, code string) {
	respondJSON(w, status, map[string]failure{"error": {Code: code, Message: err.Error()}})
}

// statusOf maps an error to its HTTP status and machine-readable code.
func statusOf(err error) (status int, code string) {
	var found *errs.Error
	if !errors.As(err, &found) {
		return http.StatusInternalServerError, "internal"
	}
	switch found.Kind {
	case errs.NotFound:
		return http.StatusNotFound, "not_found"
	case errs.Ambiguous:
		return http.StatusNotFound, "ambiguous"
	case errs.Conflict:
		return http.StatusConflict, "conflict"
	case errs.Database:
		return http.StatusServiceUnavailable, "database"
	default:
		return http.StatusBadRequest, "input"
	}
}

func respondError(w http.ResponseWriter, err error) {
	var asked *question
	if errors.As(err, &asked) {
		respondJSON(w, http.StatusConflict, map[string]failure{
			"error": {Code: asked.code, Message: asked.message, Details: asked.details},
		})
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		fail(w, errors.New("request body is larger than 1 MiB"), http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	status, code := statusOf(err)
	if status == http.StatusInternalServerError {
		fail(w, errors.New("internal error"), status, code)
		return
	}
	fail(w, err, status, code)
}

// decode reads a JSON object body into dst; unknown fields are refused.
func decode(r *http.Request, dst any) error {
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		return errs.Inputf("Body must be application/json")
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return errs.Inputf("Invalid request body: %s", err.Error())
	}
	if decoder.More() {
		return errs.Inputf("Invalid request body: more than one value")
	}
	return nil
}
