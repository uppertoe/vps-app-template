#!/usr/bin/env bash
# check-ci-tenancy.sh: make ci (scripts/ci.sh) on an app that declares
# teams (Gas #59). The locked-down probe starts the image with
# GATEWAY_SENDS_TEAM=true, GATEWAY_ASSERTION=enforce and
# GATEWAY_SIGNING_KEYS_FILE naming the dev key set, which it mounts; without
# testdata/dev-signing-keys.pub it fails, naming the file, before starting
# the image; and kitgate runs on the image CI built, with the app's own
# matrix. An app without teams runs exactly as before.
#
# ci.sh runs in copies of this checkout with stand-ins for go, make, docker
# and curl, which record what they are asked to do and succeed.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-ci-tenancy: $*" >&2; exit 1; }

unset CI_SMOKE_HTTP_PORT
fakes="$work/bin"
mkdir -p "$fakes"
cat >"$fakes/go" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_DIR/go.log"
case "$*" in
  "list -m -f {{.Version}} github.com/uppertoe/vps-app-kit") echo v0.0.0-check ;;
  "env GOVERSION") echo go1.27.4 ;;
esac
exit 0
SH
cat >"$fakes/make" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_DIR/make.log"
exit 0
SH
cat >"$fakes/docker" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_DIR/docker.log"
case "$1" in
run)
  case " $* " in *" --name app-ci "*) printf '%s\n' "$@" > "$FAKE_DIR/run.args" ;; esac
  echo cafe ;;
