package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// Baseline is how the run compares with the committed baseline for its
// dataset and hardware (docs/PERFORMANCE.md, "Baselines"). Flags never
// change the outcome.
type Baseline struct {
	// Status is compared, no-baseline, different-dataset, empty-dataset or
	// not-comparable.
	Status  string `json:"status"`
	File    string `json:"file,omitempty"`
	Release string `json:"release,omitempty"`
	Flags   []Flag `json:"flags"`
}

// Flag is one metric more than the threshold worse than the baseline.
type Flag struct {
	Scenario  string  `json:"scenario"`
	Metric    string  `json:"metric"`
	Baseline  float64 `json:"baseline"`
	Now       float64 `json:"now"`
	ChangePct float64 `json:"change_pct"`
}

type baselineFile struct {
	Release string `json:"release"`
	Dataset struct {
		Checksum string `json:"checksum"`
	} `json:"dataset"`
	Scenarios []struct {
		Name    string `json:"name"`
		Metrics map[string]struct {
			Median float64 `json:"median"`
		} `json:"metrics"`
	} `json:"scenarios"`
}

// FlagPercent reads PERF_FLAG_PCT: an integer from 1 to 500, and 20 for
// anything else.
func FlagPercent(s string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 1 && n <= 500 {
		return n
	}
	return 20
}

// Compare sets rec.Baseline from the baseline in dir for the run's dataset
// and hardware, flagging each metric more than pct per cent above the
// baseline's median.
func Compare(rec *Record, dir string, pct int) {
	b := &Baseline{Flags: []Flag{}}
	rec.Baseline = b
	switch {
	case rec.Outcome != Pass:
		b.Status = "not-comparable"
		return
	case rec.Dataset.Name == "" || rec.Dataset.Name == "empty":
		b.Status = "empty-dataset"
		return
	}
	path := filepath.Join(dir, rec.Dataset.Name, rec.Hardware+".json")
	data, err := os.ReadFile(path)
	var f baselineFile
	if err != nil || json.Unmarshal(data, &f) != nil {
		b.Status = "no-baseline"
		return
	}
	b.File, b.Release = path, f.Release
	if f.Dataset.Checksum != rec.Dataset.Checksum {
		b.Status = "different-dataset"
		return
	}
	b.Status = "compared"
	for _, s := range rec.Scenarios {
		now := scenarioMetrics(s)
		for _, bs := range f.Scenarios {
			if bs.Name != s.Name {
				continue
			}
			for k, m := range bs.Metrics {
				v, ok := now[k]
				if !ok || m.Median <= 0 {
					continue
				}
				if v*100 > m.Median*float64(100+pct) {
					b.Flags = append(b.Flags, Flag{Scenario: s.Name, Metric: k, Baseline: m.Median, Now: v,
						ChangePct: math.Round((v-m.Median)/m.Median*1000) / 10})
				}
			}
		}
	}
	sortFlags(b.Flags)
}

func sortFlags(fs []Flag) {
	for i := range fs {
		for j := i + 1; j < len(fs); j++ {
			if fs[j].Scenario < fs[i].Scenario || (fs[j].Scenario == fs[i].Scenario && fs[j].Metric < fs[i].Metric) {
				fs[i], fs[j] = fs[j], fs[i]
			}
		}
	}
}

// scenarioMetrics are the figures a baseline keeps, as perf/baseline names
// them.
func scenarioMetrics(s Scenario) map[string]float64 {
	out := map[string]float64{}
	for _, r := range s.Routes {
		if r.P95 != nil {
			out["p95_ms."+r.Route] = *r.P95
		}
	}
	if s.MemoryPeakMiB != nil {
		out["memory_peak_mib"] = *s.MemoryPeakMiB
	}
	if s.CPUMsPerRequest != nil {
		out["cpu_ms_per_request"] = *s.CPUMsPerRequest
	}
	if s.QueriesPerRequest != nil {
		out["queries_per_request"] = *s.QueriesPerRequest
	}
	return out
}

var notHardware = regexp.MustCompile(`[^a-z0-9.-]`)

// Hardware is the run's hardware class, <os>-<arch>-<cpus>cpu-<GiB>gib, with
// the memory perf.sh read (0 when it could not), or
// PERF_HARDWARE reduced to [a-z0-9.-] and 60 characters.
func Hardware(memGiB string) string {
	if v := os.Getenv("PERF_HARDWARE"); v != "" {
		v = notHardware.ReplaceAllString(v, "")
		if len(v) > 60 {
			v = v[:60]
		}
		if v != "" {
			return v
		}
	}
	gib, _ := strconv.ParseInt(memGiB, 10, 64)
	return fmt.Sprintf("%s-%s-%dcpu-%dgib", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), max(gib, 0))
}

// trim prints a number without trailing zeros.
func trim(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
