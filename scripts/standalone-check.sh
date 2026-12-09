#!/usr/bin/env bash
# standalone-check.sh — run the standalone profile (deploy/standalone/) with
# the app's image and prove its boundary: an anonymous request is refused, a
# person with the role gets in, a person without it is refused, a forged
# identity header has no effect, and nothing but Caddy can reach the app.
#
#   scripts/standalone-check.sh [image]     default image: app:ci
#
# It exits 0 when every check passes, 1 when one fails, and 2 when it skips
# an app with teams, which this profile cannot run.
#
# KEEP=1 leaves the stack and its files in place afterwards, and prints
# where they are.
#
# Needs Docker with Compose v2.24 or later, and python3. The stack runs in a
# Compose project of its own, with no port published on this computer; the
# requests come from a curl container on Caddy's outside network. Authelia
# asks for a password only here, because adding an authenticator needs a
# phone; the rest of its configuration is the profile's own. Everything is
# removed at the end, whether the checks pass or fail.
set -euo pipefail

cd "$(dirname "$0")/.."
IMAGE="${1:-app:ci}"
# A header echo that stands in for the app in the last check.
ECHO_IMAGE="traefik/whoami:v1.12.0@sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44"
CURL_IMAGE="curlimages/curl:8.23.0@sha256:3fb7e13e5d179a845c97d78204f3f1064d1907037f26a3ebf91710571151fd93"
AUTHELIA_IMAGE="$(sed -n 's/^ *image: \(authelia\/authelia:.*\)$/\1/p' deploy/standalone/docker-compose.yml)"
NAME="$(sed -n 's/^name: *//p' app.yaml)"
SUB="$(sed -n 's/^subdomain: *//p' app.yaml)"
DOMAIN=standalone.internal
APP_HOST="$SUB.$DOMAIN"
PROJECT="standalone-check-$$"

fail() { echo "standalone-check: FAIL: $*" >&2; exit 1; }
pass() { echo "standalone-check: ok: $*"; }

# An app with teams (teams in app.yaml) starts only when the gateway
# signs each person's team, and Authelia signs nothing, so this profile
# cannot run it. The check says so and exits 2, as make perf does for a
# skip, so the skip never reads as a pass.
if grep -qE '^(teams|tenancy):' app.yaml; then
  echo "standalone-check: skipped: app.yaml declares teams, which need Interlock to sign the team each person works in. The standalone profile cannot run this app; see docs/STANDALONE.md."
  exit 2
fi

docker image inspect "$IMAGE" >/dev/null 2>&1 || fail "no image $IMAGE; build it first (docker build -t $IMAGE .)"

work="$(mktemp -d)"
compose() { docker compose -p "$PROJECT" --project-directory "$work/deploy/standalone" \
  -f "$work/deploy/standalone/docker-compose.yml" -f "$work/deploy/standalone/check.override.yml" "$@"; }
cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    echo "--- logs" >&2
    compose logs --no-color --tail 80 >&2 2>/dev/null || true
  fi
  if [[ "${KEEP:-}" == 1 ]]; then
    echo "standalone-check: KEEP=1: the stack is project $PROJECT, with its files in $work/deploy/standalone"
    exit $status
  fi
  docker rm -f "$PROJECT-probe" >/dev/null 2>&1 || true
  COMPOSE_PROFILES=echo compose down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
  exit $status
}
trap cleanup EXIT

# The profile as an operator would lay it out, beside the app's routes.
mkdir -p "$work/deploy/apps/$NAME"
cp -R deploy/standalone "$work/deploy/standalone"
cp "deploy/apps/$NAME/$NAME.caddy" "$work/deploy/apps/$NAME/"
s="$work/deploy/standalone"
rand() { od -An -tx1 -N32 /dev/urandom | tr -d ' \n'; }
printf 'DOMAIN=%s\nACME_EMAIL=check@example.org\n' "$DOMAIN" > "$s/.env"
printf 'AUTHELIA_SESSION_SECRET=%s\nAUTHELIA_STORAGE_ENCRYPTION_KEY=%s\nAUTHELIA_IDENTITY_VALIDATION_RESET_PASSWORD_JWT_SECRET=%s\n' \
  "$(rand)" "$(rand)" "$(rand)" > "$s/authelia.env"
printf 'PUBLIC_URL=https://%s\nGATEWAY_ASSERTION=off\nEMAIL_BACKEND=off\n' "$APP_HOST" > "$s/app.env"
grep -q 'policy: two_factor' "$s/authelia/configuration.yml" || fail "configuration.yml no longer asks for two_factor"
sed -i.bak 's/policy: two_factor/policy: one_factor/' "$s/authelia/configuration.yml" && rm "$s/authelia/configuration.yml.bak"
# The app's image, and no port published here.
cat > "$s/check.override.yml" <<EOF
services:
  caddy:
    ports: !reset []
  $NAME:
    image: $IMAGE
EOF

