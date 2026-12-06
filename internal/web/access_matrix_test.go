package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uppertoe/vps-app-kit/sqlitex"
	"github.com/uppertoe/vps-app-kit/testkit"

	app "github.com/uppertoe/vps-app-template"
	"github.com/uppertoe/vps-app-template/internal/config"
	"github.com/uppertoe/vps-app-template/internal/store"
)

// matrixActions builds the request for each row of
// design-docs/access-matrix.md, under the row's id. Add an entry in the same
// change as the row; the test fails when either has no partner.
var matrixActions = map[string]testkit.Action{
	"note.list": testkit.List("notes", func() *http.Request {
		return httptest.NewRequest(http.MethodGet, "/notes", nil)
	}),
	"note.add": testkit.Create("notes", func(marker string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/notes", strings.NewReader(url.Values{"body": {"Note " + marker}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return r
	}),
	"note.count": testkit.List("notes", func() *http.Request {
		return httptest.NewRequest(http.MethodGet, "/admin", nil)
	}),
}

// matrixSeeds adds one record owned by owner to each table, with marker in
// the text the app shows, and returns its key. Add an entry for each table
// declared under records in app.yaml. owner holds, besides their own roles,
// every role the table's rules name, so a seed through owner.Context passes
// the same check as the page, even on a table only administrators change.
var matrixSeeds = map[string]func(t *testing.T, st *store.Store, owner testkit.Identity, marker string) string{
	"notes": func(t *testing.T, st *store.Store, owner testkit.Identity, marker string) string {
		ctx := owner.Context(context.Background())
		g, err := st.Records().Create(ctx, "notes")
		if err != nil {
			t.Fatal(err)
		}
		n, err := st.AddNote(ctx, g, "Note "+marker)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(n.ID)
	},
}

// matrixChildSeeds adds one record to a child table (child_of in app.yaml)
// under the parent record whose key is parentKey, added by owner, with
// marker in the text the app shows, and returns its key. Add an entry for
// each child table; see "Records that belong to another record" in
// docs/RECIPES.md.
var matrixChildSeeds = map[string]func(t *testing.T, st *store.Store, parentKey string, owner testkit.Identity, marker string) string{}

// matrixStates puts a seeded record into a state, for a row whose action
// names one with In, such as a request that has been resolved. Add an entry
// for each table such a row acts on.
var matrixStates = map[string]func(t *testing.T, st *store.Store, key string, owner testkit.Identity, state string){}

// TestAccessMatrix checks the app against design-docs/access-matrix.md, as
// the owner, another person, an administrator, a visitor who is not signed
// in, a device on the organisation's network and a break-glass card.
func TestAccessMatrix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	// The counter makes the test fail on a list that runs a query for each
	// record (N+1); see docs/PERFORMANCE.md.
	queries := new(testkit.Queries)
	st, err := store.OpenWith(context.Background(), path, queries.Wrap)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db, err := sqlitex.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m, err := app.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	// Every request carries the gateway's signed assertion, and the app
	// runs in enforce, so testkit also checks that a missing, forged,
	// misdirected or expired assertion is refused.
	signer := testkit.SignedIdentity(t, m.Name)
	srv, err := New(Deps{Config: config.Config{PublicURL: origin}, Store: st,
		Log:  slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})),
		Site: Site{Name: m.Name, Title: "Starter app", Organisation: "Org", ContactEmail: "help@example.org", DataClass: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Run(t, "../../design-docs/access-matrix.md", testkit.Options{
		Handler:   srv.Handler(),
		Origin:    origin,
		Manifest:  m,
		DB:        db,
		Queries:   queries,
		AdminRole: AdminRole,
		Signer:    signer,
		Seed: func(t *testing.T, table string, owner testkit.Identity, marker string) string {
			seed, ok := matrixSeeds[table]
			if !ok {
				t.Fatalf("matrixSeeds has no entry for %s", table)
			}
			return seed(t, st, owner, marker)
		},
		SeedUnder: func(t *testing.T, table, parentKey string, owner testkit.Identity, marker string) string {
			seed, ok := matrixChildSeeds[table]
			if !ok {
				t.Fatalf("matrixChildSeeds has no entry for %s", table)
			}
			return seed(t, st, parentKey, owner, marker)
		},
		State: func(t *testing.T, table, key string, owner testkit.Identity, state string) {
			set, ok := matrixStates[table]
			if !ok {
				t.Fatalf("matrixStates has no entry for %s", table)
			}
			set(t, st, key, owner, state)
		},
	}, matrixActions)
}
