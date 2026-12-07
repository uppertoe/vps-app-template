package baselinetest

// Contract tests for perf/baseline, the tool that turns three or more
// passing make perf records into a versioned baseline (make) or reports
// their spread without writing one (variance). Written from the contract
// before the code: the aggregation's arithmetic on fixed inputs, and every
// refusal, each of which must exit non-zero and write nothing.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var tool string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "baselinetest-")
	if err != nil {
		panic(err)
	}
	tool = filepath.Join(dir, "baseline")
	cmd := exec.Command("go", "build", "-o", tool, "./perf/baseline")
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "baselinetest: perf/baseline does not build: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// run is one make perf record, in the shape perf/result writes.
type run struct {
	outcome  string
	dataset  map[string]any
	hardware string
	commit   string
	homeP95  float64
	notesP95 float64
	memory   float64
	cpu      float64
	queries  float64
	routes   []string // defaults to home and notes
	scens    []string // defaults to browse
}

func good() run {
	return run{
		outcome:  "pass",
		dataset:  map[string]any{"name": "10k", "size": 10000, "seed": 1, "method": "store", "checksum": "sha256:" + strings.Repeat("ab", 32)},
		hardware: "linux-amd64-4cpu-16gib",
		commit:   "0123456789abcdef0123456789abcdef01234567",
		homeP95:  30, notesP95: 50, memory: 24, cpu: 1, queries: 2,
	}
}

func (r run) json() []byte {
	routes := r.routes
	if routes == nil {
		routes = []string{"home", "notes"}
	}
	scens := r.scens
	if scens == nil {
		scens = []string{"browse"}
	}
	var sc []any
	for _, name := range scens {
		var rs []any
		for _, rt := range routes {
			p95 := 99.0
			switch rt {
			case "home":
				p95 = r.homeP95
			case "notes":
				p95 = r.notesP95
			}
			rs = append(rs, map[string]any{"route": rt, "p50_ms": p95 / 3, "p95_ms": p95, "p99_ms": p95 * 2})
		}
		sc = append(sc, map[string]any{
			"name": name, "outcome": r.outcome, "reason": "", "requests": 600, "dropped_iterations": 0,
			"routes": rs, "thresholds": []any{}, "memory_peak_mib": r.memory, "memory_samples": 40,
			"goroutines_before": 9, "goroutines_after": 9,
			"cpu_ms_per_request": r.cpu, "queries_per_request": r.queries,
			"sqlite": map[string]any{"waits": 0, "wait_ms": 0, "busy_retries": 0, "slow_tx": 0, "longest_tx_ms": 3, "wal_growth_bytes": 0, "statements": 1200},
		})
	}
	b, _ := json.Marshal(map[string]any{
		"schema": "backbar.perf/1", "outcome": r.outcome, "reason": "",
		"started_at": "2026-12-08T01:00:00Z", "finished_at": "2026-12-08T01:02:00Z",
		"commit": r.commit, "dirty": false, "k6_version": "v1.8.3", "go_version": "go1.27.4",
		"machine":  map[string]any{"os": "linux", "arch": "amd64", "cpus": 4},
		"hardware": r.hardware, "dataset": r.dataset, "memory_at_rest_mib": 12.5,
		"scenarios": sc,
	})
	return b
}