# Three people: alex holds both roles, blake only user, casey neither.
PASSWORD="$(rand)"
hash="$(docker run --rm "$AUTHELIA_IMAGE" authelia crypto hash generate argon2 \
  --password "$PASSWORD" --memory 8192 --iterations 1 --parallelism 1 | sed -n 's/^Digest: //p')"
[[ -n "$hash" ]] || fail "Authelia did not hash the test password"
cat > "$s/authelia/users.yml" <<EOF
users:
  alex:
    displayname: Alex Admin
    email: alex@example.org
    password: "$hash"
    groups: [user, admin]
  blake:
    displayname: Blake User
    email: blake@example.org
    password: "$hash"
    groups: [user]
  casey:
    displayname: Casey Outsider
    email: casey@example.org
    password: "$hash"
    groups: [visitors]
EOF

# The non-root services need to read these bind mounts even under a
# restrictive umask. The fixtures stay inside the private work directory.
chmod 0644 "$s/Caddyfile" "$work/deploy/apps/$NAME/$NAME.caddy" \
  "$s/authelia/configuration.yml" "$s/authelia/users.yml"

# Every container carries the platform's hardening, and every image but the
# app's is pinned by digest.
compose config --format json | python3 -c '
import json, sys
name, image = sys.argv[1], sys.argv[2]
bad = []
for svc, c in json.load(sys.stdin)["services"].items():
    user = str(c.get("user", ""))
    # volume-init runs as root, with only the capabilities chown needs.
    if svc != "volume-init" and (user in ("", "0", "root") or user.startswith(("0:", "root:"))):
        bad.append(f"{svc}: runs as root")
    if "ALL" not in c.get("cap_drop", []):
        bad.append(f"{svc}: does not drop every capability")
    if "no-new-privileges:true" not in c.get("security_opt", []):
        bad.append(f"{svc}: lacks no-new-privileges")
    if not c.get("read_only"):
        bad.append(f"{svc}: root file system is writable")
    if not c.get("mem_limit") or not c.get("pids_limit"):
        bad.append(f"{svc}: lacks a memory or process limit")
    if svc != name and "@sha256:" not in c.get("image", ""):
        bad.append(f"{svc}: image is not pinned by digest")
    if svc == name and (c.get("ports") or set(c.get("networks", {})) != {"app"}):
        bad.append(f"{svc}: publishes a port or joins a network other than app")
if bad:
    sys.exit("\n".join(bad))
' "$NAME" "$IMAGE" || fail "a container lacks the platform's hardening"
pass "every container is hardened, and every image but the app's is pinned"

compose up -d --wait --wait-timeout 180 >/dev/null || fail "the stack did not become healthy"
pass "the stack is up and healthy"

