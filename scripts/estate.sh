#!/usr/bin/env bash
# make estate / make estate-fit: run several copies of the app, Caddy and
# Interlock inside one Docker-in-Docker "box" held to a small server's memory
# and processor, load them from k6 in a container of its own, and write one
# record to estate/out/result.json. See docs/PERFORMANCE.md, "The estate on
# one small server".
#
#   make estate                    BOX=small (512 MiB, 1 CPU), APPS=6
#   make estate BOX=large APPS=8   2048 MiB, 1 CPU
#   make estate-fit                APPS 2, 4, 6 … 12 until one fails
#
# Exits 0 pass, 1 fail, 2 skipped, 3 inconclusive. The box needs a
# privileged container, so rootless Docker gives skipped. This runs only on
# a developer's computer, never in CI.
set -uo pipefail
cd "$(dirname "$0")/.."

MODE="${ESTATE_MODE:-estate}"   # estate or fit
OUT=estate/out
FACTS="$OUT/facts"
RESULT="$OUT/result.json"
rm -rf "$OUT"
mkdir -p "$FACTS" bin
rm -f bin/estateresult
work="$(mktemp -d)"
box=""
k6c=""
sampler=""
TAG="$$"

# Pinned images. The box is Docker-in-Docker; Caddy is Gas standalone's;
# Interlock is its latest published image, which has -init.
DIND="docker:28.5.2-dind@sha256:2a232a42256f70d78e3cc5d2b5d6b3276710a0de0596c145f627ecfae90282ac"
CADDY="caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0"
INTERLOCK="ghcr.io/uppertoe/vps-scaffold-auth:latest@sha256:43a1c960dfba5c71df5a9d97520754810ea29afcf2ab4796c43f975e7411a7dc"
ALPINE="alpine:3.22.2@sha256:4b7ce07002c69e8f3d704a9c5d6fd3053be500b7f1c69fc0d80990c2ad8dd412"

IDLE_SECONDS="${ESTATE_IDLE_SECONDS:-60}"
PHASE_SECONDS="${ESTATE_PHASE_SECONDS:-60}"

fact() { printf '%s=%s\n' "$1" "$2" >>"$FACTS/$3.facts"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

stop_containers() {
  [ -n "${sampler:-}" ] && kill "$sampler" 2>/dev/null
  sampler=""
  [ -n "$k6c" ] && docker rm -f "$k6c" >/dev/null 2>&1
  [ -n "$box" ] && docker rm -f "$box" >/dev/null 2>&1
  k6c=""; box=""
}

# The record is written whatever happens.
finish() {
  trap - EXIT INT TERM
  stop_containers
  rm -rf "$work"
  fact finished_at "$(now)" run
  if [ -x bin/estateresult ]; then
    rm -f "$RESULT"
    bin/estateresult -facts "$FACTS" -out "$RESULT"
    code=$?
    case "$code" in 0|1|2|3) [ -f "$RESULT" ] && exit "$code" ;; esac
  fi
  printf '{\n  "schema": "backbar.estate/1",\n  "outcome": "inconclusive",\n  "reason": "The result tool did not decide an outcome."\n}\n' >"$RESULT"
  echo "make estate: inconclusive. The result tool did not decide an outcome." >&2
  exit 3
}
trap finish EXIT
trap 'fact interrupted "The run was interrupted." run; exit' INT TERM

skip() { fact skip "$1" run; exit; }
# bgwait runs a command that may take long in the background and waits for
# it, so that an interrupt reaches the trap at once.
bgwait() { "$@" & local p=$!; wait "$p"; }
inconclusive() { fact inconclusive "$1" run; exit; }

fact started_at "$(now)" run
fact commit "$(git rev-parse HEAD 2>/dev/null || echo unknown)" run
if [ -n "$(git status --porcelain 2>/dev/null)" ]; then fact dirty true run; else fact dirty false run; fi
fact auth_chain not-measured run
fact auth_chain_reason "Load reaches the apps through Caddy without the gateway, because the gateway's demonstration build that serves personas is not complete yet; the gateway runs in the box so that its memory counts." run

