// A signed-in person adding notes through htmx, as the notes page does.
// make perf runs this against a local build; see docs/PERFORMANCE.md.
import http from 'k6/http';
import { check } from 'k6';

const BASE = __ENV.BASE || 'http://127.0.0.1:8090';
// The app's PUBLIC_URL, which a write's Origin must match.
const ORIGIN = __ENV.ORIGIN || BASE;

export const options = {
  scenarios: {
    // An open workload at a fixed rate; see browse.js.
    write: {
      executor: 'constant-arrival-rate',
      rate: 10,
      timeUnit: '1s',
      duration: '30s',
      preAllocatedVUs: 10,
      maxVUs: 50,
    },
  },
  thresholds: {
    'http_req_duration{route:add-note}': ['p(95)<200', 'p(99)<500'],
    http_req_failed: ['rate<0.01'],
    checks: ['rate>0.99'],
    dropped_iterations: ['count<1'],
  },
};

export default function () {
  const n = (__VU % 50) + 1;
  const headers = {
    'Remote-Email': `person${n}@example.org`,
    'Remote-User': `person${n}@example.org`,
    'Remote-Roles': 'user',
    // The kit refuses a write that the browser did not send from the app.
    Origin: ORIGIN,
    'Sec-Fetch-Site': 'same-origin',
    'HX-Request': 'true',
  };
  const res = http.post(`${BASE}/notes`, { body: `Load test note ${__ITER}` }, { headers, tags: { route: 'add-note' } });
  check(res, { 'saved 200': (r) => r.status === 200 });
}
