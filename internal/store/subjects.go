package store

import (
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
)

// subjectFor is the subject to store: normalized, and spelled as the first entry
// that has it does, so that "subject a" joins "Subject A". "" stays "" (none).
func (s *Store) subjectFor(name string) (string, error) {
	subject, err := parse.NormalizeSubject(name)
	if err != nil || subject == "" {
		return "", err
	}
	known, err := values[string](s, "SELECT subject FROM entries WHERE casefold(subject) = ? ORDER BY id LIMIT 1",
		pytext.Casefold(subject))
	if err != nil || len(known) == 0 {
		return subject, err
	}
	return known[0], nil
}

// SubjectCount is a subject with the number of visible entries that have it.
type SubjectCount struct {
	Subject string
	Count   int
	// Last is the local date of its newest entry.
	Last string
}

// Subjects lists the subjects of visible entries, the most recently used first.
func (s *Store) Subjects() ([]SubjectCount, error) {
	return query(s, func(scan func(...any) error) (SubjectCount, error) {
		var c SubjectCount
		err := scan(&c.Subject, &c.Count, &c.Last)
		return c, err
	}, `SELECT min(subject), count(*), max(local_date) FROM entries
		WHERE deleted_at IS NULL AND subject IS NOT NULL
		GROUP BY casefold(subject) ORDER BY max(local_date) DESC, min(subject)`)
}
