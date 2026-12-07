// Command baseline turns make perf records into a versioned baseline, or
// reports how much they vary (docs/PERFORMANCE.md, "Baselines").
//
//	go run ./perf/baseline make -out FILE [-release R] result1.json result2.json result3.json …
//	go run ./perf/baseline variance result1.json result2.json result3.json …
//
// Both need at least three records that passed on the same seeded dataset,
// hardware class, commit, scenarios and routes. make writes the baseline
// file; variance prints each metric's median, minimum, maximum and
// coefficient of variation and writes perf/out/variance.json. Nothing is
// written when the records cannot be combined.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const schema = "backbar.perf-baseline/1"

// record is the part of perf/out/result.json a baseline reads.
type record struct {
	Outcome   string     `json:"outcome"`
	Commit    string     `json:"commit"`
	K6Version string     `json:"k6_version"`
	GoVersion string     `json:"go_version"`
	Hardware  string     `json:"hardware"`
	Dataset   dataset    `json:"dataset"`
	Scenarios []scenario `json:"scenarios"`
}

type dataset struct {
	Name     string   `json:"name"`
	Size     *float64 `json:"size,omitempty"`
	Seed     *float64 `json:"seed,omitempty"`
	Checksum string   `json:"checksum,omitempty"`
}

type scenario struct {
	Name              string   `json:"name"`
	Routes            []route  `json:"routes"`
	MemoryPeakMiB     *float64 `json:"memory_peak_mib"`
	CPUMsPerRequest   *float64 `json:"cpu_ms_per_request"`
	QueriesPerRequest *float64 `json:"queries_per_request"`
}

type route struct {
	Route string   `json:"route"`
	P95   *float64 `json:"p95_ms"`
}

// Stat is one metric across the runs.
type Stat struct {
	Median float64 `json:"median"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	CV     float64 `json:"cv"`
}

type outScenario struct {
	Name    string          `json:"name"`
	Metrics map[string]Stat `json:"metrics"`
}

type baseline struct {
	Schema    string        `json:"schema"`
	Release   string        `json:"release"`
	Commit    string        `json:"commit"`
	Dataset   dataset       `json:"dataset"`
	Hardware  string        `json:"hardware"`
	K6Version string        `json:"k6_version"`
	GoVersion string        `json:"go_version"`
	Runs      int           `json:"runs"`
	CreatedAt string        `json:"created_at"`
	Scenarios []outScenario `json:"scenarios"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "make":
		fs := flag.NewFlagSet("make", flag.ExitOnError)
		out := fs.String("out", "", "the baseline file to write")
		release := fs.String("release", "", "the release the baseline belongs to, such as v0.3.0 (default main@<commit>)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			err = errors.New("make needs -out")
			break
		}
		err = makeBaseline(*out, *release, fs.Args())
	case "variance":
		err = variance(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "perf baseline:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: baseline make -out FILE [-release R] RESULT… | baseline variance RESULT…")
	os.Exit(2)
}

func makeBaseline(out, release string, paths []string) error {
	b, err := aggregate(paths)
	if err != nil {
		return err
	}
	if release == "" {
		release = "main@" + b.Commit[:min(12, len(b.Commit))]
	}
	b.Release = release
	return write(out, b)
}

func variance(paths []string) error {
	b, err := aggregate(paths)
	if err != nil {
		return err
	}
	b.Release = "variance"
	fmt.Printf("%-30s %-28s %10s %10s %10s %7s\n", "scenario", "metric", "median", "min", "max", "cv")
	for _, s := range b.Scenarios {
		keys := make([]string, 0, len(s.Metrics))
		for k := range s.Metrics {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m := s.Metrics[k]
			fmt.Printf("%-30s %-28s %10.2f %10.2f %10.2f %7.3f\n", s.Name, k, m.Median, m.Min, m.Max, m.CV)
		}
	}
	return write(filepath.Join("perf", "out", "variance.json"), b)
}

