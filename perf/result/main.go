// Command result decides the outcome of a make perf run and writes its
// record, perf/out/result.json (docs/PERFORMANCE.md, "The result").
// scripts/perf.sh gathers the run's facts into a directory of KEY=VALUE
// files and calls it once at the end, whatever happened:
//
//	go run ./perf/result -facts <dir> -out perf/out/result.json
//
// It exits 0 for pass, 1 for fail, 2 for skipped and 3 for inconclusive, and
// make perf exits with the same code. A run is a pass only when every
// scenario ran, made requests, met every threshold its script declares and
// dropped no iterations, and the memory sampler and the profiler worked
// throughout. Anything it cannot confirm is inconclusive, never a pass.
//
// The record holds measurements and provenance only: no header, identity or
// setting from the app's environment.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Schema names the record's format.
const Schema = "backbar.perf/1"

// The outcomes, and the exit code for each.
const (
	Pass         = "pass"
	Fail         = "fail"
	Skipped      = "skipped"
	Inconclusive = "inconclusive"
)

var exitCodes = map[string]int{Pass: 0, Fail: 1, Skipped: 2, Inconclusive: 3}

// ExitCode is the exit code for an outcome. An outcome it does not know
// exits as inconclusive.
func ExitCode(outcome string) int {
	if c, ok := exitCodes[outcome]; ok {
		return c
	}
	return exitCodes[Inconclusive]
}

// k6's exit code when the run finished and a threshold was crossed.
const k6ThresholdsFailed = 99

// Record is perf/out/result.json.
type Record struct {
	Schema          string     `json:"schema"`
	Outcome         string     `json:"outcome"`
	Reason          string     `json:"reason"`
	StartedAt       string     `json:"started_at"`
	FinishedAt      string     `json:"finished_at"`
	Commit          string     `json:"commit"`
	Dirty           bool       `json:"dirty"`
	K6Version       string     `json:"k6_version"`
	GoVersion       string     `json:"go_version"`
	Machine         Machine    `json:"machine"`
	Hardware        string     `json:"hardware"`
	Dataset         Dataset    `json:"dataset"`
	MemoryAtRestMiB *float64   `json:"memory_at_rest_mib"`
	Scenarios       []Scenario `json:"scenarios"`
	Baseline        *Baseline  `json:"baseline,omitempty"`
}

// Machine is the computer the run used.
type Machine struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	CPUs int    `json:"cpus"`
}

// Dataset names the data the app held during the run: "empty", or a
// seeded dataset (make seed) with its plan, method and checksum.
type Dataset struct {
	Name     string   `json:"name"`
	Size     *float64 `json:"size,omitempty"`
	Seed     *float64 `json:"seed,omitempty"`
	Method   string   `json:"method,omitempty"`
	Checksum string   `json:"checksum,omitempty"`
}

// SQLite is what the database did during a scenario, from the perf build's
// /debug/sqlite read before and after it: numbers only.
type SQLite struct {
	Waits          int64 `json:"waits"`
	WaitMS         int64 `json:"wait_ms"`
	BusyRetries    int64 `json:"busy_retries"`
	SlowTx         int64 `json:"slow_tx"`
	LongestTxMS    int64 `json:"longest_tx_ms"`
	WALGrowthBytes int64 `json:"wal_growth_bytes"`
	Statements     int64 `json:"statements"`
}

// Scenario is one k6 script's run.
type Scenario struct {
	Name              string      `json:"name"`
	Outcome           string      `json:"outcome"`
	Reason            string      `json:"reason"`
	K6Exit            *int        `json:"k6_exit"`
	Requests          *float64    `json:"requests"`
	DroppedIterations *float64    `json:"dropped_iterations"`
	Routes            []Route     `json:"routes"`
	Thresholds        []Threshold `json:"thresholds"`
	MemoryPeakMiB     *float64    `json:"memory_peak_mib"`
	MemorySamples     int         `json:"memory_samples"`
	GoroutinesBefore  *int        `json:"goroutines_before"`
	GoroutinesAfter   *int        `json:"goroutines_after"`
	SQLite            *SQLite     `json:"sqlite"`
	CPUMsPerRequest   *float64    `json:"cpu_ms_per_request"`
	QueriesPerRequest *float64    `json:"queries_per_request"`
	processOK         bool
}

