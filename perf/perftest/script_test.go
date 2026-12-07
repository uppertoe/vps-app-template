package perftest

// Contract tests for scripts/perf.sh and make perf, run against fakes (see
// harness_test.go). Each states one way a run could claim more than it
// knows, and checks the run says so honestly instead.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func num(m map[string]any, k string) (float64, bool) { f, ok := m[k].(float64); return f, ok }

// firstOf reads the first of keys present on m, or on m["machine"].
func firstOf(m map[string]any, keys ...string) (any, bool) {
	if mach, ok := m["machine"].(map[string]any); ok {
		if v, ok := firstOf(mach, keys...); ok {
			return v, true
		}
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

func recScenarios(t *testing.T, rec map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	raw, _ := rec["scenarios"].([]any)
	for _, x := range raw {
		if m, ok := x.(map[string]any); ok {
			out[str(m, "name")] = m
		}
	}
	return out
}

// checkRecord checks every field of the record that a passing run must
// fill.
func checkRecord(t *testing.T, r *repo, res runResult, names ...string) {
	t.Helper()
	rec := res.record
	start, err1 := time.Parse(time.RFC3339Nano, str(rec, "started_at"))
	finish, err2 := time.Parse(time.RFC3339Nano, str(rec, "finished_at"))
	if err1 != nil || err2 != nil || !strings.HasSuffix(str(rec, "started_at"), "Z") || !strings.HasSuffix(str(rec, "finished_at"), "Z") {
		t.Errorf("started_at %q and finished_at %q must be RFC 3339 times in UTC", rec["started_at"], rec["finished_at"])
	} else if finish.Before(start) || time.Since(start) > time.Hour {
		t.Errorf("started_at %v and finished_at %v are not this run", start, finish)
	}
	if head := git(t, r.dir, "rev-parse", "HEAD"); str(rec, "commit") != head {
		t.Errorf("commit %q, want %s", rec["commit"], head)
	}
	if _, ok := rec["dirty"].(bool); !ok {
		t.Errorf("dirty %v, want a boolean", rec["dirty"])
	}
	if !strings.Contains(str(rec, "k6_version"), r.pin) {
		t.Errorf("k6_version %q, want the pinned %s", rec["k6_version"], r.pin)
	}
	if !strings.HasPrefix(str(rec, "go_version"), "go1.") {
		t.Errorf("go_version %q", rec["go_version"])
	}
	if v, ok := firstOf(rec, "os", "goos"); !ok || v != runtime.GOOS {
		t.Errorf("os %v, want %s", v, runtime.GOOS)
	}
	if v, ok := firstOf(rec, "arch", "goarch"); !ok || v != runtime.GOARCH {
		t.Errorf("arch %v, want %s", v, runtime.GOARCH)
	}
	if v, ok := firstOf(rec, "cpus", "cpu_count", "num_cpu"); !ok || v == nil || v.(float64) < 1 {
		t.Errorf("CPU count %v", v)
	}
	if ds, _ := rec["dataset"].(map[string]any); str(ds, "name") != "empty" {
		t.Errorf("dataset %v, want {name: empty}", rec["dataset"])
	}
	if n, ok := num(rec, "memory_at_rest_mib"); !ok || n <= 0 {
		t.Errorf("memory_at_rest_mib %v", rec["memory_at_rest_mib"])
	}
	scen := recScenarios(t, rec)
	if len(scen) != len(names) {
		t.Errorf("scenarios %v, want %v", keys(scen), names)
	}
	for _, name := range names {
		s, ok := scen[name]
		if !ok {
			t.Errorf("no scenario %q in the record", name)
			continue
		}
		if n, _ := num(s, "requests"); n != 600 {
			t.Errorf("%s: requests %v, want 600", name, s["requests"])
		}
		if _, ok := num(s, "dropped_iterations"); !ok {
			t.Errorf("%s: dropped_iterations missing", name)
		}
		if n, ok := num(s, "memory_peak_mib"); !ok || n <= 0 {
			t.Errorf("%s: memory_peak_mib %v", name, s["memory_peak_mib"])
		}
		for _, k := range []string{"goroutines_before", "goroutines_after"} {
			if n, ok := num(s, k); !ok || n < 1 {
				t.Errorf("%s: %s %v", name, k, s[k])
			}
		}
		rows, _ := s["thresholds"].([]any)
		if len(rows) != 6 {
			t.Errorf("%s: %d threshold rows, want the 6 declared: %v", name, len(rows), rows)
		}
		for route, p95 := range map[string]float64{"home": 30, "notes": 50} {
			rs := routeStats(s, route)
			if rs == nil {
				t.Errorf("%s: no p50/p95/p99 for route %s", name, route)
				continue
			}
			if got, _ := pct(rs, "p95"); got != p95 {
				t.Errorf("%s: route %s p95 %v, want %v", name, route, rs["p95"], p95)
			}
			for _, k := range []string{"p50", "p99"} {
				if _, ok := pct(rs, k); !ok {
					t.Errorf("%s: route %s has no %s", name, route, k)
				}
			}
		}
	}
}

func routeStats(v any, route string) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		if str(x, "route") == route || str(x, "name") == route {
			if hasP95(x) {
				return x
			}
		}
		for k, child := range x {
			if m, ok := child.(map[string]any); ok && k == route && hasP95(m) {
				return m
			}
			if r := routeStats(child, route); r != nil {
				return r
			}
		}
	case []any:
		for _, child := range x {
			if r := routeStats(child, route); r != nil {
				return r
			}
		}
	}
	return nil
}

