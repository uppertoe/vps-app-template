package perftest

// Contract tests for seeded data (make seed, make perf DATA=) and the SQLite
// counters (/debug/sqlite and their place in the record), written from the
// contract before the code. The harness tests run only with PERF_HARNESS=1;
// the static checks always run.

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/seed"
	"github.com/uppertoe/vps-app-kit/sqlitex"
)

// --- Static checks: always run. ---

// The seed command and the /debug/sqlite path exist only in the perf build.
// The files that make up the ordinary build are the ones go itself selects
// with no tags, so a build constraint that is wrong, misspelt or missing
// shows up here as the file being included.
func TestPerfOnlyCodeIsTagged(t *testing.T) {
	goFiles := func(pkg string) []string {
		t.Helper()
		cmd := exec.Command("go", "list", "-e", "-f", `{{range .GoFiles}}{{.}}{{"\n"}}{{end}}`, pkg)
		cmd.Dir = repoRoot
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		return strings.Fields(string(out))
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "cmd/seed")); err != nil {
		t.Errorf("cmd/seed does not exist")
	} else if files := goFiles("./cmd/seed"); len(files) != 0 {
		t.Errorf("the ordinary build includes cmd/seed (%v); it must be built only with -tags perf", files)
	}
	for _, f := range goFiles("./cmd/server") {
		b, err := os.ReadFile(filepath.Join(repoRoot, "cmd/server", f))
		must(t, err)
		for _, needle := range []string{"/debug/sqlite", "/debug/process"} {
			if strings.Contains(string(b), needle) {
				t.Errorf("cmd/server/%s names %s but is part of the ordinary build; it must be built only with -tags perf", f, needle)
			}
		}
	}
	// git's own answer on whether the seeded data would be committed.
	err := exec.Command("git", "-C", repoRoot, "check-ignore", "-q", "perf/data/seed.db").Run()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
		t.Errorf(".gitignore does not ignore perf/data/")
	}
}

// --- The record's SQLite figures, through the fakes. ---

func TestSQLiteFiguresInTheRecord(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	res := r.run()
	r.expect(res, "pass")
	want := map[string]float64{"waits": 3, "wait_ms": 10, "busy_retries": 1, "slow_tx": 1, "longest_tx_ms": 7, "wal_growth_bytes": 1000, "statements": 1200}
	for name, s := range recScenarios(t, res.record) {
		sq, ok := s["sqlite"].(map[string]any)
		if !ok {
			t.Errorf("%s: no sqlite object: %v", name, s["sqlite"])
			continue
		}
		for k, v := range want {
			if got, _ := num(sq, k); got != v {
				t.Errorf("%s: sqlite.%s = %v, want %v (one reading before and one after the scenario)", name, k, sq[k], v)
			}
		}
	}
	for _, bad := range []string{"canary", "SELECT", "last_sql"} {
		if strings.Contains(res.raw, bad) {
			t.Errorf("result.json holds %q from /debug/sqlite", bad)
		}
	}
}

func TestSQLiteReadingMissingIsInconclusive(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing", "garbage"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			res := r.run("SCENARIO=alpha", "FAKE_SQLITE="+mode)
			r.expect(res, "inconclusive")
			if s := recScenarios(t, res.record)["alpha"]; s == nil || s["sqlite"] != nil {
				t.Errorf("with /debug/sqlite %s, sqlite = %v, want null", mode, s["sqlite"])
			}
		})
	}
}

// --- make perf DATA=, through the fakes. ---

func TestDataThatIsNotASizeSkips(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"bogus", "0", "1.5k", "10K0", "-5", "10k;touch pwned", "../../x"} {
		t.Run(data, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			res := r.run("SCENARIO=alpha", "DATA="+data)
			r.expect(res, "skipped")
			if reason, _ := res.record["reason"].(string); !strings.Contains(reason, "is not a dataset size") {
				t.Errorf("reason %q, want it to say DATA is not a dataset size", reason)
			}
			if strings.Contains(r.k6Log(), " run ") {
				t.Errorf("k6 ran with DATA=%s", data)
			}
			if _, err := os.Stat(filepath.Join(r.dir, "pwned")); err == nil {
				t.Errorf("DATA=%q ran a command", data)
			}
		})
	}
}

