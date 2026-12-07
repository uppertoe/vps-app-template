package store

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uppertoe/vps-app-kit/ownership"
)

// Note is one note.
type Note struct {
	ID        int64
	Body      string
	CreatedAt time.Time
}

// MaxNoteLength is the longest note, in characters.
const MaxNoteLength = 2000

// ErrNoteLength is returned for an empty or over-long note.
var ErrNoteLength = errors.New("a note must be between 1 and 2000 characters")

// AddNote saves a note. g comes from ownership's Create for notes, so a
// handler cannot add one without asking first. The notes are public under
// app.yaml's records, so g names no owner to store.
func (s *Store) AddNote(ctx context.Context, g ownership.Grant, body string) (Note, error) {
	if _, err := g.Owner("notes"); err != nil {
		return Note{}, err
	}
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > MaxNoteLength {
		return Note{}, ErrNoteLength
	}
	at := s.now()
	var id int64
	if err := s.db.QueryRowContext(ctx, `INSERT INTO notes(body, created_at) VALUES (?, ?) RETURNING id`, body, at).Scan(&id); err != nil {
		return Note{}, err
	}
	t, _ := time.Parse(time.RFC3339Nano, at)
	return Note{ID: id, Body: body, CreatedAt: t}, nil
}

// Notes lists the newest notes in the scope first.
func (s *Store) Notes(ctx context.Context, scope ownership.Scope, limit int) ([]Note, error) {
	cond, args, err := scope.Where("notes")
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, body, created_at FROM notes WHERE `+cond+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		var n Note
		var at string
		if err := rows.Scan(&n.ID, &n.Body, &at); err != nil {
			return nil, err
		}
		n.CreatedAt, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, n)
	}
	return out, rows.Err()
}

// Note returns the note with id, if it is in the scope.
func (s *Store) Note(ctx context.Context, scope ownership.Scope, id int64) (Note, error) {
	cond, args, err := scope.Where("notes")
	if err != nil {
		return Note{}, err
	}
	var n Note
	var at string
	err = s.db.QueryRowContext(ctx, `SELECT id, body, created_at FROM notes WHERE id = ? AND `+cond, append([]any{id}, args...)...).Scan(&n.ID, &n.Body, &at)
	if err != nil {
		return Note{}, err
	}
	n.CreatedAt, _ = time.Parse(time.RFC3339Nano, at)
	return n, nil
}

// CountNotes counts the notes in the scope.
func (s *Store) CountNotes(ctx context.Context, scope ownership.Scope) (int, error) {
	cond, args, err := scope.Where("notes")
	if err != nil {
		return 0, err
	}
	var n int
	err = s.db.QueryRowContext(ctx, `/* scan: the admin page shows the total number of notes */ SELECT count(*) FROM notes WHERE `+cond, args...).Scan(&n)
	return n, err
}
