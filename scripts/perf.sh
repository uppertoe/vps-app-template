#!/usr/bin/env bash
# make perf: build the app with the profiler, start it on a temporary
# database, run each k6 scenario in perf/k6/ against it as signed-in people,
# and write one record of the run to perf/out/result.json, with the k6
# summaries and profiles beside it. See docs/PERFORMANCE.md.
#
#   make perf                      every scenario
#   make perf SCENARIO=browse      one scenario
#
# An app that keeps its records apart for each team (teams in
# app.yaml) accepts only identities the gateway has signed. For such an app
# k6 reaches it through perf/gateway, a stand-in for the gateway on PERF_PORT
# that signs each request in the team tenant-a, and the app itself
# listens on a port of its own. An app without teams runs as before, with
# k6 setting the identity headers itself.
#
# The script exits 0 for pass, 1 for fail, 2 for skipped and 3 for
# inconclusive, and the record says which and why. It never exits 0 unless
# every scenario ran and met its thresholds. perf/result decides the outcome
# from the facts gathered here; this script only gathers them.
set -uo pipefail
cd "$(dirname "$0")/.."

PORT="${PERF_PORT:-8090}"
PPROF_PORT="${PPROF_PORT:-6061}"
BASE="http://127.0.0.1:${PORT}"
# The app's own port, behind the stand-in for the gateway. It follows PORT,
# so that two runs on different ports never share one.
if [ "$PORT" -gt 55535 ]; then APP_PORT=$((PORT - 10000)); else APP_PORT=$((PORT + 10000)); fi
APP_PORT="${PERF_APP_PORT:-$APP_PORT}"
tenancy=""
grep -qE '^(teams|tenancy):' app.yaml 2>/dev/null && tenancy=1
OUT=perf/out
FACTS="$OUT/facts"
RESULT="$OUT/result.json"
rm -rf "$OUT"
mkdir -p "$FACTS" bin
# A result tool left by an earlier run never decides this one.
rm -f bin/perfresult
work="$(mktemp -d)"
pid=""
gw=""
sampler=""
k6pid=""
nogo=""

fact() { printf '%s=%s\n' "$1" "$2" >>"$FACTS/$3.facts"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

# The record is written whatever happens, including on an interrupt.
finish() {
  trap - EXIT INT TERM
  [ -n "$k6pid" ] && kill "$k6pid" 2>/dev/null
  [ -n "$sampler" ] && kill "$sampler" 2>/dev/null
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; fi
  if [ -n "$gw" ]; then kill "$gw" 2>/dev/null; wait "$gw" 2>/dev/null; fi
  rm -rf "$work"
  fact finished_at "$(now)" run
  if [ -x bin/perfresult ]; then
    rm -f "$RESULT"
    bin/perfresult -facts "$FACTS" -out "$RESULT" -baselines perf/baselines
    code=$?
    # The exit code counts only when the record exists and says the same
    # outcome. A panic also exits 2, which must never read as skipped.
    want=""
    case "$code" in 0) want=pass ;; 1) want=fail ;; 2) want=skipped ;; 3) want=inconclusive ;; esac
    if [ -n "$want" ] && [ -f "$RESULT" ] \
      && [ "$(sed -n 's/^  "outcome": "\([a-z]*\)",$/\1/p' "$RESULT")" = "$want" ]; then
      exit "$code"
    fi
    printf '{\n  "schema": "backbar.perf/1",\n  "outcome": "inconclusive",\n  "reason": "The result tool stopped with exit code %s without a matching record, so no outcome was decided."\n}\n' "$code" >"$RESULT"
    echo "make perf: inconclusive. The result tool stopped with exit code $code." >&2
    exit 3
  fi
  # Without Go there is no result tool, so the script writes the record
  # itself: skipped when Go is missing, inconclusive otherwise.
  if [ -n "$nogo" ]; then
    printf '{\n  "schema": "backbar.perf/1",\n  "outcome": "skipped",\n  "reason": "%s"\n}\n' "$nogo" >"$RESULT"
    echo "make perf: skipped. $nogo" >&2
    exit 2
  fi
  printf '{\n  "schema": "backbar.perf/1",\n  "outcome": "inconclusive",\n  "reason": "The result tool could not be built, so no outcome was decided."\n}\n' >"$RESULT"
  echo "make perf: inconclusive. The result tool could not be built." >&2
  exit 3
}
trap finish EXIT
trap 'fact inconclusive "The run was interrupted." run; exit' INT TERM

skip() { fact skip "$1" run; exit; }
inconclusive() { fact inconclusive "$1" run; exit; }

