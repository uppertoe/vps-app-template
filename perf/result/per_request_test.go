package main

// Contract tests for the per-request figures a baseline compares: CPU time
// and queries per request, from the /debug/process and /debug/sqlite
// readings either side of a scenario, and an inconclusive scenario when a
// reading is missing.

import (
	"strings"
	"testing"
)

func TestPerRequestFigures(t *testing.T) {
	rec := decide(t, goodRun())
	if got := str(rec, "outcome"); got != "pass" {
		t.Fatalf("outcome %q (reason %q)", got, str(rec, "reason"))
	}
	s := scenarioNamed(t, rec, "browse")
	// 600 requests; CPU 1000 -> 1600 ms; statements 100 -> 1300.
	if v, ok := num(s, "cpu_ms_per_request"); !ok || v != 1.00 {
		t.Errorf("cpu_ms_per_request %v, want 1 (600 ms over 600 requests)", s["cpu_ms_per_request"])
	}
	if v, ok := num(s, "queries_per_request"); !ok || v != 2.00 {
		t.Errorf("queries_per_request %v, want 2 (1200 statements over 600 requests)", s["queries_per_request"])
	}
	if strings.Contains(rec["__raw"].(string), "canary") {
		t.Errorf("the record holds text from /debug/process or /debug/sqlite")
	}

	// Two decimals: 700 ms over 600 requests is 1.1666…, recorded as 1.17.
	rec = decide(t, goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.CPUAfterMS = 1700 })))
	if v, _ := num(scenarioNamed(t, rec, "browse"), "cpu_ms_per_request"); v != 1.17 {
		t.Errorf("cpu_ms_per_request %v for 700 ms over 600 requests, want 1.17", v)
	}
}

func TestMissingProcessReadingIsInconclusive(t *testing.T) {
	for _, mode := range []string{"no-before", "no-after", "garbage", "not-a-number"} {
		t.Run(mode, func(t *testing.T) {
			rec := decide(t, goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.Process = mode })))
			if got := str(rec, "outcome"); got != "inconclusive" {
				t.Errorf("outcome %q, want inconclusive", got)
			}
			s := scenarioNamed(t, rec, "browse")
			if str(s, "outcome") != "inconclusive" || strings.TrimSpace(str(s, "reason")) == "" {
				t.Errorf("scenario %v", s)
			}
			if v, ok := s["cpu_ms_per_request"]; ok && v != nil {
				t.Errorf("cpu_ms_per_request %v with a %s reading, want null", v, mode)
			}
		})
	}
	// A missed threshold is still a fail.
	failing := with(goodScenario("browse"), func(s *scenarioFacts) {
		s.Process = "no-after"
		s.K6Exit = 99
		s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
			if m.Name == "http_req_duration{route:home}" {
				m.Thresholds["p(95)<200"] = false
			}
			return true
		}), nil)
	})
	if got := str(decide(t, goodRun(failing)), "outcome"); got != "fail" {
		t.Errorf("a missed threshold with no process reading: outcome %q, want fail", got)
	}
}