// Route is the response times of one route, in milliseconds.
type Route struct {
	Route string   `json:"route"`
	P50   *float64 `json:"p50_ms"`
	P95   *float64 `json:"p95_ms"`
	P99   *float64 `json:"p99_ms"`
}

// Threshold is one threshold the script declares, and whether the run met
// it. OK is null when the summary does not report it.
type Threshold struct {
	Metric     string `json:"metric"`
	Expression string `json:"expression"`
	OK         *bool  `json:"ok"`
}

func main() {
	facts := flag.String("facts", "", "the directory of facts scripts/perf.sh gathered")
	out := flag.String("out", "perf/out/result.json", "where to write the record")
	baselines := flag.String("baselines", "", "the directory of committed baselines to compare with")
	flag.Parse()
	rec := Build(*facts)
	if *baselines != "" {
		Compare(&rec, *baselines, FlagPercent(os.Getenv("PERF_FLAG_PCT")))
	}
	if err := Write(*out, rec); err != nil {
		fmt.Fprintln(os.Stderr, "perf result:", err)
		os.Exit(exitCodes[Inconclusive])
	}
	if rec.Baseline != nil {
		for _, f := range rec.Baseline.Flags {
			fmt.Printf("Slower than the baseline: %s %s %s → %s (+%.1f%%)\n", f.Scenario, f.Metric, trim(f.Baseline), trim(f.Now), f.ChangePct)
		}
	}
	fmt.Printf("make perf: %s. %s\n", rec.Outcome, rec.Reason)
	fmt.Printf("The record is %s.\n", *out)
	os.Exit(ExitCode(rec.Outcome))
}

// Write writes the record through a temporary file, so that a reader never
// sees half a record.
func Write(path string, rec Record) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rec); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Build reads the facts directory and decides the record. A missing or
// unreadable directory gives an inconclusive record, never a pass.
func Build(dir string) Record {
	rec := Record{
		Schema:    Schema,
		GoVersion: runtime.Version(),
		Machine:   Machine{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU()},
		Dataset:   Dataset{Name: "empty"},
		Scenarios: []Scenario{},
	}
	run, err := readFacts(filepath.Join(dir, "run.facts"))
	if err != nil {
		rec.Outcome, rec.Reason = Inconclusive, "The run's facts could not be read: "+err.Error()+"."
		return rec
	}
	rec.Hardware = Hardware(run["mem_gib"])
	rec.StartedAt = run["started_at"]
	rec.FinishedAt = run["finished_at"]
	rec.Commit = run["commit"]
	rec.Dirty = run["dirty"] == "true"
	rec.K6Version = run["k6_version"]
	datasetProblem := ""
	if name := run["dataset"]; name != "" && name != "empty" {
		rec.Dataset.Name = name
		rec.Dataset.Method = run["dataset_method"]
		rec.Dataset.Checksum = run["dataset_checksum"]
		if v, ok := number(run["dataset_size"]); ok {
			rec.Dataset.Size = &v
		}
		if v, ok := number(run["dataset_seed"]); ok {
			rec.Dataset.Seed = &v
		}
		if rec.Dataset.Size == nil || rec.Dataset.Seed == nil || rec.Dataset.Method == "" || !strings.HasPrefix(rec.Dataset.Checksum, "sha256:") {
			datasetProblem = "The dataset " + name + " is not fully recorded, so the run cannot show which data it used."
		}
	}
	if v, ok := number(run["rest_rss_kb"]); ok {
		mib := round(v / 1024)
		rec.MemoryAtRestMiB = &mib
	}

	if r := run["skip"]; r != "" {
		rec.Outcome, rec.Reason = Skipped, r
		return rec
	}

	names, bad := scenarioNames(run["scenarios"])
	if bad != "" {
		rec.Outcome, rec.Reason = Inconclusive, bad
		return rec
	}
	for _, name := range names {
		rec.Scenarios = append(rec.Scenarios, buildScenario(dir, name))
	}
	rec.Outcome, rec.Reason = decideRun(run, rec.Scenarios)
	if datasetProblem != "" && rec.Outcome == Pass {
		rec.Outcome, rec.Reason = Inconclusive, datasetProblem
	}
	return rec
}

