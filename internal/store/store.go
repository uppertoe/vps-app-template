// Package store holds the app's data in SQLite. Keep one file per concern
// (notes.go, and so on). Every query takes its values as parameters: never
// build SQL from strings.
package store

import (
	"context"
	"database/sql"
	"embed"
	"io/fs"
	"time"

	"github.com/uppertoe/vps-app-kit/ownership"
	"github.com/uppertoe/vps-app-kit/sqlitex"
	"github.com/uppertoe/vps-app-kit/webhook"

	app "github.com/uppertoe/vps-app-template"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store wraps the database.
type Store struct {
	db   *sql.DB
	path string
	own  *ownership.Policy
}

// Open opens the database at path, checks it, runs the migrations and
// builds the ownership policy from records in app.yaml, which refuses a
// declared table or column that the database lacks.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sqlitex.Open(path)
	if err != nil {
		return nil, err
	}
	if err := sqlitex.Check(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	sub, _ := fs.Sub(migrations, "migrations")
	if err := sqlitex.Migrate(ctx, db, sub); err != nil {
		db.Close()
		return nil, err
	}
	m, err := app.Manifest()
	if err != nil {
		db.Close()
		return nil, err
	}
	own, err := ownership.New(ctx, db, m)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, path: path, own: own}, nil
}

// Records is the ownership policy for the tables under records in
// app.yaml. Handlers check with it before they call a store function that
// takes an ownership.Grant or ownership.Scope.
func (s *Store) Records() *ownership.Policy { return s.own }

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Path is the live database's path, for the snapshot.
func (s *Store) Path() string { return s.path }

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// WebhookReplay keeps webhook delivery IDs in the app's database, so a
// replayed delivery is refused (see docs/RECIPES.md).
func (s *Store) WebhookReplay(ctx context.Context) (*webhook.SQLiteReplay, error) {
	return webhook.NewSQLiteReplay(ctx, s.db)
}