fact started_at "$(now)" run
# The computer's memory in whole GiB, for the hardware class.
case "$(uname -s)" in
  Darwin) mem_bytes="$(sysctl -n hw.memsize 2>/dev/null)" ;;
  *) mem_bytes="$(awk '/^MemTotal:/ {print $2 * 1024; exit}' /proc/meminfo 2>/dev/null)" ;;
esac
case "$mem_bytes" in ''|*[!0-9]*) mem_bytes=0 ;; esac
fact mem_gib "$(( mem_bytes / 1073741824 ))" run
fact commit "$(git rev-parse HEAD 2>/dev/null || echo unknown)" run
if [ -n "$(git status --porcelain 2>/dev/null)" ]; then fact dirty true run; else fact dirty false run; fi

if ! command -v go >/dev/null 2>&1; then
  nogo="make perf needs Go, which this computer does not have. Run make doctor, which says how to install it."
  skip "$nogo"
fi
# Every Go build, k6's included, uses the toolchain the app's go.mod names.
GOTOOLCHAIN="$(go env GOVERSION)" || skip "Go could not select the toolchain go.mod names. Run make doctor."
export GOTOOLCHAIN

go build -o bin/perfresult ./perf/result || inconclusive "The result tool did not build."

# The dataset: empty unless DATA names a size, which is checked here before
# anything is built or run.
data="${DATA:-}"
if [ -n "$data" ]; then
  records=""
  if printf '%s' "$data" | grep -Eq '^[1-9][0-9]{0,7}[kKmM]?$'; then
    case "$data" in
      *[kK]) records=$(( ${data%?} * 1000 )) ;;
      *[mM]) records=$(( ${data%?} * 1000000 )) ;;
      *) records=$data ;;
    esac
  fi
  if [ -z "$records" ] || [ "$records" -gt 10000000 ]; then
    skip "DATA=$data is not a dataset size such as 100, 10k, 100k or 1m."
  fi
else
  fact dataset empty run
fi

# The scenarios.
if [ -n "${SCENARIO:-}" ]; then
  [ -f "perf/k6/${SCENARIO}.js" ] || skip "SCENARIO=${SCENARIO} names no file in perf/k6/."
  scenarios=("perf/k6/${SCENARIO}.js")
