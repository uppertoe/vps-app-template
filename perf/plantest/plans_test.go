package plantest

// Contract tests for the query-plan check in Gas (internal/web's
// TestQueryPlans), written from the contract before the code. Each test
// copies the repository, changes the copy where the test says, and runs the
// check there with the real Go:
//
//   - the starter passes on 10,000 seeded notes, with the notes list
//     warning and the admin count declared, and writes
//     perf/out/query-plans.json with no value from the data;
//   - the check is skipped, with its reason, unless PERF_HARNESS=1 or
//     TestQueryPlans is named;
//   - a count without its scan: comment, a declaration with an empty
//     reason, and a notes list without its LIMIT each make it fail.
//
// Every test here skips, with its reason, once app.yaml declares no notes
// table, or keeps the notes apart for each workspace: such an app has
// nothing here to prove.
//
// The tests need PERF_HARNESS=1, as the check itself does. The static check
// on CountNotes always runs.

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/manifest"
)

var repoRoot = func() string {
	p, err := filepath.Abs("../..")
	if err != nil {
		panic(err)
	}
	return p
}()

const harnessOff = "set PERF_HARNESS=1 to run the query-plan contract tests"

var harnessOn = os.Getenv("PERF_HARNESS") == "1"

var scanComment = regexp.MustCompile(`/\*\s*scan:\s*(.*?)\s*\*/|--\s*scan:\s*([^\n` + "`" + `]*)`)

// starterNotes skips a test of the starter's notes once the app has
// removed them. These tests prove the template's own query-plan check on
// the notes; an app without them proves its pages with TestQueryPlans
// itself, on its own seeded data (docs/RECIPES.md, "Removing the starter's
// notes").
func starterNotes(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := m.RecordFor("notes")
	if !ok {
		t.Skip("app.yaml declares no notes table, so this test of the starter's notes does not apply; TestQueryPlans checks the app's own pages")
	}
	if rec.Tenant != "" {
		t.Skip("app.yaml keeps the notes apart for each workspace, so their queries search the workspace's rows by index rather than scan the table, and this test of the starter's untenanted notes does not apply; TestQueryPlans checks the app's own pages")
	}
}

// countNotesSQL returns the source of the CountNotes method.
func countNotesSQL(t *testing.T, dir string) (file, body string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "internal/store/*.go"))
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		i := strings.Index(src, "func (s *Store) CountNotes(")
		if i < 0 {
			continue
		}
		j := strings.Index(src[i:], "\n}\n")
		if j < 0 {
			t.Fatalf("CountNotes in %s has no end", f)
		}
		return f, src[i : i+j+3]
	}
	t.Fatal("no CountNotes in internal/store")
	return "", ""
}

// The admin count reads every note, so it carries a scan: comment with a
// real reason. Always runs.
func TestCountNotesDeclaresItsScan(t *testing.T) {
	starterNotes(t)
	_, body := countNotesSQL(t, repoRoot)
	m := scanComment.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("CountNotes's query has no scan: comment:\n%s", body)
	}
	reason := strings.TrimSpace(m[1] + m[2])
	if len(strings.Fields(reason)) < 3 {
		t.Errorf("CountNotes's scan: reason %q is not a real reason", reason)
	}
}

func copyRepo(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "repo")
	var rels []string
	if out, err := exec.Command("git", "-C", repoRoot, "ls-files", "-co", "--exclude-standard", "-z").Output(); err == nil {
		rels = strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	} else {
		filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(repoRoot, p)
			if d.IsDir() {
				switch rel {
				case ".git", "bin", "data", "perf/out", "perf/data":
					return filepath.SkipDir
				}
				return nil
			}
			rels = append(rels, filepath.ToSlash(rel))
			return nil
		})
	}
	for _, rel := range rels {
		if rel == "" || strings.HasPrefix(rel, "perf/out/") || strings.HasPrefix(rel, "perf/data/") || strings.HasPrefix(rel, "bin/") {
			continue
		}
		src := filepath.Join(repoRoot, rel)
		fi, err := os.Lstat(src)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		d := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(d), 0o755); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(src)
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(out, in)
		in.Close()
		out.Close()
	}
	return dst
}

