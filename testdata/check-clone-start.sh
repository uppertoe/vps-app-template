#!/usr/bin/env bash
# check-clone-start.sh: an app started from a clone of the template, as the
# README describes, must be able to push to a new repository. The clone is
# shallow, and a shallow history cannot be pushed to a new repository, so
# init.sh replaces the history when the clone's remote is the template. A
# copy made with "Use this template" must keep its history, and a clone that
# holds local work must be refused before anything changes.
#
# By default the clone is taken from a copy of this checkout's commit, with
# its remote then set to the template's address, so the check tests this
# branch, even from CI's detached checkout. With
# CLONE_SOURCE=https://github.com/uppertoe/vps-app-template.git it clones the
# public template instead and tests this checkout's init.sh against it.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
template_url=https://github.com/uppertoe/vps-app-template.git
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-clone-start: $*" >&2; exit 1; }
g() { git -c user.name=check -c user.email=check@example.org -c commit.gpgsign=false "$@"; }

source="${CLONE_SOURCE:-}"
if [[ -z "$source" ]]; then
  mkdir "$work/src"
  git -C "$root" archive HEAD | tar -x -C "$work/src"
  g -C "$work/src" init -q -b main
  g -C "$work/src" add -A
  g -C "$work/src" commit -q -m "The template"
  source="file://$work/src"
fi

# clone DIR REMOTE: a shallow clone, as the README shows, with origin set to
# REMOTE and this checkout's init.sh in place of the clone's.
clone() {
  git clone -q --depth 1 "$source" "$1"
  git -C "$1" remote set-url origin "$2"
  cp "$root/scripts/init.sh" "$1/scripts/init.sh"
}
init() {
  (cd "$1" && scripts/init.sh --offline --yes --name rota --title "Rota" \
    --contact "Check Person" --contact-email check@example.org \
    --organisation "Check Hospital" >"$work/init.log" 2>&1) \
    || { tail -40 "$work/init.log" >&2; fail "init.sh failed in $1"; }
}

# 1. A clone of the template, set up as documented, pushes to a new repository.
clone "$work/app" "$template_url"
[[ "$(git -C "$work/app" rev-parse --is-shallow-repository)" == true ]] \
  || fail "the clone is not shallow, so this check would not test what the README describes"
init "$work/app"
[[ "$(git -C "$work/app" rev-parse --is-shallow-repository)" == false ]] || fail "the app's history is still the shallow clone's"
[[ -z "$(git -C "$work/app" remote)" ]] || fail "the app still has a remote after init.sh"
! git -C "$work/app" rev-parse -q --verify HEAD >/dev/null || fail "the app's history still holds the template's commits"
g -C "$work/app" add -A
g -C "$work/app" commit -q -m "Start the app"
git init -q --bare "$work/remote.git"
git -C "$work/app" remote add origin "$work/remote.git"
git -C "$work/app" push -q origin main || fail "the app could not be pushed to a new repository"
[[ "$(git -C "$work/remote.git" rev-parse main)" == "$(git -C "$work/app" rev-parse HEAD)" ]] \
  || fail "the new repository does not hold the app's commit"

# 2. A copy made with "Use this template" keeps its history and its remote.
clone "$work/own" https://github.com/example-owner/rota.git
before="$(git -C "$work/own" rev-parse HEAD)"
init "$work/own"
[[ "$(git -C "$work/own" rev-parse HEAD)" == "$before" ]] || fail "init.sh replaced the history of a copy made with Use this template"
[[ "$(git -C "$work/own" remote get-url origin)" == https://github.com/example-owner/rota.git ]] \
  || fail "init.sh changed the remote of a copy made with Use this template"

# 3. A clone of the template holding a local commit is refused, unchanged.
clone "$work/busy" "$template_url"
g -C "$work/busy" commit -q --allow-empty -m "Local work"
before="$(git -C "$work/busy" rev-parse HEAD)"
if (cd "$work/busy" && scripts/init.sh --offline --yes --name rota --title "Rota" \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/init.log" 2>&1); then
  fail "init.sh replaced the history of a clone that holds a local commit"
fi
grep -q 'holds work that is not on the template' "$work/init.log" \
  || { cat "$work/init.log" >&2; fail "init.sh refused the clone for another reason"; }
[[ "$(git -C "$work/busy" rev-parse HEAD)" == "$before" ]] && grep -q '^name: starterapp$' "$work/busy/app.yaml" \
  || fail "init.sh changed a clone it refused"

echo "check-clone-start: ok"
