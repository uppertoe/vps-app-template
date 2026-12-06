#!/usr/bin/env bash
# make perf: build the app with the profiler, start it on a temporary
# database, run each k6 scenario in perf/k6/ against it as signed-in people,
# and write the results and profiles to perf/out/. Fails when a scenario
# misses its thresholds. See docs/PERFORMANCE.md.
#
#   make perf                      every scenario
#   make perf SCENARIO=browse      one scenario
set -euo pipefail
cd "$(dirname "$0")/.."

if ! command -v k6 >/dev/null 2>&1; then
  echo "make perf needs k6: https://grafana.com/docs/k6/latest/set-up/install-k6/ (on a Mac, brew install k6)." >&2
  exit 1
fi

PORT="${PERF_PORT:-8090}"
PPROF_PORT="${PPROF_PORT:-6061}"
BASE="http://127.0.0.1:${PORT}"
OUT=perf/out
mkdir -p "$OUT" bin
work="$(mktemp -d)"
pid=""
cleanup() {
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  rm -rf "$work"
}
trap cleanup EXIT

CGO_ENABLED=0 go build -tags perf -trimpath -o bin/perf-server ./cmd/server

LISTEN_ADDR="127.0.0.1:${PORT}" PUBLIC_URL="$BASE" PPROF_PORT="$PPROF_PORT" \
  SQLITE_PATH="$work/app.db" SNAPSHOT_PATH="$work/snapshot/app.db" \
  EMAIL_BACKEND=log EMAIL_FROM='Perf <perf@example.org>' \
  bin/perf-server >"$OUT/server.log" 2>&1 &
pid=$!

for _ in $(seq 1 100); do
  curl -fsS "$BASE/healthz" >/dev/null 2>&1 && break
  sleep 0.1
done
curl -fsS "$BASE/healthz" >/dev/null || { echo "The app did not start; see $OUT/server.log." >&2; exit 1; }

rss() { ps -o rss= -p "$pid" | tr -d ' '; }
echo "Memory at rest: $(( $(rss) / 1024 )) MB"

if [ -n "${SCENARIO:-}" ]; then
  scenarios=("perf/k6/${SCENARIO}.js")
else
  scenarios=(perf/k6/*.js)
fi

status=0
for s in "${scenarios[@]}"; do
  name="$(basename "$s" .js)"
  echo "Scenario $name"
  # A CPU profile of the middle of the run.
  ( sleep 5; curl -fsS -o "$OUT/$name.cpu.pprof" "http://127.0.0.1:${PPROF_PORT}/debug/pprof/profile?seconds=20" ) &
  prof=$!
  k6 run --quiet -e BASE="$BASE" -e ORIGIN="$BASE" --summary-export "$OUT/$name.json" "$s" || status=$?
  wait "$prof" || true
  curl -fsS -o "$OUT/$name.heap.pprof" "http://127.0.0.1:${PPROF_PORT}/debug/pprof/heap"
  echo "Memory after $name: $(( $(rss) / 1024 )) MB"
done

echo "Results and profiles are in $OUT/. Read a profile with: go tool pprof -top $OUT/<scenario>.cpu.pprof"
exit "$status"