# A curl container on Caddy's outside network, which stands for the internet.
docker run -d --name "$PROJECT-probe" --network "${PROJECT}_edge" --entrypoint sleep "$CURL_IMAGE" 600 >/dev/null
caddy_ip="$(docker inspect -f "{{(index .NetworkSettings.Networks \"${PROJECT}_edge\").IPAddress}}" "$(compose ps -q caddy)")"
# req JAR PATH [curl args...] prints the status code, then the body, of
# https://APP_HOST/PATH; JAR is a cookie jar name, or - for none.
req() {
  local jar="$1" path="$2"; shift 2
  local j=()
  [[ "$jar" != - ]] && j=(-b "/tmp/$jar" -c "/tmp/$jar")
  docker exec "$PROJECT-probe" curl -sk --max-time 10 ${j[@]+"${j[@]}"} \
    --resolve "$APP_HOST:443:$caddy_ip" --resolve "auth.$DOMAIN:443:$caddy_ip" \
    -o /tmp/body -w '%{http_code}' "$@" "https://$APP_HOST$path" || true
}
body() { docker exec "$PROJECT-probe" cat /tmp/body; }
login() {
  local code
  code="$(docker exec "$PROJECT-probe" curl -sk --max-time 20 -c "/tmp/$1" -b "/tmp/$1" \
    --resolve "auth.$DOMAIN:443:$caddy_ip" -o /dev/null -w '%{http_code}' \
    -H 'Content-Type: application/json' \
    --data "{\"username\":\"$1\",\"password\":\"$PASSWORD\",\"keepMeLoggedIn\":false,\"targetURL\":\"https://$APP_HOST/\"}" \
    "https://auth.$DOMAIN/api/firstfactor")"
  [[ "$code" == 200 ]] || fail "$1 could not sign in to Authelia (HTTP $code)"
}
expect() { # expect WANT GOT what
  [[ " $1 " == *" $2 "* ]] || fail "$3: wanted HTTP $1, got $2"
  pass "$3 (HTTP $2)"
}

expect 200 "$(req - /)" "the public landing page answers anyone"

# 1. Nobody signed in.
expect "302 401" "$(req - /notes)" "an anonymous request for a user page is refused"
expect "302 401" "$(req - /admin)" "an anonymous request for an admin page is refused"
expect "302 401" "$(req - /admin -H 'Remote-User: alex' -H 'Remote-Email: alex@example.org' \
  -H 'Remote-Roles: user,admin' -H 'Remote-Groups: user,admin')" \
  "an anonymous request with forged identity headers is refused"

# 2. A person who holds the role.
login alex
expect 200 "$(req alex /admin)" "alex, who holds admin, opens the admin page"
login blake
expect 200 "$(req blake /notes)" "blake, who holds user, opens the notes page"
note="standalone check $$"
expect "200 303" "$(req blake /notes -X POST -H "Origin: https://$APP_HOST" --data-urlencode "body=$note")" \
  "blake adds a note"
req blake /notes >/dev/null
body | grep -q "$note" || fail "the note blake added is not listed"
pass "the note blake added is listed"

# 3. People without the role.
expect 403 "$(req blake /admin)" "blake, who does not hold admin, is refused the admin page"
# The refusal comes from Caddy's role check, not only from the app's own.
body | grep -q 'You do not hold the role this page needs' || fail "Caddy let blake through to the admin page; only the app refused"
pass "Caddy itself refuses blake the admin page"
login casey
expect 403 "$(req casey /notes)" "casey, who holds no role, is refused the notes page"

# 4. Forged headers from a signed-in person are deleted and change nothing.
expect 403 "$(req blake /admin -H 'Remote-Roles: user,admin' -H 'Remote-Groups: admin' \
  -H 'Remote-Email: alex@example.org' -H 'Remote-User: Alex Admin')" \
  "blake's forged admin headers do not open the admin page"
expect 200 "$(req blake /notes -H 'Remote-Email: alex@example.org' -H 'Remote-User: Alex Admin')" \
  "blake opens the notes page with forged headers naming alex"
body | grep -q 'Blake User' || fail "the notes page does not name blake"
! body | grep -q 'Alex Admin' || fail "the notes page names alex, from a forged header"
pass "the page names blake, not the forged alex"
expect 403 "$(req casey /notes -H 'Remote-Roles: user' -H 'Remote-Groups: user')" \
  "casey's forged user header does not open the notes page"

# 5. Nothing but Caddy reaches the app.
app_id="$(compose ps -q "$NAME")"
[[ "$(docker inspect -f '{{json .NetworkSettings.Ports}}' "$app_id")" =~ ^(\{\}|null|\{\"8080/tcp\":null\})$ ]] \
  || fail "the app publishes a port: $(docker inspect -f '{{json .NetworkSettings.Ports}}' "$app_id")"
pass "the app publishes no port"
app_ip="$(docker inspect -f "{{(index .NetworkSettings.Networks \"${PROJECT}_app\").IPAddress}}" "$app_id")"
for target in "http://$NAME:8080/healthz" "http://$app_ip:8080/healthz"; do
  if docker exec "$PROJECT-probe" curl -s --max-time 3 -o /dev/null "$target"; then
    fail "the outside network reaches the app at $target"
  fi
  if docker exec "$(compose ps -q authelia)" timeout 5 wget -q -O /dev/null "$target" 2>/dev/null; then
    fail "Authelia's network reaches the app at $target"
  fi
done
pass "neither the outside network nor Authelia's reaches the app"

# 6. What reaches the app. A header echo takes the app's place, under the
# app's name and on the app's network, and prints the headers Caddy sends.
# Forged headers that Authelia's answer would not replace must be gone too.
cat >> "$s/check.override.yml" <<EOF
  echo-as-app:
    image: $ECHO_IMAGE
    command: ["--port", "8080"]
    user: "65532:65532"
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    read_only: true
    mem_limit: 32m
    pids_limit: 32
    networks:
      app:
        aliases: [$NAME]
    profiles: [echo]
EOF
compose stop "$NAME" >/dev/null 2>&1
compose --profile echo up -d --no-deps echo-as-app >/dev/null 2>&1
forged=(-H 'Remote-User: Alex Admin' -H 'Remote-Email: alex@example.org' -H 'Remote-Roles: user,admin'
  -H 'Remote-Groups: admin' -H 'Remote-Name: Alex Admin' -H 'Remote-Tenant: forged'
  -H 'Remote-Assertion: forged' -H 'Remote-Reader: person')
for _ in $(seq 1 20); do [[ "$(req - /)" == 200 ]] && break; sleep 0.5; done
expect 200 "$(req - / "${forged[@]}")" "the echo, in the app's place, answers a public page sent forged headers"
! body | grep -qi '^Remote-' || fail "a forged identity header reached a public page: $(body | grep -i '^Remote-')"
! body | grep -q 'authelia_session' || fail "the Authelia session cookie reached a public page"
pass "no identity header reaches a public page"
expect 200 "$(req blake /notes "${forged[@]}")" "the echo answers blake's page sent forged headers"
got="$(body | grep -i '^Remote-' | tr -d '\r' | sort)"
want="$(printf 'Remote-Email: blake@example.org\nRemote-Roles: user\nRemote-User: Blake User\n')"
[[ "$got" == "$want" ]] || fail "the app was sent these identity headers for blake:
$got"
! body | grep -q 'authelia_session' || fail "the Authelia session cookie reached the app"
pass "the app is sent only Authelia's identity for blake, and no session cookie"

echo "standalone-check: every check passed"
