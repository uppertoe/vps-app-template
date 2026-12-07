package main

// Contract tests for the outcome of a make perf run. They are written from
// the contract, not from the code: an outcome of pass needs every one of
// its conditions, and every way of falling short of one is a separate case
// below. The API they call is in adapter_test.go.

import (
	"fmt"
	"strings"
	"testing"
)

type runFacts struct {
	K6Available bool
	SkipReason  string
	AppStarted  bool
	Scenarios   []scenarioFacts
	Extra       []string // more run.facts lines, such as the dataset's
}

type scenarioFacts struct {
	Name             string
	Summary          []byte
	K6Exit           int
	Declared         map[string][]string
	MemorySamples    int
	MemoryPeakMiB    float64
	GoroutinesBefore int
	GoroutinesAfter  int
	SamplerErr       string
	ProfilerErr      string
	// SQLite is how the /debug/sqlite readings arrive: "" for a good pair,
	// "no-before", "no-after" or "garbage".
	SQLite string
	// Process is how the /debug/process readings arrive: "" for a good
	// pair (1000 then 1600 ms), "no-before", "no-after", "garbage" or
	// "not-a-number". CPUAfterMS, when set, replaces the after reading.
	Process    string
	CPUAfterMS int
}

type metricSpec struct {
	Name       string
	Values     map[string]any
	Thresholds map[string]bool // expression -> ok
}

// The scenario that should pass: two routes, each with its own p95 and p99
// threshold, an error-rate threshold and a dropped-iterations threshold,
// all present in the summary and all met.
func declared() map[string][]string {
	return map[string][]string{
		"http_req_failed":                {"rate<0.01"},
		"http_req_duration{route:home}":  {"p(95)<200", "p(99)<500"},
		"http_req_duration{route:notes}": {"p(95)<200", "p(99)<500"},
		"dropped_iterations":             {"count<1"},
	}
}

func trend(p50, p95, p99 float64) map[string]any {
	return map[string]any{"avg": p50, "min": 1.0, "med": p50, "max": p99 + 5, "p(50)": p50, "p(90)": p95 - 1, "p(95)": p95, "p(99)": p99}
}

func goodMetrics() []metricSpec {
	return []metricSpec{
		{Name: "http_reqs", Values: map[string]any{"count": 600.0, "rate": 20.0}},
		{Name: "iterations", Values: map[string]any{"count": 300.0, "rate": 10.0}},
		{Name: "http_req_failed", Values: map[string]any{"passes": 0.0, "fails": 600.0, "value": 0.0}, Thresholds: map[string]bool{"rate<0.01": true}},
		{Name: "http_req_duration", Values: trend(10, 40, 80)},
		{Name: "http_req_duration{route:home}", Values: trend(8, 30, 60), Thresholds: map[string]bool{"p(95)<200": true, "p(99)<500": true}},
		{Name: "http_req_duration{route:notes}", Values: trend(12, 50, 90), Thresholds: map[string]bool{"p(95)<200": true, "p(99)<500": true}},
		{Name: "dropped_iterations", Values: map[string]any{"count": 0.0, "rate": 0.0}, Thresholds: map[string]bool{"count<1": true}},
	}
}

// edit returns goodMetrics with fn applied to each metric; fn returns false
// to drop the metric.
func edit(fn func(m *metricSpec) bool) []metricSpec {
	var out []metricSpec
	for _, m := range goodMetrics() {
		if fn(&m) {
			out = append(out, m)
		}
	}
	return out
}

func goodScenario(name string) scenarioFacts {
	return scenarioFacts{
		Name:             name,
		Summary:          summaryJSON(goodMetrics(), nil),
		K6Exit:           0,
		Declared:         declared(),
		MemorySamples:    40,
		MemoryPeakMiB:    31.5,
		GoroutinesBefore: 9,
		GoroutinesAfter:  9,
	}
}

func goodRun(scenarios ...scenarioFacts) runFacts {
	if len(scenarios) == 0 {
		scenarios = []scenarioFacts{goodScenario("browse")}
	}
	return runFacts{K6Available: true, AppStarted: true, Scenarios: scenarios}
}

