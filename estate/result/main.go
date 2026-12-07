// Command result decides the outcome of a make estate or make estate-fit
// run and writes its record, estate/out/result.json (docs/PERFORMANCE.md,
// "The estate on one small server"). scripts/estate.sh gathers the run's
// facts into a directory and calls it once at the end, whatever happened:
//
//	go run ./estate/result -facts <dir> -out estate/out/result.json
//	go run ./estate/result -facts <dir> -check mixed.6   (exit 0 when that phase passed)
//
// It exits 0 for pass, 1 for fail, 2 for skipped and 3 for inconclusive. A
// run is a pass only when every phase ran, was measured and passed. The
// record holds measurements and provenance only: no header, address or
// setting from a container's environment.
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
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Schema names the record's format.
const Schema = "backbar.estate/1"

// The outcomes.
const (
	Pass         = "pass"
	Fail         = "fail"
	Skipped      = "skipped"
	Inconclusive = "inconclusive"
)

var exitCodes = map[string]int{Pass: 0, Fail: 1, Skipped: 2, Inconclusive: 3}

// ExitCode is the exit code for an outcome; an unknown outcome is
// inconclusive.
func ExitCode(outcome string) int {
	if c, ok := exitCodes[outcome]; ok {
		return c
	}
	return exitCodes[Inconclusive]
}

// The pass rules (docs/PERFORMANCE.md).
const (
	maxP95MS       = 200.0
	maxErrorRate   = 0.01
	maxNoisyRatio  = 3.0
	k6Thresholds   = 99
	estatePhases   = "idle mixed noisy"
	hostOverhead   = 77
	maintenancePk  = 111
	hostOverheadSo = `vps-base-template docs/03-provisioning-a-server.md, "The 512 MB floor, measured" (6 December 2026): the host at rest used about 225 MB, of which Docker and containerd held about 110 MB and the measured containers (Caddy 11, the gateway 12, ntfy 11 and the app about 4 MB) 38 MB, all of which the box already counts, leaving 77 MiB; the nightly host apply peaked at 336 MB, 111 MiB above rest`
)

// Record is estate/out/result.json.
type Record struct {
	Schema        string            `json:"schema"`
	Outcome       string            `json:"outcome"`
	Reason        string            `json:"reason"`
	StartedAt     string            `json:"started_at"`
	FinishedAt    string            `json:"finished_at"`
	Commit        string            `json:"commit"`
	Dirty         bool              `json:"dirty"`
	Hardware      string            `json:"hardware"`
	DockerVersion string            `json:"docker_version"`
	K6Version     string            `json:"k6_version"`
	Images        map[string]string `json:"images"`
	Box           Box               `json:"box"`
	Dataset       *Dataset          `json:"dataset"`
	Apps          int               `json:"apps"`
	AuthChain     string            `json:"auth_chain"`
	AuthReason    string            `json:"auth_chain_reason"`
	Phases        map[string]any    `json:"phases"`
	Fit           *Fit              `json:"fit"`
	HostOverhead  HostOverhead      `json:"host_overhead"`
}

// Box is the container that stands in for the server.
type Box struct {
	Name      string  `json:"name"`
	MemoryMiB float64 `json:"memory_mib"`
	CPUs      float64 `json:"cpus"`
}

// Dataset is the seeded data each app held.
type Dataset struct {
	Name     string  `json:"name"`
	Size     float64 `json:"size"`
	Seed     float64 `json:"seed"`
	Checksum string  `json:"checksum"`
}

// HostOverhead is what a real server's host takes outside the box, from
// Machine's measurement, cited.
type HostOverhead struct {
	RestMiB            float64 `json:"rest_mib"`
	MaintenancePeakMiB float64 `json:"maintenance_peak_mib"`
	Source             string  `json:"source"`
}

