package views

import (
	"encoding/json"
	"strings"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
)

// Todo is a todo as JSON output shows it.
type Todo struct {
	ID        string   `json:"id"`
	EntryID   int64    `json:"entry_id"`
	Text      string   `json:"text"`
	Status    string   `json:"status"`
	Due       *string  `json:"due"`
	Scheduled *string  `json:"scheduled"`
	Priority  string   `json:"priority"`
	Blocked   *string  `json:"blocked"`
	CreatedAt string   `json:"created_at"`
	Tags      []string `json:"tags"`
}

// Null is nil for "", which JSON shows as null.
func Null(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// NewTodo serializes a todo.
func NewTodo(row store.Todo) Todo {
	return Todo{
		row.ID, row.EntryID, row.Text, row.Status, Null(row.Due), Null(row.Scheduled), row.Priority,
		Null(row.Blocked), row.CreatedAt, parse.Tags(row.Text),
	}
}

// Mention is where a todo's ID is named.
type Mention struct {
	Kind      string  `json:"kind"`
	EntryID   int64   `json:"entry_id"`
	TodoID    *string `json:"todo_id"`
	Status    *string `json:"status"`
	CreatedAt string  `json:"created_at"`
	Text      string  `json:"text"`
}

// NewMention serializes a mention.
func NewMention(item store.Mention) Mention {
	if item.Kind == "todo" {
		row := item.Todo
		return Mention{item.Kind, row.EntryID, Null(row.ID), Null(row.Status), row.CreatedAt, item.Text}
	}
	return Mention{Kind: item.Kind, EntryID: item.Entry.ID, CreatedAt: item.Entry.CreatedAt, Text: item.Text}
}

// Entry is an entry with its todos as JSON output shows it.
type Entry struct {
	ID        int64    `json:"id"`
	CreatedAt string   `json:"created_at"`
	TZ        string   `json:"tz"`
	LocalDate string   `json:"local_date"`
	Body      string   `json:"body"`
	Subject   *string  `json:"subject"`
	Tags      []string `json:"tags"`
	Todos     []Todo   `json:"todos"`
	DeletedAt *string  `json:"deleted_at"`
}

// Subject is a subject with its visible entries as JSON output shows it.
type Subject struct {
	Subject string `json:"subject"`
	Entries int    `json:"entries"`
	Last    string `json:"last"`
}

// NewEntry serializes an entry and its todos.
func NewEntry(row store.Entry, todos []store.Todo) Entry {
	listed := make([]Todo, len(todos))
	for i, todo := range todos {
		listed[i] = NewTodo(todo)
	}
	return Entry{
		row.ID, row.CreatedAt, row.TZ, row.LocalDate, row.Body, Null(row.Subject), parse.Tags(row.Body), listed,
		Null(row.DeletedAt),
	}
}

// JSON encodes a value on one line, with what would be raw on a terminal escaped.
func JSON(value any) (string, error) {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return EscapeJSON(strings.TrimSuffix(out.String(), "\n")), err
}

// OpenGroup is open todos under one heading.
type OpenGroup struct {
	Title string
	Rows  []store.Todo
}

// GroupOpen splits open todos into overdue, blocked, due or planned up to today,
// and later; each once.
func GroupOpen(rows []store.Todo, today civil.Date) []OpenGroup {
	groups := []OpenGroup{{Title: "overdue"}, {Title: "blocked"}, {Title: "today"}, {Title: "later"}}
	now := today.String()
	due := func(date string) bool { return date != "" && date <= now }
	for _, row := range rows {
		at := 3
		switch {
		case row.Due != "" && row.Due < now:
			at = 0
		case row.Blocked != "":
			at = 1
		case due(row.Due) || due(row.Scheduled):
			at = 2
		}
		groups[at].Rows = append(groups[at].Rows, row)
	}
	return groups
}