func with(s scenarioFacts, fn func(*scenarioFacts)) scenarioFacts {
	fn(&s)
	return s
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func num(m map[string]any, k string) (float64, bool) {
	f, ok := m[k].(float64)
	return f, ok
}

func scenarios(t *testing.T, rec map[string]any) []map[string]any {
	t.Helper()
	raw, ok := rec["scenarios"].([]any)
	if !ok {
		t.Fatalf("record has no scenarios array: %s", rec["__raw"])
	}
	var out []map[string]any
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("scenario is not an object: %v", r)
		}
		out = append(out, m)
	}
	return out
}

func scenarioNamed(t *testing.T, rec map[string]any, name string) map[string]any {
	t.Helper()
	for _, s := range scenarios(t, rec) {
		if str(s, "name") == name {
			return s
		}
	}
	t.Fatalf("record has no scenario %q: %s", name, rec["__raw"])
	return nil
}

// routeStats finds the percentiles recorded for a route anywhere in the
// scenario: either an object keyed by the route's name, or an object whose
// "route" field is the name. The tests do not fix the layout, only that
// p50, p95 and p99 are there for each route.
func routeStats(v any, route string) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		if str(x, "route") == route || str(x, "name") == route {
			if hasP95(x) {
				return x
			}
		}
		for k, child := range x {
			if k == route {
				if m, ok := child.(map[string]any); ok && hasP95(m) {
					return m
				}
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

func TestPassNeedsEveryCondition(t *testing.T) {
	rec := decide(t, goodRun())
	if got := str(rec, "outcome"); got != "pass" {
		t.Fatalf("the good run: outcome %q, want pass (reason %q)", got, str(rec, "reason"))
	}
	if got := str(rec, "schema"); got != "backbar.perf/1" {
		t.Errorf("schema %q, want backbar.perf/1", got)
	}
	s := scenarioNamed(t, rec, "browse")
	if got := str(s, "outcome"); got != "pass" {
		t.Errorf("scenario outcome %q, want pass", got)
	}
	if n, _ := num(s, "requests"); n != 600 {
		t.Errorf("requests %v, want 600", s["requests"])
	}
	if n, ok := num(s, "dropped_iterations"); !ok || n != 0 {
		t.Errorf("dropped_iterations %v, want 0", s["dropped_iterations"])
	}
	if n, _ := num(s, "memory_peak_mib"); n != 31.5 {
		t.Errorf("memory_peak_mib %v, want 31.5", s["memory_peak_mib"])
	}
	if n, _ := num(s, "goroutines_before"); n != 9 {
		t.Errorf("goroutines_before %v, want 9", s["goroutines_before"])
	}
	if n, _ := num(s, "goroutines_after"); n != 9 {
		t.Errorf("goroutines_after %v, want 9", s["goroutines_after"])
	}
	for route, want := range map[string][3]float64{"home": {8, 30, 60}, "notes": {12, 50, 90}} {
		r := routeStats(s, route)
		if r == nil {
			t.Errorf("no p50/p95/p99 for route %q in %v", route, s)
			continue
		}
		for i, k := range []string{"p50", "p95", "p99"} {
			if got, _ := pct(r, k); got != want[i] {
				t.Errorf("route %s %s = %v, want %v", route, k, r[k], want[i])
			}
		}
	}
	rows, _ := s["thresholds"].([]any)
	seen := map[string]bool{}
	for _, r := range rows {
		m, _ := r.(map[string]any)
		key := str(m, "metric") + " " + str(m, "expression")
		ok, isBool := m["ok"].(bool)
		if !isBool {
			t.Errorf("threshold %s: ok is %v, want a boolean", key, m["ok"])
		}
		if !ok {
			t.Errorf("threshold %s: ok false in a passing run", key)
		}
		seen[key] = true
	}
	for metric, exprs := range declared() {
		for _, e := range exprs {
			if !seen[metric+" "+e] {
				t.Errorf("declared threshold %s %s is not in the record's thresholds %v", metric, e, rows)
			}
		}
	}
}

// Each case falls short of one condition for pass. None may pass, and each
// must say why.
func TestNoForgedPass(t *testing.T) {
	cases := []struct {
		name string
		run  runFacts
		want []string // acceptable outcomes
	}{
		{"summary file missing", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.Summary = nil })), []string{"inconclusive"}},
		{"summary file empty", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.Summary = []byte{} })), []string{"inconclusive"}},
		{"summary is an empty object", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.Summary = []byte(`{}`) })), []string{"inconclusive"}},
		{"summary has no metrics", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.Summary = []byte(`{"metrics":{}}`) })), []string{"inconclusive"}},
		{"summary is not JSON", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.Summary = []byte("k6 summary\n✓ checks") })), []string{"inconclusive"}},
		{"summary is truncated", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = s.Summary[:len(s.Summary)/2]
		})), []string{"inconclusive"}},
		{"a declared metric is missing from the summary", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool { return m.Name != "http_req_duration{route:notes}" }), nil)
		})), []string{"inconclusive"}},
		{"a declared expression is missing from the summary", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
				if m.Name == "http_req_duration{route:home}" {
					delete(m.Thresholds, "p(99)<500")
				}
				return true
			}), nil)
		})), []string{"inconclusive"}},
		{"a declared metric has no thresholds in the summary", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
				if m.Name == "dropped_iterations" {
					m.Thresholds = nil
				}
				return true
			}), nil)
		})), []string{"inconclusive"}},
		{"the dropped-iterations threshold is missing", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool { return m.Name != "dropped_iterations" }), nil)
		})), []string{"inconclusive"}},
		{"zero requests", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
				if m.Name == "http_reqs" || m.Name == "iterations" {
					m.Values = map[string]any{"count": 0.0, "rate": 0.0}
				}
				return true
			}), nil)
		})), []string{"inconclusive"}},
		{"no http_reqs metric at all", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool { return m.Name != "http_reqs" }), nil)
		})), []string{"inconclusive"}},
		{"one of two scenarios made no requests", goodRun(goodScenario("browse"), with(goodScenario("write"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
				if m.Name == "http_reqs" {
					m.Values = map[string]any{"count": 0.0, "rate": 0.0}
				}
				return true
			}), nil)
		})), []string{"inconclusive"}},
		{"no scenario ran", runFacts{K6Available: true, AppStarted: true}, []string{"skipped", "inconclusive"}},
		{"iterations were dropped though the thresholds say ok", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
				if m.Name == "dropped_iterations" {
					m.Values = map[string]any{"count": 12.0, "rate": 0.4}
				}
				return true
			}), nil)
		})), []string{"inconclusive", "fail"}},
		{"the sampler took no sample", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.MemorySamples = 0 })), []string{"inconclusive"}},
		{"the sampler failed", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.SamplerErr = "ps: no such process" })), []string{"inconclusive"}},
		{"the profiler failed", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.ProfilerErr = "connection refused" })), []string{"inconclusive"}},
		{"k6 failed to run the script (107)", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.K6Exit = 107 })), []string{"inconclusive"}},
		{"k6 exited 1", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.K6Exit = 1 })), []string{"inconclusive"}},
		{"k6 was killed (137)", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.K6Exit = 137 })), []string{"inconclusive"}},
		{"k6 crashed (SIGSEGV, 139) after some requests", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.K6Exit = 139
			s.Summary = nil
		})), []string{"inconclusive"}},
		{"k6 exited 0 but the legacy summary marks a threshold failed", goodRun(with(goodScenario("browse"), func(s *scenarioFacts) {
			s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
				if m.Name == "http_req_duration{route:home}" {
					m.Thresholds["p(95)<200"] = false
				}
				return true
			}), nil)
		})), []string{"inconclusive", "fail"}},
		{"k6 is unavailable", runFacts{K6Available: false, SkipReason: "go build of go.k6.io/k6 failed: no network"}, []string{"skipped"}},
		{"the app did not start", runFacts{K6Available: true, AppStarted: false}, []string{"inconclusive"}},
		{"one scenario passed and one could not be judged", goodRun(goodScenario("browse"), with(goodScenario("write"), func(s *scenarioFacts) { s.Summary = nil })), []string{"inconclusive"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := decide(t, c.run)
			got := str(rec, "outcome")
			if !contains(c.want, got) {
				t.Fatalf("outcome %q, want one of %v (reason %q)", got, c.want, str(rec, "reason"))
			}
			if strings.TrimSpace(str(rec, "reason")) == "" {
				t.Errorf("outcome %s has no reason", got)
			}
			if str(rec, "schema") != "backbar.perf/1" {
				t.Errorf("schema %q on a %s record", str(rec, "schema"), got)
			}
		})
	}
}

