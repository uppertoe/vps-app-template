package perftest

// A static check of the real scenarios in perf/k6/: an open-loop executor
// only, a route tag on every request, and a p95 and p99 threshold for every
// route, with a dropped-iterations threshold to turn an app that cannot keep
// up into a fail.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	executorRe  = regexp.MustCompile(`executor\s*:\s*['"]([\w-]+)['"]`)
	httpCallRe  = regexp.MustCompile(`\bhttp\.(get|post|put|patch|del|head|options|request|batch|asyncRequest)\s*\(`)
	routeLitRe  = regexp.MustCompile(`route\s*:\s*['"]([\w./-]+)['"]`)
	routeThRe   = regexp.MustCompile(`['"]http_req_duration\{route:([\w./-]+)\}['"]\s*:\s*\[([^\]]*)\]`)
	droppedThRe = regexp.MustCompile(`['"]?dropped_iterations['"]?\s*:\s*\[[^\]]+\]`)
	commentRe   = regexp.MustCompile(`(?m)(^|\s)//.*$|(?s)/\*.*?\*/`)
)

// Guards the k6 scenarios' open-loop executor, route tags and thresholds.
// Running them needs k6 and a live app, which this suite does not have, so
// the scripts are read as text with their comments removed.
func TestScenariosAreOpenLoopAndTagged(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(repoRoot, "perf/k6/*.js"))
	if len(files) == 0 {
		t.Fatal("no scenarios in perf/k6/")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		must(t, err)
		src := commentRe.ReplaceAllString(string(b), "")
		name := filepath.Base(f)

		execs := executorRe.FindAllStringSubmatch(src, -1)
		if len(execs) == 0 {
			t.Errorf("%s declares no scenario executor", name)
		}
		for _, e := range execs {
			if e[1] != "constant-arrival-rate" {
				t.Errorf("%s uses executor %q; every scenario must use constant-arrival-rate", name, e[1])
			}
		}
		if regexp.MustCompile(`\b(vus|stages|iterations)\s*:`).MatchString(src) && !strings.Contains(src, "preAllocatedVUs") {
			t.Errorf("%s sets vus, stages or iterations outside an arrival-rate scenario", name)
		}

		for _, loc := range httpCallRe.FindAllStringIndex(src, -1) {
			args := balanced(src[loc[1]-1:])
			if !strings.Contains(args, "route") {
				line := strings.Count(src[:loc[0]], "\n") + 1
				t.Errorf("%s:%d: request %s has no route tag", name, line, strings.TrimSpace(firstLine(src[loc[0]:])))
			}
		}

		withTh := map[string]string{}
		for _, m := range routeThRe.FindAllStringSubmatch(src, -1) {
			withTh[m[1]] = m[2]
		}
		routes := routeLitRe.FindAllStringSubmatch(src, -1)
		if len(routes) == 0 && len(withTh) == 0 {
			t.Errorf("%s names no route", name)
		}
		for _, m := range routes {
			exprs, ok := withTh[m[1]]
			if !ok {
				t.Errorf("%s: route %q has no http_req_duration{route:%s} threshold", name, m[1], m[1])
				continue
			}
			for _, p := range []string{"p(95)", "p(99)"} {
				if !strings.Contains(exprs, p) {
					t.Errorf("%s: route %q has no %s threshold", name, m[1], p)
				}
			}
		}
		if !droppedThRe.MatchString(src) {
			t.Errorf("%s has no dropped_iterations threshold", name)
		}
	}
}

// balanced returns the text from an opening parenthesis to its match.
func balanced(s string) string {
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
