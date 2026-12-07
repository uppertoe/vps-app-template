#!/usr/bin/env bash
# check-template-sync.sh: an app made with init.sh records where it started,
# and make template-sync then brings the template's later changes to the
# managed files. A file the app has not changed is updated, a file it has
# changed is left alone unless --merge is given, a file outside the managed
# list is never touched, and --check only warns. An app made before the
# record existed can adopt it.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-template-sync: $*" >&2; exit 1; }
g() { git -c user.name=check -c user.email=check@example.org -c commit.gpgsign=false "$@"; }

# A stand-in for the template's repository, holding this checkout.
tpl="$work/template"
mkdir "$tpl"
(cd "$root" && git ls-files -co --exclude-standard -z | xargs -0 tar -cf -) | tar -xf - -C "$tpl"
(cd "$tpl" && g init -q -b main && g add -A && g commit -q -m start)
start="$(git -C "$tpl" rev-parse HEAD)"

app="$work/app"
g clone -q "$tpl" "$app"
(cd "$app" && scripts/init.sh --offline --yes --name rota --title "Rota" \
  --module github.com/example-owner/rota --time-zone UTC \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/init.log" 2>&1) \
  || { tail -40 "$work/init.log" >&2; fail "init.sh failed"; }
cd "$app"
g add -A && g commit -q -m "the app"
export TEMPLATE_URL="$tpl"
grep -q '^rename name rota$' .template-sync || fail "init.sh did not record the app's name"
grep -qE '^managed AGENTS.md [0-9a-f]{40}$' .template-sync || fail "init.sh did not record AGENTS.md's starting version"
scripts/template-sync.sh --check >"$work/c0" 2>&1 || fail "--check failed on a fresh app"
grep -q 'match the template' "$work/c0" || { cat "$work/c0" >&2; fail "a fresh app is reported as behind the template"; }

# The template changes three managed files and adds one.
(cd "$tpl" \
  && printf '\nA new rule about deploy/apps/starterapp/.\n' >>docs/COPY.md \
  && printf '\nA new rule for every app.\n' >>AGENTS.md \
  && printf '\nAn old line, changed by the template.\n' >>docs/DESIGN.md \
  && printf '# New\n\nA new guide for starterapp.\n' >docs/NEW.md \
  && printf 'managed docs/NEW.md\n' >>.template-sync \
  && printf '\nThe template changed its README.\n' >>README.md \
  && g add -A && g commit -q -m later)
# The app has changed AGENTS.md and its README, and DESIGN.md to the same
# text the template now has.
printf '\nThis app keeps its own rule.\n' >>AGENTS.md
printf '\nAn old line, changed by the template.\n' >>docs/DESIGN.md
cp README.md "$work/readme"
g commit -qam "the app's own changes"

scripts/template-sync.sh --check >"$work/c1" 2>&1 || fail "--check must never fail"
for want in 'docs/COPY.md is behind' 'AGENTS.md is behind the template, and the app has changed it' 'added docs/NEW.md'; do
  grep -q "$want" "$work/c1" || { cat "$work/c1" >&2; fail "--check did not report: $want"; }
done
git diff --quiet || fail "--check changed a file"

scripts/template-sync.sh >"$work/s1" 2>&1 || { cat "$work/s1" >&2; fail "make template-sync failed"; }
grep -q 'A new rule about deploy/apps/rota/' docs/COPY.md || fail "docs/COPY.md was not updated, or not renamed for the app"
grep -q 'A new guide for rota' docs/NEW.md || fail "docs/NEW.md was not added"
grep -q 'This app keeps its own rule' AGENTS.md || fail "the app's change to AGENTS.md was lost"
! grep -q 'A new rule for every app' AGENTS.md || fail "AGENTS.md, which the app changed, was overwritten"
grep -q '+A new rule for every app' "$work/s1" || { cat "$work/s1" >&2; fail "the template's change to AGENTS.md was not shown"; }
cmp -s README.md "$work/readme" || fail "README.md, which is not managed, was changed"
[[ "$(grep -c 'An old line, changed by the template' docs/DESIGN.md)" == 1 ]] || fail "docs/DESIGN.md was changed twice"
tb() { git -C "$tpl" rev-parse "HEAD:$1"; }
grep -qx "managed docs/COPY.md $(tb docs/COPY.md)" .template-sync || fail "the record was not moved on for docs/COPY.md"
grep -qx "managed docs/NEW.md $(tb docs/NEW.md)" .template-sync || fail "the record does not list docs/NEW.md"
grep -qx "managed docs/DESIGN.md $(tb docs/DESIGN.md)" .template-sync || fail "the record was not moved on for docs/DESIGN.md"
grep -q "^managed AGENTS.md $(tb AGENTS.md)" .template-sync && fail "the record was moved on for AGENTS.md, which was not updated"

scripts/template-sync.sh --merge >"$work/s2" 2>&1 || { cat "$work/s2" >&2; fail "--merge failed"; }
grep -q 'This app keeps its own rule' AGENTS.md || fail "--merge lost the app's change to AGENTS.md"
grep -q 'A new rule for every app' AGENTS.md || fail "--merge did not bring the template's change to AGENTS.md"
scripts/template-sync.sh >"$work/s3" 2>&1
grep -q 'match the template' "$work/s3" || { cat "$work/s3" >&2; fail "a synced app is still reported as behind"; }

# An app made before the record existed adopts it at the commit it started
# from, and then takes the changes since.
g checkout -q -- . && g clean -qfd
git rm -q --cached .template-sync && rm .template-sync
scripts/template-sync.sh --check >"$work/c2" 2>&1 || fail "--check failed without a record"
grep -q 'ADOPT=' "$work/c2" || { cat "$work/c2" >&2; fail "--check did not say how to adopt the record"; }
scripts/template-sync.sh --adopt "$start" >"$work/a" 2>&1 || { cat "$work/a" >&2; fail "--adopt failed"; }
grep -q '^rename image ghcr.io/example-owner/rota$' .template-sync || fail "--adopt did not read the image from the bundle"
scripts/template-sync.sh >"$work/s4" 2>&1 || { cat "$work/s4" >&2; fail "make template-sync failed after --adopt"; }
grep -q 'A new rule about deploy/apps/rota/' docs/COPY.md || fail "the adopted app did not take the template's change"
echo "check-template-sync: ok"
