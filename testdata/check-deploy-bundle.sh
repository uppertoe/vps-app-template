#!/usr/bin/env bash
# check-deploy-bundle.sh: the server bundle in deploy/apps/starterapp/ must
# load with `docker compose config` before any settings exist, as it does in
# a server repo on a laptop, and must give the app at least 120 seconds to
# start, which a deploy on a one-vCPU server needs.
set -euo pipefail
cd "$(dirname "$0")/.."
compose=deploy/apps/starterapp/docker-compose.yml
fail() { echo "check-deploy-bundle: $*" >&2; exit 1; }

[[ ! -e deploy/apps/starterapp/.env ]] || fail "remove deploy/apps/starterapp/.env before running this check"
docker compose -f "$compose" config -q \
  || fail "docker compose config refuses $compose without a .env; keep env_file's 'required: false'"

secs="$(sed -n 's/^ *start_period: *\([0-9][0-9]*\)s.*/\1/p' "$compose" | head -n1)"
[[ -n "$secs" ]] || fail "$compose has no healthcheck start_period in whole seconds, such as 120s"
(( secs >= 120 )) || fail "$compose has start_period: ${secs}s; use 120s or more, because a deploy on a one-vCPU server can delay the first healthy answer by minutes"
echo "check-deploy-bundle: ok"
