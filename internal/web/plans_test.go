package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/seed"
	"github.com/uppertoe/vps-app-kit/sqlitex"
	"github.com/uppertoe/vps-app-kit/testkit"

	app "github.com/uppertoe/vps-app-template"
	"github.com/uppertoe/vps-app-template/internal/config"
	"github.com/uppertoe/vps-app-template/internal/store"
)

// planNotes is the size of the dataset the query plans are read on.
const planNotes = 10000

// planTenant is the workspace the seeded data and the administrator are
// in, for an app that declares tenancy.
const planTenant = testkit.TenantA

// seedPlanData fills the database with the seeded data. When the app
// removes the starter's notes, this is the function it changes: it writes
// the app's own growing tables, in planTenant when the app declares
// tenancy, as cmd/seed does.
// errStarterNotesGone is seedPlanData's answer when app.yaml no longer
// declares the starter's notes, which it seeds: the app replaces it.
var errStarterNotesGone = errors.New("app.yaml declares no notes table, but seedPlanData still seeds the starter's notes; rewrite seedPlanData to seed the app's own tables, and TestQueryPlans then checks the app's pages (docs/RECIPES.md, \"Removing the starter's notes\")")

func seedPlanData(ctx context.Context, path string, plan seed.Plan) error {
	m, err := app.Manifest()
	if err != nil {
		return err
	}
	cols := []string{"body", "created_at"}
	// A notes table kept apart for each workspace holds its rows in
	// planTenant, where the administrator works.
	rec, ok := m.RecordFor("notes")
	if !ok {
		return errStarterNotesGone
	}
	if rec.Tenant != "" {
		cols = append(cols, rec.Tenant)
	}
	db, err := sqlitex.Open(path)
	if err != nil {
		return err
	}
	err = seed.Bulk(ctx, db, plan, "notes", cols, func(i int) []any {
		row := []any{plan.Text(i, 12), plan.Time(i).UTC().Format(time.RFC3339Nano)}
		if rec.Tenant != "" {
			row = append(row, planTenant)
		}
		return row
	})
	return errors.Join(err, db.Close())
}

// TestQueryPlans reads SQLite's plan for every query the app's pages run,
// on 10,000 seeded notes, and fails on a page that reads every row of a
// growing table (docs/PERFORMANCE.md, "Query plans"). It writes the
// findings, declared scans included, to perf/out/query-plans.json. It takes
// a few seconds, so it runs with PERF_HARNESS=1, as make ci and CI set.
func TestQueryPlans(t *testing.T) {
	if os.Getenv("PERF_HARNESS") != "1" {
		t.Skip("set PERF_HARNESS=1 to run the query-plan check on 10,000 seeded notes")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "plans.db")
	m, err := app.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	// Before the store opens: SignedIdentity sets the settings that the
	// store of an app that declares tenancy needs.
	signer := testkit.SignedIdentity(t, m.Name)

	// The schema, through the store, then the seeded data in bulk.
	st0, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	st0.Close()
	plan := seed.DefaultPlan(planNotes)
	if err := seedPlanData(ctx, path, plan); errors.Is(err, errStarterNotesGone) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}

	plans := new(testkit.Plans)
	st, err := store.OpenWith(ctx, path, plans.Wrap)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv, err := New(Deps{Config: config.Config{PublicURL: origin}, Store: st,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Site: Site{Name: m.Name, Title: "Starter app", Organisation: "Org", ContactEmail: "help@example.org", DataClass: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	plans.Reset()

	// Every page a signed-in administrator can open, as the first and
	// busiest of the seeded people.
	who := testkit.Identity{Email: plan.Owner(0), Roles: []string{"user", AdminRole}}
	if m.Tenancy != nil {
		who.Tenant = planTenant
	}
	h := srv.Handler()
	for _, rt := range srv.Routes().Routes() {
		// "/{$}" is the exact path "/"; a path ending "/" is a whole
		// subtree, such as static files, and a path with another "{" needs
		// a record's id.
		path := strings.TrimSuffix(rt.Path, "{$}")
		if (rt.Method != "" && rt.Method != http.MethodGet) || strings.Contains(path, "{") || (strings.HasSuffix(rt.Path, "/") && rt.Path != "/") {
			continue
		}
		if !rt.Level.Anonymous() && !rt.Level.Allows(who.Gateway()) {
			continue
		}
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		who.Sign(r)
		signer.Sign(r)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("GET %s answered %d", rt.Path, w.Code)
		}
	}
	if plans.Statements() == 0 {
		t.Fatal("the pages ran no queries, so there is no plan to check")
	}

	sqlDB, err := sqlitex.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	findings, err := testkit.CheckPlans(ctx, sqlDB, plans, testkit.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Level  string `json:"level"`
		Table  string `json:"table"`
		Rows   int64  `json:"rows"`
		SQL    string `json:"sql"`
		Detail string `json:"detail"`
		Reason string `json:"reason"`
	}
	report := struct {
		Schema   string `json:"schema"`
		Dataset  any    `json:"dataset"`
		Findings []row  `json:"findings"`
	}{Schema: "backbar.query-plans/1", Dataset: map[string]any{"name": "10k", "size": planNotes, "seed": plan.Seed}, Findings: []row{}}
	for _, f := range findings {
		var n int64
		if err := sqlDB.QueryRowContext(ctx, `SELECT count(*) FROM "`+f.Table+`"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		report.Findings = append(report.Findings, row{f.Level, f.Table, n, f.SQL, f.Detail, f.Reason})
		switch f.Level {
		case "fail":
			t.Errorf("query plan: %s (%s)", f.Reason, f.SQL)
		case "declared":
			t.Logf("query plan: %s (%s)", f.Reason, f.SQL)
		default:
			t.Logf("query plan: %s: %s (%s)", f.Level, f.Reason, f.SQL)
		}
	}
	out := filepath.Join("..", "..", "perf", "out", "query-plans.json")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
