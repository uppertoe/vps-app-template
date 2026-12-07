#!/usr/bin/env bash
# template-sync.sh — bring the template's later improvements to the files an
# app shares with it (make template-sync).
#
# .template-sync lists the managed files: the rules and guides an app copies
# from the template and does not usually change, such as AGENTS.md and the
# docs. scripts/init.sh records, for each one, the version the app started
# from. This script fetches the template, compares each managed file with
# that version, and then:
#
#   - takes the template's new version of a file the app has not changed;
#   - shows the template's change to a file the app has changed, and leaves
#     the file alone, unless --merge is given, when it merges the change in
#     with git merge-file and leaves conflict markers where both changed;
#   - adds a managed file the template has added, if the app has no file of
#     that name.
#
# It never touches a file that .template-sync does not list, never deletes a
# file, and never commits. Check the result with git diff, then commit it.
#
#   scripts/template-sync.sh                 compare with the template's main
#   scripts/template-sync.sh --ref v1.2.0    compare with a tag or commit
#   scripts/template-sync.sh --merge         also merge into changed files
#   scripts/template-sync.sh --check         report only; always exits 0
#   scripts/template-sync.sh --adopt REF     start recording, for an app made
#                                            before .template-sync existed
#
# --adopt REF records the managed files at the template's REF as the versions
# the app started from, without changing any of them. Choose the commit of
# the template the app was made from, or the nearest one before it; a later
# make template-sync then shows each change since. TEMPLATE_URL overrides the
# template's address.
set -euo pipefail

cd "$(dirname "$0")/.."

record=.template-sync
ref=main mode=sync merge=0 adopt=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --ref) ref="$2"; shift 2 ;;
    --merge) merge=1; shift ;;
    --check) mode=check; shift ;;
    --adopt) adopt="$2"; mode=adopt; shift 2 ;;
    *) echo "template-sync: unknown option $1" >&2; exit 2 ;;
  esac
done

gha=0; [[ "${GITHUB_ACTIONS:-}" == true ]] && gha=1
# In --check, every problem is a warning and the exit status is 0.
warn() {
  if [[ $gha -eq 1 ]]; then echo "::warning title=Template files::$*"; else echo "template-sync: $*" >&2; fi
}
fail() {
  if [[ $mode == check ]]; then warn "$*"; exit 0; fi
  echo "template-sync: $*" >&2; exit 1
}

if grep -q '^name: starte[r]app$' app.yaml 2>/dev/null; then
  [[ $mode == check ]] && { echo "template-sync: this is the template itself, so there is nothing to compare."; exit 0; }
  fail "this copy has not been initialised; run scripts/init.sh first"
fi
if [[ ! -f $record ]]; then
  [[ $mode == adopt ]] || fail "this app has no $record, so the template version it started from is not known. Run make template-sync ADOPT=<the template commit the app was made from>."
  # A record for an app made before .template-sync existed, with the names
  # init.sh gave it, read from the app's own files.
  name="$(sed -n 's/^name: *//p' app.yaml | head -n1)"
  title="$(sed -n 's/^title: *//p' app.yaml | head -n1)"
  module="$(sed -n 's/^module //p' go.mod | head -n1)"
  image="$(sed -n 's/^ *image: *\([^:@ ]*\).*/\1/p' "deploy/apps/$name/docker-compose.yml" 2>/dev/null | head -n1)"
  [[ -n "$name" && -n "$title" && -n "$module" && -n "$image" ]] \
    || fail "could not read the app's name, title, module and image from app.yaml, go.mod and deploy/apps/<name>/docker-compose.yml"
  {
    echo "# make template-sync reads this file (scripts/template-sync.sh). Add or"
    echo "# remove a managed line to choose which files follow the template."
    echo "template https://github.com/uppertoe/vps-app-template.git"
    echo "rename name $name"
    echo "rename prefix ${name//-/_}"
    echo "rename title $title"
    echo "rename module $module"
    echo "rename image $image"
  } >"$record"
fi

