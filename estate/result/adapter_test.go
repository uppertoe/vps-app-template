package main

// The adapter between the contract tests in decide_test.go and estate/result.
// It is the only test file that knows the facts layout and the record's key
// names, so that when either differs from the package, this file changes
// and the contract tests do not.
//
// The facts directory, as scripts/estate.sh would write it:
//
//	run.facts                  KEY=VALUE: started_at, finished_at, commit,
//	                           dirty, mem_gib, docker_version, k6_version,
//	                           image_caddy, image_interlock, image_app, box,
//	                           box_memory_mib, box_cpus, dataset,
//	                           dataset_size, dataset_seed, dataset_checksum,
//	                           apps, auth_chain, auth_chain_reason, phases
//	                           (space-separated, in order), fit (the N tried,
//	                           in order, for estate-fit), and optionally
//	                           skip=<reason>, inconclusive=<reason> or
//	                           interrupted=<reason>
//	phase.<p>.facts            k6_exit, box_memory_current_mib and
//	                           box_working_set_mib (idle),
//	                           box_memory_peak_mib (the box's lifetime peak,
//	                           for information), box_working_set_peak_mib
//	                           and box_working_set_samples (the phase's own
//	                           samples of memory.current - inactive_file),
//	                           box_oom_kill (the phase's rise in the box's
//	                           memory.events oom_kill) (mixed, noisy),
//	                           container_memory_mib.<name>, oom_kill.<name>,
//	                           box_oom_killed=true, inconclusive=<reason>
//	phase.<p>.summary.json     k6's --summary-export (mixed, noisy)
//
// For estate-fit the mixed phase for N apps is phase "mixed.<N>".
//
// Build(dir) decides the record, Write(path, rec) writes it, and
// ExitCode(outcome) maps an outcome to 0-3, as in perf/result.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func decide(t *testing.T, in runFacts) map[string]any {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := []string{
		"started_at=2026-12-08T01:00:00Z",
		"finished_at=2026-12-08T01:05:00Z",
		"commit=0123456789abcdef0123456789abcdef01234567",
		"dirty=false",
		"mem_gib=16",
		"docker_version=29.1.0",
		"k6_version=v1.8.3",
		"image_caddy=caddy@sha256:" + strings.Repeat("c", 64),
		"image_interlock=interlock@sha256:" + strings.Repeat("d", 64),
		"image_app=sha256:" + strings.Repeat("e", 64),
		"box=" + in.Box,
		fmt.Sprintf("box_memory_mib=%d", in.BoxMiB),
		"box_cpus=1",
		"dataset=10k", "dataset_size=10000", "dataset_seed=1",
		"dataset_checksum=sha256:" + strings.Repeat("ab", 32),
		fmt.Sprintf("apps=%d", in.Apps),
		"auth_chain=not-measured",
		"auth_chain_reason=the demo gateway build that serves personas is not complete",
	}
	var names []string
	for _, p := range in.Phases {
		names = append(names, p.Name)
	}
	run = append(run, "phases="+strings.Join(names, " "))
	if in.Fit != nil {
		var ns []string
		for _, n := range in.Fit {
			ns = append(ns, fmt.Sprint(n))
		}
		run = append(run, "fit="+strings.Join(ns, " "))
	}
	if in.Skip != "" {
		run = append(run, "skip="+in.Skip)
	}
	if in.Inconclusive != "" {
		run = append(run, "inconclusive="+in.Inconclusive)
	}
	if in.Interrupted {
		run = append(run, "interrupted=the run was interrupted")
	}
	if in.InterlockNotStarted {
		run = append(run, "interlock_not_started=true")
	}
	run = append(run, in.Extra...)
	write("run.facts", strings.Join(run, "\n")+"\n")

	for _, p := range in.Phases {
		var f []string
		if p.Name != "idle" {
			f = append(f, fmt.Sprintf("k6_exit=%d", p.K6Exit))
		}
		if p.BoxCurrentMiB >= 0 && p.Name == "idle" {
			f = append(f, fmt.Sprintf("box_memory_current_mib=%g", p.BoxCurrentMiB))
		}
		if p.BoxPeakMiB >= 0 && p.Name != "idle" {
			f = append(f, fmt.Sprintf("box_memory_peak_mib=%g", p.BoxPeakMiB))
		}
		if p.Name == "idle" && p.WSMiB >= 0 {
			f = append(f, fmt.Sprintf("box_working_set_mib=%g", p.WSMiB))
		}
		if p.Name != "idle" {
			if p.WSPeakMiB >= 0 {
				f = append(f, fmt.Sprintf("box_working_set_peak_mib=%g", p.WSPeakMiB))
			}
			if p.WSSamples >= 0 {
				f = append(f, fmt.Sprintf("box_working_set_samples=%d", p.WSSamples))
			}
			f = append(f, fmt.Sprintf("box_oom_kill=%d", p.BoxOOMKill))
		}
		var cs []string
		for c := range p.ContainerMiB {
			cs = append(cs, c)
		}
		sort.Strings(cs)
		for _, c := range cs {
			f = append(f, fmt.Sprintf("container_memory_mib.%s=%g", c, p.ContainerMiB[c]))
		}
		for c, n := range p.OOMKills {
			f = append(f, fmt.Sprintf("oom_kill.%s=%d", c, n))
		}
		if p.BoxOOM {
			f = append(f, "box_oom_killed=true")
		}
		if p.Inconclusive != "" {
			f = append(f, "inconclusive="+p.Inconclusive)
		}
		write("phase."+p.Name+".facts", strings.Join(f, "\n")+"\n")
		if p.Summary != nil {
			write("phase."+p.Name+".summary.json", string(p.Summary))
		}
	}

	rec := Build(dir)
	path := filepath.Join(t.TempDir(), "result.json")
	if err := Write(path, rec); err != nil {
		t.Fatalf("Write: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("result.json is not JSON: %v\n%s", err, b)
	}
	m["__raw"] = string(b)
	return m
}