func TestThresholdFailure(t *testing.T) {
	failing := with(goodScenario("browse"), func(s *scenarioFacts) {
		s.K6Exit = 99
		s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
			if m.Name == "http_req_duration{route:notes}" {
				m.Values = trend(120, 260, 400)
				m.Thresholds["p(95)<200"] = false
			}
			return true
		}), nil)
	})
	rec := decide(t, goodRun(failing))
	if got := str(rec, "outcome"); got != "fail" {
		t.Fatalf("outcome %q, want fail (reason %q)", got, str(rec, "reason"))
	}
	s := scenarioNamed(t, rec, "browse")
	if got := str(s, "outcome"); got != "fail" {
		t.Errorf("scenario outcome %q, want fail", got)
	}
	found := false
	rows, _ := s["thresholds"].([]any)
	for _, r := range rows {
		m, _ := r.(map[string]any)
		if str(m, "metric") == "http_req_duration{route:notes}" && str(m, "expression") == "p(95)<200" {
			found = true
			if ok, _ := m["ok"].(bool); ok {
				t.Errorf("the failed threshold is recorded as ok")
			}
		}
	}
	if !found {
		t.Errorf("the failed threshold is not in the record: %v", rows)
	}

	// Dropped iterations turn an app that cannot keep up into a fail.
	dropped := with(goodScenario("browse"), func(s *scenarioFacts) {
		s.K6Exit = 99
		s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
			if m.Name == "dropped_iterations" {
				m.Values = map[string]any{"count": 37.0, "rate": 1.2}
				m.Thresholds["count<1"] = false
			}
			return true
		}), nil)
	})
	rec = decide(t, goodRun(dropped))
	if got := str(rec, "outcome"); got != "fail" {
		t.Errorf("dropped iterations: outcome %q, want fail", got)
	}
	if n, _ := num(scenarioNamed(t, rec, "browse"), "dropped_iterations"); n != 37 {
		t.Errorf("dropped_iterations %v, want 37", scenarioNamed(t, rec, "browse")["dropped_iterations"])
	}

	// One failed scenario fails the run, even when another passed.
	rec = decide(t, goodRun(goodScenario("write"), failing))
	if got := str(rec, "outcome"); got != "fail" {
		t.Errorf("pass + fail: outcome %q, want fail", got)
	}

	// Exit 99 with no summary is never a pass.
	rec = decide(t, goodRun(with(failing, func(s *scenarioFacts) { s.Summary = nil })))
	if got := str(rec, "outcome"); got == "pass" || got == "skipped" {
		t.Errorf("exit 99 with no summary: outcome %q", got)
	}
}

