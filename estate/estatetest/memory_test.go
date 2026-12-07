package estatetest

// Script tests for how the estate measures memory, with the fake docker:
// each phase's figure is the box's working set (memory.current less
// inactive_file) sampled during that phase, not the lifetime memory.peak,
// which file cache and start-up leave at the limit; the box's own OOM
// kills, and those of Caddy and the gateway, fail a phase; and a gateway
// that does not start makes the run inconclusive. Gated by PERF_HARNESS.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fullRun sets up a repository copy and a fake docker that carry the script
// through every phase quickly: a passing k6 summary, a prebuilt (dummy)
// Linux k6, a one-second settle and two-second phases.
func fullRun(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, true)
	ms := map[string]any{
		"http_req_duration":  map[string]any{"med": 5.0, "p(95)": 20.0, "p(99)": 40.0, "max": 60.0},
		"http_req_failed":    map[string]any{"passes": 0, "fails": 600, "value": 0.0},
		"http_reqs":          map[string]any{"count": 600, "rate": 10.0},
		"dropped_iterations": map[string]any{"count": 0, "rate": 0},
	}
	for _, a := range []string{"app-1", "app-2", "app-3", "app-4", "app-5", "app-6"} {
		ms["http_req_duration{app:"+a+"}"] = map[string]any{"med": 5.0, "p(95)": 20.0, "p(99)": 40.0, "max": 60.0}
		ms["http_req_failed{app:"+a+"}"] = map[string]any{"passes": 0, "fails": 100, "value": 0.0}
		ms["http_reqs{app:"+a+"}"] = map[string]any{"count": 100, "rate": 1.6}
	}
	b, _ := json.Marshal(map[string]any{"root_group": map[string]any{"name": "", "path": "", "id": "x", "groups": map[string]any{}, "checks": map[string]any{}}, "metrics": ms})
	must(t, os.WriteFile(filepath.Join(e.fake, "summary.json"), b, 0o644))
	must(t, os.MkdirAll(filepath.Join(e.dir, "bin"), 0o755))
	for _, arch := range []string{"amd64", "arm64"} {
		must(t, os.WriteFile(filepath.Join(e.dir, "bin", "k6-linux-"+arch), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	}
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) full(extra ...string) result {
	e.t.Helper()
	return e.script(append([]string{"ESTATE_IDLE_SECONDS=1", "ESTATE_PHASE_SECONDS=2", "FAKE_K6_SECONDS=2", "APPS=6"}, extra...)...)
}

func phaseOf(t *testing.T, r result, name string) map[string]any {
	t.Helper()
	ps, _ := r.record["phases"].(map[string]any)
	p, _ := ps[name].(map[string]any)
	if p == nil {
		t.Fatalf("no %s phase in the record (outcome %v, reason %v)\n%s", name, r.record["outcome"], r.record["reason"], tail(r.output))
	}
	return p
}

// The lifetime peak sits at the limit (file cache and start-up), while the
// working set during each phase is 200 MiB: the phases pass on the working
// set, and the lifetime peak is kept for information only.
func TestWorkingSetNotLifetimePeak(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	e := fullRun(t)
	r := e.full() // current 300 MiB, inactive_file 100 MiB, peak 512 MiB
	if r.record == nil {
		t.Fatalf("no record\n%s", tail(r.output))
	}
	for _, name := range []string{"mixed", "noisy"} {
		p := phaseOf(t, r, name)
		if v, _ := p["box_working_set_peak_mib"].(float64); v != 200 {
			t.Errorf("%s box_working_set_peak_mib %v, want 200 (memory.current less inactive_file)", name, p["box_working_set_peak_mib"])
		}
		if v, _ := p["box_memory_peak_mib"].(float64); v != 512 {
			t.Errorf("%s box_memory_peak_mib %v, want the lifetime 512, kept for information", name, p["box_memory_peak_mib"])
		}
		if p["outcome"] != "pass" {
			t.Errorf("%s phase %v: a lifetime peak at the limit must not fail it when the working set is well under (reason %v)", name, p["outcome"], p["reason"])
		}
		if v, ok := p["box_oom_kills"].(float64); !ok || v != 0 {
			t.Errorf("%s box_oom_kills %v, want 0", name, p["box_oom_kills"])
		}
	}
	if v, _ := phaseOf(t, r, "idle")["box_working_set_mib"].(float64); v != 200 {
		t.Errorf("idle box_working_set_mib %v, want 200", phaseOf(t, r, "idle")["box_working_set_mib"])
	}
	if r.code != 0 || r.record["outcome"] != "pass" {
		t.Errorf("outcome %v exit %d, want pass 0 (reason %v)\n%s", r.record["outcome"], r.code, r.record["reason"], tail(r.output))
	}

	// The working set at the limit fails, whatever the lifetime peak says.
	e2 := fullRun(t)
	r = e2.full("FAKE_CURRENT=641728512", "FAKE_INACTIVE=104857600", "FAKE_PEAK=300000000") // 612 - 100 = 512 MiB
	if p := phaseOf(t, r, "mixed"); p["outcome"] != "fail" {
		t.Errorf("a working set at the 512 MiB limit: mixed %v, want fail", p["outcome"])
	}
	if r.code != 1 {
		t.Errorf("exit %d, want 1", r.code)
	}
}

func TestBoxOOMKillFails(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	e := fullRun(t)
	r := e.full("FAKE_BOX_OOM=1")
	p := phaseOf(t, r, "mixed")
	if v, _ := p["box_oom_kills"].(float64); v < 1 {
		t.Errorf("box_oom_kills %v while the box's memory.events oom_kill rose", p["box_oom_kills"])
	}
	if p["outcome"] != "fail" || r.code == 0 {
		t.Errorf("mixed %v, exit %d: an OOM kill inside the box must fail the phase", p["outcome"], r.code)
	}
}

func TestCaddyAndGatewayOOMCount(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	for _, c := range []string{"caddy", "interlock"} {
		t.Run(c, func(t *testing.T) {
			t.Parallel()
			e := fullRun(t)
			r := e.full("FAKE_OOM_CONTAINER=" + c)
			p := phaseOf(t, r, "mixed")
			if v, _ := p["oom_kills"].(float64); v < 1 || p["outcome"] != "fail" {
				t.Errorf("%s OOM-killed: oom_kills %v, outcome %v, want at least 1 and fail", c, p["oom_kills"], p["outcome"])
			}
		})
	}
}

func TestGatewayNotStartedIsInconclusive(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	t.Parallel()
	e := fullRun(t)
	r := e.full("FAKE_INTERLOCK=fail")
	expectOutcome(t, r, "inconclusive", 3)
	reason, _ := r.record["reason"].(string)
	if !strings.Contains(strings.ToLower(reason), "gateway") {
		t.Errorf("reason %q does not say the gateway did not start", reason)
	}
}