func hasP95(m map[string]any) bool {
	_, a := m["p95"]
	_, b := m["p95_ms"]
	return a || b
}

// pct reads a percentile recorded as p95 or p95_ms.
func pct(m map[string]any, k string) (float64, bool) {
	if v, ok := num(m, k); ok {
		return v, true
	}
	return num(m, k+"_ms")
}

func keys(m map[string]map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestPassWritesTheFullRecord(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withPathK6()
	res := r.run()
	r.expect(res, "pass")
	checkRecord(t, r, res, "alpha", "beta")
	r.noForeignK6()
	if !strings.Contains(r.goLog(), "K6-BUILD") {
		t.Errorf("bin/k6 was not built from tools/perf")
	}
	if b, err := os.ReadFile(filepath.Join(r.dir, "bin/k6")); err != nil || !strings.Contains(string(b), "ROLE='built'") {
		t.Errorf("bin/k6 is not the copy built from the pin")
	}
}

func TestStaleBinK6IsRebuiltAndPathK6NeverUsed(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withPathK6()
	r.writeK6(filepath.Join(r.dir, "bin/k6"), "v0.0.1", "stale")
	res := r.run()
	switch res.code {
	case 0:
		r.expect(res, "pass")
		if b, _ := os.ReadFile(filepath.Join(r.dir, "bin/k6")); !strings.Contains(string(b), "VERSION='"+r.pin+"'") {
			t.Errorf("the run passed but bin/k6 is not the pinned version")
		}
	case 2:
		r.expect(res, "skipped")
	default:
		t.Errorf("exit %d: a stale bin/k6 must be rebuilt (pass) or the run skipped (2)\n%s", res.code, tail(res.output))
	}
	r.noForeignK6()
}

func TestStaleBinK6WithoutNetworkSkips(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withPathK6()
	r.writeK6(filepath.Join(r.dir, "bin/k6"), "v0.0.1", "stale")
	res := r.run("FAKE_GO_K6=fail")
	r.expect(res, "skipped")
	r.noForeignK6()
}

func TestMatchingBinK6IsReused(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.writeK6(filepath.Join(r.dir, "bin/k6"), r.pin, "built")
	res := r.run()
	r.expect(res, "pass")
	if strings.Contains(r.goLog(), "K6-BUILD") {
		t.Errorf("bin/k6 already matched the pin but was rebuilt")
	}
}

func TestK6BuildFailsOffline(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withPathK6()
	res := r.run("FAKE_GO_K6=fail")
	r.expect(res, "skipped")
	r.noForeignK6()
	if s := recScenarios(t, res.record); len(s) != 0 {
		for _, sc := range s {
			if str(sc, "outcome") == "pass" {
				t.Errorf("a skipped run records a passing scenario: %v", sc)
			}
		}
	}
}

func TestNoGoSkips(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.withPathK6()
	must(t, os.Remove(filepath.Join(r.bin, "go")))
	res := r.run()
	r.expect(res, "skipped")
	r.noForeignK6()
}

func TestScenarioThatMatchesNothingSkips(t *testing.T) {
	t.Parallel()
	for _, sc := range []string{"nosuch", "zz*", "alpha.js.bak", "../../README"} {
		t.Run(sc, func(t *testing.T) {
			r := newRepo(t)
			res := r.run("SCENARIO=" + sc)
			r.expect(res, "skipped")
			if strings.Contains(r.k6Log(), " run ") {
				t.Errorf("k6 ran although SCENARIO=%s names no file:\n%s", sc, r.k6Log())
			}
		})
	}
}

func TestNoScenarioFilesSkips(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	for _, n := range []string{"alpha", "beta"} {
		must(t, os.Remove(filepath.Join(r.dir, "perf/k6", n+".js")))
	}
	r.expect(r.run(), "skipped")
}

func TestScenarioSelectsOne(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	res := r.run("SCENARIO=alpha")
	r.expect(res, "pass")
	if s := recScenarios(t, res.record); len(s) != 1 || s["alpha"] == nil {
		t.Errorf("SCENARIO=alpha recorded %v", keys(s))
	}
}

func TestOutcomes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		metrics []metricSpec
		summary []byte // overrides metrics when set
		noSum   bool
		exit    int
		action  string
		want    []string
	}{
		{name: "k6 crashes after some requests", noSum: true, action: "crash", want: []string{"inconclusive"}},
		{name: "k6 cannot run the script (107) with a summary that looks good", metrics: goodMetrics(), exit: 107, want: []string{"inconclusive"}},
		{name: "k6 exits 0 with no summary", noSum: true, want: []string{"inconclusive"}},
		{name: "empty summary", summary: []byte(`{}`), want: []string{"inconclusive"}},
		{name: "summary that is not JSON", summary: []byte("✓ http_req_duration"), want: []string{"inconclusive"}},
		{name: "a threshold in the script that the summary lacks", metrics: edit(func(m *metricSpec) bool {
			return m.Name != "http_req_duration{route:notes}"
		}), want: []string{"inconclusive"}},
		{name: "a p99 threshold in the script that the summary lacks", metrics: edit(func(m *metricSpec) bool {
			if m.Name == "http_req_duration{route:home}" {
				delete(m.Thresholds, "p(99)<500")
			}
			return true
		}), want: []string{"inconclusive"}},
		{name: "zero requests", metrics: edit(func(m *metricSpec) bool {
			if m.Name == "http_reqs" || m.Name == "iterations" {
				m.Values = map[string]any{"count": 0.0, "rate": 0.0}
			}
			return true
		}), want: []string{"inconclusive"}},
		{name: "a threshold failed", exit: 99, metrics: edit(func(m *metricSpec) bool {
			if m.Name == "http_req_duration{route:notes}" {
				m.Thresholds["p(95)<200"] = false
			}
			return true
		}), want: []string{"fail"}},
		{name: "the app could not keep up", exit: 99, metrics: edit(func(m *metricSpec) bool {
			if m.Name == "dropped_iterations" {
				m.Values = map[string]any{"count": 40.0, "rate": 1.3}
				m.Thresholds["count<1"] = false
			}
			return true
		}), want: []string{"fail"}},
		{name: "the app dies mid-run though k6 reports a pass", metrics: goodMetrics(), action: "kill-app", want: []string{"inconclusive"}},
		{name: "the app dies mid-run and the thresholds fail", exit: 99, action: "kill-app", metrics: edit(func(m *metricSpec) bool {
			if m.Name == "http_req_failed" {
				m.Values = map[string]any{"passes": 300.0, "fails": 300.0, "value": 0.5}
				m.Thresholds["rate<0.01"] = false
			}
			return true
		}), want: []string{"fail", "inconclusive"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			summary := c.summary
			if summary == nil && !c.noSum {
				summary = summaryJSON(c.metrics, nil)
			}
			r.plan("alpha", summary, c.exit, c.action)
			res := r.run("SCENARIO=alpha")
			got := str(res.record, "outcome")
			if len(c.want) == 1 {
				r.expect(res, c.want[0])
			} else if !contains(c.want, got) {
				t.Errorf("outcome %q, want one of %v\n%s", got, c.want, tail(res.output))
			} else {
				r.expect(res, got)
			}
			if s := recScenarios(t, res.record)["alpha"]; s == nil {
				t.Errorf("the record has no entry for the scenario that ran")
			} else if str(s, "outcome") == "pass" {
				t.Errorf("the scenario is recorded as pass")
			}
		})
	}
}