url="${TEMPLATE_URL:-$(sed -n 's/^template //p' "$record" | head -n1)}"
[[ -n "$url" ]] || fail "$record names no template"

# The values scripts/init.sh put in place of the template's names. The
# template's files are renamed the same way before they are compared, so a
# managed file that only init.sh changed counts as unchanged.
rename_value() { sed -n "s/^rename $1 //p" "$record" | head -n1; }
for k in name prefix title module image; do
  [[ -n "$(rename_value "$k")" ]] || fail "$record has no 'rename $k' line"
done
TS_NAME="$(rename_value name)" TS_PREFIX="$(rename_value prefix)" TS_TITLE="$(rename_value title)"
TS_MODULE="$(rename_value module)" TS_IMAGE="$(rename_value image)"
export TS_NAME TS_PREFIX TS_TITLE TS_MODULE TS_IMAGE
# The same substitutions as scripts/init.sh. Each pattern is written so that
# it does not match itself, because init.sh runs over this file too.
rename() {
  perl -0pe '
    s{(?<!//)github\.com/uppertoe/vps-app-templat[e]}{$ENV{TS_MODULE}}g;
    s{starte[r]app_}{$ENV{TS_PREFIX}_}g;
    s{starte[r]app}{$ENV{TS_NAME}}g;
    s{Starte[r] app}{$ENV{TS_TITLE}}g;
    s{ghcr\.io/OWNER/REPO}{$ENV{TS_IMAGE}}g;
  '
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
tpl="$work/template.git"
git clone --quiet --bare "$url" "$tpl" 2>"$work/clone.log" \
  || fail "could not fetch the template from $url: $(tail -n1 "$work/clone.log")"
target_ref="${adopt:-$ref}"
target="$(git -C "$tpl" rev-parse --verify --quiet "$target_ref^{commit}")" \
  || fail "the template has no branch, tag or commit named $target_ref"

# blob_at COMMIT PATH: the blob id of PATH at COMMIT, or nothing.
blob_at() { git -C "$tpl" rev-parse --verify --quiet "$1:$2" 2>/dev/null || true; }
blob() { git -C "$tpl" cat-file blob "$1"; }

# The managed files: those the app's record lists, and those the template's
# record at the target lists, so a file the template starts managing is
# offered too. An app adopting an old commit also takes the list from the
# template's main.
managed=()
while read -r p; do managed+=("$p"); done < <(
  { sed -n 's/^managed \([^ ]*\).*/\1/p' "$record"
    git -C "$tpl" show "$target:$record" 2>/dev/null | sed -n 's/^managed \([^ ]*\).*/\1/p'
    [[ $mode != adopt ]] || git -C "$tpl" show "HEAD:$record" 2>/dev/null | sed -n 's/^managed \([^ ]*\).*/\1/p'
  } | awk '!seen[$0]++')

base_of() { sed -n "s|^managed $1 \\([0-9a-f]*\\)\$|\\1|p" "$record" | head -n1; }

# set_base PATH BLOB: record BLOB as the version of PATH the app now holds.
updates=()
set_base() { updates+=("$1 $2"); }
write_record() {
  [[ ${#updates[@]} -gt 0 || $mode == adopt ]] || return 0
  local out="$work/record" line p b u done_paths=" "
  while IFS= read -r line; do
    if [[ "$line" =~ ^managed\ ([^ ]+) ]]; then
      p="${BASH_REMATCH[1]}" b=""
      for u in "${updates[@]}"; do [[ "${u%% *}" == "$p" ]] && b="${u#* }"; done
      if [[ -n "$b" ]]; then line="managed $p $b"; fi
      done_paths+="$p "
    fi
    printf '%s\n' "$line"
  done <"$record" >"$out"
  for u in "${updates[@]}"; do
    [[ "$done_paths" == *" ${u%% *} "* ]] || printf 'managed %s\n' "$u" >>"$out"
  done
  mv "$out" "$record"
}

if [[ $mode == adopt ]]; then
  for p in "${managed[@]}"; do
    b="$(blob_at "$target" "$p")"
    if [[ -n "$b" ]]; then set_base "$p" "$b"; else echo "template-sync: the template has no $p at $adopt; left unrecorded."; fi
  done
  write_record
  echo "template-sync: recorded the template at $adopt ($target) as the version this app started from."
  echo "Run make template-sync to see what the template has changed since."
  exit 0
fi

behind=0 changed=0 applied=0 merged=0 conflicts=0
for p in "${managed[@]}"; do
  base="$(base_of "$p")"
  up="$(blob_at "$target" "$p")"
  if [[ -z "$up" ]]; then
    [[ -n "$base" ]] && echo "template-sync: the template no longer has $p. The app keeps its copy; delete it yourself if it is no longer wanted."
    continue
  fi
  [[ "$base" == "$up" ]] && continue
  blob "$up" | rename >"$work/up"
  if [[ ! -e "$p" ]]; then
    if [[ -n "$base" ]]; then
      echo "template-sync: $p is managed but the app has deleted it; left deleted."
      continue
    fi
    behind=$((behind + 1))
    if [[ $mode == check ]]; then warn "The template has added $p. Run make template-sync to add it."; continue; fi
    mkdir -p "$(dirname "$p")"; cp "$work/up" "$p"; set_base "$p" "$up"; applied=$((applied + 1))
    echo "added    $p"
    continue
  fi
  if [[ -z "$base" ]] || ! git -C "$tpl" cat-file -e "$base" 2>/dev/null; then
    # Without the starting version, nothing can tell the app's changes from
    # the template's, so the file is treated as changed by the app.
    : >"$work/base"; known=0
  else
    blob "$base" | rename >"$work/base"; known=1
  fi
  if cmp -s "$p" "$work/up"; then
    set_base "$p" "$up"   # the app already has the template's version
    continue
  fi
  behind=$((behind + 1))
  if [[ $known -eq 1 ]] && cmp -s "$p" "$work/base"; then
    if [[ $mode == check ]]; then warn "$p is behind the template. Run make template-sync to update it."; continue; fi
    cat "$work/up" >"$p"; set_base "$p" "$up"; applied=$((applied + 1))
    echo "updated  $p"
    continue
  fi
  changed=$((changed + 1))
  if [[ $mode == check ]]; then
    warn "$p is behind the template, and the app has changed it. Run make template-sync to see the template's change."
    continue
  fi
  if [[ $merge -eq 1 && $known -eq 1 ]]; then
    if git merge-file -L "$p (this app)" -L "$p (the template, before)" -L "$p (the template, now)" "$p" "$work/base" "$work/up"; then
      echo "merged   $p"; merged=$((merged + 1))
    else
      echo "merged   $p, with conflicts to resolve"; conflicts=$((conflicts + 1))
    fi
    set_base "$p" "$up"
    continue
  fi
  echo
  echo "changed  $p: the app has changed this file, so it was left alone. The template's change is:"
  if [[ $known -eq 1 ]]; then
    git --no-pager diff --no-index --no-color -- "$work/base" "$work/up" \
      | sed -e "s|a$work/base|a/$p|; s|b$work/up|b/$p|" || true
  else
    git --no-pager diff --no-index --no-color -- "$p" "$work/up" \
      | sed -e "s|b$work/up|b/$p (the template)|" || true
  fi
done

if [[ $mode == check ]]; then
  if [[ $behind -eq 0 ]]; then echo "template-sync: the managed files match the template at $ref."; fi
  exit 0
fi
write_record
echo
if [[ $behind -eq 0 ]]; then
  echo "template-sync: the managed files match the template at $ref."
  exit 0
fi
echo "template-sync: $applied updated or added, $merged merged, $conflicts merged with conflicts, $((changed - merged - conflicts)) left for you."
[[ $conflicts -eq 0 ]] || echo "Resolve the conflict markers in the merged files before committing."
[[ $((changed - merged - conflicts)) -eq 0 ]] || echo "Run make template-sync MERGE=1 to merge the template's change into each file the app has changed."
echo "Check the result with git diff, then commit it with .template-sync."
