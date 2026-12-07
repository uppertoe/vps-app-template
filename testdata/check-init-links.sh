#!/usr/bin/env bash
# check-init-links.sh: init.sh renames the template's module path to the
# app's, but links that name the template or the kit must keep naming them.
# The app's README says the app came from the template, with a link to it.
# init.sh also writes the time zone it is given into the server bundle, and
# refuses a zone the app would refuse, or a design it does not offer, before
# changing anything. A new app keeps its own palette unless its author
# chooses a pack. init.sh keeps the development key set in testdata/, and
# removes the rest of that folder, which holds the template's own checks.
# The check runs init.sh in a copy of this checkout and reads the result.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-init-links: $*" >&2; exit 1; }

copy() { mkdir "$1"; (cd "$root" && git ls-files -z | xargs -0 tar -cf -) | tar -xf - -C "$1"; }

bad="$work/bad"
copy "$bad"
if (cd "$bad" && scripts/init.sh --offline --yes --name rota --title "Rota" \
  --module github.com/example-owner/rota --time-zone Australia/Nowhere \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/bad.log" 2>&1); then
  fail "init.sh accepted the time zone Australia/Nowhere"
fi
grep -q 'time zone must be named' "$work/bad.log" || { cat "$work/bad.log" >&2; fail "init.sh refused the time zone without saying why"; }
grep -q '^name: starterapp$' "$bad/app.yaml" || fail "init.sh changed the copy before refusing the time zone"

rm -rf "$bad"; copy "$bad"
if (cd "$bad" && scripts/init.sh --offline --yes --name rota --title "Rota" \
  --module github.com/example-owner/rota --time-zone UTC --pack plaid \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/bad.log" 2>&1); then
  fail "init.sh accepted the design plaid"
fi
grep -q 'design must be own' "$work/bad.log" || { cat "$work/bad.log" >&2; fail "init.sh refused the design without saying why"; }
grep -q '^name: starterapp$' "$bad/app.yaml" || fail "init.sh changed the copy before refusing the design"

app="$work/app"
copy "$app"
(cd "$app" && TIME_ZONE=Australia/Melbourne scripts/init.sh --offline --yes --name rota --title "Rota" \
  --module github.com/example-owner/rota \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/init.log" 2>&1) \
  || { tail -40 "$work/init.log" >&2; fail "init.sh failed"; }

cd "$app"
grep -qx 'TIME_ZONE=Australia/Melbourne' deploy/apps/rota/.env.example \
  || fail "init.sh did not write TIME_ZONE from the environment into deploy/apps/rota/.env.example"
grep -q '^  name: ""$' brand/brand.yaml || fail "init.sh with --yes named a pack; a new app keeps its own palette unless its author chooses a pack"
[[ ! -e internal/web/v1_golden_test.go && ! -e brand/v1_golden_test.go ]] || fail "init.sh left the template's version 1 golden tests in the app"
cmp -s testdata/dev-signing-keys.pub "$root/testdata/dev-signing-keys.pub" \
  || fail "init.sh removed or changed testdata/dev-signing-keys.pub, which the workspaces recipe's make run reads"
others="$(find testdata -mindepth 1 ! -name dev-signing-keys.pub)"
[[ -z "$others" ]] || fail "init.sh left the template's own checks in testdata/:
$others"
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
