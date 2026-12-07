package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A scenario's facts as perf.sh writes them, for a run that met every
// threshold. Each case below changes one thing.
type fixture struct {
	run        string
	facts      string
	thresholds string
	summary    string
	rss        string
	omit       string // a file perf.sh never wrote
}

func good() fixture {
	return fixture{
		run:        "started_at=2026-12-07T00:00:00Z\ncommit=abc\ndirty=false\nk6_version=v1.8.3\nrest_rss_kb=20480\nscenarios=browse\n",
		facts:      "goroutines_before=8\nk6_exit=0\nprofile=ok\ngoroutines_after=8\n",
		thresholds: `{"thresholds":{"http_req_duration{route:home}":["p(95)<200"],"dropped_iterations":["count<1"]}}`,
		summary: `{"metrics":{
			"http_reqs":{"count":120},
			"dropped_iterations":{"count":0,"thresholds":{"count<1":false}},
			"http_req_duration{route:home}":{"med":1,"p(95)":2,"p(99)":3,"thresholds":{"p(95)<200":false}}}}`,
		rss: "20480\n28672\n",
	}
}

func (f fixture) build(t *testing.T) Record {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"run.facts":                           f.run,
		"scenario.browse.facts":               f.facts,
		"scenario.browse.thresholds.json":     f.thresholds,
		"scenario.browse.summary.json":        f.summary,
		"scenario.browse.sqlite_before.json":  `{"waits":0,"wait_ms":0,"busy_retries":0,"slow_tx":0,"longest_tx_ms":0,"wal_bytes":0,"statements":0}`,
		"scenario.browse.process_before.json": `{"cpu_ms":10}`,
		"scenario.browse.process_after.json":  `{"cpu_ms":20}`,
		"scenario.browse.sqlite_after.json":   `{"waits":1,"wait_ms":2,"busy_retries":0,"slow_tx":0,"longest_tx_ms":3,"wal_bytes":4096,"statements":240}`,
		"scenario.browse.rss":                 f.rss,
	}
	for name, body := range files {
		if name == f.omit {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Build(dir)
}

func TestOutcomes(t *testing.T) {
	cases := map[string]struct {
		change func(*fixture)
		want   string
	}{
		"every threshold met": {func(*fixture) {}, Pass},
		"a threshold missed": {func(f *fixture) {
			f.facts = strings.Replace(f.facts, "k6_exit=0", "k6_exit=99", 1)
			f.summary = strings.Replace(f.summary, `"p(95)<200":false`, `"p(95)<200":true`, 1)
		}, Fail},
		"iterations dropped": {func(f *fixture) {
			f.summary = strings.Replace(f.summary, `"count":0,`, `"count":4,`, 1)
		}, Fail},
		"k6 crashed": {func(f *fixture) {
			f.facts = strings.Replace(f.facts, "k6_exit=0", "k6_exit=107", 1)
		}, Inconclusive},
		"k6 exit code missing": {func(f *fixture) {
			f.facts = strings.Replace(f.facts, "k6_exit=0\n", "", 1)
		}, Inconclusive},
		"no summary":       {func(f *fixture) { f.omit = "scenario.browse.summary.json" }, Inconclusive},
		"summary not JSON": {func(f *fixture) { f.summary = "{" }, Inconclusive},
		"empty summary":    {func(f *fixture) { f.summary = `{}` }, Inconclusive},
		"declared threshold absent from summary": {func(f *fixture) {
			f.thresholds = strings.Replace(f.thresholds, `["p(95)<200"]`, `["p(95)<200","p(99)<500"]`, 1)
		}, Inconclusive},
		"no declared thresholds": {func(f *fixture) { f.thresholds = `{"thresholds":{}}` }, Inconclusive},
		"no requests": {func(f *fixture) {
			f.summary = strings.Replace(f.summary, `"count":120`, `"count":0`, 1)
		}, Inconclusive},
		"no memory samples": {func(f *fixture) { f.rss = "" }, Inconclusive},
		"profiler failed": {func(f *fixture) {
			f.facts = strings.Replace(f.facts, "profile=ok\n", "", 1)
		}, Inconclusive},
		"app stopped": {func(f *fixture) { f.facts += "inconclusive=The app stopped.\n" }, Inconclusive},
		"exit 99 with nothing missed": {func(f *fixture) {
			f.facts = strings.Replace(f.facts, "k6_exit=0", "k6_exit=99", 1)
		}, Inconclusive},
		"scenario never reported": {func(f *fixture) { f.omit = "scenario.browse.facts" }, Inconclusive},
		"skipped":                 {func(f *fixture) { f.run += "skip=k6 could not be built.\n" }, Skipped},
		"no scenario planned": {func(f *fixture) {
			f.run = strings.Replace(f.run, "scenarios=browse\n", "", 1)
		}, Inconclusive},
		"run interrupted after a pass": {func(f *fixture) { f.run += "inconclusive=The run was interrupted.\n" }, Inconclusive},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := good()
			c.change(&f)
			rec := f.build(t)
			if rec.Outcome != c.want {
				t.Fatalf("outcome %s (%s), want %s", rec.Outcome, rec.Reason, c.want)
			}
			if rec.Reason == "" {
				t.Fatal("the record gives no reason")
			}
		})
	}
}

func TestNoFactsIsInconclusive(t *testing.T) {
	if rec := Build(filepath.Join(t.TempDir(), "missing")); rec.Outcome != Inconclusive {
		t.Fatalf("outcome %s, want inconclusive", rec.Outcome)
	}
}

func TestExitCodes(t *testing.T) {
	want := map[string]int{Pass: 0, Fail: 1, Skipped: 2, Inconclusive: 3}
	for o, c := range want {
		if exitCodes[o] != c {
			t.Errorf("%s exits %d, want %d", o, exitCodes[o], c)
		}
	}
}

func TestRecordFields(t *testing.T) {
	rec := good().build(t)
	path := filepath.Join(t.TempDir(), "out", "result.json")
	if err := Write(path, rec); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["schema"] != Schema || got["k6_version"] != "v1.8.3" || got["commit"] != "abc" {
		t.Fatalf("record %s", b)
	}
	s := rec.Scenarios[0]
	if s.MemoryPeakMiB == nil || *s.MemoryPeakMiB != 28 {
		t.Errorf("memory peak %v, want 28", s.MemoryPeakMiB)
	}
	if len(s.Routes) != 1 || s.Routes[0].Route != "home" || s.Routes[0].P95 == nil || *s.Routes[0].P95 != 2 {
		t.Errorf("routes %+v", s.Routes)
	}
}
