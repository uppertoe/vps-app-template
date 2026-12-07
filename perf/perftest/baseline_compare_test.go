package perftest

// Contract tests for the hardware class and the comparison against a
// committed baseline, through scripts/perf.sh and the fakes. Written from
// the contract before the code. A comparison only flags: it never changes
// the outcome or the exit code, and when it does not compare, the record
// says why.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const box = "test-box"

func baselineOf(t *testing.T, rec map[string]any) map[string]any {
	t.Helper()
	b, ok := rec["baseline"].(map[string]any)
	if !ok {
		t.Fatalf("the record has no baseline object: %v", rec["baseline"])
	}
	return b
}

func flagsOf(b map[string]any) []map[string]any {
	var out []map[string]any
	raw, _ := b["flags"].([]any)
	for _, f := range raw {
		if m, ok := f.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// writeBaseline commits a baseline for DATA=100 on the test box.
func (r *repo) writeBaseline(checksum string, metrics map[string]map[string]float64) string {
	r.t.Helper()
	ms := map[string]any{}
	for k, v := range metrics {
		ms[k] = v
	}
	doc := map[string]any{
		"schema": "backbar.perf-baseline/1", "release": "v0.0.1", "commit": strings.Repeat("a", 40),
		"dataset":  map[string]any{"name": "100", "size": 100, "seed": 1, "checksum": checksum},
		"hardware": box, "k6_version": r.pin, "go_version": "go1.27.4", "runs": 5,
		"created_at": "2026-12-08T00:00:00Z",
		"scenarios":  []any{map[string]any{"name": "alpha", "metrics": ms}},
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	p := filepath.Join(r.dir, "perf/baselines/100", box+".json")
	must(r.t, os.MkdirAll(filepath.Dir(p), 0o755))
	must(r.t, os.WriteFile(p, b, 0o644))
	return p
}

func m(median float64) map[string]float64 {
	return map[string]float64{"median": median, "min": median, "max": median, "cv": 0}
}

// The run's own figures, from the fakes: p95 home 30 and notes 50 ms,
// 1 ms of CPU and 2 queries per request. Against these medians:
//
//	p95_ms.home         25   +20.0%  exactly the threshold: not flagged
//	p95_ms.notes        41   +22.0%  flagged
//	memory_peak_mib     1e6          faster: not flagged
//	cpu_ms_per_request  0            a zero baseline: not flagged
//	queries_per_request 1    +100.0% flagged
//	p95_ms.gone         1            no longer measured: not flagged
func flagMedians() map[string]map[string]float64 {
	return map[string]map[string]float64{
		"p95_ms.home": m(25), "p95_ms.notes": m(41), "memory_peak_mib": m(1e6),
		"cpu_ms_per_request": m(0), "queries_per_request": m(1), "p95_ms.gone": m(1),
	}
}

// seeded runs make perf on DATA=100 once, so that the dataset's checksum
// is known, and returns it.
func seeded(t *testing.T, r *repo) string {
	t.Helper()
	res := r.run("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE="+box)
	r.expect(res, "pass")
	ds, _ := res.record["dataset"].(map[string]any)
	c := str(ds, "checksum")
	if c == "" {
		t.Fatalf("no dataset checksum: %v", ds)
	}
	if b := baselineOf(t, res.record); b["status"] != "no-baseline" {
		t.Errorf("with no baseline file: status %v, want no-baseline", b["status"])
	}
	return c
}

func TestBaselineStatuses(t *testing.T) {
	// The comparison runs on DATA=100, which make seed builds from the
	// starter's notes.
	starterNotes(t)
	t.Parallel()
	r := newRepo(t)

	// DATA unset: the empty database is never compared.
	res := r.run("SCENARIO=alpha", "PERF_HARDWARE="+box)
	r.expect(res, "pass")
	if b := baselineOf(t, res.record); b["status"] != "empty-dataset" || len(flagsOf(b)) != 0 {
		t.Errorf("DATA unset: baseline %v, want status empty-dataset and no flags", b)
	}

	checksum := seeded(t, r) // and no-baseline

	// A baseline of another dataset is not compared.
	r.writeBaseline("sha256:"+strings.Repeat("0", 64), flagMedians())
	res = r.run("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE="+box)
	r.expect(res, "pass")
	if b := baselineOf(t, res.record); b["status"] != "different-dataset" || len(flagsOf(b)) != 0 {
		t.Errorf("a different checksum: baseline %v, want status different-dataset and no flags", b)
	}

	// Another hardware class has no baseline.
	r.writeBaseline(checksum, flagMedians())
	res = r.run("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE=other-box")
	r.expect(res, "pass")
	if b := baselineOf(t, res.record); b["status"] != "no-baseline" {
		t.Errorf("another hardware class: status %v, want no-baseline", b["status"])
	}

	// A run that did not pass is not compared, and its outcome stands.
	failing := edit(func(m *metricSpec) bool {
		if m.Name == "http_req_duration{route:home}" {
			m.Thresholds["p(95)<200"] = false
		}
		return true
	})
	r.plan("alpha", summaryJSON(failing, nil), 99, "")
	res = r.run("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE="+box)
	r.expect(res, "fail")
	if b := baselineOf(t, res.record); b["status"] != "not-comparable" || len(flagsOf(b)) != 0 {
		t.Errorf("a failed run: baseline %v, want status not-comparable and no flags", b)
	}
}

func TestBaselineFlags(t *testing.T) {
	// The comparison runs on DATA=100, which make seed builds from the
	// starter's notes.
	starterNotes(t)
	t.Parallel()
	r := newRepo(t)
	checksum := seeded(t, r)
	r.writeBaseline(checksum, flagMedians())

	res := r.run("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE="+box)
	// Flags never change the outcome or the exit code.
	r.expect(res, "pass")
	b := baselineOf(t, res.record)
	if b["status"] != "compared" {
		t.Fatalf("status %v, want compared", b["status"])
	}
	if b["release"] != "v0.0.1" || !strings.HasSuffix(str(b, "file"), filepath.Join("perf/baselines/100", box+".json")) {
		t.Errorf("baseline release %v, file %v", b["release"], b["file"])
	}
	got := map[string]map[string]any{}
	for _, f := range flagsOf(b) {
		got[str(f, "metric")] = f
		if f["scenario"] != "alpha" {
			t.Errorf("flag %v names scenario %v", f, f["scenario"])
		}
	}
	if len(got) != 2 || got["p95_ms.notes"] == nil || got["queries_per_request"] == nil {
		t.Fatalf("flags %v, want exactly p95_ms.notes and queries_per_request", flagsOf(b))
	}
	for metric, want := range map[string][3]float64{
		"p95_ms.notes":        {41, 50, 22.0},
		"queries_per_request": {1, 2, 100.0},
	} {
		f := got[metric]
		if v, _ := num(f, "baseline"); v != want[0] {
			t.Errorf("%s baseline %v, want %v", metric, f["baseline"], want[0])
		}
		if v, _ := num(f, "now"); v != want[1] {
			t.Errorf("%s now %v, want %v", metric, f["now"], want[1])
		}
		if v, _ := num(f, "change_pct"); v != want[2] {
			t.Errorf("%s change_pct %v, want %v", metric, f["change_pct"], want[2])
		}
	}
	for _, line := range []string{
		"Slower than the baseline: alpha p95_ms.notes",
		"Slower than the baseline: alpha queries_per_request",
	} {
		if !strings.Contains(res.output, line) {
			t.Errorf("the output does not say %q:\n%s", line, tail(res.output))
		}
	}
	if !strings.Contains(res.output, "(+22.0%)") || !strings.Contains(res.output, "(+100.0%)") {
		t.Errorf("the output does not give the changes:\n%s", tail(res.output))
	}
	if strings.Contains(res.output, "Slower than the baseline: alpha p95_ms.home") {
		t.Errorf("exactly +20%% was flagged")
	}

	// make perf's exit code is unchanged by flags.
	mk := r.make("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE="+box)
	if mk.code != 0 {
		t.Errorf("make perf exit %d with flags on a pass", mk.code)
	}

	// PERF_FLAG_PCT: an integer from 1 to 500; anything else means 20.
	for _, c := range []struct {
		pct  string
		want []string
	}{
		{"19", []string{"p95_ms.home", "p95_ms.notes", "queries_per_request"}},
		{"1", []string{"p95_ms.home", "p95_ms.notes", "queries_per_request"}},
		{"22", []string{"queries_per_request"}},
		{"500", nil},
		{"0", []string{"p95_ms.notes", "queries_per_request"}},
		{"501", []string{"p95_ms.notes", "queries_per_request"}},
		{"-5", []string{"p95_ms.notes", "queries_per_request"}},
		{"20.5", []string{"p95_ms.notes", "queries_per_request"}},
		{"abc", []string{"p95_ms.notes", "queries_per_request"}},
		{"", []string{"p95_ms.notes", "queries_per_request"}},
	} {
		res := r.run("SCENARIO=alpha", "DATA=100", "PERF_HARDWARE="+box, "PERF_FLAG_PCT="+c.pct)
		if res.code != 0 || str(res.record, "outcome") != "pass" {
			t.Errorf("PERF_FLAG_PCT=%q: exit %d, outcome %v", c.pct, res.code, res.record["outcome"])
			continue
		}
		var names []string
		for _, f := range flagsOf(baselineOf(t, res.record)) {
			names = append(names, str(f, "metric"))
		}
		if strings.Join(sorted(names), ",") != strings.Join(c.want, ",") {
			t.Errorf("PERF_FLAG_PCT=%q flags %v, want %v", c.pct, names, c.want)
		}
	}
}

func sorted(xs []string) []string {
	out := append([]string(nil), xs...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// totalGiB is this computer's memory in whole GiB, rounded down.
func totalGiB(t *testing.T) int {
	t.Helper()
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
		if err != nil {
			t.Skip("sysctl hw.memsize is not available")
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		return int(n >> 30)
	case "linux":
		b, err := os.ReadFile("/proc/meminfo")
		if err != nil {
			t.Skip("no /proc/meminfo")
		}
		mm := regexp.MustCompile(`(?m)^MemTotal:\s+(\d+) kB`).FindSubmatch(b)
		n, _ := strconv.ParseInt(string(mm[1]), 10, 64)
		return int(n >> 20)
	}
	t.Skipf("no memory check for %s", runtime.GOOS)
	return 0
}

func TestHardwareClass(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	res := r.run("SCENARIO=alpha")
	r.expect(res, "pass")
	want := fmt.Sprintf("%s-%s-%dcpu-%dgib", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), totalGiB(t))
	if got := str(res.record, "hardware"); got != want {
		t.Errorf("hardware %q, want %q", got, want)
	}

	for in, want := range map[string]string{
		"lab-box-1":             "lab-box-1",
		"test_box/../x!! $Y;":   "testbox..x",
		strings.Repeat("a", 80): strings.Repeat("a", 60),
	} {
		res := r.run("SCENARIO=alpha", "PERF_HARDWARE="+in)
		if got := str(res.record, "hardware"); got != want {
			t.Errorf("PERF_HARDWARE=%q: hardware %q, want %q", in, got, want)
		}
		if strings.ContainsAny(str(res.record, "hardware"), "/ $;!_") {
			t.Errorf("hardware %q keeps a character outside [a-z0-9.-]", res.record["hardware"])
		}
	}
}

// /debug/process, like /debug/sqlite, is read either side of a scenario;
// a reading that fails makes the scenario inconclusive.
func TestProcessReadingMissingIsInconclusive(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing", "garbage"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			res := r.run("SCENARIO=alpha", "FAKE_PROCESS="+mode)
			r.expect(res, "inconclusive")
		})
	}
	r := newRepo(t)
	res := r.run("SCENARIO=alpha")
	r.expect(res, "pass")
	s := recScenarios(t, res.record)["alpha"]
	if v, _ := num(s, "cpu_ms_per_request"); v != 1 {
		t.Errorf("cpu_ms_per_request %v, want 1 (600 ms over 600 requests)", s["cpu_ms_per_request"])
	}
	if v, _ := num(s, "queries_per_request"); v != 2 {
		t.Errorf("queries_per_request %v, want 2 (1200 statements over 600 requests)", s["queries_per_request"])
	}
	if strings.Contains(res.raw, "canary-process") {
		t.Errorf("the record holds text from /debug/process")
	}
}

func TestDebugProcessOnlyInThePerfBuild(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	plain := buildServer(t, "")
	b, err := os.ReadFile(plain)
	must(t, err)
	if strings.Contains(string(b), "/debug/process") {
		t.Errorf("the ordinary build contains the string /debug/process")
	}
	app, pp := startServer(t, plain)
	if resp, err := httpGet("http://127.0.0.1:" + pp + "/debug/process"); err == nil {
		resp.Body.Close()
		t.Errorf("the ordinary build answers on PPROF_PORT (%d)", resp.StatusCode)
	}
	if resp, err := httpGet("http://127.0.0.1:" + app + "/debug/process"); err == nil {
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Errorf("the ordinary build answers /debug/process on the app's port")
		}
	}

	_, pp = startServer(t, buildServer(t, "perf"))
	resp, err := httpGet("http://127.0.0.1:" + pp + "/debug/process")
	if err != nil {
		t.Fatalf("the perf build does not answer /debug/process: %v", err)
	}
	defer resp.Body.Close()
	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil || resp.StatusCode != 200 {
		t.Fatalf("/debug/process: %d %v", resp.StatusCode, err)
	}
	if v, ok := doc["cpu_ms"].(float64); !ok || v < 0 || len(doc) != 1 {
		t.Errorf("/debug/process answers %v, want exactly {cpu_ms: <number>}", doc)
	}
}

func httpGet(url string) (*http.Response, error) { return http.Get(url) }