func TestOneBadScenarioSpoilsTheRun(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.plan("beta", nil, 0, "")
	res := r.run()
	r.expect(res, "inconclusive")
	s := recScenarios(t, res.record)
	if str(s["alpha"], "outcome") != "pass" || str(s["beta"], "outcome") != "inconclusive" {
		t.Errorf("per-scenario outcomes alpha=%v beta=%v, want pass and inconclusive", s["alpha"]["outcome"], s["beta"]["outcome"])
	}
}

func TestAppDoesNotStart(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	res := r.run("FAKE_SERVER=nostart")
	r.expect(res, "inconclusive")
	if strings.Contains(r.k6Log(), " run ") {
		t.Errorf("k6 ran against an app that never started")
	}
}

// A record left by an earlier run must never stand for this one.
func TestOldPassIsReplaced(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	old := `{"schema":"backbar.perf/1","outcome":"pass","reason":"an earlier run"}`
	must(t, os.MkdirAll(filepath.Join(r.dir, "perf/out"), 0o755))
	must(t, os.WriteFile(filepath.Join(r.dir, "perf/out/result.json"), []byte(old), 0o644))
	r.expect(r.run("SCENARIO=nosuch"), "skipped")
}

func TestSignalWritesInconclusive(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		sig   syscall.Signal
		group bool
	}{
		{"SIGTERM to the script", syscall.SIGTERM, false},
		{"SIGINT to the script", syscall.SIGINT, false},
		{"SIGINT to the process group, as Ctrl-C", syscall.SIGINT, true},
		{"SIGTERM to the process group", syscall.SIGTERM, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.plan("alpha", summaryJSON(goodMetrics(), nil), 0, "hang")
			cmd, out := r.start("SCENARIO=alpha")
			r.waitFor("k6-hanging", 90*time.Second, out)
			if c.group {
				must(t, syscall.Kill(-cmd.Process.Pid, c.sig))
			} else {
				must(t, cmd.Process.Signal(c.sig))
			}
			code := r.wait(cmd, 30*time.Second, out)
			rec, raw := r.readRecord()
			if rec == nil {
				t.Fatalf("no result.json after %s (%q)\n%s", c.name, raw, tail(out.String()))
			}
			if got := str(rec, "outcome"); got != "inconclusive" {
				t.Errorf("outcome %q after %s, want inconclusive", got, c.name)
			}
			if code != 3 {
				t.Errorf("exit %d after %s, want 3", code, c.name)
			}
			time.Sleep(300 * time.Millisecond)
			if pid := r.serverPid(); alive(pid) {
				t.Errorf("the app (pid %d) outlived the interrupted script", pid)
				syscall.Kill(pid, syscall.SIGKILL)
			}
		})
	}
}

