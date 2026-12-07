#!/usr/bin/env bash
# init.sh — turn a fresh copy of vps-app-template into your app.
#
# Run it once, from the repository root, straight after "Use this template":
#
#   scripts/init.sh
#
# It asks for the app's name, title, address, data class, time zone and design, renames
# everything in one pass, removes the files that belong only to the
# template, regenerates the Caddy snippet, connections and records pages and
# the declaration, and runs the
# tests. It writes no secrets and changes nothing outside this folder.
#
# For CI and scripted use, every answer can be given as a flag. Put real
# names in place of the examples, which the script refuses:
#   scripts/init.sh --name rota --title "Rota" --subdomain rota \
#     --module github.com/example-owner/rota --owner example-owner --repo rota \
#     --codeowner example-approver --data-class none \
#     --time-zone Australia/Melbourne --yes
#
# The design is the app's own palette unless you choose otherwise. The script
# offers the Backbar pack for the app's role (sailcloth for members,
# chartroom for staff, datasheet for operators), which brings dark mode and
# the native structure (docs/DESIGN.md). Give it with --pack, or --pack own
# to keep the palette; --yes keeps the palette.
#
# The time zone can also come from the environment, which skips its question
# even without --yes:
#
#   TIME_ZONE=Australia/Melbourne scripts/init.sh
#
# To start without "Use this template", clone a fresh copy and run the
# script in it, usually with --offline:
#
#   git clone --depth 1 https://github.com/uppertoe/vps-app-template.git myapp
#   cd myapp && scripts/init.sh --offline
#
# The template's history is not the app's, so in a copy whose remote is the
# template the script replaces the Git history with a new, empty repository.
# A copy made with "Use this template" keeps its history.
#
# For a trial on this computer, before there is a GitHub repository, add
# --offline. The script then asks nothing about GitHub and never calls it:
# the owner is example-owner unless the git remote names one, and CODEOWNERS
# carries a TODO in place of an approver. Without --offline, the script still
# never looks up a name it has guessed: it checks only the approver's
# username that you typed, and refuses placeholder names.
set -euo pipefail

cd "$(dirname "$0")/.."

if [[ ! -f app.yaml ]] || ! grep -q '^name: starterapp$' app.yaml; then
  echo "init.sh: this copy has already been initialised (app.yaml no longer names starterapp)." >&2
  exit 1
fi

name="" title="" subdomain="" module="" owner="" repo="" codeowner="" data_class="" contact="" contact_email="" organisation="" pack="" yes=0 offline=0
time_zone="${TIME_ZONE:-}"
# The tests at the end must not inherit the zone from this shell.
unset TIME_ZONE
while [[ $# -gt 0 ]]; do
  case "$1" in
    --name) name="$2"; shift 2 ;;
    --title) title="$2"; shift 2 ;;
    --subdomain) subdomain="$2"; shift 2 ;;
    --module) module="$2"; shift 2 ;;
    --owner) owner="$2"; shift 2 ;;
    --repo) repo="$2"; shift 2 ;;
    --codeowner) codeowner="$2"; shift 2 ;;
    --data-class) data_class="$2"; shift 2 ;;
    --contact) contact="$2"; shift 2 ;;
    --contact-email) contact_email="$2"; shift 2 ;;
    --organisation) organisation="$2"; shift 2 ;;
    --time-zone) time_zone="$2"; shift 2 ;;
    --pack) pack="$2"; shift 2 ;;
    --yes) yes=1; shift ;;
    --offline) offline=1; shift ;;
    *) echo "init.sh: unknown option $1" >&2; exit 2 ;;
  esac
done

# Defaults from the git remote, when there is one. A copy cloned from the
# template itself, rather than made with "Use this template", still points
# at the template: that remote names nothing about this app, and the script
# replaces the copy's history once the copy is set up, which also removes the
# remote, so that nothing is pushed back there.
remote="$(git remote get-url origin 2>/dev/null || true)"
template_remote=0
if [[ "$remote" =~ github\.com[:/][^/]+/vps-app-template(\.git)?/?$ ]]; then
  template_remote=1
  remote=""