func write(path string, b baseline) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// aggregate reads the records, checks they can be combined, and works out
// each metric's statistics.
func aggregate(paths []string) (baseline, error) {
	if len(paths) < 3 {
		return baseline{}, fmt.Errorf("a baseline needs at least three runs, and %d were given", len(paths))
	}
	var recs []record
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return baseline{}, fmt.Errorf("%s cannot be read", filepath.Base(p))
		}
		var r record
		if err := json.Unmarshal(data, &r); err != nil {
			return baseline{}, fmt.Errorf("%s is not a make perf record", filepath.Base(p))
		}
		if r.Outcome != "pass" {
			return baseline{}, fmt.Errorf("%s did not pass (%s); only passing runs make a baseline", filepath.Base(p), r.Outcome)
		}
		if r.Dataset.Name == "" || r.Dataset.Name == "empty" || r.Dataset.Checksum == "" {
			return baseline{}, fmt.Errorf("%s ran on the empty database; run make perf DATA=10k", filepath.Base(p))
		}
		recs = append(recs, r)
	}
	first := recs[0]
	for i, r := range recs[1:] {
		name := filepath.Base(paths[i+1])
		switch {
		case r.Dataset.Name != first.Dataset.Name || r.Dataset.Checksum != first.Dataset.Checksum:
			return baseline{}, fmt.Errorf("%s ran on a different dataset", name)
		case r.Hardware != first.Hardware:
			return baseline{}, fmt.Errorf("%s ran on different hardware (%s, not %s)", name, r.Hardware, first.Hardware)
		case r.Commit != first.Commit:
			return baseline{}, fmt.Errorf("%s measured a different commit", name)
		case shape(r) != shape(first):
			return baseline{}, fmt.Errorf("%s has different scenarios or routes", name)
		}
	}

	b := baseline{
		Schema: schema, Commit: first.Commit, Dataset: first.Dataset, Hardware: first.Hardware,
		K6Version: first.K6Version, GoVersion: first.GoVersion, Runs: len(recs),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for si, s := range first.Scenarios {
		values := map[string][]float64{}
		for _, r := range recs {
			for k, v := range metrics(r.Scenarios[si]) {
				values[k] = append(values[k], v)
			}
		}
		out := outScenario{Name: s.Name, Metrics: map[string]Stat{}}
		for k, vs := range values {
			if len(vs) != len(recs) {
				return baseline{}, fmt.Errorf("the metric %s of %s is missing from a run", k, s.Name)
			}
			out.Metrics[k] = stats(vs)
		}
		b.Scenarios = append(b.Scenarios, out)
	}
	return b, nil
}

// shape names a record's scenarios and routes, to compare runs.
func shape(r record) string {
	var parts []string
	for _, s := range r.Scenarios {
		var routes []string
		for _, rt := range s.Routes {
			routes = append(routes, rt.Route)
		}
		sort.Strings(routes)
		parts = append(parts, s.Name+":"+strings.Join(routes, ","))
	}
	return strings.Join(parts, ";")
}

// metrics are the figures a baseline keeps for a scenario.
func metrics(s scenario) map[string]float64 {
	out := map[string]float64{}
	for _, rt := range s.Routes {
		if rt.P95 != nil {
			out["p95_ms."+rt.Route] = *rt.P95
		}
	}
	for k, v := range map[string]*float64{
		"memory_peak_mib": s.MemoryPeakMiB, "cpu_ms_per_request": s.CPUMsPerRequest, "queries_per_request": s.QueriesPerRequest,
	} {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

// stats are the median, the extremes and the coefficient of variation
// (population standard deviation over the mean, 0 when the mean is 0).
func stats(vs []float64) Stat {
	s := append([]float64(nil), vs...)
	sort.Float64s(s)
	n := len(s)
	median := s[n/2]
	if n%2 == 0 {
		median = (s[n/2-1] + s[n/2]) / 2
	}
	mean := 0.0
	for _, v := range s {
		mean += v
	}
	mean /= float64(n)
	cv := 0.0
	if mean != 0 {
		ss := 0.0
		for _, v := range s {
			ss += (v - mean) * (v - mean)
		}
		cv = math.Round(math.Sqrt(ss/float64(n))/math.Abs(mean)*1000) / 1000
	}
	return Stat{Median: median, Min: s[0], Max: s[n-1], CV: cv}
}
