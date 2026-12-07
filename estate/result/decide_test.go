package main

// Contract tests for the estate record (make estate, make estate-fit),
// written from the contract before the code. A pass needs every phase run
// and passed; anything the run could not measure is inconclusive; a skip
// says why nothing was measured; and fit reports what the box held and
// what a real 512 MB server would hold, with the host overhead cited.

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

type runFacts struct {
	Box          string
	BoxMiB       int
	Apps         int
	Phases       []phaseFacts
	Fit          []int
	Skip         string
	Inconclusive string
	Interrupted  bool
	Extra        []string
	// InterlockNotStarted: the gateway's container did not start.
	InterlockNotStarted bool
}

type phaseFacts struct {
	Name          string
	K6Exit        int
	BoxCurrentMiB float64 // idle; -1 for a missing reading
	BoxPeakMiB    float64 // mixed and noisy, the lifetime peak; -1 for a missing reading
	WSMiB         float64 // idle working set; -1 for a missing reading
	WSPeakMiB     float64 // mixed and noisy, the phase's working-set peak; -1 for missing
	WSSamples     int     // samples behind WSPeakMiB; -1 for missing
	BoxOOMKill    int     // the phase's rise in the box's own oom_kill
	ContainerMiB  map[string]float64
	OOMKills      map[string]int
	BoxOOM        bool
	Inconclusive  string
	Summary       []byte // nil when missing
}

type phaseLoad struct {
	P95, P99, ErrorRate, Requests, Dropped, App1_503 float64
	AppP95, AppErrors                                map[string]float64
}

var apps6 = []string{"app-1", "app-2", "app-3", "app-4", "app-5", "app-6"}

func mixedLoad() phaseLoad {
	l := phaseLoad{P95: 80, P99: 150, ErrorRate: 0, Requests: 1800, AppP95: map[string]float64{}, AppErrors: map[string]float64{}}
	for i, a := range apps6 {
		l.AppP95[a] = 70 + float64(i)
	}
	return l
}

// noisyLoad: app-1 at ten times its rate, shedding with 503s; the others
// at 1.5 times their mixed p95.
func noisyLoad() phaseLoad {
	l := mixedLoad()
	l.App1_503 = 40
	l.AppErrors["app-1"] = 40
	for i, a := range apps6[1:] {
		l.AppP95[a] = (71 + float64(i)) * 1.5
	}
	l.AppP95["app-1"] = 400
	l.P95, l.P99 = 300, 600
	l.ErrorRate = 0.02 // app-1's 503s, which the noisy phase allows
	return l
}

func idle() phaseFacts {
	return phaseFacts{Name: "idle", BoxCurrentMiB: 210, BoxPeakMiB: -1, WSMiB: 180, WSPeakMiB: -1, WSSamples: -1,
		ContainerMiB: map[string]float64{"caddy": 11, "interlock": 12, "app-1": 9, "app-2": 9}}
}

func mixed() phaseFacts {
	return phaseFacts{Name: "mixed", BoxCurrentMiB: -1, BoxPeakMiB: 510, WSMiB: -1, WSPeakMiB: 330, WSSamples: 240, Summary: summaryJSON(mixedLoad()),
		OOMKills: map[string]int{"caddy": 0, "app-1": 0}}
}

func noisy() phaseFacts {
	return phaseFacts{Name: "noisy", BoxCurrentMiB: -1, BoxPeakMiB: 511, WSMiB: -1, WSPeakMiB: 360, WSSamples: 240, Summary: summaryJSON(noisyLoad()),
		OOMKills: map[string]int{"caddy": 0, "app-1": 0}}
}

func goodRun() runFacts {
	return runFacts{Box: "small", BoxMiB: 512, Apps: 6, Phases: []phaseFacts{idle(), mixed(), noisy()}}
}