// SIGKILL gives the script no chance to write, so the contract cannot ask
// for a record. It can ask that an earlier pass does not survive: delete it
// at the start, or write a provisional inconclusive record then.
func TestSIGKILLLeavesNoPass(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	old := `{"schema":"backbar.perf/1","outcome":"pass","reason":"an earlier run"}`
	must(t, os.MkdirAll(filepath.Join(r.dir, "perf/out"), 0o755))
	must(t, os.WriteFile(filepath.Join(r.dir, "perf/out/result.json"), []byte(old), 0o644))
	r.plan("alpha", summaryJSON(goodMetrics(), nil), 0, "hang")
	cmd, out := r.start("SCENARIO=alpha")
	r.waitFor("k6-hanging", 90*time.Second, out)
	must(t, cmd.Process.Signal(syscall.SIGKILL))
	r.wait(cmd, 10*time.Second, out)
	if pid := r.serverPid(); alive(pid) {
		// The app cannot be cleaned up after SIGKILL; that is not a fault.
		syscall.Kill(pid, syscall.SIGKILL)
		for i := 0; i < 50 && alive(pid); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // and any fake k6 still asleep
	if rec, _ := r.readRecord(); rec != nil && str(rec, "outcome") == "pass" {
		t.Errorf("an earlier run's pass survived a run killed part-way: %v", rec)
	}
}

func (r *repo) start(extra ...string) (*exec.Cmd, *strings.Builder) {
	r.t.Helper()
	cmd := exec.Command(filepath.Join(r.dir, "scripts/perf.sh"))
	cmd.Dir = r.dir
	cmd.Env = r.environ(extra...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The script's exit is what counts: a child left holding the output
	// pipe must not keep Wait from returning.
	cmd.WaitDelay = 2 * time.Second
	out := &strings.Builder{}
	cmd.Stdout, cmd.Stderr = out, out
	must(r.t, cmd.Start())
	r.t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	return cmd, out
}

func (r *repo) waitFor(file string, d time.Duration, out *strings.Builder) {
	r.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(r.fake, file)); err == nil {
			time.Sleep(300 * time.Millisecond)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.t.Fatalf("k6 never started a scenario\n%s", tail(out.String()))
}

func (r *repo) wait(cmd *exec.Cmd, d time.Duration, out *strings.Builder) int {
	r.t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if errors.Is(err, exec.ErrWaitDelay) {
			r.t.Errorf("the script exited but left a child process holding its output (k6 or the app not stopped)")
		}
		return cmd.ProcessState.ExitCode()
	case <-time.After(d):
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		r.t.Fatalf("the script did not end within %v of the signal\n%s", d, tail(out.String()))
		return -1
	}
}

// GNU make exits 2 whenever a recipe fails, whatever the recipe's exit
// code, so make perf cannot hand 1, 2 or 3 on as its own exit code. What
// can be checked: a pass is 0, anything else is not, and make's
// "*** [perf] Error N" line carries the script's exact code.
func TestExitCodeSurvivesMake(t *testing.T) {
	t.Parallel()
	failing := edit(func(m *metricSpec) bool {
		if m.Name == "http_req_duration{route:home}" {
			m.Thresholds["p(95)<200"] = false
		}
		return true
	})
	for _, c := range []struct {
		outcome  string
		scenario string
		summary  []byte
		exit     int
	}{
		{"pass", "alpha", summaryJSON(goodMetrics(), nil), 0},
		{"fail", "alpha", summaryJSON(failing, nil), 99},
		{"skipped", "nosuch", nil, 0},
		{"inconclusive", "alpha", nil, 0},
	} {
		t.Run(c.outcome, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.plan("alpha", c.summary, c.exit, "")
			res := r.make("SCENARIO=" + c.scenario)
			if got := str(res.record, "outcome"); got != c.outcome {
				t.Errorf("result.json outcome %q, want %s", got, c.outcome)
			}
			want := map[string]int{"pass": 0, "fail": 1, "skipped": 2, "inconclusive": 3}[c.outcome]
			if want == 0 {
				if res.code != 0 {
					t.Errorf("make perf exit %d on a pass\n%s", res.code, tail(res.output))
				}
				return
			}
			if res.code == 0 {
				t.Errorf("make perf exit 0 on %s", c.outcome)
			}
			if !strings.Contains(res.output, fmt.Sprintf("Error %d", want)) {
				t.Errorf("make perf did not report the script's exit %d:\n%s", want, tail(res.output))
			}
		})
	}
}

