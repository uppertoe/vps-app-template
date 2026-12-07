package main

// The adapter between the contract tests in decide_test.go and the API of
// perf/result. It is the only test file that names that API, so that the
// contract tests stay the same if the API changes: when the facts layout or
// a name below differs from the package, edit this file and nothing else.
//
// The API, as the builder described it: perf.sh writes a facts directory,
// Build(dir) decides the outcome and returns the Record, Write(path, rec)
// writes result.json, and ExitCode(outcome) maps an outcome to 0-3.
//
// summaryJSON builds k6's --summary-export file. k6 v1 still writes that
// file in the legacy shape: each metric's values sit directly on the
// metric, and a threshold's value is true when the threshold FAILED (k6's
// summary-wrapper.js writes `thresholds[name] = !threshold.ok`).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	var names []string
	for _, s := range in.Scenarios {
		names = append(names, s.Name)
	}
	run := []string{
		"started_at=2026-12-07T01:00:00Z",
		"finished_at=2026-12-07T01:02:00Z",
		"commit=0123456789abcdef0123456789abcdef01234567",
		"dirty=false",
		"dataset=empty",
		"k6_version=v1.8.3",
		"rest_rss_kb=20480",
		"scenarios=" + strings.Join(names, " "),
	}
	if !in.K6Available {
		reason := in.SkipReason
		if reason == "" {
			reason = "k6 is unavailable"
		}
		run = append(run, "skip="+reason)
	}
	if in.K6Available && !in.AppStarted {
		run = append(run, "inconclusive=the app did not start")
	}
	run = append(run, in.Extra...)
	write("run.facts", strings.Join(run, "\n")+"\n")

	for _, s := range in.Scenarios {
		facts := []string{
			fmt.Sprintf("k6_exit=%d", s.K6Exit),
			fmt.Sprintf("goroutines_before=%d", s.GoroutinesBefore),
			fmt.Sprintf("goroutines_after=%d", s.GoroutinesAfter),
		}
		if s.ProfilerErr == "" {
			facts = append(facts, "profile=ok")
		}
		if s.SamplerErr != "" {
			facts = append(facts, "inconclusive=the memory sampler failed: "+s.SamplerErr)
		}
		write("scenario."+s.Name+".facts", strings.Join(facts, "\n")+"\n")
		th, _ := json.Marshal(map[string]any{"thresholds": s.Declared})
		write("scenario."+s.Name+".thresholds.json", string(th))
		// The /debug/sqlite readings before and after the scenario. The
		// after reading carries a canary text field that must never reach
		// the record.
		before := `{"waits":10,"wait_ms":100,"busy_retries":2,"slow_tx":0,"longest_tx_ms":0,"wal_bytes":4096,"statements":100}`
		after := `{"waits":13,"wait_ms":110,"busy_retries":3,"slow_tx":1,"longest_tx_ms":7,"wal_bytes":5096,"statements":1300,"last_sql":"SELECT canary-sql"}`
		switch s.SQLite {
		case "no-before":
			before = ""
		case "no-after":
			after = ""
		case "garbage":
			after = "sqlite: <html>"
		}
		if before != "" {
			write("scenario."+s.Name+".sqlite_before.json", before)
		}
		if after != "" {
			write("scenario."+s.Name+".sqlite_after.json", after)
		}
		// The /debug/process readings: 600 ms of CPU over the scenario.
		pbefore, pafter := `{"cpu_ms":1000}`, `{"cpu_ms":1600,"cmdline":"canary-process"}`
		if s.CPUAfterMS != 0 {
			pafter = fmt.Sprintf(`{"cpu_ms":%d}`, s.CPUAfterMS)
		}
		switch s.Process {
		case "no-before":
			pbefore = ""
		case "no-after":
			pafter = ""
		case "garbage":
			pafter = "process: <html>"
		case "not-a-number":
			pafter = `{"cpu_ms":"lots"}`
		}
		if pbefore != "" {
			write("scenario."+s.Name+".process_before.json", pbefore)
		}
		if pafter != "" {
			write("scenario."+s.Name+".process_after.json", pafter)
		}
		if s.Summary != nil {
			write("scenario."+s.Name+".summary.json", string(s.Summary))
		}
		var rss []string
		for i := 0; i < s.MemorySamples; i++ {
			kb := int(s.MemoryPeakMiB * 1024)
			if i < s.MemorySamples-1 {
				kb = kb / 2
			}
			rss = append(rss, fmt.Sprint(kb))
		}
		if s.SamplerErr == "" {
			write("scenario."+s.Name+".rss", strings.Join(rss, "\n"))
		}
	}

	rec := Build(dir)
	path := filepath.Join(t.TempDir(), "result.json")
	if err := Write(path, rec); err != nil {
		t.Fatalf("Write: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read result.json: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("result.json is not a JSON object: %v\n%s", err, b)
	}
	m["__raw"] = string(b)
	return m
}

func exitCode(outcome string) int { return ExitCode(outcome) }

// summaryJSON writes a k6 --summary-export file for the given metrics.
func summaryJSON(metrics []metricSpec, extra map[string]any) []byte {
	ms := map[string]any{}
	for _, m := range metrics {
		v := map[string]any{}
		for k, x := range m.Values {
			v[k] = x
		}
		if len(m.Thresholds) > 0 {
			th := map[string]any{}
			for expr, ok := range m.Thresholds {
				th[expr] = !ok // legacy shape: true means the threshold failed
			}
			v["thresholds"] = th
		}
		ms[m.Name] = v
	}
	doc := map[string]any{
		"root_group": map[string]any{"name": "", "path": "", "id": "d41d8cd98f00b204e9800998ecf8427e", "groups": map[string]any{}, "checks": map[string]any{}},
		"metrics":    ms,
	}
	for k, v := range extra {
		doc[k] = v
	}
	b, _ := json.Marshal(doc)
	return b
}