// Fit is how many apps fit, measured in the box and worked out for a real
// 512 MB server.
type Fit struct {
	Tried                      []int    `json:"tried"`
	InBox                      int      `json:"in_box"`
	OnReal512                  *int     `json:"on_real_512"`
	OnReal512DuringMaintenance *int     `json:"on_real_512_during_maintenance"`
	RealThresholdMiB           *float64 `json:"real_threshold_mib"`
	MaintenanceThresholdMiB    *float64 `json:"maintenance_threshold_mib"`
}

// Idle is the footprint at rest.
type Idle struct {
	Outcome       string             `json:"outcome"`
	Reason        string             `json:"reason"`
	BoxMemoryMiB  *float64           `json:"box_memory_mib"`
	BoxWorkingSet *float64           `json:"box_working_set_mib"`
	ContainersMiB map[string]float64 `json:"containers_mib"`
}

// Load is a phase under load.
type Load struct {
	Outcome           string             `json:"outcome"`
	Reason            string             `json:"reason"`
	Requests          *float64           `json:"requests"`
	P95MS             *float64           `json:"p95_ms"`
	P99MS             *float64           `json:"p99_ms"`
	P95ByApp          map[string]float64 `json:"p95_ms_by_app"`
	ErrorRate         *float64           `json:"error_rate"`
	DroppedIterations *float64           `json:"dropped_iterations"`
	BoxMemoryPeakMiB  *float64           `json:"box_memory_peak_mib"`
	BoxWorkingSetPeak *float64           `json:"box_working_set_peak_mib"`
	WorkingSetSamples int                `json:"box_working_set_samples"`
	OOMKills          int                `json:"oom_kills"`
	BoxOOMKills       int                `json:"box_oom_kills"`
	P95RatioByApp     map[string]float64 `json:"p95_ratio_by_app,omitempty"`
	App1_503Share     *float64           `json:"app1_503_share,omitempty"`
}

func main() {
	facts := flag.String("facts", "", "the directory of facts scripts/estate.sh gathered")
	out := flag.String("out", "estate/out/result.json", "where to write the record")
	check := flag.String("check", "", "report only whether this phase passed, by exit code")
	flag.Parse()
	if *check != "" {
		run, _ := readFacts(filepath.Join(*facts, "run.facts"))
		boxMiB, _ := number(run["box_memory_mib"])
		p := loadPhase(*facts, *check, boxMiB)
		fmt.Printf("%s: %s. %s\n", *check, p.Outcome, p.Reason)
		os.Exit(ExitCode(p.Outcome))
	}
	rec := Build(*facts)
	if err := Write(*out, rec); err != nil {
		fmt.Fprintln(os.Stderr, "estate result:", err)
		os.Exit(exitCodes[Inconclusive])
	}
	fmt.Printf("make estate: %s. %s\n", rec.Outcome, rec.Reason)
	fmt.Printf("The record is %s.\n", *out)
	os.Exit(ExitCode(rec.Outcome))
}