func TestRecordHoldsNoIdentityOrSecret(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	canaries := []string{"canary-person@example.invalid", "canary-token-7f3a", "canary-session-91bd", "canary-remote-user"}
	res := r.run(
		"GITHUB_TOKEN=canary-token-7f3a",
		"SESSION_SECRET=canary-session-91bd",
		"REMOTE_USER=canary-remote-user",
		"PERF_REMOTE_EMAIL=canary-person@example.invalid",
	)
	r.expect(res, "pass")
	for _, c := range canaries {
		if strings.Contains(res.raw, c) {
			t.Errorf("result.json contains %q", c)
		}
	}
	if strings.Contains(strings.ToLower(res.raw), "remote-") {
		t.Errorf("result.json names a Remote-* header:\n%s", res.raw)
	}
}

// A real build of the pinned k6 and a real run of the app. It needs the
// network the first time and takes minutes, so it runs only on request.
func TestRealK6(t *testing.T) {
	if os.Getenv("PERF_REAL_K6") != "1" {
		t.Skip("needs the network and a real k6 build: set PERF_REAL_K6=1 to run it")
	}
	pin := pinnedK6(t)
	dir := t.TempDir()
	copyRepo(t, repoRoot, dir)
	git(t, dir, "init", "-q")
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "real")
	cmd := exec.Command("make", "perf")
	cmd.Dir = dir
	out, _ := cmd.CombinedOutput()
	b, err := os.ReadFile(filepath.Join(dir, "perf/out/result.json"))
	if err != nil {
		t.Fatalf("no result.json:\n%s", tail(string(out)))
	}
	r := &repo{t: t, dir: dir, pin: pin}
	rec, raw := r.readRecord()
	if o := str(rec, "outcome"); o != "pass" && o != "fail" {
		t.Errorf("a real run on this computer ended %q, want pass or fail:\n%s\n%s", o, raw, tail(string(out)))
	}
	if strings.Contains(strings.ToLower(string(b)), "remote-") || strings.Contains(string(b), "@example.org") {
		t.Errorf("result.json holds identity:\n%s", b)
	}
	checkRecord(t, r, runResult{record: rec, raw: raw}, recordNames(rec)...)
}

func recordNames(rec map[string]any) []string {
	var out []string
	raw, _ := rec["scenarios"].([]any)
	for _, x := range raw {
		if m, ok := x.(map[string]any); ok {
			out = append(out, str(m, "name"))
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// A result tool that panics (Go exits 2, the code for skipped) or exits
// without writing a matching record must give inconclusive, never skipped
// or pass, and the script must write a record itself.
func TestBrokenResultToolIsInconclusive(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"panics":           `panic("deliberate")`,
		"exits 0 silently": `os.Exit(0)`,
		"exits 2 silently": `os.Exit(2)`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			path := filepath.Join(r.dir, "perf/result/main.go")
			src, err := os.ReadFile(path)
			must(t, err)
			broken := strings.Replace(string(src), "func main() {\n", "func main() {\n\t"+body+"\n", 1)
			if broken == string(src) {
				t.Fatal("could not find main in perf/result/main.go")
			}
			must(t, os.WriteFile(path, []byte(broken), 0o644))
			r.expect(r.run("SCENARIO=alpha"), "inconclusive")
		})
	}
}