if ! command -v go >/dev/null 2>&1; then
  skip "make estate needs Go, which this computer does not have. Run make doctor, which says how to install it."
fi
go build -o bin/estateresult ./estate/result || inconclusive "The result tool did not build."

# The box.
BOX="${BOX:-small}"
case "$BOX" in
  small) mib=512; cpus=1 ;;
  large) mib=2048; cpus=1 ;;
  *) skip "BOX=$BOX is not small or large" ;;
esac
case "${BOX_MEMORY_MIB:-}" in '') ;; *[!0-9]*) skip "BOX_MEMORY_MIB=${BOX_MEMORY_MIB} is not a whole number of MiB" ;; *) mib="$BOX_MEMORY_MIB" ;; esac
case "${BOX_CPUS:-}" in '') ;; *[!0-9.]*) skip "BOX_CPUS=${BOX_CPUS} is not a number" ;; *) cpus="$BOX_CPUS" ;; esac
fact box "$BOX" run
fact box_memory_mib "$mib" run
fact box_cpus "$cpus" run

if [ "$MODE" = fit ]; then
  ns="2 4 6 8 10 12"
else
  APPS="${APPS:-6}"
  case "$APPS" in
    [1-9]|1[0-2]) ;;
    *) skip "APPS=$APPS is outside 1 to 12" ;;
  esac
  ns="$APPS"
  fact apps "$APPS" run
fi

# Docker, its daemon and enough memory for the box, k6 and the computer.
command -v docker >/dev/null 2>&1 || skip "docker is not installed"
docker info >/dev/null 2>&1 || skip "the Docker daemon is not running"
fact docker_version "$(docker version --format '{{.Server.Version}}' 2>/dev/null | head -1)" run
total="$(docker info --format '{{.MemTotal}}' 2>/dev/null | head -1)"
case "$total" in ''|*[!0-9]*) total=0 ;; esac
total_mib=$(( total / 1048576 ))
fact mem_gib "$(( total / 1073741824 ))" run
need=$(( mib + 256 + 512 ))
[ "$total_mib" -ge "$need" ] || skip "the computer has $total_mib MiB, less than the box, k6 and 512 MiB to spare"

fact image_caddy "$CADDY" run
fact image_interlock "$INTERLOCK" run

# The seeded dataset every app copy starts from.
if ! bgwait make seed SIZE=10k >"$OUT/seed.log" 2>&1; then
  inconclusive "The 10k dataset could not be built; see $OUT/seed.log."
fi
side=perf/data/10k-1.json
fact dataset 10k run
fact dataset_size 10000 run
fact dataset_seed 1 run
fact dataset_checksum "$(sed -n 's/.*"checksum": *"\(sha256:[0-9a-f]*\)".*/\1/p' "$side" | head -1)" run

# The app's image, built once and loaded into each box.
bgwait docker build -q -t estate-app:local . >"$OUT/build.log" 2>&1 || inconclusive "The app's image did not build; see $OUT/build.log."
fact image_app "$(docker inspect -f '{{.Id}}' estate-app:local 2>/dev/null | head -1)" run
docker save -o "$work/app.tar" estate-app:local || inconclusive "The app's image could not be saved for the box."

# k6, the pinned build from tools/perf, for Linux.
want="$(go -C tools/perf list -m -f '{{.Version}}' go.k6.io/k6 2>/dev/null)"
fact k6_version "$want" run
arch="$(docker version --format '{{.Server.Arch}}' 2>/dev/null | head -1)"
case "$arch" in arm64|aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
if [ ! -x bin/k6-linux-"$arch" ]; then
  GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go -C tools/perf build -o "$PWD/bin/k6-linux-$arch" go.k6.io/k6 \
    || inconclusive "k6 $want could not be built for Linux."
fi

