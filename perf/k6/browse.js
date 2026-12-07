// A signed-in person reading the app: the landing page, then the notes
// list. make perf runs this against a local build; see docs/PERFORMANCE.md.
// Copy this file for each page that lists records or does heavy work, and
// keep the thresholds.
import http from 'k6/http';
import { check } from 'k6';

const BASE = __ENV.BASE || 'http://127.0.0.1:8090';

export const options = {
  scenarios: {
    // An open workload: k6 starts a new visit at a fixed rate whether or not
    // the last one has finished, so a slow app shows as slow answers and
    // dropped visits rather than as fewer requests.
    browse: {
      executor: 'constant-arrival-rate',
      rate: 20,
      timeUnit: '1s',
      duration: '30s',
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
  },
  // Each route has its own thresholds, named by the route tag on its
  // requests. make perf reports every route that has one.
  thresholds: {
    'http_req_duration{route:home}': ['p(95)<200', 'p(99)<500'],
    'http_req_duration{route:notes}': ['p(95)<200', 'p(99)<500'],
    http_req_failed: ['rate<0.01'],
    checks: ['rate>0.99'],
    dropped_iterations: ['count<1'],
  },
};

// The app trusts the identity headers the gateway sets; here k6 sets them,
// as the gateway would, for a person who holds the user role.
function person() {
  const n = (__VU % 50) + 1;
  return {
    'Remote-Email': `person${n}@example.org`,
    'Remote-User': `person${n}@example.org`,
    'Remote-Roles': 'user',
  };
}

export default function () {
  const headers = person();
  const home = http.get(`${BASE}/`, { headers, tags: { route: 'home' } });
  check(home, { 'home 200': (r) => r.status === 200 });
  const notes = http.get(`${BASE}/notes`, { headers, tags: { route: 'notes' } });
  check(notes, { 'notes 200': (r) => r.status === 200 });
}