func TestContractExitCodes(t *testing.T) {
	for outcome, want := range map[string]int{"pass": 0, "fail": 1, "skipped": 2, "inconclusive": 3} {
		if got := exitCode(outcome); got != want {
			t.Errorf("ExitCode(%s) = %d, want %d", outcome, got, want)
		}
	}
}

// The summary can carry text from the script, such as check and group
// names, and submetrics tagged with anything. None of it is copied into the
// record unless it is a declared threshold or a route.
func TestRecordHoldsNoIdentity(t *testing.T) {
	const canary = "canary-person@example.invalid"
	metrics := append(goodMetrics(), metricSpec{
		Name:   fmt.Sprintf("http_req_duration{remote_email:%s}", canary),
		Values: trend(1, 2, 3),
	})
	extra := map[string]any{
		"root_group": map[string]any{
			"name": "", "path": "", "id": "x",
			"groups": map[string]any{},
			"checks": map[string]any{
				"Remote-Email " + canary: map[string]any{"name": "Remote-Email " + canary, "passes": 1, "fails": 0},
			},
		},
		"setup_data": map[string]any{"Remote-User": canary, "session": "s3cr3t-canary-token"},
	}
	s := goodScenario("browse")
	s.Summary = summaryJSON(metrics, extra)
	rec := decide(t, goodRun(s))
	raw := rec["__raw"].(string)
	for _, bad := range []string{canary, "s3cr3t-canary-token"} {
		if strings.Contains(raw, bad) {
			t.Errorf("record contains %q:\n%s", bad, raw)
		}
	}
	if strings.Contains(strings.ToLower(raw), "remote-") {
		t.Errorf("record contains a Remote-* header name:\n%s", raw)
	}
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

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