create) echo cafe ;;
cp) last=""; for a in "$@"; do last="$a"; done; : > "$last" ;;
exec) case " $* " in *" -routes "*) printf 'GET /notes role user\n' ;; esac ;;
inspect) echo 10001 ;;
esac
exit 0
SH
cat >"$fakes/curl" <<'SH'
#!/bin/sh
for a in "$@"; do last="$a"; done
printf '%s\n' "$last" >> "$FAKE_DIR/curl.log"
case "$last" in */dev/identity) printf 404 ;; *) printf 401 ;; esac
SH
printf '#!/bin/sh\nexit 0\n' >"$fakes/sleep"
chmod +x "$fakes"/*

# runci <name> <teams|tenancy|none> <keys 0|1>: a copy, ci.sh, and its logs in
# $work/<name>.
runci() {
  local name=$1 declaration=$2 keys=$3 app="$work/$1/app"
  mkdir -p "$work/$name/fake" "$app"
  (cd "$root" && git ls-files -z | xargs -0 tar -cf -) | tar -xf - -C "$app"
  case "$declaration" in
    teams) perl -0pi -e 's{\nrecords:\n}{\nteams:\n  label: Team\nrecords:\n}; s{(  - table: notes\n)}{$1    team: team\n}' "$app/app.yaml" ;;
    tenancy) perl -0pi -e 's{\nrecords:\n}{\ntenancy:\n  label: Team\nrecords:\n}; s{(  - table: notes\n)}{$1    tenant: team\n}' "$app/app.yaml" ;;
  esac
  if [[ $declaration != none ]]; then
    grep -q "^$declaration:" "$app/app.yaml" || fail "could not declare teams in the copy"
  fi
  [[ $keys == 1 ]] || rm -f "$app/testdata/dev-signing-keys.pub"
  printf '#!/bin/sh\nexit 0\n' >"$app/scripts/standalone-check.sh"
  set +e
  (cd "$app" && PATH="$fakes:$PATH" FAKE_DIR="$work/$name/fake" SKIP_MUTATE=1 scripts/ci.sh) >"$work/$name/out" 2>&1
  echo $? >"$work/$name/code"
  set -e
}
arg_after() { awk -v k="$2" 'p {print; exit} $0 == k {p=1}' "$1"; }
envval() { # envval <args file> <NAME>
  awk -v n="$2" 'p {split($0, kv, "="); if (kv[1] == n) {sub(/^[^=]*=/, ""); print; exit}; p=0} $0 == "-e" || $0 == "--env" {p=1} index($0, "--env=" n "=") == 1 {sub(/^--env=[^=]*=/, ""); print; exit}' "$1"
}

assert_probe_port() {
  local dir=$1 port=$2
  [[ "$(arg_after "$dir/fake/run.args" -p)" == "127.0.0.1:$port:8080" ]] || fail "wrong probe port mapping"
  printf 'http://127.0.0.1:%s/dev/identity\nhttp://127.0.0.1:%s/notes\n' "$port" "$port" > "$dir/want.urls"
  cmp "$dir/want.urls" "$dir/fake/curl.log" || fail "probe URLs do not match the published port"
}

# --- A tenanted app with the dev key set.
runci tenanted teams 1
d="$work/tenanted"
[[ "$(cat "$d/code")" == 0 ]] || { tail -30 "$d/out" >&2; fail "ci.sh failed on a tenanted app with the dev key set"; }
assert_probe_port "$d" 18080
args="$d/fake/run.args"
[[ -f "$args" ]] || fail "the locked-down probe never started the image"
[[ "$(envval "$args" GATEWAY_SENDS_TEAM)" == true ]] || fail "the probe did not pass GATEWAY_SENDS_TEAM=true: $(tr '\n' ' ' <"$args")"
[[ "$(envval "$args" GATEWAY_ASSERTION)" == enforce ]] || fail "the probe did not pass GATEWAY_ASSERTION=enforce: $(tr '\n' ' ' <"$args")"
keys="$(envval "$args" GATEWAY_SIGNING_KEYS_FILE)"
mount="$(grep -E 'dev-signing-keys\.pub' "$args" | head -1 || true)"
case "$mount" in
  *type=*) target="$(tr ',' '\n' <<<"$mount" | sed -n 's/^\(target\|destination\|dst\)=//p' | head -1)" ;;
  *) target="$(cut -d: -f2 <<<"$mount")" ;;
esac
[[ -n "$keys" && "$keys" == "$target" ]] || fail "GATEWAY_SIGNING_KEYS_FILE is '$keys', and the dev key set is mounted at '$target'; they must be the same file"
grep -E 'cmd/kitgate@' "$d/fake/go.log" >"$d/kitgate" || fail "kitgate did not run on a tenanted app"
grep -q -- '-image app:ci' "$d/kitgate" || fail "kitgate did not run on the image CI built: $(cat "$d/kitgate")"
grep -q -- '-matrix' "$d/kitgate" && fail "kitgate was given a matrix other than the app's own: $(cat "$d/kitgate")"
grep -q '^skipped: the standalone profile (app.yaml declares teams' "$d/out" || fail "ci.sh did not skip the standalone profile, with its reason, for an app with teams"
[[ "$(grep -c '^build ' "$d/fake/docker.log")" == 1 ]] || fail "ci.sh built more than one image for a tenanted app:
$(grep '^build ' "$d/fake/docker.log")"

# --- A tenanted app without the dev key set.
runci nokeys teams 0
d="$work/nokeys"
[[ "$(cat "$d/code")" != 0 ]] || fail "ci.sh passed a tenanted app with no testdata/dev-signing-keys.pub"
grep -q 'dev-signing-keys.pub' "$d/out" || { tail -20 "$d/out" >&2; fail "the failure does not name testdata/dev-signing-keys.pub"; }
[[ ! -f "$d/fake/run.args" ]] || fail "the probe started the image before checking the key set"

# --- An app without tenancy.
CI_SMOKE_HTTP_PORT=0043210 runci plain none 0
d="$work/plain"
[[ "$(cat "$d/code")" == 0 ]] || { tail -30 "$d/out" >&2; fail "ci.sh failed on an app without teams and without testdata/"; }
assert_probe_port "$d" 43210
args="$d/fake/run.args"
for k in GATEWAY_SENDS_TEAM GATEWAY_ASSERTION GATEWAY_SIGNING_KEYS_FILE; do
  [[ -z "$(envval "$args" "$k")" ]] || fail "an app without teams was given $k"
done
grep -q 'signing-keys' "$args" && fail "an app without teams had a key set mounted"
grep -E 'cmd/kitgate@' "$d/fake/go.log" | grep -q -- '-image app:ci' || fail "kitgate did not run on an app without teams"

# The preceding template taught the old declaration spelling.
runci legacy tenancy 1
d="$work/legacy"
[[ "$(cat "$d/code")" == 0 ]] || { tail -30 "$d/out" >&2; fail "ci.sh failed on an app declaring legacy tenancy"; }
[[ "$(envval "$d/fake/run.args" GATEWAY_SENDS_TEAM)" == true ]] || fail "the probe missed the legacy tenancy declaration"
grep -q '^skipped: the standalone profile (app.yaml declares teams' "$d/out" || fail "ci.sh did not skip standalone for the legacy tenancy declaration"

# Invalid input stops before the Go tool, make or Docker can write or clean up.
mkdir "$work/invalid"
for value in '' 0 65536 -1 1e2 '80:80' 999999999999999999; do
  if (cd "$d/app" && CI_SMOKE_HTTP_PORT="$value" PATH="$fakes:$PATH" FAKE_DIR="$work/invalid" scripts/ci.sh) > "$work/invalid.out" 2>&1; then
    fail "ci.sh accepted an invalid smoke port"
  fi
  grep -q 'CI_SMOKE_HTTP_PORT must be a decimal port' "$work/invalid.out" || fail "missing port diagnostic"
  [[ -z "$(ls -A "$work/invalid")" ]] || fail "ci.sh ran tools before validating the port"
done

echo "check-ci-tenancy: ok"