inner() { docker exec "$box" docker "$@"; }
cg() { docker exec "$box" cat "/sys/fs/cgroup/$1" 2>/dev/null | head -1; }
mibof() { case "$1" in ''|*[!0-9]*) echo "" ;; *) awk -v b="$1" 'BEGIN { printf "%.1f", b / 1048576 }' ;; esac; }

# start_box brings up a fresh box with n app copies, or skips.
start_box() {
  local n=$1 err
  err="$(docker run -d --privileged --name "estate-box-$TAG" --memory "${mib}m" --memory-swap "${mib}m" --cpus "$cpus" "$DIND" 2>&1)"
  if [ $? -ne 0 ]; then
    case "$err" in
      *privileged*|*rootless*|*userns*|*"user namespace"*) skip "Docker refused a privileged container, as rootless Docker does" ;;
      *) skip "the box did not start" ;;
    esac
  fi
  box="$(printf '%s' "$err" | tail -1)"
  local max want_b
  max="$(cg memory.max)"
  want_b=$(( mib * 1048576 ))
  [ "$max" = "$want_b" ] || skip "the box's cgroup reports memory.max $max, not $want_b"

  # The box's own Docker.
  local i
  for i in $(seq 1 60); do bgwait inner info >/dev/null 2>&1 && break; sleep 1; done
  bgwait inner info >/dev/null 2>&1 || inconclusive "The Docker inside the box did not start."

  docker exec -i "$box" docker load <"$work/app.tar" >/dev/null || inconclusive "The app's image could not be loaded into the box."
  docker exec "$box" mkdir -p /estate
  docker cp perf/data/10k-1.db "$box:/estate/data.db" >/dev/null || inconclusive "The dataset could not be copied into the box."
  caddyfile "$n" >"$work/Caddyfile"
  docker cp "$work/Caddyfile" "$box:/estate/Caddyfile" >/dev/null
  inner network create estate >/dev/null

  # The gateway, at rest: its own configuration, written by its -init.
  inner volume create auth_data >/dev/null
  printf '@contract\t2\n\nstarter\tuser\tUser\tapp.{$DOMAIN}\n@label\tstarter\tStarter app\n@path\tstarter\t*\tuser\n' >"$work/app-roles.tsv"
  docker exec "$box" mkdir -p /estate/auth
  docker cp "$work/app-roles.tsv" "$box:/estate/auth/app-roles.tsv" >/dev/null
  inner run --rm -v /estate/auth:/work --user 0 "$INTERLOCK" -init /work/.env -init-profile personal >"$OUT/interlock-init.log" 2>&1
  inner run -d --name interlock --network estate --memory 128m --read-only --tmpfs /tmp \
    --env-file /estate/auth/.env -e RESTORE_GUARD_DIR=/guard -e APP_ROLES_FILE=/etc/vps-auth/app-roles.tsv -e DOMAIN=estate -e AUTH_PUBLIC_URL=https://auth.estate \
    -e COOKIE_DOMAIN=estate -e DEFAULT_REDIRECT=https://estate/ -e ADMIN_EMAILS=admin@example.org \
    -e "EMAIL_FROM=Estate <estate@example.org>" -e SMTP_HOST=localhost -e SMTP_USERNAME=estate -e SMTP_PASSWORD=estate \
    -v auth_data:/data -v auth_guard:/guard -v /estate/auth:/etc/vps-auth:ro "$INTERLOCK" >"$OUT/interlock-run.log" 2>&1 \
    || fact interlock_not_started true run

  for i in $(seq 1 "$n"); do
    inner volume create "app$i" >/dev/null
    inner run --rm -v "app$i:/data" -v /estate:/src "$ALPINE" sh -c 'cp /src/data.db /data/app.db && chown -R 65532:65532 /data' >/dev/null \
      || { fact inconclusive "app-$i's data could not be prepared." "phase.$2"; return 1; }
    inner run -d --name "app-$i" --network estate --memory 128m --read-only --tmpfs /tmp \
      -e LISTEN_ADDR=:8080 -e "PUBLIC_URL=https://app-$i.estate" -e SQLITE_PATH=/data/app.db \
      -e SNAPSHOT_PATH=/data/snapshot/app.db -e EMAIL_BACKEND=off \
      -e TIME_ZONE=UTC -e GATEWAY_ASSERTION=off -v "app$i:/data" estate-app:local >/dev/null \
      || { fact inconclusive "app-$i did not start." "phase.$2"; return 1; }
  done
  inner run -d --name caddy --network estate --memory 64m -p 80:80 -v /estate/Caddyfile:/etc/caddy/Caddyfile:ro "$CADDY" >/dev/null \
    || { fact inconclusive "Caddy did not start." "phase.$2"; return 1; }
  # What is running, and each container's own log, for finding a fault;
  # these stay in estate/out and never enter the record.
  sleep 5
  { inner ps -a; for i in interlock caddy $(seq -f 'app-%g' 1 "$n"); do echo "== $i"; inner logs --tail 20 "$i" 2>&1; done; } >"$OUT/box-$2.log" 2>&1
  return 0
}

