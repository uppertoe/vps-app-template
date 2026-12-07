// The estate's load: every app at RATE_PER_APP visits a second, as signed-in
// people browsing the notes list and, one visit in five, adding a note. With
// NOISY_FACTOR above 1, app-1 alone is driven that many times harder.
// scripts/estate.sh runs it in its own container; see docs/PERFORMANCE.md.
//
// The thresholds never fail: they exist so that k6 reports each app's
// figures, and estate/result applies the pass rules.
import http from 'k6/http';
import { check } from 'k6';

const BASE = __ENV.BASE || 'http://127.0.0.1:80';
const APPS = Number(__ENV.APPS || 6);
const RATE = Number(__ENV.RATE_PER_APP || 5);
const NOISY = Number(__ENV.NOISY_FACTOR || 1);
const DURATION = __ENV.DURATION || '60s';

const scenarios = {};
const thresholds = {
  http_req_duration: ['p(95)>=0'],
  http_req_failed: ['rate>=0'],
  'http_reqs{app:app-1,status:503}': ['count>=0'],
};
for (let i = 1; i <= APPS; i++) {
  const app = `app-${i}`;
  const rate = i === 1 ? RATE * NOISY : RATE;
  scenarios[app] = {
    executor: 'constant-arrival-rate',
    rate,
    timeUnit: '1s',
    duration: DURATION,
    preAllocatedVUs: Math.max(5, rate * 2),
    maxVUs: Math.max(20, rate * 10),
    env: { APP: app },
    tags: { app },
  };
  thresholds[`http_req_duration{app:${app}}`] = ['p(95)>=0'];
  thresholds[`http_req_failed{app:${app}}`] = ['rate>=0'];
  thresholds[`http_reqs{app:${app}}`] = ['count>=0'];
}

export const options = { scenarios, thresholds, summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max'] };

export default function () {
  const app = __ENV.APP;
  const host = `${app}.estate`;
  const n = (__VU % 50) + 1;
  const headers = {
    Host: host,
    'Remote-Email': `person${n}@example.org`,
    'Remote-User': `person${n}@example.org`,
    'Remote-Roles': 'user',
  };
  if (__ITER % 5 === 4) {
    const res = http.post(`${BASE}/notes`, { body: `Estate note ${__ITER}` }, {
      headers: Object.assign({ Origin: `https://${host}`, 'Sec-Fetch-Site': 'same-origin', 'HX-Request': 'true' }, headers),
    });
    check(res, { saved: (r) => r.status === 200 || r.status === 503 });
    return;
  }
  const res = http.get(`${BASE}/notes`, { headers });
  check(res, { read: (r) => r.status === 200 || r.status === 503 });
}