func withPhase(r runFacts, name string, fn func(p *phaseFacts)) runFacts {
	ps := append([]phaseFacts(nil), r.Phases...)
	for i := range ps {
		if ps[i].Name == name {
			fn(&ps[i])
		}
	}
	r.Phases = ps
	return r
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func num(m map[string]any, k string) (float64, bool) { f, ok := m[k].(float64); return f, ok }

func phase(t *testing.T, rec map[string]any, name string) map[string]any {
	t.Helper()
	ps, _ := rec["phases"].(map[string]any)
	if ps == nil {
		t.Fatalf("the record has no phases object: %s", rec["__raw"])
	}
	p, _ := ps[name].(map[string]any)
	return p
}

func expect(t *testing.T, rec map[string]any, outcome string) {
	t.Helper()
	if got := str(rec, "outcome"); got != outcome {
		t.Errorf("outcome %q, want %q (reason %q)", got, outcome, str(rec, "reason"))
	}
	if str(rec, "schema") != "backbar.estate/1" {
		t.Errorf("schema %q", rec["schema"])
	}
	if outcome != "pass" && strings.TrimSpace(str(rec, "reason")) == "" {
		t.Errorf("a %s record has no reason", outcome)
	}
}

func TestEstatePass(t *testing.T) {
	rec := decide(t, goodRun())
	expect(t, rec, "pass")
	box, _ := rec["box"].(map[string]any)
	if str(box, "name") != "small" || box["memory_mib"] != 512.0 || box["cpus"] != 1.0 {
		t.Errorf("box %v", box)
	}
	if rec["apps"] != 6.0 {
		t.Errorf("apps %v", rec["apps"])
	}
	if rec["auth_chain"] != "not-measured" || !strings.Contains(rec["__raw"].(string), "persona") {
		t.Errorf("auth_chain %v, want not-measured with its reason", rec["auth_chain"])
	}
	ds, _ := rec["dataset"].(map[string]any)
	if str(ds, "name") != "10k" || ds["size"] != 10000.0 || ds["seed"] != 1.0 || !strings.HasPrefix(str(ds, "checksum"), "sha256:") {
		t.Errorf("dataset %v", ds)
	}
	im, _ := rec["images"].(map[string]any)
	for _, k := range []string{"caddy", "interlock", "app"} {
		if !strings.Contains(str(im, k), "sha256:") {
			t.Errorf("images.%s %v, want a digest or image ID", k, im[k])
		}
	}
	for _, k := range []string{"started_at", "finished_at", "commit", "hardware", "docker_version", "k6_version"} {
		if str(rec, k) == "" {
			t.Errorf("no %s", k)
		}
	}
	if _, ok := rec["dirty"].(bool); !ok {
		t.Errorf("dirty %v", rec["dirty"])
	}
	if rec["fit"] != nil {
		t.Errorf("fit %v outside estate-fit, want null", rec["fit"])
	}

	id := phase(t, rec, "idle")
	if v, _ := num(id, key["current"]); v != 210 {
		t.Errorf("idle box memory %v, want 210 MiB", id[key["current"]])
	}
	if cs, _ := id[key["containers"]].(map[string]any); cs["caddy"] != 11.0 || cs["interlock"] != 12.0 {
		t.Errorf("idle containers %v", id[key["containers"]])
	}
	mx := phase(t, rec, "mixed")
	if v, _ := num(mx, key["p95"]); v != 80 {
		t.Errorf("mixed p95 %v", mx[key["p95"]])
	}
	if v, _ := num(mx, key["p99"]); v != 150 {
		t.Errorf("mixed p99 %v", mx[key["p99"]])
	}
	if by, _ := mx[key["p95_by_app"]].(map[string]any); len(by) != 6 || by["app-3"] != 72.0 {
		t.Errorf("mixed p95 by app %v", mx[key["p95_by_app"]])
	}
	if v, _ := num(mx, key["ws_peak"]); v != 330 {
		t.Errorf("mixed working-set peak %v, want 330", mx[key["ws_peak"]])
	}
	if v, _ := num(mx, key["peak"]); v != 510 {
		t.Errorf("mixed lifetime peak %v, want 510, kept for information", mx[key["peak"]])
	}
	if v, ok := num(mx, key["box_oom"]); !ok || v != 0 {
		t.Errorf("mixed box_oom_kills %v", mx[key["box_oom"]])
	}
	if v, _ := num(id, key["ws"]); v != 180 {
		t.Errorf("idle working set %v, want 180", id[key["ws"]])
	}
	if v, ok := num(mx, key["oom"]); !ok || v != 0 {
		t.Errorf("mixed oom_kills %v", mx[key["oom"]])
	}
	nz := phase(t, rec, "noisy")
	ratios, _ := nz[key["ratio_by_app"]].(map[string]any)
	if len(ratios) != 5 || ratios["app-1"] != nil {
		t.Errorf("noisy ratios %v, want the five other apps only", ratios)
	}
	if r, _ := ratios["app-2"].(float64); math.Abs(r-1.5) > 0.01 {
		t.Errorf("app-2's p95 ratio %v, want 1.5 (its noisy p95 over its mixed p95)", ratios["app-2"])
	}
	if v, _ := num(nz, key["app1_503"]); math.Abs(v-0.4) > 1e-9 {
		t.Errorf("app-1's 503 share %v, want 0.4", nz[key["app1_503"]])
	}
}

func TestMixedPassRule(t *testing.T) {
	load := func(fn func(l *phaseLoad)) runFacts {
		l := mixedLoad()
		fn(&l)
		return withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.Summary = summaryJSON(l) })
	}
	cases := []struct {
		name string
		run  runFacts
		want string
	}{
		{"p95 just under 200 ms", load(func(l *phaseLoad) { l.P95 = 199.9 }), "pass"},
		{"p95 at 200 ms", load(func(l *phaseLoad) { l.P95 = 200 }), "fail"},
		{"errors just under 1%", load(func(l *phaseLoad) { l.ErrorRate = 0.0099 }), "pass"},
		{"errors at 1%", load(func(l *phaseLoad) { l.ErrorRate = 0.01 }), "fail"},
		{"one dropped iteration", load(func(l *phaseLoad) { l.Dropped = 1 }), "fail"},
		{"an app OOM-killed", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.OOMKills = map[string]int{"app-4": 1} }), "fail"},
		{"working set just under the limit", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.WSPeakMiB = 511.9 }), "pass"},
		{"working set at the limit", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.WSPeakMiB = 512 }), "fail"},
		{"lifetime peak at the limit, working set well under", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.BoxPeakMiB = 512; p.WSPeakMiB = 300 }), "pass"},
		{"an OOM kill inside the box", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.BoxOOMKill = 1 }), "fail"},
		{"Caddy OOM-killed", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.OOMKills = map[string]int{"caddy": 1} }), "fail"},
		{"the gateway OOM-killed", withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.OOMKills = map[string]int{"interlock": 1} }), "fail"},
		{"k6 reports a missed threshold (99)", withPhase(goodRun(), "mixed", func(p *phaseFacts) {
			p.K6Exit = 99
			p.Summary = summaryJSON(func() phaseLoad { l := mixedLoad(); l.P95 = 250; return l }())
		}), "fail"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := decide(t, c.run)
			expect(t, rec, c.want)
			if c.want == "fail" && str(phase(t, rec, "mixed"), key["phase_outcome"]) != "fail" {
				t.Errorf("the mixed phase is not marked fail: %v", phase(t, rec, "mixed"))
			}
		})
	}
}