# The box's working set, memory.current less the file cache the kernel can
# take back (inactive_file), is what decides whether the apps fit. A loop
# samples it several times a second during a load phase and keeps the
# maximum, so start-up and cache never count.
working_set_bytes() {
  local c i
  c="$(cg memory.current)"
  case "$c" in ''|*[!0-9]*) return ;; esac
  i="$(docker exec "$box" cat /sys/fs/cgroup/memory.stat 2>/dev/null | awk '$1 == "inactive_file" { print $2; exit }')"
  case "$i" in ''|*[!0-9]*) i=0 ;; esac
  echo $(( c - i ))
}

start_sampler() {
  rm -f "$work/ws"
  (
    m=0; n=0
    while [ ! -f "$work/ws.stop" ]; do
      w="$(working_set_bytes)"
      if [ -n "$w" ]; then
        [ "$w" -gt "$m" ] && m=$w
        n=$((n + 1))
        echo "$m $n" >"$work/ws.tmp" && mv "$work/ws.tmp" "$work/ws"
      fi
      sleep 0.25
    done
  ) &
  sampler=$!
}

stop_sampler() {
  touch "$work/ws.stop"
  [ -n "${sampler:-}" ] && wait "$sampler" 2>/dev/null
  sampler=""
  rm -f "$work/ws.stop"
  local line max count
  line="$(head -1 "$work/ws" 2>/dev/null)"
  max="${line%% *}"; count="${line##* }"
  case "$max" in ''|*[!0-9]*) ;; *) fact box_working_set_peak_mib "$(mibof "$max")" "$1" ;; esac
  case "$count" in ''|*[!0-9]*) fact box_working_set_samples 0 "$1" ;; *) fact box_working_set_samples "$count" "$1" ;; esac
}

working_set() { mibof "$(working_set_bytes)"; }

box_oom_kills() { docker exec "$box" cat /sys/fs/cgroup/memory.events 2>/dev/null | awk '$1 == "oom_kill" { print $2; exit }'; }

# caddyfile routes each app by host name. The identity headers k6 sets pass
# through, which only this benchmark does: a deployed Caddy replaces them.
caddyfile() {
  printf '{\n\tauto_https off\n\tadmin off\n}\n'
  local i
  for i in $(seq 1 "$1"); do
    printf 'http://app-%d.estate:80 {\n\treverse_proxy app-%d:8080\n}\n' "$i" "$i"
  done
}

