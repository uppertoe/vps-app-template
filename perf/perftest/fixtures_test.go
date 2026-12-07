package perftest

import (
	"encoding/json"
	"strings"
)

// The fixture scenario: an open-loop workload over two routes, each with its
// own p95 and p99 threshold, an error-rate threshold and a dropped-iterations
// threshold. It sends identity headers whose values must never reach the
// record.
const scenarioTemplate = `import http from 'k6/http';
import { check } from 'k6';

const BASE = __ENV.BASE || 'http://127.0.0.1:8090';

export const options = {
  scenarios: {
    NAME: { executor: 'constant-arrival-rate', rate: 20, timeUnit: '1s', duration: '30s', preAllocatedVUs: 20, maxVUs: 40 },
  },
  summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(50)', 'p(90)', 'p(95)', 'p(99)'],
  thresholds: {
    http_req_failed: ['rate<0.01'],
    'http_req_duration{route:home}': ['p(95)<200', 'p(99)<500'],
    'http_req_duration{route:notes}': ['p(95)<200', 'p(99)<500'],
    dropped_iterations: ['count<1'],
  },
};

const headers = {
  'Remote-Email': 'canary-person@example.invalid',
  'Remote-User': 'canary-person@example.invalid',
  'Remote-Roles': 'user',
};

export default function () {
  check(http.get(` + "`${BASE}/`" + `, { headers, tags: { route: 'home' } }), { 'home 200': (r) => r.status === 200 });
  check(http.get(` + "`${BASE}/notes`" + `, { headers, tags: { route: 'notes' } }), { 'notes 200': (r) => r.status === 200 });
}
`

func scenarioJS(name string) string { return strings.ReplaceAll(scenarioTemplate, "NAME", name) }

func declared() map[string][]string {
	return map[string][]string{
		"http_req_failed":                {"rate<0.01"},
		"http_req_duration{route:home}":  {"p(95)<200", "p(99)<500"},
		"http_req_duration{route:notes}": {"p(95)<200", "p(99)<500"},
		"dropped_iterations":             {"count<1"},
	}
}

type metricSpec struct {
	Name       string
	Values     map[string]any
	Thresholds map[string]bool // expression -> ok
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

func edit(fn func(m *metricSpec) bool) []metricSpec {
	var out []metricSpec
	for _, m := range goodMetrics() {
		if fn(&m) {
			out = append(out, m)
		}
	}
	return out
}

// summaryJSON writes k6's --summary-export file, in the legacy shape k6 v1
// still writes there: values flat on each metric, and a threshold's value
// true when the threshold FAILED.
func summaryJSON(metrics []metricSpec, extra map[string]any) []byte {
	ms := map[string]any{}
	for _, m := range metrics {
		v := map[string]any{}
		for k, x := range m.Values {
			v[k] = x
		}
		if len(m.Thresholds) > 0 {
			th := map[string]any{}
			for expr, ok := range m.Thresholds {
				th[expr] = !ok
			}
			v["thresholds"] = th
		}
		ms[m.Name] = v
	}
	doc := map[string]any{
		"root_group": map[string]any{"name": "", "path": "", "id": "d41d8cd98f00b204e9800998ecf8427e", "groups": map[string]any{},
			"checks": map[string]any{"Remote-Email canary-person@example.invalid": map[string]any{"name": "Remote-Email canary-person@example.invalid", "passes": 600, "fails": 0}}},
		"metrics": ms,
	}
	for k, v := range extra {
		doc[k] = v
	}
	b, _ := json.Marshal(doc)
	return b
}
