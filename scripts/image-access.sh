#!/usr/bin/env bash
# image-access.sh: say whether a server can pull this app's image without
# signing in to GitHub's container registry.
#
#   scripts/image-access.sh [ghcr.io/OWNER/REPO]
#
# Without an argument it reads OWNER/REPO from the git remote. It asks GHCR
# anonymously for the image's "main" tag, as a server that has not signed in
# would, and sends no credentials.
set -euo pipefail
cd "$(dirname "$0")/.."

image="${1:-}"
if [[ -z "$image" ]]; then
  remote="$(git remote get-url origin 2>/dev/null || true)"
  [[ "$remote" =~ github\.com[:/]([^/]+)/([^/]+)$ ]] \
    || { echo "image-access.sh: no GitHub remote; pass the image, such as ghcr.io/example-org/my-app" >&2; exit 2; }
  image="ghcr.io/${BASH_REMATCH[1]}/${BASH_REMATCH[2]%.git}"
fi
image="$(printf '%s' "${image#ghcr.io/}" | tr '[:upper:]' '[:lower:]')"

token="$(curl -fsS "https://ghcr.io/token?scope=repository:${image}:pull" 2>/dev/null \
  | python3 -c 'import json, sys; print(json.load(sys.stdin).get("token", ""))' 2>/dev/null || true)"
code="$(curl -s -o /dev/null -w '%{http_code}' -I \
  -H "Authorization: Bearer ${token}" \
  -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json' \
  "https://ghcr.io/v2/${image}/manifests/main")"

if [[ "$code" == 200 ]]; then
  echo "ghcr.io/${image}:main is public. A server pulls it without signing in."
  exit 0
fi
if [[ -n "$token" && "$code" == 404 ]]; then
  echo "ghcr.io/${image} is public, but has no main tag yet. CI publishes it on the first push to main that passes."
  exit 1
fi
cat <<MSG
ghcr.io/${image}:main cannot be pulled without signing in (HTTP ${code}). The image
is private, or CI has not published it yet. If CI on main has passed, the image is
private, and the server must be signed in to GHCR before the first deploy, or the
deploy fails with "unauthorized". docs/DEPLOYING.md, "A private image", gives the
steps. The server repo's CI also needs a GHCR_READ_TOKEN repository secret to
check the image's provenance.
MSG
exit 1