func TestDataThatCannotBeBuiltIsInconclusive(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	res := r.run("SCENARIO=alpha", "DATA=100", "FAKE_GO_SEED=fail")
	r.expect(res, "inconclusive")
	if strings.Contains(r.k6Log(), " run ") {
		t.Errorf("k6 ran against an app without its dataset")
	}
}

// An unbuildable dataset never becomes a pass on an empty database, even
// with a pass from a run without DATA in perf/out beforehand.
func TestDataNeverFallsBackToEmpty(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.expect(r.run("SCENARIO=alpha"), "pass")
	res := r.run("SCENARIO=alpha", "DATA=10k", "FAKE_GO_SEED=fail")
	if got := str(res.record, "outcome"); got == "pass" {
		t.Errorf("DATA=10k passed although the dataset could not be built")
	}
	if ds, _ := res.record["dataset"].(map[string]any); str(ds, "name") == "empty" && str(res.record, "outcome") == "pass" {
		t.Errorf("DATA=10k ran on the empty database")
	}
}

func TestDataIsTheAppsDatabase(t *testing.T) {
	starterNotes(t)
	t.Parallel()
	r := newRepo(t)
	res := r.run("SCENARIO=alpha", "DATA=100")
	r.expect(res, "pass")
	ds, _ := res.record["dataset"].(map[string]any)
	if str(ds, "name") != "100" || str(ds, "method") != "store" {
		t.Errorf("dataset %v, want name 100 and method store", ds)
	}
	if n, _ := num(ds, "size"); n != 100 {
		t.Errorf("dataset.size %v", ds["size"])
	}
	if n, _ := num(ds, "seed"); n != 1 {
		t.Errorf("dataset.seed %v", ds["seed"])
	}
	side := readSidecar(t, filepath.Join(r.dir, "perf/data/100-1.json"))
	if str(ds, "checksum") == "" || str(ds, "checksum") != str(side, "checksum") {
		t.Errorf("record checksum %v, sidecar %v", ds["checksum"], side["checksum"])
	}
	// The app started on a copy of the seeded database, not the cache itself
	// and not an empty one.
	given := filepath.Join(r.fake, "app-at-start.db")
	if _, err := os.Stat(given); err != nil {
		t.Fatalf("the app was given no database at start")
	}
	if got := checksum(t, given); got != str(side, "checksum") {
		t.Errorf("the app's database at start has checksum %s, the dataset %s", got, side["checksum"])
	}
	if c := checksum(t, filepath.Join(r.dir, "perf/data/100-1.db")); c != str(side, "checksum") {
		t.Errorf("the run changed the cached dataset: %s, sidecar %s", c, side["checksum"])
	}
}

// --- make seed, with the real Go. ---

func readSidecar(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no sidecar: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("the sidecar is not JSON: %v\n%s", err, b)
	}
	return m
}