func exitCode(outcome string) int { return ExitCode(outcome) }

// The record's key names, in one place.
var key = map[string]string{
	"p95":           "p95_ms",
	"p99":           "p99_ms",
	"p95_by_app":    "p95_ms_by_app",
	"error_rate":    "error_rate",
	"dropped":       "dropped_iterations",
	"peak":          "box_memory_peak_mib",
	"ws_peak":       "box_working_set_peak_mib",
	"ws":            "box_working_set_mib",
	"box_oom":       "box_oom_kills",
	"current":       "box_memory_mib",
	"containers":    "containers_mib",
	"oom":           "oom_kills",
	"ratio_by_app":  "p95_ratio_by_app",
	"app1_503":      "app1_503_share",
	"phase_outcome": "outcome",
}

// summaryJSON writes a k6 --summary-export file (the legacy shape) for an
// estate phase: overall and per-app durations, errors, requests and
// dropped iterations.
func summaryJSON(s phaseLoad) []byte {
	trend := func(p95, p99 float64) map[string]any {
		return map[string]any{"avg": p95 / 2, "min": 1.0, "med": p95 / 2, "max": p99 + 1, "p(95)": p95, "p(99)": p99}
	}
	ms := map[string]any{
		"http_req_duration":  trend(s.P95, s.P99),
		"http_reqs":          map[string]any{"count": s.Requests, "rate": s.Requests / 60},
		"http_req_failed":    map[string]any{"passes": s.ErrorRate * s.Requests, "fails": (1 - s.ErrorRate) * s.Requests, "value": s.ErrorRate},
		"dropped_iterations": map[string]any{"count": s.Dropped, "rate": s.Dropped / 60},
	}
	for app, p95 := range s.AppP95 {
		ms["http_req_duration{app:"+app+"}"] = trend(p95, p95*1.5)
		e := s.AppErrors[app]
		ms["http_req_failed{app:"+app+"}"] = map[string]any{"passes": e, "fails": 100 - e, "value": e / 100}
		ms["http_reqs{app:"+app+"}"] = map[string]any{"count": 100.0, "rate": 100.0 / 60}
	}
	if s.App1_503 > 0 {
		ms["http_reqs{app:app-1,status:503}"] = map[string]any{"count": s.App1_503, "rate": s.App1_503 / 60}
	}
	doc := map[string]any{
		"root_group": map[string]any{"name": "", "path": "", "id": "x", "groups": map[string]any{},
			"checks": map[string]any{"Remote-Email canary-person@example.invalid": map[string]any{"passes": 1, "fails": 0}}},
		"metrics": ms,
	}
	b, _ := json.Marshal(doc)
	return b
}