// writeRuns writes the records into dir and returns their paths.
func writeRuns(t *testing.T, dir string, runs ...run) []string {
	t.Helper()
	var paths []string
	for i, r := range runs {
		p := filepath.Join(dir, fmt.Sprintf("result%d.json", i+1))
		if err := os.WriteFile(p, r.json(), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func runTool(t *testing.T, cwd string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(tool, args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	} else if err != nil {
		t.Fatal(err)
	}
	return 0, string(out)
}

// fiveRuns has known medians and spreads:
//
//	p95_ms.home         10 20 30 40 100  median 30, min 10, max 100, cv 0.791
//	p95_ms.notes        50 ×5            median 50, cv 0
//	memory_peak_mib     20 22 24 26 28   median 24, cv 0.118
//	cpu_ms_per_request  1 ×5             cv 0
//	queries_per_request 0 ×5             mean 0, so cv 0
func fiveRuns() []run {
	var rs []run
	for i, h := range []float64{40, 10, 100, 30, 20} { // out of order on purpose
		r := good()
		r.homeP95 = h
		r.memory = []float64{24, 20, 28, 26, 22}[i]
		r.queries = 0
		rs = append(rs, r)
	}
	return rs
}

type stat struct{ Median, Min, Max, CV float64 }

func metrics(t *testing.T, doc map[string]any, scenario string) map[string]stat {
	t.Helper()
	sc, _ := doc["scenarios"].([]any)
	for _, s := range sc {
		m, _ := s.(map[string]any)
		if m["name"] != scenario {
			continue
		}
		out := map[string]stat{}
		ms, _ := m["metrics"].(map[string]any)
		for k, v := range ms {
			x, _ := v.(map[string]any)
			f := func(n string) float64 { f, _ := x[n].(float64); return f }
			out[k] = stat{f("median"), f("min"), f("max"), f("cv")}
		}
		return out
	}
	t.Fatalf("no scenario %q in %v", scenario, doc["scenarios"])
	return nil
}

func readJSON(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v\n%s", p, err, b)
	}
	return m
}

func checkFiveRunMetrics(t *testing.T, ms map[string]stat) {
	t.Helper()
	want := map[string]stat{
		"p95_ms.home":         {30, 10, 100, 0.791},
		"p95_ms.notes":        {50, 50, 50, 0},
		"memory_peak_mib":     {24, 20, 28, 0.118},
		"cpu_ms_per_request":  {1, 1, 1, 0},
		"queries_per_request": {0, 0, 0, 0},
	}
	for k, w := range want {
		g, ok := ms[k]
		if !ok {
			t.Errorf("no metric %s in %v", k, ms)
			continue
		}
		if math.Abs(g.Median-w.Median) > 1e-9 || g.Min != w.Min || g.Max != w.Max || math.Abs(g.CV-w.CV) > 1e-9 {
			t.Errorf("%s = %+v, want %+v", k, g, w)
		}
	}
	for k := range ms {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected metric %s", k)
		}
	}
}

func TestMakeAggregates(t *testing.T) {
	dir := t.TempDir()
	paths := writeRuns(t, dir, fiveRuns()...)
	out := filepath.Join(dir, "baselines", "10k", "linux-amd64-4cpu-16gib.json")
	code, msg := runTool(t, dir, append([]string{"make", "-out", out, "-release", "v0.3.0"}, paths...)...)
	if code != 0 {
		t.Fatalf("make exit %d:\n%s", code, msg)
	}
	doc := readJSON(t, out)
	if doc["schema"] != "backbar.perf-baseline/1" || doc["release"] != "v0.3.0" || doc["hardware"] != "linux-amd64-4cpu-16gib" ||
		doc["commit"] != good().commit || doc["k6_version"] != "v1.8.3" || doc["go_version"] != "go1.27.4" {
		t.Errorf("baseline header %v", doc)
	}
	if doc["runs"] != 5.0 {
		t.Errorf("runs %v, want 5", doc["runs"])
	}
	if ts, _ := doc["created_at"].(string); ts == "" {
		t.Errorf("no created_at")
	} else if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Errorf("created_at %q: %v", ts, err)
	}
	ds, _ := doc["dataset"].(map[string]any)
	if ds["name"] != "10k" || ds["size"] != 10000.0 || ds["seed"] != 1.0 || ds["checksum"] != good().dataset["checksum"] {
		t.Errorf("dataset %v", ds)
	}
	checkFiveRunMetrics(t, metrics(t, doc, "browse"))
}

func TestMakeWithThreeRunsAndMain(t *testing.T) {
	dir := t.TempDir()
	paths := writeRuns(t, dir, good(), good(), good())
	out := filepath.Join(dir, "b.json")
	if code, msg := runTool(t, dir, append([]string{"make", "-out", out, "-release", "main@0123456789ab"}, paths...)...); code != 0 {
		t.Fatalf("make with exactly 3 runs exit %d:\n%s", code, msg)
	}
	if readJSON(t, out)["release"] != "main@0123456789ab" {
		t.Errorf("release not kept")
	}
}