func openRO(t *testing.T, path string) *sql.DB {
	t.Helper()
	// Copy first, so that opening (which may write a WAL) never touches the
	// file under test.
	tmp := filepath.Join(t.TempDir(), "copy.db")
	b, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(tmp, b, 0o600))
	for _, ext := range []string{"-wal", "-shm"} {
		if w, err := os.ReadFile(path + ext); err == nil {
			must(t, os.WriteFile(tmp+ext, w, 0o600))
		}
	}
	db, err := sqlitex.Open(tmp)
	must(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func checksum(t *testing.T, path string) string {
	t.Helper()
	c, err := seed.Checksum(context.Background(), openRO(t, path), "notes")
	if err != nil {
		t.Fatalf("Checksum(%s): %v", filepath.Base(path), err)
	}
	return c
}

func (r *repo) seed(args ...string) runResult {
	r.t.Helper()
	return r.makeTarget(append([]string{"seed"}, args...))
}

func modTime(t *testing.T, p string) time.Time {
	fi, err := os.Stat(p)
	must(t, err)
	return fi.ModTime()
}

var sha = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func TestMakeSeedBuildsAndRecords(t *testing.T) {
	starterNotes(t)
	t.Parallel()
	r := newRepo(t)
	res := r.seed("SIZE=100")
	if res.code != 0 {
		t.Fatalf("make seed SIZE=100 exit %d\n%s", res.code, tail(res.output))
	}
	db := filepath.Join(r.dir, "perf/data/100-1.db")
	side := readSidecar(t, filepath.Join(r.dir, "perf/data/100-1.json"))
	if side["schema"] != "backbar.dataset/1" || side["name"] != "100" || side["method"] != "store" {
		t.Errorf("sidecar %v", side)
	}
	if n, _ := num(side, "size"); n != 100 {
		t.Errorf("sidecar size %v", side["size"])
	}
	if n, _ := num(side, "seed"); n != 1 {
		t.Errorf("sidecar seed %v", side["seed"])
	}
	for _, k := range []string{"checksum", "migrations"} {
		if !sha.MatchString(str(side, k)) {
			t.Errorf("sidecar %s %v, want sha256:<64 hex>", k, side[k])
		}
	}
	if c := checksum(t, db); c != str(side, "checksum") {
		t.Errorf("the database's checksum %s differs from the sidecar's %s", c, side["checksum"])
	}
	var n int
	must(t, openRO(t, db).QueryRow(`SELECT count(*) FROM notes`).Scan(&n))
	if n != 100 {
		t.Errorf("%d notes, want 100", n)
	}
	// The seed made no outside contact and left no personal data.
	noPersonalData(t, openRO(t, db))
}

func noPersonalData(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM notes`)
	must(t, err)
	defer rows.Close()
	cols, _ := rows.Columns()
	email := regexp.MustCompile(`[A-Za-z0-9._%+-]+@([A-Za-z0-9.-]+)`)
	phone := regexp.MustCompile(`\+?[0-9][0-9 ()-]{7,}[0-9]`)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		must(t, rows.Scan(ptrs...))
		for i, v := range vals {
			s, ok := v.(string)
			if !ok {
				continue
			}
			for _, m := range email.FindAllStringSubmatch(s, -1) {
				if m[1] != "example.org" {
					t.Errorf("notes.%s holds an address outside example.org: %q", cols[i], m[0])
				}
			}
			if strings.Contains(cols[i], "body") && phone.MatchString(s) {
				t.Errorf("notes.%s holds something like a phone number: %q", cols[i], s)
			}
		}
	}
}

func TestMakeSeedIsDeterministic(t *testing.T) {
	starterNotes(t)
	t.Parallel()
	a, b := newRepo(t), newRepo(t)
	for _, r := range []*repo{a, b} {
		if res := r.seed("SIZE=100"); res.code != 0 {
			t.Fatalf("make seed exit %d\n%s", res.code, tail(res.output))
		}
	}
	ca := str(readSidecar(t, filepath.Join(a.dir, "perf/data/100-1.json")), "checksum")
	cb := str(readSidecar(t, filepath.Join(b.dir, "perf/data/100-1.json")), "checksum")
	if ca == "" || ca != cb {
		t.Errorf("two builds of the same plan give %s and %s", ca, cb)
	}
	if res := a.seed("SIZE=100", "SEED=2"); res.code != 0 {
		t.Fatalf("make seed SEED=2 exit %d\n%s", res.code, tail(res.output))
	}
	c2 := str(readSidecar(t, filepath.Join(a.dir, "perf/data/100-2.json")), "checksum")
	if c2 == ca {
		t.Errorf("seeds 1 and 2 give the same checksum")
	}
}

func TestMakeSeedReusesAndRefusesTheCache(t *testing.T) {
	starterNotes(t)
	t.Parallel()
	r := newRepo(t)
	db := filepath.Join(r.dir, "perf/data/100-1.db")
	sc := filepath.Join(r.dir, "perf/data/100-1.json")
	if res := r.seed("SIZE=100"); res.code != 0 {
		t.Fatalf("make seed exit %d\n%s", res.code, tail(res.output))
	}
	good := str(readSidecar(t, sc), "checksum")

	// Reused untouched.
	before := modTime(t, db)
	time.Sleep(1100 * time.Millisecond)
	if res := r.seed("SIZE=100"); res.code != 0 {
		t.Fatalf("make seed (reuse) exit %d", res.code)
	}
	if !modTime(t, db).Equal(before) {
		t.Errorf("a good cache was rebuilt instead of reused")
	}

	rebuilt := func(name string, damage func()) {
		t.Helper()
		damage()
		res := r.seed("SIZE=100")
		if res.code != 0 {
			t.Errorf("%s: make seed exit %d\n%s", name, res.code, tail(res.output))
			return
		}
		if c := checksum(t, db); c != good {
			t.Errorf("%s: the database's checksum is %s after make seed, want the plan's %s", name, c, good)
		}
		if s := str(readSidecar(t, sc), "checksum"); s != good {
			t.Errorf("%s: the sidecar says %s, want %s", name, s, good)
		}
	}
	rebuilt("a row changed", func() {
		w, err := sqlitex.Open(db)
		must(t, err)
		_, err = w.Exec(`UPDATE notes SET body = 'tampered' WHERE id = (SELECT min(id) FROM notes)`)
		must(t, err)
		w.Close()
	})
	rebuilt("the file overwritten", func() { must(t, os.WriteFile(db, []byte("not a database"), 0o600)) })
	rebuilt("the migrations changed", func() {
		m := readSidecar(t, sc)
		m["migrations"] = "sha256:" + strings.Repeat("0", 64)
		b, _ := json.Marshal(m)
		must(t, os.WriteFile(sc, b, 0o644))
	})
	rebuilt("an old schema", func() {
		m := readSidecar(t, sc)
		m["schema"] = "backbar.dataset/0"
		b, _ := json.Marshal(m)
		must(t, os.WriteFile(sc, b, 0o644))
	})
	rebuilt("the sidecar's checksum forged to match nothing", func() {
		m := readSidecar(t, sc)
		m["checksum"] = "sha256:" + strings.Repeat("1", 64)
		b, _ := json.Marshal(m)
		must(t, os.WriteFile(sc, b, 0o644))
	})
	rebuilt("the sidecar missing", func() { must(t, os.Remove(sc)) })
	rebuilt("the database missing", func() { must(t, os.Remove(db)) })
}

func TestMakeSeedBulkAboveTheStoreLimit(t *testing.T) {
	starterNotes(t)
	t.Parallel()
	r := newRepo(t)
	res := r.seed("SIZE=10001")
	if res.code != 0 {
		t.Fatalf("make seed SIZE=10001 exit %d\n%s", res.code, tail(res.output))
	}
	side := readSidecar(t, filepath.Join(r.dir, "perf/data/10001-1.json"))
	if side["method"] != "bulk" {
		t.Errorf("method %v above StoreLimit, want bulk", side["method"])
	}
	var n int
	must(t, openRO(t, filepath.Join(r.dir, "perf/data/10001-1.db")).QueryRow(`SELECT count(*) FROM notes`).Scan(&n))
	if n != 10001 {
		t.Errorf("%d notes, want 10001", n)
	}
}

func TestMakeSeedFailsHonestly(t *testing.T) {
	t.Parallel()
	for _, size := range []string{"abc", "0", "1.5k"} {
		r := newRepo(t)
		res := r.seed("SIZE=" + size)
		if res.code == 0 {
			t.Errorf("make seed SIZE=%s exit 0", size)
		}
		if m, _ := filepath.Glob(filepath.Join(r.dir, "perf/data/*")); len(m) > 0 {
			t.Errorf("make seed SIZE=%s left %v", size, m)
		}
	}
}

// --- /debug/sqlite in the real app, by build and by request. ---

func buildServer(t *testing.T, tags string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "server")
	args := []string{"build", "-o", out}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	cmd := exec.Command(realGo, append(args, "./cmd/server")...)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %v: %v\n%s", args, err, b)
	}
	return out
}

// tenancyEnv is the settings an app that declares tenancy needs to start,
// with the development key set (testdata/dev-signing-keys.pub), and none
// for an app without tenancy. These tests send no signed-in request, so no
// key ever signs anything.
func tenancyEnv(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "app.yaml"))
	must(t, err)
	if !regexp.MustCompile(`(?m)^tenancy:`).Match(b) {
		return nil
	}
	keys := filepath.Join(repoRoot, "testdata/dev-signing-keys.pub")
	if _, err := os.Stat(keys); err != nil {
		t.Fatalf("app.yaml declares tenancy, so the app starts only with a key set, and testdata/dev-signing-keys.pub is missing; restore it from the template: %v", err)
	}
	return []string{"GATEWAY_SENDS_TENANT=true", "GATEWAY_ASSERTION=enforce", "GATEWAY_SIGNING_KEYS_FILE=" + keys}
}

// starterNotes skips a test of make seed's starter dataset once the app
// has removed the starter's notes: the app's own cmd/seed then fills its
// own tables, and its own tests prove it (docs/RECIPES.md, "Removing the
// starter's notes").
func starterNotes(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "app.yaml"))
	must(t, err)
	if !regexp.MustCompile(`(?m)^\s*-\s*table:\s*notes\s*$`).Match(b) {
		t.Skip("app.yaml declares no notes table, so this test of the starter's seeded notes does not apply")
	}
}

func startServer(t *testing.T, bin string) (app, pprofPort string) {
	t.Helper()
	app, pprofPort = freePort(t), freePort(t)
	dir := t.TempDir()
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR=127.0.0.1:"+app, "PUBLIC_URL=http://127.0.0.1:"+app, "PPROF_PORT="+pprofPort,
		"SQLITE_PATH="+filepath.Join(dir, "app.db"), "SNAPSHOT_PATH="+filepath.Join(dir, "snap/app.db"),
		"EMAIL_BACKEND=log", "EMAIL_FROM=Perf <perf@example.org>")
	cmd.Env = append(cmd.Env, tenancyEnv(t)...)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	must(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		if resp, err := http.Get("http://127.0.0.1:" + app + "/healthz"); err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the app did not start")
	return
}

func TestDebugSQLiteOnlyInThePerfBuild(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	plain := buildServer(t, "")
	b, err := os.ReadFile(plain)
	must(t, err)
	if strings.Contains(string(b), "/debug/sqlite") {
		t.Errorf("the ordinary build contains the string /debug/sqlite")
	}
	app, pp := startServer(t, plain)
	if resp, err := http.Get("http://127.0.0.1:" + pp + "/debug/sqlite"); err == nil {
		resp.Body.Close()
		t.Errorf("the ordinary build answers on PPROF_PORT (%d)", resp.StatusCode)
	}
	if resp, err := http.Get("http://127.0.0.1:" + app + "/debug/sqlite"); err == nil {
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Errorf("the ordinary build answers /debug/sqlite on the app's port")
		}
	}

	perf := buildServer(t, "perf")
	_, pp = startServer(t, perf)
	resp, err := http.Get("http://127.0.0.1:" + pp + "/debug/sqlite")
	if err != nil {
		t.Fatalf("the perf build does not answer /debug/sqlite: %v", err)
	}
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil || resp.StatusCode != 200 {
		t.Fatalf("/debug/sqlite: %d %v", resp.StatusCode, err)
	}
	want := []string{"waits", "wait_ms", "busy_retries", "slow_tx", "longest_tx_ms", "wal_bytes", "statements"}
	if len(m) != len(want) {
		t.Errorf("/debug/sqlite answers %v, want exactly %v", m, want)
	}
	for _, k := range want {
		if _, ok := m[k].(float64); !ok {
			t.Errorf("/debug/sqlite %s = %v, want a number", k, m[k])
		}
	}
}
