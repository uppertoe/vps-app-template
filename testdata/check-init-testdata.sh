#!/usr/bin/env bash
# check-init-testdata.sh: init.sh removes everything under testdata/ that
# belongs to the template's own tests, and keeps testdata/dev-signing-keys.pub,
# which the workspaces recipe tells make run to use (Gas #58). The kept file
# must be the template's, byte for byte, must still load as a key set in
# enforce, and must stay out of the image.
# The check runs init.sh --offline in a copy of this checkout.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-init-testdata: $*" >&2; exit 1; }

key=testdata/dev-signing-keys.pub
[[ -f "$root/$key" ]] || fail "the template has no $key to keep"
[[ -f "$root/capabilities.yaml" ]] || fail "the template has no capability manifest to remove"

app="$work/app"
mkdir "$app"
(cd "$root" && git ls-files -z | xargs -0 tar -cf -) | tar -xf - -C "$app"
(cd "$app" && scripts/init.sh --offline --yes --name rota --title "Rota" \
  --module github.com/example-owner/rota --time-zone UTC \
  --contact "Check Person" --contact-email check@example.org \
  --organisation "Check Hospital" >"$work/init.log" 2>&1) \
  || { tail -40 "$work/init.log" >&2; fail "init.sh failed"; }

cd "$app"
[[ ! -e capabilities.yaml ]] || fail "init.sh left the template's capability manifest in the app"
[[ -f "$key" ]] || fail "init.sh removed $key, which the workspaces recipe tells make run to use"
cmp -s "$root/$key" "$key" || fail "init.sh changed $key"
left="$(find testdata -mindepth 1 ! -path "$key" | sort)"
[[ -z "$left" ]] || fail "init.sh left the template's own test files under testdata/:
$left"
# A public key set only: nothing that could sign.
if grep -qiE 'private|BEGIN|seed|secret' <(grep -v '^#' "$key"); then
  fail "$key holds something other than public keys"
fi
grep -qx 'testdata' .dockerignore || fail ".dockerignore no longer keeps testdata/ out of the image"

# The recipe's make run settings load the kept key set in enforce.
mkdir -p "$work/keycheck"
cat >"$work/keycheck/main.go" <<'GO'
package main

import (
	"fmt"
	"os"

	"github.com/uppertoe/vps-app-kit/gateway"
)

func main() {
	if _, err := gateway.VerifierFromEnv("rota", nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
GO
mkdir -p cmd/zz-keycheck && cp "$work/keycheck/main.go" cmd/zz-keycheck/main.go
GATEWAY_ASSERTION=enforce GATEWAY_SIGNING_KEYS_FILE="$key" go run ./cmd/zz-keycheck \
  || fail "the kit refused $key as a key set in enforce"
rm -rf cmd/zz-keycheck

echo "check-init-testdata: ok"
