#!/usr/bin/env bash
# check-init-links.sh: init.sh renames the template's module path to the
# app's, but links that name the template or the kit must keep naming them.
# The app's README says the app came from the template, with a link to it.
# The check runs init.sh in a copy of this checkout and reads the result.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-init-links: $*" >&2; exit 1; }

app="$work/app"
mkdir "$app"
(cd "$root" && git ls-files -z | xargs -0 tar -cf -) | tar -xf - -C "$app"
(cd "$app" && scripts/init.sh --offline --yes --name rota --title "Rota" \
  --module github.com/example-owner/rota \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/init.log" 2>&1) \
  || { tail -40 "$work/init.log" >&2; fail "init.sh failed"; }

cd "$app"
grep -q '^module github.com/example-owner/rota$' go.mod || fail "go.mod does not name the app's module path"
grep -q '(https://github.com/uppertoe/vps-app-template)' README.md \
  || fail "the README's link to the template no longer names uppertoe/vps-app-template"
grep -q '(https://github.com/uppertoe/vps-app-kit)' README.md \
  || fail "the README's link to the kit no longer names uppertoe/vps-app-kit"
grep -q 'uses: uppertoe/vps-app-kit/.github/workflows/app-ci.yml@' .github/workflows/ci.yml \
  || fail "CI no longer calls the kit's workflow"
left="$(grep -rn 'github\.com/uppertoe/vps-app-template' . --exclude-dir=.git \
  | grep -v 'https://github\.com/uppertoe/vps-app-template' || true)"
[[ -z "$left" ]] || fail "the template's module path survives outside a link to the template:
$left"

echo "check-init-links: ok"
