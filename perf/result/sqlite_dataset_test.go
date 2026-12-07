package main

// Contract tests for the SQLite counters and the seeded dataset in the
// record: each scenario's waits, busy retries, slow transactions, longest
// transaction and WAL growth; a missing reading makes the scenario
// inconclusive; and a run with DATA set records the dataset it used and
// never passes without one.

import (
	"strings"
	"testing"
)

func TestSQLiteCountersInTheRecord(t *testing.T) {
	rec := decide(t, goodRun())
	if got := str(rec, "outcome"); got != "pass" {
		t.Fatalf("outcome %q with good SQLite readings (reason %q)", got, str(rec, "reason"))
	}
	s := scenarioNamed(t, rec, "browse")
	sq, ok := s["sqlite"].(map[string]any)
	if !ok {
		t.Fatalf("the scenario has no sqlite object: %v", s["sqlite"])
	}
	want := map[string]float64{"waits": 3, "wait_ms": 10, "busy_retries": 1, "slow_tx": 1, "longest_tx_ms": 7, "wal_growth_bytes": 1000, "statements": 1200}
	for k, v := range want {
		if got, ok := num(sq, k); !ok || got != v {
			t.Errorf("sqlite.%s = %v, want %v", k, sq[k], v)
		}
	}
	for k := range sq {
		if _, ok := want[k]; !ok {
			t.Errorf("sqlite has an unexpected field %q: %v", k, sq[k])
		}
	}
	if strings.Contains(rec["__raw"].(string), "canary") || strings.Contains(rec["__raw"].(string), "SELECT") {
		t.Errorf("the record holds text from /debug/sqlite:\n%s", rec["__raw"])
	}
}

func TestMissingSQLiteReadingIsInconclusive(t *testing.T) {
	for _, mode := range []string{"no-before", "no-after", "garbage"} {
		t.Run(mode, func(t *testing.T) {
			rec := decide(t, goodRun(with(goodScenario("browse"), func(s *scenarioFacts) { s.SQLite = mode })))
			if got := str(rec, "outcome"); got != "inconclusive" {
				t.Errorf("outcome %q, want inconclusive", got)
			}
			s := scenarioNamed(t, rec, "browse")
			if s["sqlite"] != nil {
				t.Errorf("sqlite %v, want null", s["sqlite"])
			}
			if strings.TrimSpace(str(s, "reason")) == "" {
				t.Errorf("the scenario gives no reason")
			}
		})
	}
	// A failed threshold is still a fail; the missing reading does not hide it.
	failing := with(goodScenario("browse"), func(s *scenarioFacts) {
		s.SQLite = "no-after"
		s.K6Exit = 99
		s.Summary = summaryJSON(edit(func(m *metricSpec) bool {
			if m.Name == "http_req_duration{route:home}" {
				m.Thresholds["p(95)<200"] = false
			}
			return true
		}), nil)
	})
	if got := str(decide(t, goodRun(failing)), "outcome"); got == "pass" {
		t.Errorf("a missed threshold with no SQLite reading passed")
	}
}

var seeded = []string{
	"dataset=10k",
	"dataset_size=10000",
	"dataset_seed=1",
	"dataset_method=store",
	"dataset_checksum=sha256:" + strings.Repeat("ab", 32),
}

func TestDatasetInTheRecord(t *testing.T) {
	run := goodRun()
	run.Extra = seeded
	rec := decide(t, run)
	if got := str(rec, "outcome"); got != "pass" {
		t.Fatalf("outcome %q with a seeded dataset (reason %q)", got, str(rec, "reason"))
	}
	ds, _ := rec["dataset"].(map[string]any)
	if str(ds, "name") != "10k" || str(ds, "method") != "store" || str(ds, "checksum") != "sha256:"+strings.Repeat("ab", 32) {
		t.Errorf("dataset %v", ds)
	}
	if n, _ := num(ds, "size"); n != 10000 {
		t.Errorf("dataset.size %v, want the number 10000", ds["size"])
	}
	if n, _ := num(ds, "seed"); n != 1 {
		t.Errorf("dataset.seed %v, want the number 1", ds["seed"])
	}

	empty := decide(t, goodRun())
	if ds, _ := empty["dataset"].(map[string]any); str(ds, "name") != "empty" {
		t.Errorf("with no DATA the dataset is %v, want {name: empty}", empty["dataset"])
	}
}

// DATA was set, so the run must not pass unless the dataset is fully
// recorded: a run on an empty database is never a pass for DATA=10k.
func TestDatasetWithoutChecksumNeverPasses(t *testing.T) {
	for _, drop := range []string{"dataset_checksum", "dataset_size", "dataset_method"} {
		t.Run(drop, func(t *testing.T) {
			run := goodRun()
			for _, l := range seeded {
				if !strings.HasPrefix(l, drop+"=") {
					run.Extra = append(run.Extra, l)
				}
			}
			if got := str(decide(t, run), "outcome"); got == "pass" {
				t.Errorf("a run with DATA=10k and no %s passed", drop)
			}
		})
	}
}