fi
# The clone's history is replaced at the end, so the script refuses, before
# changing anything, when that history holds work that exists nowhere else:
# a linked worktree, another branch, a stash, or a commit on neither the
# remote nor a tag.
if [[ $template_remote -eq 1 ]]; then
  if [[ ! -d .git ]] \
    || [[ "$(git for-each-ref --format=x refs/heads | wc -l | tr -d ' ')" -gt 1 ]] \
    || git rev-parse -q --verify refs/stash >/dev/null \
    || [[ -n "$(git rev-list HEAD --not --remotes --tags 2>/dev/null)" ]]; then
    echo "init.sh: this copy's remote is the template, and init.sh would replace its Git history, but the history holds work that is not on the template (a linked worktree, another branch, a stash or a local commit). Nothing has been changed. Take a fresh clone of the template and run init.sh there." >&2
    exit 1
  fi
fi
if [[ "$remote" =~ github\.com[:/]([^/]+)/([^/.]+)(\.git)?$ ]]; then
  owner="${owner:-${BASH_REMATCH[1]}}"
  repo="${repo:-${BASH_REMATCH[2]}}"
fi

# Lower case, without bash 4 (macOS ships bash 3.2).
lc() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }

ask() { # ask VAR "question" "default"
  local var="$1" q="$2" def="${3:-}" ans
  if [[ -n "${!var}" ]]; then return; fi
  if [[ $yes -eq 1 ]]; then printf -v "$var" '%s' "$def"; return; fi
  read -r -p "$q${def:+ [$def]}: " ans
  printf -v "$var" '%s' "${ans:-$def}"
}

if [[ $offline -eq 1 ]]; then
  ask name "App name, used for the folder and service in the server repo (lower case, digits, hyphens)" ""
  owner="${owner:-example-owner}"
  repo="${repo:-$name}"
  codeowner="${codeowner:-TODO}"
else
  ask repo "GitHub repository name" ""
  ask owner "GitHub owner (user or organisation)" ""
  ask name "App name, used for the folder and service in the server repo (lower case, digits, hyphens)" "$(lc "$repo")"
fi
ask title "The app's name as people see it" ""
ask subdomain "Subdomain the app is served at" "$name"
ask module "Go module path" "github.com/$owner/$repo"
# CODEOWNERS accepts a person or a team, never an organisation, so even a
# repository under an organisation names the person who approves changes to
# the app's data class, connections and compliance record. The script never
# guesses that person from the owner's name.
ask codeowner "GitHub username of the person who approves changes to app.yaml and compliance/" ""
ask data_class "Most sensitive information the app will hold: none, personal or health" "none"
ask contact "Your name, as the app's contact in its design docs" ""
ask contact_email "The address people should write to about the app" ""
ask organisation "The organisation the app belongs to, for the footer" ""
# The template has no organisation profile that names a zone, so the
# default is UTC.
ask time_zone "The time zone in which the app shows and reads dates and times, such as Australia/Melbourne" "UTC"
# A new app keeps its own palette. The pack for its role is offered as a
# choice and is never the default.
ask pack "The app's design: own for the app's own palette, or the pack for its role, which is sailcloth for members, chartroom for staff or datasheet for operators" "own"

fail() { echo "init.sh: $*" >&2; exit 1; }
[[ "$name" =~ ^[a-z][a-z0-9-]*$ ]] || fail "the app name must be lower-case letters, digits and hyphens, starting with a letter"
[[ "$subdomain" =~ ^[a-z][a-z0-9-]*$ ]] || fail "the subdomain must be one lower-case label"
[[ -n "$title" && "$title" != *$'\n'* && "$title" != *'"'* ]] || fail "the title is required and must be one line without quotes"
[[ "$module" =~ ^[a-z0-9.-]+(/[A-Za-z0-9._-]+)+$ ]] || fail "the module path must look like github.com/owner/repo"
[[ "$owner" =~ ^[A-Za-z0-9-]+$ && "$repo" =~ ^[A-Za-z0-9._-]+$ ]] || fail "the GitHub owner and repository are required"
if [[ $offline -eq 1 ]]; then
  [[ "$codeowner" == TODO || "$codeowner" =~ ^[A-Za-z0-9-]+$ ]] || fail "the approver's GitHub username must be letters, digits and hyphens"
else
  [[ "$codeowner" =~ ^[A-Za-z0-9-]+$ ]] || fail "the GitHub username of the person who approves changes is required (--codeowner)"
  # A placeholder such as jsmith may be a stranger's real account, and
  # CODEOWNERS would then ask that stranger to approve the app's changes.
  case "$(lc "$codeowner")" in
    todo|example*|your-*|yourname|username|user|owner|jsmith|johndoe|janedoe|octocat|acme*)
      fail "$codeowner looks like a placeholder, which may be a stranger's GitHub account; give the real approver, or use --offline for a trial on this computer" ;;
  esac
  if command -v gh >/dev/null 2>&1; then
    codeowner_type="$(gh api "users/$codeowner" --jq .type 2>/dev/null || true)"
    [[ -z "$codeowner_type" || "$codeowner_type" == "User" ]] || fail "$codeowner is an organisation; CODEOWNERS needs a person's GitHub username"
  fi
