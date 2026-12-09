#!/usr/bin/env bash
# check-tenanted-perf.sh: make seed, TestQueryPlans and the perf contract
# tests work on an app that declares tenancy, and the template's
# notes-specific tests skip, with their reason, on an app with no notes
# record (Gas #57).
#
# It makes two copies of this checkout. The tenanted copy follows the
# workspaces recipe for the starter's notes: tenancy in app.yaml, a tenant
# column added by a migration, and the tenant stored from the Create grant.
# The second copy drops the notes record from app.yaml.
# The make perf script itself is covered by perf/perftest/tenancy_test.go.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
fail() { echo "check-tenanted-perf: $*" >&2; exit 1; }
copy() { mkdir "$1"; (cd "$root" && git ls-files -z | xargs -0 tar -cf -) | tar -xf - -C "$1"; }

# --- The tenanted copy.
app="$work/tenanted"
copy "$app"
cd "$app"
perl -0pi -e 's{\nrecords:\n}{\ntenancy:\n  label: Workspace\nrecords:\n}; s{(  - table: notes\n)}{$1    tenant: workspace\n}' app.yaml
grep -q '^tenancy:' app.yaml && grep -q '^    tenant: workspace$' app.yaml || fail "could not declare tenancy in the copy's app.yaml"
last="$(ls internal/store/migrations | sort | tail -1)"
next="$(printf '%04d' $(( 10#${last%%_*} + 1 )))"
cat >"internal/store/migrations/${next}_workspace.sql" <<'SQL'
ALTER TABLE notes ADD COLUMN workspace TEXT;
CREATE INDEX notes_workspace ON notes(workspace, id);
SQL
perl -0pi -e 's{(\tif _, err := g\.Owner\("notes"\); err != nil \{\n\t\treturn Note\{\}, err\n\t\})}{$1\n\ttenant, err := g.Tenant("notes")\n\tif err != nil {\n\t\treturn Note{}, err\n\t}}; s{INSERT INTO notes\(body, created_at\) VALUES \(\?, \?\) RETURNING id`, body, at\)}{INSERT INTO notes(body, created_at, workspace) VALUES (?, ?, ?) RETURNING id`, body, at, tenant)}' internal/store/notes.go
grep -q 'workspace) VALUES' internal/store/notes.go || fail "could not store the tenant in the copy's AddNote"
go build ./... || fail "the tenanted copy does not build"

echo "make seed on the tenanted copy"
go run -tags perf ./cmd/seed -size 100 -seed 1 -dir "$work/data" >"$work/seed.log" 2>&1 \
  || { cat "$work/seed.log" >&2; fail "make seed failed on an app that declares tenancy"; }
# The seeded notes sit in the workspace make perf signs for (tenant-a), so
# the scenarios read them rather than an empty list.
cat >"$work/count.go" <<'GO'
package main

import (
	"fmt"
	"os"

	"github.com/uppertoe/vps-app-kit/sqlitex"
)

func main() {
	db, err := sqlitex.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var all, a int
	if err := db.QueryRow(`SELECT count(*), count(CASE WHEN workspace = 'tenant-a' THEN 1 END) FROM notes`).Scan(&all, &a); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(all, a)
}
GO
mkdir -p cmd/zz-count && cp "$work/count.go" cmd/zz-count/main.go
read -r all ina < <(go run ./cmd/zz-count "$work/data/100-1.db")
rm -rf cmd/zz-count
[[ "$all" == 100 ]] || fail "make seed wrote $all notes, not 100"
[[ "$ina" == 100 ]] || fail "make seed put $ina of 100 notes in tenant-a, the workspace make perf signs for"

echo "TestQueryPlans on the tenanted copy"
PERF_HARNESS=1 go test -tags kittest -count=1 -run '^TestQueryPlans$' ./internal/web >"$work/plans.log" 2>&1 \
  || { tail -40 "$work/plans.log" >&2; fail "TestQueryPlans failed on an app that declares tenancy"; }
grep -q -- '--- SKIP' "$work/plans.log" && fail "TestQueryPlans skipped on an app with notes"

echo "The perf contract tests on the tenanted copy"
git init -q && git add -A && git -c user.name=check -c user.email=check@example.invalid -c commit.gpgsign=false commit -q -m tenanted
PERF_HARNESS=1 go test -tags kittest -count=1 ./perf/... >"$work/perf.log" 2>&1 \
  || { grep -E -- '--- FAIL|FAIL|Error' "$work/perf.log" | head -40 >&2; fail "the perf contract tests failed on an app that declares tenancy"; }

# --- A copy with no notes record.
cd "$root"
bare="$work/bare"
copy "$bare"
cd "$bare"
perl -0pi -e 's{  - table: notes\n(?:    .*\n)+}{}' app.yaml
grep -q 'table: notes' app.yaml && fail "could not drop the notes record from the copy's app.yaml"
git init -q && git add -A && git -c user.name=check -c user.email=check@example.invalid -c commit.gpgsign=false commit -q -m bare
echo "The notes-specific tests on a copy with no notes record"
PERF_HARNESS=1 go test -tags kittest -count=1 -v ./perf/... >"$work/bare.log" 2>&1 \
  || { grep -E -- '--- FAIL|^FAIL' "$work/bare.log" | head -40 >&2; fail "the perf tests failed on an app with no notes record, rather than skipping"; }
PERF_HARNESS=1 go test -tags kittest -count=1 -v -run '^TestQueryPlans$' ./internal/web >>"$work/bare.log" 2>&1 \
  || { tail -30 "$work/bare.log" >&2; fail "TestQueryPlans failed on an app with no notes record, rather than skipping"; }
# Each skip says why: the app has no notes record.
skips="$(grep -A1 -- '--- SKIP' "$work/bare.log" | grep -v -- '--- SKIP' | grep -v '^--$' || true)"
[[ -n "$skips" ]] || fail "no test skipped on an app with no notes record"
grep -qi 'notes' <<<"$skips" || fail "the skips do not say that the app has no notes record:
$skips"
# go test -v prints a non-parallel test's log just before its SKIP line.
grep -B1 -- '--- SKIP: TestQueryPlans' "$work/bare.log" | grep -q 'declares no notes table' \
  || fail "TestQueryPlans did not skip, with its reason, on an app with no notes record"

echo "check-tenanted-perf: ok"
