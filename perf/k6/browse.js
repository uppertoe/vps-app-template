// A signed-in person reading the app: the landing page, then the notes
// list. make perf runs this against a local build; see docs/PERFORMANCE.md.
// Copy this file for each page that lists records or does heavy work, and
// keep the thresholds.
import http from 'k6/http';
import { check, sleep } from 'k6';

const BASE = __ENV.BASE || 'http://127.0.0.1:8090';

export const options = {
  scenarios: {
    browse: { executor: 'constant-vus', vus: 20, duration: '30s' },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
    http_req_duration: ['p(95)<200'],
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
  const home = http.get(`${BASE}/`, { headers });
  check(home, { 'home 200': (r) => r.status === 200 });
  const notes = http.get(`${BASE}/notes`, { headers });
  check(notes, { 'notes 200': (r) => r.status === 200 });
  sleep(1);
}