// scenarioNames is the scenarios perf.sh meant to run, in order. Each must
// have reported; one that never did is inconclusive in buildScenario. The
// second result is the reason when a name is unusable.
func scenarioNames(list string) ([]string, string) {
	var names []string
	for _, n := range strings.Fields(list) {
		if !validName(n) {
			return nil, fmt.Sprintf("The scenario name %q is not one make perf can use.", n)
		}
		names = append(names, n)
	}
	return names, ""
}

func validName(n string) bool {
	if n == "" || n == "run" {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// decideRun combines the scenarios' outcomes. A failure is a finding and
// outranks an inconclusive scenario; anything unconfirmed outranks a pass.
func decideRun(run map[string]string, sc []Scenario) (string, string) {
	if r := run["inconclusive"]; r != "" && len(sc) == 0 {
		return Inconclusive, r
	}
	if len(sc) == 0 {
		// perf.sh records a skip itself; reaching here means the run
		// stopped before any scenario was planned.
		return Inconclusive, "No scenario ran, and make perf did not say why."
	}
	var failed, unsure []string
	for _, s := range sc {
		switch s.Outcome {
		case Fail:
			failed = append(failed, s.Name)
		case Pass:
		default:
			unsure = append(unsure, s.Name)
		}
	}
	switch {
	case len(failed) > 0:
		return Fail, "A scenario missed its thresholds: " + strings.Join(failed, ", ") + "."
	case run["inconclusive"] != "":
		return Inconclusive, run["inconclusive"]
	case len(unsure) > 0:
		return Inconclusive, "A scenario could not be measured: " + strings.Join(unsure, ", ") + "."
	}
	return Pass, fmt.Sprintf("Every scenario met its thresholds (%d of %d).", len(sc), len(sc))
}

func buildScenario(dir, name string) Scenario {
	s := Scenario{Name: name, Routes: []Route{}, Thresholds: []Threshold{}}
	f, err := readFacts(filepath.Join(dir, "scenario."+name+".facts"))
	if err != nil {
		s.Outcome, s.Reason = Inconclusive, "The scenario did not report: "+err.Error()+"."
		return s
	}
	if v, err := strconv.Atoi(f["k6_exit"]); err == nil {
		s.K6Exit = &v
	}
	if v, err := strconv.Atoi(f["goroutines_before"]); err == nil {
		s.GoroutinesBefore = &v
	}
	if v, err := strconv.Atoi(f["goroutines_after"]); err == nil {
		s.GoroutinesAfter = &v
	}
	if peak, n, err := readSamples(filepath.Join(dir, "scenario."+name+".rss")); err == nil {
		s.MemorySamples = n
		if n > 0 {
			mib := round(peak / 1024)
			s.MemoryPeakMiB = &mib
		}
	}

	before, berr := readSQLite(filepath.Join(dir, "scenario."+name+".sqlite_before.json"))
	after, aerr := readSQLite(filepath.Join(dir, "scenario."+name+".sqlite_after.json"))
	if berr == nil && aerr == nil {
		s.SQLite = &SQLite{
			Waits:          after["waits"] - before["waits"],
			WaitMS:         after["wait_ms"] - before["wait_ms"],
			BusyRetries:    after["busy_retries"] - before["busy_retries"],
			SlowTx:         after["slow_tx"] - before["slow_tx"],
			LongestTxMS:    after["longest_tx_ms"],
			WALGrowthBytes: after["wal_bytes"] - before["wal_bytes"],
			Statements:     after["statements"] - before["statements"],
		}
	}
	pBefore, perr1 := readCPU(filepath.Join(dir, "scenario."+name+".process_before.json"))
	pAfter, perr2 := readCPU(filepath.Join(dir, "scenario."+name+".process_after.json"))
	s.processOK = perr1 == nil && perr2 == nil

	declared, derr := readDeclared(filepath.Join(dir, "scenario."+name+".thresholds.json"))
	summary, serr := readSummary(filepath.Join(dir, "scenario."+name+".summary.json"))
	if serr == nil {
		s.Requests = metricValue(summary, "http_reqs", "count")
		s.DroppedIterations = metricValue(summary, "dropped_iterations", "count")
		s.Routes = routes(summary)
	}
	if derr == nil {
		s.Thresholds = thresholds(declared, summary)
	}
	if s.processOK {
		s.CPUMsPerRequest = perRequest(pAfter-pBefore, s.Requests)
	}
	if s.SQLite != nil {
		s.QueriesPerRequest = perRequest(float64(s.SQLite.Statements), s.Requests)
	}
	s.Outcome, s.Reason = decideScenario(f, s, derr, serr)
	return s
}

// decideScenario applies the rules in docs/PERFORMANCE.md, "The result".
func decideScenario(f map[string]string, s Scenario, derr, serr error) (string, string) {
	if r := f["inconclusive"]; r != "" {
		return Inconclusive, r
	}
	if s.K6Exit == nil {
		return Inconclusive, "k6's exit code was not recorded."
	}
	if *s.K6Exit != 0 && *s.K6Exit != k6ThresholdsFailed {
		return Inconclusive, fmt.Sprintf("k6 stopped with exit code %d, so the run did not finish.", *s.K6Exit)
	}
	if derr != nil {
		return Inconclusive, "The script's declared thresholds could not be read: " + derr.Error() + "."
	}
	if len(s.Thresholds) == 0 {
		return Inconclusive, "The script declares no thresholds, so nothing can pass."
	}
	if serr != nil {
		return Inconclusive, "k6's summary could not be read: " + serr.Error() + "."
	}
	if s.Requests == nil || *s.Requests < 1 {
		return Inconclusive, "The scenario made no requests."
	}
	if s.DroppedIterations == nil {
		return Inconclusive, "k6's summary does not report dropped iterations."
	}
	if s.MemorySamples == 0 {
		return Inconclusive, "The memory sampler took no samples."
	}
	if s.GoroutinesBefore == nil || s.GoroutinesAfter == nil {
		return Inconclusive, "The profiler did not report the app's goroutines."
	}
	if f["profile"] != "ok" {
		return Inconclusive, "The profiler did not record the scenario."
	}
	var missed, absent []string
	for _, t := range s.Thresholds {
		switch {
		case t.OK == nil:
			absent = append(absent, t.Metric+" "+t.Expression)
		case !*t.OK:
			missed = append(missed, t.Metric+" "+t.Expression)
		}
	}
	if len(missed) > 0 {
		return Fail, "Missed: " + strings.Join(missed, "; ") + "."
	}
	if *s.DroppedIterations > 0 {
		return Fail, fmt.Sprintf("k6 dropped %v iterations because the app could not keep up.", *s.DroppedIterations)
	}
	// A missed threshold is a finding even without the counters; a pass
	// needs them.
	if s.SQLite == nil {
		return Inconclusive, "The database's counters were not read before and after the scenario."
	}
	if !s.processOK {
		return Inconclusive, "The app's processor time was not read before and after the scenario."
	}
	if len(absent) > 0 {
		return Inconclusive, "k6's summary does not report: " + strings.Join(absent, "; ") + "."
	}
	if *s.K6Exit == k6ThresholdsFailed {
		return Inconclusive, "k6 reported a missed threshold that its summary does not show."
	}
	return Pass, "Every threshold was met."
}

// summary is the part of k6's --summary-export that the record uses.
type summary struct {
	Metrics map[string]map[string]json.RawMessage `json:"metrics"`
}

func readSummary(path string) (summary, error) {
	var s summary
	b, err := os.ReadFile(path)
	if err != nil {
		return s, errors.New("it is missing")
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, errors.New("it is not valid JSON")
	}
	if s.Metrics == nil {
		return s, errors.New("it holds no metrics")
	}
	return s, nil
}

func metricValue(s summary, metric, field string) *float64 {
	raw, ok := s.Metrics[metric][field]
	if !ok {
		return nil
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// routes reports every route-tagged duration the summary holds. k6 keeps a
// sub-metric only when a threshold names it, so each route's script
// declares one.
func routes(s summary) []Route {
	var out []Route
	const prefix, suffix = "http_req_duration{route:", "}"
	for name := range s.Metrics {
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		r := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
		out = append(out, Route{
			Route: r,
			P50:   metricValue(s, name, "med"),
			P95:   metricValue(s, name, "p(95)"),
			P99:   metricValue(s, name, "p(99)"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Route < out[j].Route })
	if out == nil {
		out = []Route{}
	}
	return out
}

// sqliteKeys are the numbers /debug/sqlite reports. Anything else in the
// answer is ignored, and never reaches the record.
var sqliteKeys = []string{"waits", "wait_ms", "busy_retries", "slow_tx", "longest_tx_ms", "wal_bytes", "statements"}

// readCPU reads the process's CPU time in milliseconds from a
// /debug/process reading. Anything else in the answer is ignored.
func readCPU(path string) (float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, errors.New("the reading is missing")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return 0, errors.New("the reading is not JSON")
	}
	var v float64
	if json.Unmarshal(raw["cpu_ms"], &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, errors.New("the reading has no number for cpu_ms")
	}
	return v, nil
}

// perRequest is total over requests, to two decimals.
func perRequest(total float64, requests *float64) *float64 {
	if requests == nil || *requests <= 0 {
		return nil
	}
	v := math.Round(total / *requests * 100) / 100
	return &v
}

func readSQLite(path string) (map[string]int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("the reading is missing")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, errors.New("the reading is not JSON")
	}
	out := map[string]int64{}
	for _, k := range sqliteKeys {
		var v int64
		if json.Unmarshal(raw[k], &v) != nil {
			return nil, fmt.Errorf("the reading has no number for %s", k)
		}
		out[k] = v
	}
	return out, nil
}

// readDeclared reads the thresholds the script declares, from k6 inspect,
// so that a threshold missing from the summary is noticed rather than
// skipped.
func readDeclared(path string) (map[string][]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("they are missing")
	}
	var v struct {
		Thresholds map[string][]json.RawMessage `json:"thresholds"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, errors.New("they are not valid JSON")
	}
	out := map[string][]string{}
	for metric, list := range v.Thresholds {
		for _, raw := range list {
			// A threshold is a string, or an object with a "threshold" field.
			var expr string
			if json.Unmarshal(raw, &expr) != nil {
				var o struct {
					Threshold string `json:"threshold"`
				}
				if json.Unmarshal(raw, &o) != nil || o.Threshold == "" {
					return nil, fmt.Errorf("a threshold on %s is not one make perf understands", metric)
				}
				expr = o.Threshold
			}
			out[metric] = append(out[metric], expr)
		}
	}
	return out, nil
}

// thresholds pairs each declared threshold with the summary's verdict. In
// k6's summary export a threshold's value is true when it was crossed.
func thresholds(declared map[string][]string, s summary) []Threshold {
	out := []Threshold{}
	for metric, exprs := range declared {
		var verdicts map[string]bool
		if raw, ok := s.Metrics[metric]["thresholds"]; ok {
			_ = json.Unmarshal(raw, &verdicts)
		}
		for _, e := range exprs {
			t := Threshold{Metric: metric, Expression: e}
			if crossed, ok := verdicts[e]; ok {
				met := !crossed
				t.OK = &met
			}
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Metric != out[j].Metric {
			return out[i].Metric < out[j].Metric
		}
		return out[i].Expression < out[j].Expression
	})
	return out
}

// readSamples reads the memory sampler's file, one resident size in
// kilobytes per line, and returns the peak and the number of samples.
func readSamples(path string) (float64, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	var peak float64
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		v, ok := number(strings.TrimSpace(sc.Text()))
		if !ok || v <= 0 {
			continue
		}
		n++
		peak = math.Max(peak, v)
	}
	return peak, n, sc.Err()
}

// readFacts reads a KEY=VALUE file. A later line replaces an earlier one.
func readFacts(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("the file is missing")
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && k != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, sc.Err()
}

func number(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func round(v float64) float64 { return math.Round(v*10) / 10 }