// Write writes the record through a temporary file.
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
	if err := os.WriteFile(path+".tmp", buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Build reads the facts directory and decides the record.
func Build(dir string) Record {
	rec := Record{
		Schema: Schema, Images: map[string]string{}, Phases: nil, AuthChain: "not-measured",
		HostOverhead: HostOverhead{RestMiB: hostOverhead, MaintenancePeakMiB: maintenancePk, Source: hostOverheadSo},
	}
	run, err := readFacts(filepath.Join(dir, "run.facts"))
	if err != nil {
		rec.Outcome, rec.Reason = Inconclusive, "The run's facts could not be read."
		rec.Hardware = hardware("")
		return rec
	}
	rec.StartedAt, rec.FinishedAt = run["started_at"], run["finished_at"]
	rec.Commit, rec.Dirty = clean(run["commit"]), run["dirty"] == "true"
	rec.Hardware = hardware(run["mem_gib"])
	rec.DockerVersion, rec.K6Version = clean(run["docker_version"]), clean(run["k6_version"])
	for _, k := range []string{"caddy", "interlock", "app"} {
		rec.Images[k] = clean(run["image_"+k])
	}
	rec.Box.Name = clean(run["box"])
	rec.Box.MemoryMiB, _ = number(run["box_memory_mib"])
	rec.Box.CPUs, _ = number(run["box_cpus"])
	if n, err := strconv.Atoi(run["apps"]); err == nil {
		rec.Apps = n
	}
	if v := run["auth_chain"]; v != "" {
		rec.AuthChain = clean(v)
	}
	rec.AuthReason = sentence(run["auth_chain_reason"])
	if run["dataset"] != "" {
		size, _ := number(run["dataset_size"])
		seed, _ := number(run["dataset_seed"])
		rec.Dataset = &Dataset{Name: clean(run["dataset"]), Size: size, Seed: seed, Checksum: clean(run["dataset_checksum"])}
	}

	if r := run["skip"]; r != "" {
		rec.Outcome, rec.Reason = Skipped, sentence(r)
		return rec
	}
	if strings.TrimSpace(run["fit"]) != "" {
		buildFit(&rec, dir, run)
	} else {
		buildEstate(&rec, dir, run)
	}
	if r := run["interrupted"]; r != "" && rec.Outcome != Fail {
		rec.Outcome, rec.Reason = Inconclusive, sentence(r)
	} else if r := run["interrupted"]; r != "" {
		rec.Reason += " The run was also interrupted."
	}
	if run["interlock_not_started"] == "true" && rec.Outcome == Pass {
		rec.Outcome, rec.Reason = Inconclusive, "The gateway did not start, so the estate was smaller than the benchmark describes."
	}
	if r := run["inconclusive"]; r != "" && rec.Outcome == Pass {
		rec.Outcome, rec.Reason = Inconclusive, sentence(r)
	}
	return rec
}

func buildEstate(rec *Record, dir string, run map[string]string) {
	ran := map[string]bool{}
	for _, p := range strings.Fields(run["phases"]) {
		ran[p] = true
	}
	rec.Phases = map[string]any{"idle": nil, "mixed": nil, "noisy": nil}
	var failed, unsure []string
	note := func(name, outcome string) {
		switch outcome {
		case Fail:
			failed = append(failed, name)
		case Pass:
		default:
			unsure = append(unsure, name)
		}
	}
	for _, name := range strings.Fields(estatePhases) {
		if !ran[name] {
			unsure = append(unsure, name+" (never ran)")
			continue
		}
		if name == "idle" {
			p := idlePhase(dir)
			rec.Phases[name] = p
			note(name, p.Outcome)
			continue
		}
		var p Load
		if name == "noisy" {
			p = noisyPhase(dir, rec.Box.MemoryMiB)
		} else {
			p = loadPhase(dir, name, rec.Box.MemoryMiB)
		}
		rec.Phases[name] = p
		note(name, p.Outcome)
	}
	switch {
	case len(failed) > 0:
		rec.Outcome, rec.Reason = Fail, "A phase missed its pass rule: "+strings.Join(failed, ", ")+"."
	case len(unsure) > 0:
		rec.Outcome, rec.Reason = Inconclusive, "A phase could not be measured: "+strings.Join(unsure, ", ")+"."
	default:
		rec.Outcome, rec.Reason = Pass, "Every phase ran and met its pass rule."
	}
}

func buildFit(rec *Record, dir string, run map[string]string) {
	f := &Fit{}
	for _, s := range strings.Fields(run["fit"]) {
		if n, err := strconv.Atoi(s); err == nil {
			f.Tried = append(f.Tried, n)
		}
	}
	rec.Phases = map[string]any{}
	small := rec.Box.Name == "small" && rec.Box.MemoryMiB == 512
	realLimit, maintLimit := 512.0-hostOverhead, 512.0-hostOverhead-maintenancePk
	if small {
		f.RealThresholdMiB, f.MaintenanceThresholdMiB = &realLimit, &maintLimit
		zero1, zero2 := 0, 0
		f.OnReal512, f.OnReal512DuringMaintenance = &zero1, &zero2
	}
	unsure := ""
	for _, n := range f.Tried {
		name := fmt.Sprintf("mixed.%d", n)
		p := loadPhase(dir, name, rec.Box.MemoryMiB)
		rec.Phases[name] = p
		if p.Outcome == Inconclusive {
			unsure = name
			break
		}
		if p.Outcome != Pass {
			break
		}
		f.InBox = n
		if small && p.BoxWorkingSetPeak != nil {
			if *p.BoxWorkingSetPeak <= realLimit {
				*f.OnReal512 = n
			}
			if *p.BoxWorkingSetPeak <= maintLimit {
				*f.OnReal512DuringMaintenance = n
			}
		}
	}
	rec.Fit = f
	if unsure != "" {
		rec.Outcome, rec.Reason = Inconclusive, "The fit stopped because "+unsure+" could not be measured; the answers count only the runs before it."
		return
	}
	rec.Outcome = Pass
	rec.Reason = fmt.Sprintf("%d apps fit in the box", f.InBox)
	if small {
		rec.Reason += fmt.Sprintf(", %d on a real 512 MB server and %d while its nightly maintenance runs", *f.OnReal512, *f.OnReal512DuringMaintenance)
	}
	rec.Reason += "."
}

func idlePhase(dir string) Idle {
	p := Idle{ContainersMiB: map[string]float64{}}
	f, err := readFacts(filepath.Join(dir, "phase.idle.facts"))
	if err != nil {
		p.Outcome, p.Reason = Inconclusive, "The idle phase did not report."
		return p
	}
	if v, ok := number(f["box_memory_current_mib"]); ok {
		p.BoxMemoryMiB = &v
	}
	if v, ok := number(f["box_working_set_mib"]); ok {
		p.BoxWorkingSet = &v
	}
	for k, v := range f {
		if name, ok := strings.CutPrefix(k, "container_memory_mib."); ok && nameRe.MatchString(name) {
			if n, ok := number(v); ok {
				p.ContainersMiB[name] = n
			}
		}
	}
	switch {
	case f["inconclusive"] != "":
		p.Outcome, p.Reason = Inconclusive, sentence(f["inconclusive"])
	case f["box_oom_killed"] == "true":
		p.Outcome, p.Reason = Inconclusive, "The box itself was killed for running out of memory."
	case p.BoxMemoryMiB == nil:
		p.Outcome, p.Reason = Inconclusive, "The box's memory was not read at rest."
	default:
		p.Outcome, p.Reason = Pass, "Measured at rest."
	}
	return p
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,40}$`)

// loadPhase reads a phase under load and applies the mixed pass rule.
func loadPhase(dir, name string, boxMiB float64) Load {
	p, f, s, ok := readLoad(dir, name)
	if !ok {
		return p
	}
	if why := unmeasured(p, f, s); why != "" {
		p.Outcome, p.Reason = Inconclusive, why
		return p
	}
	k6, _ := strconv.Atoi(f["k6_exit"])
	var missed []string
	if *p.P95MS >= maxP95MS {
		missed = append(missed, fmt.Sprintf("p95 %.1f ms is not under %.0f ms", *p.P95MS, maxP95MS))
	}
	if *p.ErrorRate >= maxErrorRate {
		missed = append(missed, fmt.Sprintf("%.2f%% of requests failed", *p.ErrorRate*100))
	}
	if *p.DroppedIterations > 0 {
		missed = append(missed, fmt.Sprintf("k6 dropped %v visits", *p.DroppedIterations))
	}
	if p.OOMKills > 0 {
		missed = append(missed, fmt.Sprintf("%d containers were killed for running out of memory", p.OOMKills))
	}
	if boxMiB > 0 && *p.BoxWorkingSetPeak >= boxMiB {
		missed = append(missed, fmt.Sprintf("the box's working set peaked at %.1f MiB, its whole limit", *p.BoxWorkingSetPeak))
	}
	if p.BoxOOMKills > 0 {
		missed = append(missed, fmt.Sprintf("the kernel killed %d processes in the box for want of memory", p.BoxOOMKills))
	}
	if k6 == k6Thresholds && len(missed) == 0 {
		missed = append(missed, "k6 reported a missed threshold")
	}
	if len(missed) > 0 {
		p.Outcome, p.Reason = Fail, strings.Join(missed, "; ")+"."
		return p
	}
	p.Outcome, p.Reason = Pass, "Every pass rule was met."
	return p
}

// noisyPhase reads the noisy phase: the other apps' p95 against their
// mixed p95, and app-1's shedding.
func noisyPhase(dir string, boxMiB float64) Load {
	p, f, s, ok := readLoad(dir, "noisy")
	if !ok {
		return p
	}
	if why := unmeasured(p, f, s); why != "" {
		p.Outcome, p.Reason = Inconclusive, why
		return p
	}
	mixed, err := readSummary(filepath.Join(dir, "phase.mixed.summary.json"))
	if err != nil {
		p.Outcome, p.Reason = Inconclusive, "The mixed phase's figures, which the noisy phase is compared with, could not be read."
		return p
	}
	before := byApp(mixed, "http_req_duration", "p(95)")
	p.P95RatioByApp = map[string]float64{}
	var missed []string
	for app, now := range p.P95ByApp {
		if app == "app-1" {
			continue
		}
		was, ok := before[app]
		if !ok || was <= 0 {
			p.Outcome, p.Reason = Inconclusive, "The mixed phase has no p95 for "+app+"."
			return p
		}
		r := math.Round(now/was*1000) / 1000
		p.P95RatioByApp[app] = r
		if r > maxNoisyRatio {
			missed = append(missed, fmt.Sprintf("%s slowed to %.2f times its p95", app, r))
		}
	}
	for app, e := range byApp(s, "http_req_failed", "value") {
		if app != "app-1" && e > 0 {
			missed = append(missed, fmt.Sprintf("%s had errors while app-1 was saturated", app))
		}
	}
	total, _ := metric(s, "http_reqs{app:app-1}", "count")
	shed, _ := metric(s, "http_reqs{app:app-1,status:503}", "count")
	if total > 0 {
		v := math.Round(shed/total*1000) / 1000
		p.App1_503Share = &v
	}
	if p.OOMKills > 0 {
		missed = append(missed, fmt.Sprintf("%d containers were killed for running out of memory", p.OOMKills))
	}
	if boxMiB > 0 && *p.BoxWorkingSetPeak >= boxMiB {
		missed = append(missed, "the box's working set reached its whole limit")
	}
	if p.BoxOOMKills > 0 {
		missed = append(missed, fmt.Sprintf("the kernel killed %d processes in the box for want of memory", p.BoxOOMKills))
	}
	sort.Strings(missed)
	if len(missed) > 0 {
		p.Outcome, p.Reason = Fail, strings.Join(missed, "; ")+"."
		return p
	}
	p.Outcome, p.Reason = Pass, "The other apps kept their pace while app-1 was saturated."
	return p
}

// readLoad reads a phase's facts and k6 summary into a Load.
func readLoad(dir, name string) (Load, map[string]string, summary, bool) {
	p := Load{P95ByApp: map[string]float64{}}
	f, err := readFacts(filepath.Join(dir, "phase."+name+".facts"))
	if err != nil {
		p.Outcome, p.Reason = Inconclusive, "The "+name+" phase did not report."
		return p, nil, summary{}, false
	}
	if v, ok := number(f["box_memory_peak_mib"]); ok {
		p.BoxMemoryPeakMiB = &v
	}
	if v, ok := number(f["box_working_set_peak_mib"]); ok {
		p.BoxWorkingSetPeak = &v
	}
	if n, err := strconv.Atoi(f["box_working_set_samples"]); err == nil {
		p.WorkingSetSamples = n
	}
	if n, err := strconv.Atoi(f["box_oom_kill"]); err == nil && n > 0 {
		p.BoxOOMKills = n
	}
	for k, v := range f {
		if strings.HasPrefix(k, "oom_kill.") {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				p.OOMKills += n
			}
		}
	}
	s, serr := readSummary(filepath.Join(dir, "phase."+name+".summary.json"))
	if serr == nil {
		p.Requests = metricPtr(s, "http_reqs", "count")
		p.P95MS = metricPtr(s, "http_req_duration", "p(95)")
		p.P99MS = metricPtr(s, "http_req_duration", "p(99)")
		p.ErrorRate = metricPtr(s, "http_req_failed", "value")
		p.DroppedIterations = metricPtr(s, "dropped_iterations", "count")
		if p.DroppedIterations == nil && p.Requests != nil {
			zero := 0.0 // k6 leaves the metric out when it never dropped one
			p.DroppedIterations = &zero
		}
		p.P95ByApp = byApp(s, "http_req_duration", "p(95)")
	} else {
		s.err = serr
	}
	return p, f, s, true
}

// unmeasured is why a load phase could not be measured, or "".
func unmeasured(p Load, f map[string]string, s summary) string {
	k6, err := strconv.Atoi(f["k6_exit"])
	switch {
	case f["inconclusive"] != "":
		return sentence(f["inconclusive"])
	case f["box_oom_killed"] == "true":
		return "The box itself was killed for running out of memory."
	case err != nil:
		return "k6's exit code was not recorded."
	case k6 != 0 && k6 != k6Thresholds:
		return fmt.Sprintf("k6 stopped with exit code %d, so the phase did not finish.", k6)
	case s.err != nil:
		return "k6's summary could not be read."
	case p.Requests == nil || *p.Requests < 1:
		return "The phase made no requests."
	case p.P95MS == nil || p.P99MS == nil || p.ErrorRate == nil:
		return "k6's summary lacks the response times or the error rate."
	case p.BoxWorkingSetPeak == nil || p.WorkingSetSamples < 1:
		return "The box's working set was not sampled during the phase."
	}
	return ""
}

type summary struct {
	Metrics map[string]map[string]json.RawMessage `json:"metrics"`
	err     error
}

func readSummary(path string) (summary, error) {
	var s summary
	b, err := os.ReadFile(path)
	if err != nil {
		return s, errors.New("missing")
	}
	if json.Unmarshal(b, &s) != nil || s.Metrics == nil {
		return s, errors.New("not a k6 summary")
	}
	return s, nil
}

func metric(s summary, name, field string) (float64, bool) {
	raw, ok := s.Metrics[name][field]
	if !ok {
		return 0, false
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func metricPtr(s summary, name, field string) *float64 {
	if v, ok := metric(s, name, field); ok {
		return &v
	}
	return nil
}

var appMetric = regexp.MustCompile(`^([a-z_]+)\{app:(app-[0-9]{1,2})\}$`)

// byApp is one figure for each app's tagged metric.
func byApp(s summary, name, field string) map[string]float64 {
	out := map[string]float64{}
	for k := range s.Metrics {
		m := appMetric.FindStringSubmatch(k)
		if m == nil || m[1] != name {
			continue
		}
		if v, ok := metric(s, k, field); ok {
			out[m[2]] = v
		}
	}
	return out
}

// readFacts reads a KEY=VALUE file.
func readFacts(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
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

var notToken = regexp.MustCompile(`[^A-Za-z0-9@:._+/-]`)

// clean keeps an identifier, version or digest, and nothing else.
func clean(s string) string {
	s = notToken.ReplaceAllString(s, "")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

var notSentence = regexp.MustCompile(`[^A-Za-z0-9 ,.;:()'/_=+%-]`)

// sentence keeps a reason the script wrote, without anything that could be
// an address or a header value.
func sentence(s string) string {
	s = notSentence.ReplaceAllString(strings.TrimSpace(s), "")
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

var notHardware = regexp.MustCompile(`[^a-z0-9.-]`)

// hardware is the computer's class, as make perf names it.
func hardware(memGiB string) string {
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