else
  shopt -s nullglob
  scenarios=(perf/k6/*.js)
  shopt -u nullglob
  [ "${#scenarios[@]}" -gt 0 ] || skip "perf/k6/ holds no scenario."
fi

# The pinned k6, built from tools/perf. k6 on the PATH is never used, so every
# computer runs the version go.sum checks.
want="$(go -C tools/perf list -m -f '{{.Version}}' go.k6.io/k6 2>/dev/null)" \
  || skip "The pinned k6 version could not be read from tools/perf/go.mod."
have() { bin/k6 version 2>/dev/null | awk '{print $2; exit}'; }
if [ "$(have)" != "$want" ]; then
  echo "Building k6 $want (the first build takes a few minutes)."
  rm -f bin/k6
  go -C tools/perf build -o "$PWD/bin/k6" go.k6.io/k6 \
    || skip "k6 $want could not be built. Go may not be able to reach the module proxy; run make doctor."
fi
[ "$(have)" = "$want" ] || skip "bin/k6 reports $(have), not the pinned $want."
fact k6_version "$want" run

# A seeded dataset (make seed), built or reused, then copied so that the run
# never changes the cache. A dataset that cannot be built is inconclusive:
# the run never falls back to an empty database.
if [ -n "$data" ]; then
  name="$(printf '%s' "$data" | tr 'KM' 'km')"
  go run -tags perf,kitseed ./cmd/seed -size "$data" -seed 1 -facts "$FACTS/run.facts" >"$OUT/seed.log" 2>&1 \
    || inconclusive "The dataset DATA=$data could not be built; see $OUT/seed.log."
  cp "perf/data/$name-1.db" "$work/app.db" \
    || inconclusive "The dataset DATA=$data could not be copied for the run."
fi

CGO_ENABLED=0 go build -tags perf -trimpath -o bin/perf-server ./cmd/server \
  || inconclusive "The app did not build with the profiler."

listen="127.0.0.1:${PORT}"
tenancy_env=()
if [ -n "$tenancy" ]; then
  go test -c -o bin/perf-gateway ./perf/gateway \
    || inconclusive "The stand-in for the gateway (perf/gateway) did not build."
  PERF_GATEWAY_ADDR="$listen" PERF_GATEWAY_APP="http://127.0.0.1:${APP_PORT}" PERF_GATEWAY_KEYS="$work/signing-keys.pub" \
    bin/perf-gateway -test.run '^TestPerfGateway$' -test.timeout 2h >"$OUT/gateway.log" 2>&1 &
  gw=$!
  for _ in $(seq 1 100); do
    [ -s "$work/signing-keys.pub" ] && break
    kill -0 "$gw" 2>/dev/null || break
    sleep 0.1
  done
  [ -s "$work/signing-keys.pub" ] || inconclusive "The stand-in for the gateway did not start; see $OUT/gateway.log."
  listen="127.0.0.1:${APP_PORT}"
  tenancy_env=(GATEWAY_SENDS_TEAM=true GATEWAY_ASSERTION=enforce GATEWAY_SIGNING_KEYS_FILE="$work/signing-keys.pub")
fi

env ${tenancy_env[@]+"${tenancy_env[@]}"} \
  LISTEN_ADDR="$listen" PUBLIC_URL="$BASE" PPROF_PORT="$PPROF_PORT" \
  SQLITE_PATH="$work/app.db" SNAPSHOT_PATH="$work/snapshot/app.db" \
  EMAIL_BACKEND=log EMAIL_FROM='Perf <perf@example.org>' \
  bin/perf-server >"$OUT/server.log" 2>&1 &
pid=$!

for _ in $(seq 1 100); do
  curl -fsS "$BASE/healthz" >/dev/null 2>&1 && break
  sleep 0.1
done
curl -fsS "$BASE/healthz" >/dev/null 2>&1 || inconclusive "The app did not start; see $OUT/server.log."

alive() { kill -0 "$pid" 2>/dev/null; }
rss() { ps -o rss= -p "$pid" 2>/dev/null | tr -d ' '; }
goroutines() {
  curl -fsS "http://127.0.0.1:${PPROF_PORT}/debug/pprof/goroutine?debug=1" 2>/dev/null \
    | awk 'NR==1 && /total/ {print $NF; exit}'
}
# The database's counters (/debug/sqlite in the perf build); a reading that
# fails leaves no file, and the scenario is then inconclusive.
sqlite_read() {
  curl -fsS -o "$1" "http://127.0.0.1:${PPROF_PORT}/debug/sqlite" 2>/dev/null || rm -f "$1"
}
# The app's processor time (/debug/process), for the time each request
# costs; a reading that fails leaves no file.
process_read() {
  curl -fsS -o "$1" "http://127.0.0.1:${PPROF_PORT}/debug/process" 2>/dev/null || rm -f "$1"
}
fact rest_rss_kb "$(rss)" run

names=()
for s in "${scenarios[@]}"; do names+=("$(basename "$s" .js)"); done
fact scenarios "${names[*]}" run

for s in "${scenarios[@]}"; do
  name="$(basename "$s" .js)"
  f="scenario.$name"
  echo "Scenario $name"
  bin/k6 inspect "$s" >"$FACTS/$f.thresholds.json" 2>"$OUT/$name.inspect.log" || rm -f "$FACTS/$f.thresholds.json"
  fact goroutines_before "$(goroutines)" "$f"
  sqlite_read "$FACTS/$f.sqlite_before.json"
  process_read "$FACTS/$f.process_before.json"

  # The app's memory every quarter of a second, for the peak.
  ( while kill -0 "$pid" 2>/dev/null; do ps -o rss= -p "$pid" 2>/dev/null | tr -d ' '; sleep 0.25; done ) >"$FACTS/$f.rss" &
  sampler=$!
  # A CPU profile of the middle of the run.
  ( sleep 5; curl -fsS -o "$OUT/$name.cpu.pprof" "http://127.0.0.1:${PPROF_PORT}/debug/pprof/profile?seconds=20" ) &
  prof=$!

  # k6 runs in the background so that an interrupt reaches the trap at once
  # rather than after the scenario.
  bin/k6 run --quiet -e BASE="$BASE" -e ORIGIN="$BASE" \
    --summary-trend-stats 'med,p(95),p(99),max' \
    --summary-export "$FACTS/$f.summary.json" "$s" &
  k6pid=$!
  wait "$k6pid"
  fact k6_exit "$?" "$f"
  k6pid=""

  kill "$sampler" 2>/dev/null; wait "$sampler" 2>/dev/null; sampler=""
  wait "$prof"; prof_status=$?
  if ! alive; then
    fact inconclusive "The app stopped during the scenario; see $OUT/server.log." "$f"
    break
  fi
  if [ "$prof_status" -eq 0 ] && [ -s "$OUT/$name.cpu.pprof" ] \
    && curl -fsS -o "$OUT/$name.heap.pprof" "http://127.0.0.1:${PPROF_PORT}/debug/pprof/heap"; then
    fact profile ok "$f"
  fi
  fact goroutines_after "$(goroutines)" "$f"
  sqlite_read "$FACTS/$f.sqlite_after.json"
  process_read "$FACTS/$f.process_after.json"
  echo "Memory after $name: $(( $(rss) / 1024 )) MB"
done

echo "Profiles are in $OUT/. Read one with: go tool pprof -top $OUT/<scenario>.cpu.pprof"