fi
case "$data_class" in none|personal|health) ;; *) fail "the data class must be none, personal or health" ;; esac
pack="$(lc "$pack")"
case "$pack" in own|sailcloth|chartroom|datasheet) ;; *) fail "the design must be own, sailcloth, chartroom or datasheet" ;; esac
oneline() { [[ -n "$1" && "$1" != *'"'* && "$1" != *:* && "$1" != *$'\n'* ]]; }
oneline "$contact" || fail "your name is required, on one line without quotes or colons"
[[ "$contact_email" =~ ^[^@[:space:]]+@[^@[:space:]]+\.[^@[:space:]]+$ ]] || fail "the contact address must be an email address"
oneline "$organisation" || fail "the organisation is required, on one line without quotes or colons"
# The app reads the zone with the kit's embedded zone database, so the
# script checks it the same way.
time_zone="$(printf '%s' "$time_zone" | tr -d '[:space:]')"
[[ "$time_zone" =~ ^[A-Za-z0-9/_+-]+$ ]] && go run ./cmd/server -check-zone "$time_zone" 2>/dev/null \
  || fail "the time zone must be named as in the time-zone database, such as Australia/Melbourne or UTC"
# Names that take the app's name with underscores, such as the data volume
# and the member groups in the recipes, are renamed.
prefix="${name//-/_}"

if [[ $yes -ne 1 ]]; then
  echo
  echo "The app will be set up as follows."
  echo "  Name:        $name"
  echo "  Title:       $title"
  echo "  Address:     $subdomain.<the server's domain>"
  echo "  Module:      $module"
  echo "  Image:       ghcr.io/$(lc "$owner")/$(lc "$repo")"
  if [[ "$codeowner" == TODO ]]; then
    echo "  Approver:    none yet; CODEOWNERS carries a TODO to fill in before the first push"
  else
    echo "  Approver:    @$codeowner (CODEOWNERS)"
  fi
  echo "  Data class:  $data_class"
  echo "  Time zone:   $time_zone"
  if [[ "$pack" == own ]]; then
    echo "  Design:      the app's own palette"
  else
    echo "  Design:      the $pack pack"
  fi
  echo "  Contact:     $contact <$contact_email>, $organisation"
  read -r -p "Continue? [y/N] " ok
  [[ "$ok" =~ ^[Yy] ]] || fail "nothing has been changed"
fi

# Files that belong to the template, not to an app.
rm -rf docs/design-note.md testdata template-docs .github/workflows/template-selftest.yml
# The template's promise that apps on a version 1 pack, or on their own
# palette, render as before: tests of the template's own output, not the app's.
rm -rf brand/v1_golden_test.go brand/golden_cases_test.go brand/testdata/v1 internal/web/v1_golden_test.go internal/web/testdata/v1

# Every text file, excluding vendored code and images.
files=()
while IFS= read -r -d '' f; do files+=("$f"); done < <(
  find . -type f \
    -not -path './.git/*' -not -path './internal/web/static/js/vendor/*' \
    -not -name '*.png' -not -name '*.woff2' -not -name 'init.sh' -print0)

export NAME="$name" TITLE="$title" SUBDOMAIN="$subdomain" MODULE="$module" \
  OWNER="$owner" IMAGE="ghcr.io/$(lc "$owner")/$(lc "$repo")" PREFIX="$prefix" DATA_CLASS="$data_class" \
  CONTACT="$contact" CONTACT_EMAIL="$contact_email" ORGANISATION="$organisation" ZONE="$time_zone"