func TestNoisyPassRule(t *testing.T) {
	ratio := func(r float64, app2Errors float64) runFacts {
		l := noisyLoad()
		for i, a := range apps6[1:] {
			l.AppP95[a] = (71 + float64(i)) * 1.5
		}
		l.AppP95["app-2"] = 71 * r
		l.AppErrors["app-2"] = app2Errors
		return withPhase(goodRun(), "noisy", func(p *phaseFacts) { p.Summary = summaryJSON(l) })
	}
	expect(t, decide(t, ratio(3.0, 0)), "pass")
	expect(t, decide(t, ratio(3.05, 0)), "fail")
	expect(t, decide(t, ratio(1.2, 1)), "fail") // another app had errors
	// app-1 shedding all its load is expected, not a failure.
	l := noisyLoad()
	l.App1_503 = 100
	l.AppErrors["app-1"] = 100
	expect(t, decide(t, withPhase(goodRun(), "noisy", func(p *phaseFacts) { p.Summary = summaryJSON(l) })), "pass")
	// OOM in the noisy phase fails it.
	expect(t, decide(t, withPhase(goodRun(), "noisy", func(p *phaseFacts) { p.OOMKills = map[string]int{"app-1": 2} })), "fail")
}

func TestInconclusive(t *testing.T) {
	cases := map[string]runFacts{
		"idle memory reading missing":   withPhase(goodRun(), "idle", func(p *phaseFacts) { p.BoxCurrentMiB = -1 }),
		"mixed working set missing":     withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.WSPeakMiB = -1 }),
		"noisy working set missing":     withPhase(goodRun(), "noisy", func(p *phaseFacts) { p.WSPeakMiB = -1 }),
		"no working-set samples":        withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.WSSamples = 0 }),
		"working-set samples missing":   withPhase(goodRun(), "noisy", func(p *phaseFacts) { p.WSSamples = -1 }),
		"the gateway did not start":     func() runFacts { r := goodRun(); r.InterlockNotStarted = true; return r }(),
		"mixed summary missing":         withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.Summary = nil }),
		"mixed summary garbled":         withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.Summary = []byte("not json") }),
		"k6 stopped early (107)":        withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.K6Exit = 107 }),
		"k6 killed (137)":               withPhase(goodRun(), "noisy", func(p *phaseFacts) { p.K6Exit = 137 }),
		"a container failed to start":   withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.Inconclusive = "app-3 did not start" }),
		"the box itself was OOM-killed": withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.BoxOOM = true }),
		"interrupted":                   func() runFacts { r := goodRun(); r.Interrupted = true; return r }(),
		"a phase never ran":             func() runFacts { r := goodRun(); r.Phases = r.Phases[:2]; return r }(),
		"zero requests in a phase":      withPhase(goodRun(), "mixed", func(p *phaseFacts) { l := mixedLoad(); l.Requests = 0; p.Summary = summaryJSON(l) }),
	}
	for name, r := range cases {
		t.Run(name, func(t *testing.T) {
			rec := decide(t, r)
			expect(t, rec, "inconclusive")
		})
	}
	// An unrun phase is null.
	r := goodRun()
	r.Phases = r.Phases[:2]
	r.Interrupted = true
	if ps, _ := decide(t, r)["phases"].(map[string]any); ps["noisy"] != nil {
		t.Errorf("an unrun noisy phase is %v, want null", ps["noisy"])
	}
	// A failed phase beside an unmeasured one is never a pass.
	f := withPhase(withPhase(goodRun(), "mixed", func(p *phaseFacts) { p.OOMKills = map[string]int{"app-1": 1} }), "noisy", func(p *phaseFacts) { p.Summary = nil })
	if got := str(decide(t, f), "outcome"); got == "pass" {
		t.Errorf("a failed mixed phase and an unmeasured noisy phase passed")
	}
}

