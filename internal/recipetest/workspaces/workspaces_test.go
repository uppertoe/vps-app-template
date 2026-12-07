// Package workspaces_test is the worked example of docs/RECIPES.md's
// "Records kept apart for each workspace": a requests table kept apart for
// each workspace, checked by the access matrix and by testkit.Lifecycle. It
// is a package of its own because ownership.New records tenancy for the
// whole test binary, and the starter app declares none.
package workspaces_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/manifest"
	"github.com/uppertoe/vps-app-kit/ownership"
	"github.com/uppertoe/vps-app-kit/router"
	"github.com/uppertoe/vps-app-kit/sqlitex"
	"github.com/uppertoe/vps-app-kit/testkit"
)

const origin = "https://workspaces.example.org"

const schema = `CREATE TABLE requests (
    id           INTEGER PRIMARY KEY,
    author_email TEXT NOT NULL,
    workspace    TEXT,
    body         TEXT NOT NULL
)`

// app is the example: the database, the policy and the routes.
type app struct {
	db  *sql.DB
	own *ownership.Policy
	m   *manifest.Manifest
}

// newApp opens the database and builds the policy. The caller has already
// called testkit.SignedIdentity, which sets GATEWAY_SENDS_TENANT and
// GATEWAY_ASSERTION, without which ownership.New refuses a tenancy app.
func newApp(t *testing.T) *app {
	t.Helper()
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Load("app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	own, err := ownership.New(context.Background(), db, m)
	if err != nil {
		t.Fatal(err)
	}
	return &app{db: db, own: own, m: m}
}

// addRequest stores the tenant from the grant, beside the owner, in the
// same INSERT. Neither ever comes from the form.
func (a *app) addRequest(ctx context.Context, g ownership.Grant, body string) (int64, error) {
	owner, err := g.Owner("requests")
	if err != nil {
		return 0, err
	}
	tenant, err := g.Tenant("requests")
	if err != nil {
		return 0, err
	}
	res, err := a.db.ExecContext(ctx, `INSERT INTO requests(author_email, workspace, body) VALUES (?, ?, ?)`, owner, tenant, body)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (a *app) routes() http.Handler {
	rt := router.New(router.Options{PublicOrigin: origin, App: a.m.Name})
	rt.HandleFunc("GET /requests", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		scope, err := a.own.Visible(r.Context(), "requests")
		if err != nil {
			http.Error(w, "refused", http.StatusNotFound)
			return
		}
		cond, args, err := scope.Where("requests")
		if err != nil {
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
		rows, err := a.db.QueryContext(r.Context(), `SELECT body FROM requests WHERE `+cond+` ORDER BY id`, args...)
		if err != nil {
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				return
			}
			fmt.Fprintln(w, b)
		}
	})
	rt.HandleFunc("POST /requests", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		g, err := a.own.Create(r.Context(), "requests")
		if err != nil {
			http.Error(w, "refused", http.StatusNotFound)
			return
		}
		if _, err := a.addRequest(r.Context(), g, r.FormValue("body")); err != nil {
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/requests", http.StatusSeeOther)
	})
	return rt
}

// options are the testkit options both tests share. Seed goes through the
// app's own store function, as the person seeding, so the seed is stored in
// that person's workspace.
func (a *app) options(signer *testkit.Signer) testkit.Options {
	return testkit.Options{
		Signer:   signer,
		Handler:  a.routes(),
		Origin:   origin,
		Manifest: a.m,
		DB:       a.db,
		Seed: func(t *testing.T, table string, owner testkit.Identity, marker string) string {
			ctx := owner.Context(context.Background())
			g, err := a.own.Create(ctx, table)
			if err != nil {
				t.Fatal(err)
			}
			id, err := a.addRequest(ctx, g, "Request "+marker)
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprint(id)
		},
	}
}

func TestWorkspaceMatrix(t *testing.T) {
	// SignedIdentity first: it sets the settings ownership.New checks.
	signer := testkit.SignedIdentity(t, "workspaces")
	a := newApp(t)
	testkit.Run(t, "access-matrix.md", a.options(signer), map[string]testkit.Action{
		"request.list": testkit.List("requests", func() *http.Request {
			return httptest.NewRequest(http.MethodGet, "/requests", nil)
		}),
		"request.add": testkit.Create("requests", func(marker string) *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/requests", strings.NewReader(url.Values{"body": {"Request " + marker}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return r
		}),
	})
}

func TestWorkspaceLifecycle(t *testing.T) {
	signer := testkit.SignedIdentity(t, "workspaces")
	a := newApp(t)
	testkit.Lifecycle(t, a.options(signer), a.own)
}

// Without the two settings, the app refuses to start.
func TestWorkspaceRefusesWithoutSettings(t *testing.T) {
	t.Setenv("GATEWAY_SENDS_TENANT", "")
	t.Setenv("GATEWAY_ASSERTION", "enforce")
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Load("app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownership.New(context.Background(), db, m); err == nil {
		t.Fatal("ownership.New accepted a tenancy app without GATEWAY_SENDS_TENANT=true")
	}
}
