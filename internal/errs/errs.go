// Package errs holds the expected failures and their exit codes.
package errs

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Kind groups failures by how they are reported.
type Kind int

// The kinds of expected failure.
const (
	Input Kind = iota
	Config
	Conflict
	NotFound
	Ambiguous
	Database
)

// Error is an expected failure; it never comes with a stack trace.
type Error struct {
	Kind    Kind
	Message string
	Cause   error
}

func (e *Error) Error() string { return e.Message }

// Unwrap gives the underlying error.
func (e *Error) Unwrap() error { return e.Cause }

// ExitCode is the process exit status for this failure.
func (e *Error) ExitCode() int {
	switch e.Kind {
	case NotFound, Ambiguous:
		return 2
	case Database:
		return 3
	default:
		return 1
	}
}

// New makes a failure of one kind.
func New(kind Kind, format string, args ...any) *Error {
	message := format
	if len(args) > 0 {
		message = fmt.Sprintf(format, args...)
	}
	return &Error{Kind: kind, Message: message}
}

// Wrap makes a failure that keeps its cause.
func Wrap(cause error, kind Kind, format string, args ...any) *Error {
	err := New(kind, format, args...)
	err.Cause = cause
	return err
}

// Inputf is invalid user input or usage.
func Inputf(format string, args ...any) *Error { return New(Input, format, args...) }

// Invalid is Inputf for a finished message, which may hold percent signs.
func Invalid(message string) *Error { return &Error{Kind: Input, Message: message} }

// Configf is an invalid or unresolvable configuration.
func Configf(format string, args ...any) *Error { return New(Config, format, args...) }

// NotFoundf is a record that does not exist.
func NotFoundf(format string, args ...any) *Error { return New(NotFound, format, args...) }

// Databasef is a database lock, corruption or version error.
func Databasef(format string, args ...any) *Error { return New(Database, format, args...) }

// Is reports whether err is an expected failure of this kind.
func Is(err error, kind Kind) bool {
	var found *Error
	return errors.As(err, &found) && found.Kind == kind
}

// Stored means that a save was stored, but something after it failed.
type Stored struct{ Cause error }

func (e *Stored) Error() string { return "stored, but showing the result failed: " + e.Cause.Error() }

// Unwrap gives the failure after the save.
func (e *Stored) Unwrap() error { return e.Cause }

// IsStored reports whether err came after the save was stored.
func IsStored(err error) bool {
	var stored *Stored
	return errors.As(err, &stored)
}

// DeletionsNeeded means saving a day text would delete unconfirmed entries.
type DeletionsNeeded struct {
	IDs []int64
}

func (e *DeletionsNeeded) Error() string {
	names := make([]string, len(e.IDs))
	for i, id := range e.IDs {
		names[i] = "#" + strconv.FormatInt(id, 10)
	}
	return "Removed or emptied: " + strings.Join(names, ", ")
}

// Unwrap lets DeletionsNeeded pass as an input failure.
func (e *DeletionsNeeded) Unwrap() error { return &Error{Kind: Input, Message: e.Error()} }