func TestSkipped(t *testing.T) {
	for _, reason := range []string{
		"docker is not installed",
		"the Docker daemon is not running",
		"Docker refused a privileged container, as rootless Docker does",
		"the box's cgroup reports memory.max max, not 536870912",
		"the computer has 1024 MiB, less than the box, k6 and 512 MiB to spare",
		"APPS=13 is outside 1 to 12",
		"BOX=medium is not small or large",
	} {
		r := goodRun()
		r.Phases = nil
		r.Skip = reason
		rec := decide(t, r)
		expect(t, rec, "skipped")
		if str(rec, "reason") != reason {
			t.Errorf("reason %q, want %q", rec["reason"], reason)
		}
		if ps, _ := rec["phases"].(map[string]any); ps != nil && (ps["idle"] != nil || ps["mixed"] != nil || ps["noisy"] != nil) {
			t.Errorf("a skipped run records phases: %v", ps)
		}
	}
}

func TestExitCodes(t *testing.T) {
	for o, want := range map[string]int{"pass": 0, "fail": 1, "skipped": 2, "inconclusive": 3} {
		if got := exitCode(o); got != want {
			t.Errorf("ExitCode(%s) = %d, want %d", o, got, want)
		}
	}
}

func TestNoCanary(t *testing.T) {
	r := goodRun()
	r.Extra = []string{"secret_env=canary-env-value", "header_remote_email=canary-person@example.invalid"}
	rec := decide(t, r)
	raw := rec["__raw"].(string)
	for _, bad := range []string{"canary", "@example", "Remote-"} {
		if strings.Contains(raw, bad) {
			t.Errorf("the record holds %q:\n%s", bad, raw)
		}
	}
}

// --- fit ---

func fitRun(box string, boxMiB int, peaks map[int]float64, failAt int) runFacts {
	r := runFacts{Box: box, BoxMiB: boxMiB, Apps: 0}
	for _, n := range []int{2, 4, 6, 8, 10, 12} {
		p, ok := peaks[n]
		if !ok {
			break
		}
		r.Fit = append(r.Fit, n)
		// The lifetime peak sits at the limit; fit reads the working set.
		ph := phaseFacts{Name: fmt.Sprintf("mixed.%d", n), BoxCurrentMiB: -1, BoxPeakMiB: float64(boxMiB), WSMiB: -1, WSPeakMiB: p, WSSamples: 240, Summary: summaryJSON(mixedLoad())}
		if n == failAt {
			l := mixedLoad()
			l.P95 = 450
			ph.Summary = summaryJSON(l)
			r.Phases = append(r.Phases, ph)
			break
		}
		r.Phases = append(r.Phases, ph)
	}
	return r
}

func fitOf(t *testing.T, rec map[string]any) map[string]any {
	t.Helper()
	f, _ := rec["fit"].(map[string]any)
	if f == nil {
		t.Fatalf("no fit object: %s", rec["__raw"])
	}
	return f
}

func fitNum(t *testing.T, f map[string]any, k string) any {
	t.Helper()
	v := f[k]
	if m, ok := v.(map[string]any); ok { // an answer with its derivation
		for _, inner := range []string{"max_apps", "value", "apps"} {
			if x, ok := m[inner]; ok {
				return x
			}
		}
	}
	return v
}