# run_load runs one phase of k6 against the box.
run_load() {
  local phase=$1 n=$2 noisy=$3 f="phase.$1"
  local summary="/out/$f.summary.json"
  local oom_before
  oom_before="$(box_oom_kills)"
  start_sampler
  mkdir -p "$work/out"
  k6c="estate-k6-$TAG"
  bgwait docker run -d --name "$k6c" --network "container:$box" --cpus 1 --memory 256m \
    -v "$PWD/bin/k6-linux-$arch:/k6:ro" -v "$PWD/estate/k6:/scripts:ro" -v "$work/out:/out" "$ALPINE" \
    /k6 run --quiet -e BASE=http://127.0.0.1:80 -e "APPS=$n" -e "RATE_PER_APP=${RATE_PER_APP:-5}" \
    -e "NOISY_FACTOR=$noisy" -e "DURATION=${PHASE_SECONDS}s" --summary-export "$summary" /scripts/estate.js >/dev/null 2>&1 \
    || { fact inconclusive "k6 did not start." "$f"; k6c=""; return; }
  bgwait docker wait "$k6c" >"$work/k6.exit" 2>/dev/null
  fact k6_exit "$(head -1 "$work/k6.exit")" "$f"
  stop_sampler "$f"
  local oom_after
  oom_after="$(box_oom_kills)"
  case "$oom_before$oom_after" in *[!0-9]*|'') ;; *) fact box_oom_kill "$(( oom_after - oom_before ))" "$f" ;; esac
  docker rm -f "$k6c" >/dev/null 2>&1; k6c=""
  [ -f "$work/out/$f.summary.json" ] && cp "$work/out/$f.summary.json" "$FACTS/"
  fact box_memory_peak_mib "$(mibof "$(cg memory.peak)")" "$f"
  local i
  local c
  for c in caddy interlock $(seq -f 'app-%g' 1 "$n"); do
    case "$(inner inspect -f '{{.State.OOMKilled}}' "$c" 2>/dev/null)" in true) fact "oom_kill.$c" 1 "$f" ;; *) fact "oom_kill.$c" 0 "$f" ;; esac
  done
  case "$(docker inspect -f '{{.State.OOMKilled}}' "$box" 2>/dev/null)" in true) fact box_oom_killed true "$f" ;; esac
}

if [ "$MODE" = fit ]; then
  fact fit "" run
  tried=""
  phases=""
  for n in $ns; do
    tried="$tried $n"; phases="$phases mixed.$n"
    sed -i.bak '/^fit=/d;/^phases=/d' "$FACTS/run.facts"; rm -f "$FACTS/run.facts.bak"
    fact fit "${tried# }" run
    fact phases "${phases# }" run
    if start_box "$n" "mixed.$n"; then
      bgwait sleep "$IDLE_SECONDS"
      run_load "mixed.$n" "$n" 1
    fi
    stop_containers
    bin/estateresult -facts "$FACTS" -check "mixed.$n" || break
  done
  exit
fi

# make estate: idle, mixed, noisy on one box.
n="$ns"
start_box "$n" idle || exit
fact phases "idle" run
bgwait sleep "$IDLE_SECONDS"
fact box_memory_current_mib "$(mibof "$(cg memory.current)")" phase.idle
ws="$(working_set)"
[ -n "$ws" ] && fact box_working_set_mib "$ws" phase.idle
while read -r name usage; do
  case "$name" in caddy|interlock|app-[0-9]|app-[0-9][0-9]) fact "container_memory_mib.$name" "$usage" phase.idle ;; esac
done < <(inner stats --no-stream --format '{{.Name}} {{.MemUsage}}' 2>/dev/null \
  | awk '{ v=$2; u=v; gsub(/[0-9.]/, "", u); gsub(/[^0-9.]/, "", v); m=(u=="GiB")?v*1024:(u=="KiB"||u=="kB")?v/1024:v; printf "%s %.1f\n", $1, m }')

sed -i.bak '/^phases=/d' "$FACTS/run.facts"; rm -f "$FACTS/run.facts.bak"
fact phases "idle mixed" run
run_load mixed "$n" 1
sed -i.bak '/^phases=/d' "$FACTS/run.facts"; rm -f "$FACTS/run.facts.bak"
fact phases "idle mixed noisy" run
run_load noisy "$n" "${NOISY_FACTOR:-10}"
