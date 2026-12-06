package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/ownership"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestNotes(t *testing.T) {
	ctx := gateway.WithIdentity(context.Background(), gateway.Identity{Email: "staff@example.org", Roles: []string{"user"}})
	s := open(t)
	add, err := s.Records().Create(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.Records().Visible(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddNote(ctx, add, "  first  "); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddNote(ctx, add, "second"); err != nil {
		t.Fatal(err)
	}
	notes, err := s.Notes(ctx, all, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 || notes[0].Body != "second" || notes[1].Body != "first" {
		t.Fatalf("%+v", notes)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("é", MaxNoteLength+1)} {
		if _, err := s.AddNote(ctx, add, bad); !errors.Is(err, ErrNoteLength) {
			t.Errorf("accepted a note of %d characters", len([]rune(bad)))
		}
	}
	// Text that looks like SQL is stored as text.
	if _, err := s.AddNote(ctx, add, "'); DROP TABLE notes; --"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CountNotes(ctx, all); err != nil || n != 3 {
		t.Fatalf("count %d %v", n, err)
	}
}

// A store function refuses a grant or scope it was not given for notes.
func TestNotesNeedTheirGrant(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if _, err := s.AddNote(ctx, ownership.Grant{}, "x"); !errors.Is(err, ownership.ErrNoGrant) {
		t.Errorf("AddNote without a grant: %v", err)
	}
	if _, err := s.Notes(ctx, ownership.Scope{}, 10); !errors.Is(err, ownership.ErrNoGrant) {
		t.Errorf("Notes without a scope: %v", err)
	}
}
