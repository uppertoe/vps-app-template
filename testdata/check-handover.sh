#!/usr/bin/env bash
# check-handover.sh: make handover, in an app made with init.sh, writes a
# handover that carries the declaration and the server bundle unchanged, and
# refuses while a provisional: HARD: decision remains. The digest is given,
# so the check needs no registry or Docker.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-handover: $*" >&2; exit 1; }

app="$work/app"
mkdir "$app"
(cd "$root" && git ls-files -co --exclude-standard -z | xargs -0 tar -cf -) | tar -xf - -C "$app"
cd "$app"
scripts/init.sh --offline --yes --name rota --title "Rota" --owner example-owner --repo rota \
  --module github.com/example-owner/rota --time-zone Australia/Melbourne \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/init.log" 2>&1 \
  || { tail -40 "$work/init.log" >&2; fail "init.sh failed"; }
cat >deploy/handover.yaml <<'YAML'
roles:
  user: everyone at example.org
  admin: Check Person (check@example.org)
accounts: []
YAML
digest="sha256:$(printf 'check' | shasum -a 256 | cut -d' ' -f1)"
DIGEST="$digest" scripts/handover.sh >"$work/out" 2>&1 || { cat "$work/out" >&2; fail "make handover failed"; }
python3 - "$digest" <<'PY' || fail "the handover is not what the app holds"
import json, sys
h = json.load(open("bin/handover.json"))
assert h["handover"] == 1 and h["app"] == "rota", h["app"]
assert h["image"] == "ghcr.io/example-owner/rota:main@" + sys.argv[1], h["image"]
assert h["host"] == "rota.{$DOMAIN}", h["host"]
assert h["declaration"] == json.load(open("deploy/declaration.json")), "declaration changed"
for f in ("docker-compose.yml", "rota.caddy", ".env.example", "backup.env.example"):
    assert h["bundle"][f] == open("deploy/apps/rota/" + f).read(), f
assert "TIME_ZONE" in h["settings"]["required"] and "PUBLIC_URL" in h["settings"]["required"]
assert h["roles"] == {"user": "everyone at example.org", "admin": "Check Person (check@example.org)"}, h["roles"]
PY
[[ -z "${HANDOVER_OUT:-}" ]] || cp bin/handover.json "$HANDOVER_OUT"

printf '\n5. provisional: HARD: personal, because the app keeps names\n' >>design-docs/_index.md
rm bin/handover.json
if DIGEST="$digest" scripts/handover.sh >"$work/hard" 2>&1; then fail "make handover ran with a provisional: HARD: decision waiting"; fi
if ! grep -q 'design-docs/_index.md' "$work/hard" || ! grep -q 'may not be handed over' "$work/hard"; then
  cat "$work/hard" >&2; fail "the refusal did not name the decision"
fi
[[ ! -e bin/handover.json ]] || fail "a refused handover still wrote bin/handover.json"
echo "check-handover: ok"
