#!/usr/bin/env bash
# handover.sh — write the handover file the platform owner needs to add the
# app to a server (make handover, docs/DEPLOYING.md).
#
# It refuses while a provisional: HARD: decision remains, finds the digest
# of the image CI published from main, checks that the image's declaration
# label matches deploy/declaration.json, and writes bin/handover.json from
# cmd/handover. DIGEST=sha256:... names the digest instead, for a computer
# without Docker; the label is then not compared.
set -euo pipefail

cd "$(dirname "$0")/.."
fail() { echo "handover: $*" >&2; exit 1; }

# The same lines the kit's publish job refuses on (app-ci.yml, step hard).
hard="$(grep -rnE --include='*.go' --include='*.md' --include='*.yaml' --include='*.yml' --include='*.html' --include='*.sql' \
  --exclude-dir=.git --exclude-dir=vendor --exclude-dir=node_modules --exclude-dir=testdata \
  '(^|[[:space:]#/*<!-])provisional:[[:space:]]*HARD:' . || true)"
if [[ -n "$hard" ]]; then
  printf '%s\n' "$hard" >&2
  fail "the lines above are hard-to-undo decisions that nobody has confirmed. The app may not be handed over until a person has confirmed each one and removed its marker."
fi

name="$(sed -n 's/^name: *//p' app.yaml | head -n1)"
image="$(sed -n 's/^ *image: *\(ghcr\.io\/[^:@ ]*\):main *$/\1/p' "deploy/apps/$name/docker-compose.yml" | head -n1)"
[[ -n "$image" ]] || fail "deploy/apps/$name/docker-compose.yml has no image line of the form image: ghcr.io/<owner>/<repo>:main"

args=()
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
digest="${DIGEST:-}"
if [[ -z "$digest" ]]; then
  docker buildx version >/dev/null 2>&1 || fail "Docker with buildx is needed to find the image's digest; or give it as DIGEST=sha256:..."
  docker buildx imagetools inspect "$image:main" --format '{{json .Manifest}}' >"$work/manifest.json" \
    || fail "could not read $image:main from the registry. Has CI on main published it? For a private image, sign in to ghcr.io first."
  digest="$(sed -n 's/.*"digest": *"\(sha256:[0-9a-f]*\)".*/\1/p' "$work/manifest.json" | head -n1)"
  docker buildx imagetools inspect "$image@$digest" --format '{{json .Image}}' >"$work/image.json" \
    || fail "could not read the configuration of $image@$digest"
  args+=(-image-json "$work/image.json")
fi
args+=(-digest "$digest")
if commit="$(git rev-parse HEAD 2>/dev/null)"; then args+=(-commit "$commit"); fi
if remote="$(git remote get-url origin 2>/dev/null)"; then args+=(-repository "$remote"); fi
if [[ -n "$(git status --porcelain 2>/dev/null)" ]]; then
  echo "handover: note: the working tree has uncommitted changes, which the published image does not hold." >&2
fi

mkdir -p bin
go run ./cmd/handover "${args[@]}" >"$work/handover.json"
mv "$work/handover.json" bin/handover.json
echo "Wrote bin/handover.json. Send it to the platform owner, who adds the app with the server repo's register-app."
grep -o '"Nobody has said who should hold the role [^"]*"' bin/handover.json | tr -d '"' | sed 's/^/handover: note: /' || true