func TestFitArithmetic(t *testing.T) {
	cases := []struct {
		name        string
		peaks       map[int]float64
		failAt      int
		inBox, real float64
		maintenance float64
	}{
		{"all four pass, the largest under 435", map[int]float64{2: 180, 4: 260, 6: 340, 8: 430}, 10, 8, 8, 4},
		{"the largest over 435", map[int]float64{2: 180, 4: 260, 6: 340, 8: 450}, 10, 8, 6, 4},
		{"exactly 435 and 324 fit", map[int]float64{2: 180, 4: 324, 6: 435, 8: 500}, 10, 8, 6, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			peaks := map[int]float64{}
			for k, v := range c.peaks {
				peaks[k] = v
			}
			peaks[c.failAt] = 300 // the failing run's peak does not matter
			rec := decide(t, fitRun("small", 512, peaks, c.failAt))
			f := fitOf(t, rec)
			if v := fitNum(t, f, "in_box"); v != c.inBox {
				t.Errorf("in_box %v, want %v", v, c.inBox)
			}
			if v := fitNum(t, f, "on_real_512"); v != c.real {
				t.Errorf("on_real_512 %v, want %v", v, c.real)
			}
			if v := fitNum(t, f, "on_real_512_during_maintenance"); v != c.maintenance {
				t.Errorf("on_real_512_during_maintenance %v, want %v", v, c.maintenance)
			}
		})
	}
}

func TestFitStopsAtTheFirstFailure(t *testing.T) {
	rec := decide(t, fitRun("small", 512, map[int]float64{2: 150, 4: 200, 6: 250}, 6))
	if v := fitNum(t, fitOf(t, rec), "in_box"); v != 4.0 {
		t.Errorf("in_box %v when N=6 failed, want 4", v)
	}
	rec = decide(t, fitRun("small", 512, map[int]float64{2: 150}, 2))
	if v := fitNum(t, fitOf(t, rec), "in_box"); v != 0.0 {
		t.Errorf("in_box %v when N=2 failed, want 0", v)
	}
	all := map[int]float64{2: 100, 4: 150, 6: 200, 8: 250, 10: 280, 12: 300}
	rec = decide(t, fitRun("small", 512, all, 0))
	if v := fitNum(t, fitOf(t, rec), "in_box"); v != 12.0 {
		t.Errorf("in_box %v when every N passed, want 12", v)
	}
	if v := fitNum(t, fitOf(t, rec), "on_real_512_during_maintenance"); v != 12.0 {
		t.Errorf("during maintenance %v with every peak at most 300, want 12", v)
	}
	// A failed N with a small peak never counts towards on_real_512.
	rec = decide(t, fitRun("small", 512, map[int]float64{2: 150, 4: 200}, 4))
	if v := fitNum(t, fitOf(t, rec), "on_real_512"); v != 2.0 {
		t.Errorf("on_real_512 %v when N=4 failed, want 2", v)
	}
}

func TestFitOnLargeBox(t *testing.T) {
	rec := decide(t, fitRun("large", 2048, map[int]float64{2: 300, 4: 500, 6: 700}, 8))
	f := fitOf(t, rec)
	if v := fitNum(t, f, "in_box"); v != 6.0 {
		t.Errorf("in_box %v", v)
	}
	for _, k := range []string{"on_real_512", "on_real_512_during_maintenance"} {
		if f[k] != nil {
			t.Errorf("%s %v on BOX=large, want null", k, f[k])
		}
	}
}

func TestHostOverheadCited(t *testing.T) {
	rec := decide(t, fitRun("small", 512, map[int]float64{2: 180, 4: 260}, 6))
	ho, _ := rec["host_overhead"].(map[string]any)
	if ho == nil {
		f := fitOf(t, rec)
		ho, _ = f["host_overhead"].(map[string]any)
	}
	if ho == nil {
		t.Fatalf("no host_overhead object: %s", rec["__raw"])
	}
	if ho["rest_mib"] != 77.0 || ho["maintenance_peak_mib"] != 111.0 {
		t.Errorf("host_overhead %v, want rest 77 and maintenance peak 111", ho)
	}
	src := str(ho, "source")
	for _, want := range []string{"vps-base-template", "docs/03-provisioning-a-server.md", "The 512 MB floor, measured", "6 December 2026"} {
		if !strings.Contains(src, want) {
			t.Errorf("source %q does not cite %q", src, want)
		}
	}
}