type run struct {
	code   int
	output string
}

// goTest runs go test in dir with the given arguments and environment.
func goTest(t *testing.T, dir string, env []string, args ...string) run {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append([]string{"test", "-count=1"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(filterEnv(os.Environ(), "PERF_HARNESS"), env...)
	out, err := cmd.CombinedOutput()
	r := run{output: string(out)}
	if ee, ok := err.(*exec.ExitError); ok {
		r.code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
	if ctx.Err() != nil {
		t.Fatalf("go test %v did not finish within 8 minutes", args)
	}
	return r
}

func filterEnv(env []string, drop string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, drop+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func checkPlans(t *testing.T, dir string) run {
	t.Helper()
	return goTest(t, dir, []string{"PERF_HARNESS=1"}, "-v", "-run", "^TestQueryPlans$", "./internal/web")
}

func readReport(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "perf/out/query-plans.json"))
	if err != nil {
		t.Fatalf("no perf/out/query-plans.json: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("query-plans.json is not JSON: %v\n%s", err, b)
	}
	m["__raw"] = string(b)
	return m
}

func findings(m map[string]any) []map[string]any {
	var out []map[string]any
	raw, _ := m["findings"].([]any)
	for _, f := range raw {
		if x, ok := f.(map[string]any); ok {
			out = append(out, x)
		}
	}
	return out
}

func TestStarterPassesOnSeededNotes(t *testing.T) {
	starterNotes(t)
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	dir := copyRepo(t)
	r := checkPlans(t, dir)
	if r.code != 0 || !strings.Contains(r.output, "--- PASS: TestQueryPlans") {
		t.Fatalf("the starter's query-plan check did not pass (exit %d):\n%s", r.code, tail(r.output))
	}
	if !strings.Contains(r.output, "query plan: declared") {
		t.Errorf("the check did not log the declared count with \"query plan: declared\":\n%s", tail(r.output))
	}

	m := readReport(t, dir)
	if m["schema"] != "backbar.query-plans/1" {
		t.Errorf("schema %v", m["schema"])
	}
	ds, _ := m["dataset"].(map[string]any)
	if ds["name"] != "10k" || ds["size"] != 10000.0 || ds["seed"] != 1.0 {
		t.Errorf("dataset %v, want {name 10k, size 10000, seed 1}: the plans must be read on the seeded notes", ds)
	}
	var warnList, declaredCount bool
	for _, f := range findings(m) {
		for _, k := range []string{"level", "table", "rows", "sql", "detail", "reason"} {
			if _, ok := f[k]; !ok {
				t.Errorf("a finding has no %s: %v", k, f)
			}
		}
		sql, _ := f["sql"].(string)
		switch f["level"] {
		case "fail":
			t.Errorf("the starter has a failing plan: %v", f)
		case "warn":
			if f["table"] == "notes" && strings.Contains(sql, "ORDER BY id DESC LIMIT") {
				warnList = true
			}
		case "declared":
			if f["table"] == "notes" && strings.Contains(strings.ToLower(sql), "count(") {
				declaredCount = true
				if f["rows"] != 10000.0 {
					t.Errorf("the declared count reports %v rows, want 10000", f["rows"])
				}
			}
		default:
			t.Errorf("a finding has level %v", f["level"])
		}
	}
	if !warnList {
		t.Errorf("no warn for the notes list (ORDER BY id DESC LIMIT): %s", m["__raw"])
	}
	if !declaredCount {
		t.Errorf("no declared finding for the admin count: %s", m["__raw"])
	}
	raw := m["__raw"].(string)
	if strings.Contains(raw, "@") {
		t.Errorf("query-plans.json holds an address:\n%s", raw)
	}
	if lit := regexp.MustCompile(`'[^?'][^']*'`).FindString(raw); lit != "" {
		t.Errorf("query-plans.json holds a string literal %s:\n%s", lit, raw)
	}
	for _, w := range []string{"anchor", "harbour", "tiller"} { // words the seed writes into notes
		if strings.Contains(raw, w) {
			t.Errorf("query-plans.json holds seeded note text (%q)", w)
		}
	}
}

// Without PERF_HARNESS, and with TestQueryPlans not named in -run, the
// check skips with its reason, so go test ./... pays nothing for it.
func TestSkippedWithoutTheHarness(t *testing.T) {
	starterNotes(t)
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	dir := copyRepo(t)
	r := goTest(t, dir, nil, "-v", "-run", "TestQuery", "./internal/web")
	if !strings.Contains(r.output, "--- SKIP: TestQueryPlans") ||
		!strings.Contains(r.output, "set PERF_HARNESS=1 to run the query-plan check on 10,000 seeded notes") {
		t.Errorf("without PERF_HARNESS, TestQueryPlans did not skip with its reason:\n%s", tail(r.output))
	}
	if _, err := os.Stat(filepath.Join(dir, "perf/out/query-plans.json")); err == nil {
		t.Errorf("a skipped check wrote perf/out/query-plans.json")
	}
}

// mutate copies the repository and applies fn to the file holding
// CountNotes and Notes.
func mutate(t *testing.T, fn func(src string) string) string {
	t.Helper()
	dir := copyRepo(t)
	f, _ := countNotesSQL(t, dir)
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	out := fn(src)
	if out == src {
		t.Fatalf("the mutation changed nothing in %s", filepath.Base(f))
	}
	if err := os.WriteFile(f, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func expectFail(t *testing.T, dir, why string) {
	t.Helper()
	r := checkPlans(t, dir)
	if r.code == 0 {
		t.Errorf("%s, but the query-plan check passed:\n%s", why, tail(r.output))
		return
	}
	if !strings.Contains(r.output, "query plan:") || !strings.Contains(r.output, "notes") {
		t.Errorf("%s: the check failed, but not with a query plan finding on notes:\n%s", why, tail(r.output))
	}
}

func TestCountWithoutDeclarationFails(t *testing.T) {
	starterNotes(t)
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	dir := mutate(t, func(src string) string {
		i := strings.Index(src, "func (s *Store) CountNotes(")
		j := i + strings.Index(src[i:], "\n}\n")
		body := scanComment.ReplaceAllString(src[i:j], "")
		return src[:i] + body + src[j:]
	})
	expectFail(t, dir, "CountNotes lost its scan: comment")
}

func TestEmptyDeclarationFails(t *testing.T) {
	starterNotes(t)
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	dir := mutate(t, func(src string) string {
		i := strings.Index(src, "func (s *Store) CountNotes(")
		j := i + strings.Index(src[i:], "\n}\n")
		body := scanComment.ReplaceAllStringFunc(src[i:j], func(m string) string {
			if strings.HasPrefix(m, "/*") {
				return "/* scan: */"
			}
			return "-- scan:"
		})
		return src[:i] + body + src[j:]
	})
	expectFail(t, dir, "CountNotes's scan: comment has an empty reason")
}

func TestListWithoutLimitFails(t *testing.T) {
	starterNotes(t)
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	dir := mutate(t, func(src string) string {
		// The notes list reads every note when it loses its LIMIT; the limit
		// argument goes too.
		src = strings.Replace(src, "ORDER BY id DESC LIMIT ?`, append(args, limit)...)", "ORDER BY id DESC`, args...)", 1)
		return strings.Replace(src, "func (s *Store) Notes(ctx context.Context, scope ownership.Scope, limit int)", "func (s *Store) Notes(ctx context.Context, scope ownership.Scope, _ int)", 1)
	})
	expectFail(t, dir, "the notes list lost its LIMIT")
}

func tail(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) > 60 {
		lines = lines[len(lines)-60:]
	}
	return strings.Join(lines, "\n")
}