# The script renames the module path wherever code names it, but a web
# address such as https://github.com/uppertoe/vps-app-template links to the
# template itself, which the app's README names as its origin, so the script
# leaves every such address alone.
perl -0pi -e '
  s{(?<!//)github\.com/uppertoe/vps-app-template}{$ENV{MODULE}}g;
  s{starterapp_}{$ENV{PREFIX}_}g;
  s{starterapp}{$ENV{NAME}}g;
  s{Starter app}{$ENV{TITLE}}g;
  s{^subdomain: starter$}{subdomain: $ENV{SUBDOMAIN}}m;
  s{^data_class: none$}{data_class: $ENV{DATA_CLASS}}m;
  s{ghcr\.io/OWNER/REPO}{$ENV{IMAGE}}g;
' "${files[@]}"
# Your details in the design docs and the brand.
perl -pi -e 's{^contact: Your name$}{contact: $ENV{CONTACT}}; s{^decided-by: Your name$}{decided-by: $ENV{CONTACT}}' design-docs/_index.md
perl -pi -e 's{^organisation: .*$}{organisation: $ENV{ORGANISATION}}; s{^contact_email: .*$}{contact_email: $ENV{CONTACT_EMAIL}}' brand/brand.yaml
# The app's README replaces the template's, which describes starting an app.
mv docs/README.app.md README.md
# The template's approver is replaced by yours, in CODEOWNERS only.
if [[ "$codeowner" == TODO ]]; then
  perl -0pi -e 's{\A}{# TODO: replace TODO--approver below with the GitHub username of the person\n# who approves these changes, before the first push. The double hyphen makes\n# it a name no GitHub account can have.\n}; s{\@uppertoe\b}{\@TODO--approver}g' .github/CODEOWNERS
else
  CODEOWNER="$codeowner" perl -pi -e 's{\@uppertoe\b}{\@$ENV{CODEOWNER}}g' .github/CODEOWNERS
fi

mv deploy/apps/starterapp "deploy/apps/$name"
mv "deploy/apps/$name/starterapp.caddy" "deploy/apps/$name/$name.caddy"
# The example sender names the app, not the template.
perl -pi -e 's{^#EMAIL_FROM=.* <starter\@example\.org>$}{#EMAIL_FROM=$ENV{TITLE} <$ENV{SUBDOMAIN}\@example.org>}' "deploy/apps/$name/.env.example"
# The standalone profile names the app's address by its subdomain.
perl -pi -e 's{\bstarter\.(?=<DOMAIN|CHANGE_ME)}{$ENV{SUBDOMAIN}.}g' \
  deploy/standalone/.env.example deploy/standalone/app.env.example docs/STANDALONE.md
# The app's time zone, which the platform owner copies into the server's
# settings with the rest, and which make run uses.
perl -pi -e 's{^#?TIME_ZONE=.*$}{TIME_ZONE=$ENV{ZONE}}' "deploy/apps/$name/.env.example"

if [[ "$pack" != own ]]; then
  echo "Copying the $pack pack."
  PACK="$pack" perl -0pi -e 's{^(pack:\n  name: )""}{$1$ENV{PACK}}m' brand/brand.yaml
  grep -q "^  name: $pack\$" brand/brand.yaml || fail "brand/brand.yaml no longer has the template's pack: section; name the pack there by hand"
  if ! make pack || ! go run ./brand/gen; then
    perl -0pi -e 's{^(pack:\n  name: )\S+}{$1""}m' brand/brand.yaml
    rm -rf brand/pack
    go run ./brand/gen >/dev/null
    echo "init.sh could not copy the $pack pack, so the app keeps its own palette for now." >&2
    echo "Once Go can reach the network, set pack.name to $pack in brand/brand.yaml, then run make pack and make generate." >&2
  fi
fi

echo "Regenerating the Caddy snippet, the connections page, the records page and the declaration."
go run ./cmd/server -caddy > "deploy/apps/$name/$name.caddy"
go run ./cmd/server -connections > design-docs/connections.md
go run ./cmd/server -records > design-docs/records.md
go run ./cmd/server -declaration > deploy/declaration.json
echo "Running the tests."
go vet ./...
go test ./...

rm -- "$0"
if [[ $template_remote -eq 1 ]]; then
  # The history came from the template, and a shallow clone's history cannot
  # be pushed to a new repository at all, so the app starts a history of its own.
  rm -rf .git
  git init -q -b main
  echo "Replaced the Git history, which was the template's, with a new, empty repository."
  echo "Once you have committed the result, add your own repository with: git remote add origin <its address>"
fi
echo
echo "The app is set up. Commit the result, then read AGENTS.md before adding features."
echo "Run it locally with: make run"
if [[ $offline -eq 1 ]]; then
  echo "This copy was set up offline, for a trial. It names example-owner and has no approver."
  echo "For the real app, start again from a fresh copy and run scripts/init.sh without --offline."
fi
echo "When the app goes on a server, the platform owner turns on push to deploy with:"
echo "  gh secret set RENOVATE_DISPATCH_TOKEN -R $owner/$repo"
echo "Once CI on main has published the image, check whether the server can pull it"
echo "without signing in: make image-access"
