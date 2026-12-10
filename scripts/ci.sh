#!/usr/bin/env bash
# ci.sh — run, on this computer, every check the app's CI runs (make ci).
#
# It runs the checks in the order CI does and stops at the first failure.
# Checks that need Docker (gitleaks, the image, the locked-down probe,
# kitgate and the standalone profile) are skipped, with a message, when Docker is not running; CI still
# runs them. kitmutate runs only when app.yaml declares records, and takes a
# minute or two, so set SKIP_MUTATE=1 to leave it out.
set -euo pipefail

# The published image stays on loopback. Only its local test port is configurable.
smoke_http_port=${CI_SMOKE_HTTP_PORT-18080}
if [[ "$smoke_http_port" =~ ^0*([1-9][0-9]{0,4})$ ]] && (( BASH_REMATCH[1] <= 65535 )); then
  smoke_http_port=${BASH_REMATCH[1]}
else
  echo "CI_SMOKE_HTTP_PORT must be a decimal port between 1 and 65535" >&2
  exit 1
fi
probe_url="http://127.0.0.1:$smoke_http_port"

cd "$(dirname "$0")/.."

KIT=github.com/uppertoe/vps-app-kit
KIT_VERSION="$(go list -m -f '{{.Version}}' "$KIT")"
# Every tool runs with the toolchain go.mod names, as CI does.
GOTOOLCHAIN="$(go env GOVERSION)"
export GOTOOLCHAIN
# The gitleaks image CI uses (app-ci.yml); change them together.
GITLEAKS="zricethezav/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f"

step() { printf '\n== %s\n' "$*"; }
skipped=()
skip() { skipped+=("$1"); printf 'skipped: %s\n' "$1"; }

step "Lint: formatting, staticcheck, govulncheck and kitlint"
make lint

step "Tests with the race detector"
go vet ./...
PERF_HARNESS=1 go test -tags kittest -race -count=1 ./...

step "The previous release on this release's migrations (kitcompat)"
if git rev-parse --verify --quiet "origin/main^{commit}" >/dev/null; then
  go run "$KIT/cmd/kitcompat@$KIT_VERSION" -base origin/main .
else
  skip "kitcompat (there is no origin/main to compare with)"
fi

step "Generated files match a fresh generation"
if ! make check-generated; then
  echo "The generated files above differ. Run make generate, check the diff and commit it." >&2
  exit 1
fi

if docker info >/dev/null 2>&1; then
  step "Secrets in the history (gitleaks)"
  docker run --rm -v "$PWD:/repo:ro" "$GITLEAKS" detect --source /repo --no-banner --redact

  step "Build the image"
  docker build -t app:ci .
  id="$(docker create app:ci)"
  trap 'docker rm -f app-ci >/dev/null 2>&1 || true; docker volume rm app-ci-data >/dev/null 2>&1 || true' EXIT
  bin="$(mktemp)"
  docker cp "$id:/app" "$bin"
  docker rm "$id" >/dev/null
  if grep -q 'kit_dev_identity' "$bin"; then
    echo "The image was built with the dev tag." >&2
    exit 1
  fi
  rm -f "$bin"

  step "Run the image locked down and probe it"
  # An app that declares teams starts only with the gateway's team
  # setting, in enforce, and with a key set to load: the development key
  # set, whose private half was never kept, so nothing can sign for it.
  tenancy=()
  if grep -qE '^(teams|tenancy):' app.yaml; then
    keys=testdata/dev-signing-keys.pub
    if [[ ! -f "$keys" ]]; then
      echo "app.yaml declares teams, so the app starts only with a key set, and $keys is missing. Restore it from the template (uppertoe/vps-app-template, testdata/dev-signing-keys.pub)." >&2
      exit 1
    fi
    tenancy=(-e GATEWAY_SENDS_TEAM=true -e GATEWAY_ASSERTION=enforce
      -e GATEWAY_SIGNING_KEYS_FILE=/etc/vps-auth/signing-keys.pub
      -v "$PWD/$keys:/etc/vps-auth/signing-keys.pub:ro")
  fi
  docker rm -f app-ci >/dev/null 2>&1 || true
  docker volume create app-ci-data >/dev/null
  docker run -d --name app-ci --read-only --tmpfs /tmp --cap-drop ALL \
    --security-opt no-new-privileges:true --memory 256m --pids-limit 128 \
    -v app-ci-data:/data -e PUBLIC_URL=https://app.example.org \
    ${tenancy[@]+"${tenancy[@]}"} \
    -p "127.0.0.1:$smoke_http_port:8080" app:ci >/dev/null
  for _ in $(seq 1 30); do docker exec app-ci /app -healthcheck >/dev/null 2>&1 && break; sleep 1; done
  docker exec app-ci /app -healthcheck
  user="$(docker inspect -f '{{.Config.User}}' app-ci)"
  case "$user" in ""|0|root|0:*|root:*) echo "The image runs as root." >&2; exit 1 ;; esac
  code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
  test "$(code "$probe_url/dev/identity")" = 404 || { echo "/dev/identity is served by the image." >&2; exit 1; }
  for path in $(docker exec app-ci /app -routes | awk '$3 != "public" && $1 == "GET" && $2 !~ /[{]/ {print $2}'); do
    got="$(code -H 'Remote-Email: x@example.org' -H 'Remote-Email: y@example.org' -H 'Remote-Groups: admin' "$probe_url$path")"
    test "$got" = 401 || { echo "GET $path with repeated identity headers answered $got" >&2; exit 1; }
  done
  docker rm -f app-ci >/dev/null
  docker volume rm app-ci-data >/dev/null

  step "Access rules through the real gateway (kitgate)"
  go run "$KIT/cmd/kitgate@$KIT_VERSION" -image app:ci

  if grep -qE '^(teams|tenancy):' app.yaml; then
    skip "the standalone profile (app.yaml declares teams, which need Interlock; Authelia signs no team)"
  else
    step "The standalone profile, behind Caddy and Authelia without the platform"
    scripts/standalone-check.sh app:ci
  fi
else
  skip "gitleaks, the image build, the locked-down probe, kitgate and the standalone profile (Docker is not running)"
fi

if [[ "${SKIP_MUTATE:-}" == 1 ]]; then
  skip "kitmutate (SKIP_MUTATE=1 was set)"
elif grep -q '^records:' app.yaml; then
  step "The access matrix catches a missing check on every table and operation (kitmutate -ops)"
  go run "$KIT/cmd/kitmutate@$KIT_VERSION" -ops .
fi

echo
if [[ ${#skipped[@]} -gt 0 ]]; then
  echo "Every check that ran here passed. These were skipped here, and CI still runs them:"
  printf '  - %s\n' "${skipped[@]}"
else
  echo "Every check CI runs passed."
fi