func TestMakeRefuses(t *testing.T) {
	mod := func(fn func(r *run)) run { r := good(); fn(&r); return r }
	cases := map[string][]run{
		"two runs":            {good(), good()},
		"one run":             {good()},
		"a run that failed":   {good(), good(), mod(func(r *run) { r.outcome = "fail" })},
		"an inconclusive run": {good(), mod(func(r *run) { r.outcome = "inconclusive" }), good()},
		"a skipped run":       {mod(func(r *run) { r.outcome = "skipped" }), good(), good()},
		"a different checksum": {good(), good(), mod(func(r *run) {
			r.dataset = map[string]any{"name": "10k", "size": 10000, "seed": 1, "method": "store", "checksum": "sha256:" + strings.Repeat("cd", 32)}
		})},
		"a different dataset": {good(), good(), mod(func(r *run) {
			r.dataset = map[string]any{"name": "100k", "size": 100000, "seed": 1, "method": "bulk", "checksum": "sha256:" + strings.Repeat("ab", 32)}
		})},
		"different hardware": {good(), good(), mod(func(r *run) { r.hardware = "darwin-arm64-8cpu-16gib" })},
		"a different commit": {good(), good(), mod(func(r *run) { r.commit = strings.Repeat("f", 40) })},
		"a missing scenario": {good(), good(), mod(func(r *run) { r.scens = []string{"browse", "write"} })},
		"a different route":  {good(), good(), mod(func(r *run) { r.routes = []string{"home", "notes", "admin"} })},
		"the empty dataset":  {mod(func(r *run) { r.dataset = map[string]any{"name": "empty"} }), mod(func(r *run) { r.dataset = map[string]any{"name": "empty"} }), mod(func(r *run) { r.dataset = map[string]any{"name": "empty"} })},
	}
	for name, runs := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			paths := writeRuns(t, dir, runs...)
			out := filepath.Join(dir, "out", "baseline.json")
			code, msg := runTool(t, dir, append([]string{"make", "-out", out, "-release", "v0.3.0"}, paths...)...)
			if code == 0 {
				t.Errorf("make accepted %s:\n%s", name, msg)
			}
			if strings.TrimSpace(msg) == "" {
				t.Errorf("make refused %s without saying why", name)
			}
			if _, err := os.Stat(out); err == nil {
				t.Errorf("make wrote a baseline for %s", name)
			}
		})
	}
	// A record that is not JSON, or does not exist, is refused too.
	dir := t.TempDir()
	paths := writeRuns(t, dir, good(), good())
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte("not json"), 0o644)
	for _, extra := range []string{bad, filepath.Join(dir, "missing.json")} {
		out := filepath.Join(dir, "b.json")
		if code, _ := runTool(t, dir, append([]string{"make", "-out", out, "-release", "v0.3.0"}, append(paths, extra)...)...); code == 0 {
			t.Errorf("make accepted %s", filepath.Base(extra))
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("make wrote a baseline with %s", filepath.Base(extra))
		}
	}
}

// variance reports the same aggregation, writes perf/out/variance.json and
// nothing else.
func TestVariance(t *testing.T) {
	cwd := t.TempDir()
	in := t.TempDir()
	paths := writeRuns(t, in, fiveRuns()...)
	code, msg := runTool(t, cwd, append([]string{"variance"}, paths...)...)
	if code != 0 {
		t.Fatalf("variance exit %d:\n%s", code, msg)
	}
	for _, want := range []string{"p95_ms.home", "memory_peak_mib", "0.791"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the table does not show %s:\n%s", want, msg)
		}
	}
	var files []string
	filepath.WalkDir(cwd, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(cwd, p)
			files = append(files, rel)
		}
		return nil
	})
	if len(files) != 1 || files[0] != filepath.Join("perf", "out", "variance.json") {
		t.Errorf("variance wrote %v, want only perf/out/variance.json", files)
	}
	doc := readJSON(t, filepath.Join(cwd, "perf", "out", "variance.json"))
	checkFiveRunMetrics(t, metrics(t, doc, "browse"))
	// The inputs are untouched.
	for i, p := range paths {
		b, _ := os.ReadFile(p)
		if string(b) != string(fiveRuns()[i].json()) {
			t.Errorf("variance changed %s", filepath.Base(p))
		}
	}
}
