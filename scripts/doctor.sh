#!/usr/bin/env bash
# make doctor: check that this computer has the tools the project needs, at
# the versions it pins, and say how to fix anything missing. It reads only:
# it never installs anything. It writes a report for agents to doctor.json.
#
# Exit codes: 0 when every required check is ok (warnings allowed), 1 when a
# required check failed, 2 when the operating system is not supported.
#
# Knobs, for tests: DOCTOR_OS (mac, wsl, linux, or anything else for an
# unsupported system), DOCTOR_REPORT (the report's path) and
# DOCTOR_DOCKER_TIMEOUT (seconds to wait for Docker, 10 by default).
#
# The report never holds a path, a user or host name, an environment value
# or a Docker endpoint: only fixed words, and versions reduced to
# [0-9A-Za-z._+-]. Bash 3.2, as macOS ships it.
set -uo pipefail
cd "$(dirname "$0")/.."

REPORT="${DOCTOR_REPORT:-doctor.json}"
TIMEOUT="${DOCTOR_DOCKER_TIMEOUT:-10}"
export GOTOOLCHAIN=local

# ---- The text people read. The owner approves every string in this block.

# The fixes, keyed by check, problem and operating system ("any" when the
# same text serves every system).
fix_text() { # check problem os context
  case "$1:$2:$3" in
    os:unsupported_os:*)
      echo "make doctor runs on a Mac, on Linux, or on Windows inside WSL. On Windows, install WSL by running wsl --install in PowerShell, then open this folder from the Ubuntu terminal and run make doctor again." ;;
    mise:missing:mac)
      echo "mise installs this project's pinned tools without administrator rights. Install it with brew install mise, or with curl https://mise.run | sh, follow the installer's instructions to activate mise in your shell, then run mise install in this folder." ;;
    mise:missing:*)
      echo "mise installs this project's pinned tools without administrator rights. Install it with curl https://mise.run | sh, follow the installer's instructions to activate mise in your shell, then run mise install in this folder." ;;
    mise:too_old:*)
      echo "Your mise is older than this project needs. Update it with mise self-update, then run mise install in this folder." ;;
    go:missing:*)
      echo "Go is not installed. Run mise install in this folder, which installs the Go version that mise.toml names, then open a new terminal. If you do not have mise, install it first, as the mise line above explains." ;;
    go:wrong_version:*)
      echo "Your Go is $5, and this project pins $6. Go downloads the pinned version itself when it builds the project, so the project still works. To match the pin exactly, run mise install in this folder." ;;
    go:too_old:*)
      echo "Your Go is too old to download the pinned version itself. Run mise install in this folder, then open a new terminal." ;;
    go_pins:pins_disagree:*)
      echo "mise.toml pins Go $5, and go.mod names $6. Change the Go version in mise.toml to match go.mod, because go.mod is what the build uses." ;;
    git:missing:mac|make:missing:mac|curl:missing:mac)
      echo "Install Apple's command line tools by running xcode-select --install. They include git, make and curl. Then run make doctor again." ;;
    git:missing:*|make:missing:*|curl:missing:*)
      echo "Install $1 with your system's package manager, for example sudo apt install git make curl on Ubuntu, then run make doctor again." ;;
    docker_cli:missing:mac)
      echo "Docker is the one tool you install yourself. On a Mac, install Docker Desktop, OrbStack, or Colima (brew install colima docker), then run make doctor again." ;;
    docker_cli:missing:wsl)
      echo "Docker is the one tool you install yourself. Install Docker Desktop for Windows, turn on WSL integration for your Ubuntu distribution in its settings (Resources, then WSL integration), then run make doctor again from WSL." ;;
    docker_cli:missing:*)
      echo "Docker is the one tool you install yourself. Install Docker Engine by following the instructions for your distribution at docs.docker.com/engine/install, add yourself to the docker group, sign out and back in, then run make doctor again." ;;
    docker_daemon:not_running:*)
      case "$3:$4" in
        *:nocli) echo "Docker cannot run until Docker is installed, as the line above explains. Once it is installed, run make doctor again." ;;
        mac:colima) echo "Docker is installed but not running. Start Colima by running colima start, then run make doctor again." ;;
        mac:orbstack) echo "Docker is installed but not running. Open OrbStack, then run make doctor again." ;;
        mac:*) echo "Docker is installed but not running. Open Docker Desktop and wait until Docker Desktop says Docker is running, then run make doctor again." ;;
        wsl:*) echo "Docker is installed but not running. Start Docker Desktop on Windows, check that WSL integration is on for this distribution, then run make doctor again." ;;
        *) echo "Docker is installed but not running. Start it by running sudo systemctl start docker, then run make doctor again." ;;
      esac ;;
    k6:missing:*|k6:wrong_version:*)
      echo "make perf builds the pinned k6 the first time it runs, which takes a few minutes, and make doctor then reports k6 as in place. Nothing needs doing now." ;;
    *) echo "Run make doctor again after fixing the line above." ;;
  esac
}

# ---- The checks.

clean() { tr -cd '0-9A-Za-z._+-' | cut -c1-40; }

# ver PATTERN: the first match of a version pattern in the input, and nothing
# else, so that a version string carrying a path or a name loses it.
ver() { grep -oE "$1" | head -1 | cut -c1-40; }

# older a b: true when version a is older than version b, comparing the
# numeric fields in turn.
older() {
  local IFS=.
  local -a a=($(printf '%s' "$1" | tr -cd '0-9.')) b=($(printf '%s' "$2" | tr -cd '0-9.'))
  local i x y
  for ((i = 0; i < 4; i++)); do
    x="${a[i]:-0}"; y="${b[i]:-0}"
    [ "$((10#$x))" -lt "$((10#$y))" ] && return 0
    [ "$((10#$x))" -gt "$((10#$y))" ] && return 1
  done
  return 1
}

detect_os() {
  if [ -n "${DOCTOR_OS:-}" ]; then
    case "$DOCTOR_OS" in mac | wsl | linux) echo "$DOCTOR_OS" ;; *) echo other ;; esac
    return
  fi
  case "$(uname -s 2>/dev/null)" in
    Darwin) echo mac ;;
    Linux)
      if grep -qiE 'microsoft|wsl' /proc/version 2>/dev/null; then echo wsl; else echo linux; fi ;;
    *) echo other ;;
  esac
}

detect_arch() {
  case "$(uname -m 2>/dev/null)" in
    x86_64 | amd64) echo x86_64 ;;
    arm64 | aarch64) echo arm64 ;;
    *) uname -m 2>/dev/null | clean ;;
  esac
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
checks=()   # JSON objects
failed=0
context=""  # which Docker engine, for the fix text only

json_str() { # a string, or null when empty
  if [ -z "$1" ]; then printf 'null'; else
    printf '"%s"' "$(printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g')"
  fi
}

# record id required status problem found wanted
record() {
  local id="$1" required="$2" status="$3" problem="$4" found="$5" wanted="$6" fix=""
  if [ "$status" != ok ]; then fix="$(fix_text "$id" "$problem" "$OS" "$context" "$found" "$wanted")"; fi
  [ "$status" = fail ] && [ "$required" = true ] && failed=1
  checks+=("{\"id\": $(json_str "$id"), \"required\": $required, \"status\": $(json_str "$status"), \"problem\": $(json_str "$problem"), \"found\": $(json_str "$found"), \"wanted\": $(json_str "$wanted"), \"fix\": $(json_str "$fix")}")
  printf '%-4s  %-13s %s\n' "$status" "$id" "${found:-}"
  if [ -n "$fix" ]; then printf '      %s\n' "$fix"; fi
}

write_report() {
  local outcome="$1" i
  {
    printf '{\n  "schema": "backbar.doctor/1",\n'
    printf '  "outcome": "%s",\n' "$outcome"
    printf '  "generated_at": "%s",\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf '  "os": "%s",\n  "arch": %s,\n  "checks": [' "$OS" "$(json_str "$ARCH")"
    for ((i = 0; i < ${#checks[@]}; i++)); do
      [ "$i" -gt 0 ] && printf ','
      printf '\n    %s' "${checks[i]}"
    done
    printf '\n  ]\n}\n'
  } >"$REPORT.tmp" && mv "$REPORT.tmp" "$REPORT"
}

# The operating system.
if [ "$OS" = other ]; then
  record os true fail unsupported_os "" ""
  write_report unsupported
  exit 2
fi
record os true ok "" "$OS" ""

# mise, which is recommended rather than required.
mise_min="$(sed -n 's/^min_version *= *"\([^"]*\)".*/\1/p' mise.toml 2>/dev/null | clean)"
if ! command -v mise >/dev/null 2>&1; then
  record mise false warn missing "" "$mise_min"
else
  v="$(mise --version 2>/dev/null | head -1 | ver '[0-9]+(\.[0-9]+)+')"
  if [ -n "$mise_min" ] && { [ -z "$v" ] || older "$v" "$mise_min"; }; then
    record mise false warn too_old "$v" "$mise_min"
  else
    record mise false ok "" "$v" "$mise_min"
  fi
fi

# Go: the toolchain go.mod names, which mise.toml must pin too.
gomod_go="$(sed -n 's/^toolchain \(go[0-9.]*\).*/\1/p' go.mod 2>/dev/null | clean)"
[ -n "$gomod_go" ] || gomod_go="go$(sed -n 's/^go \([0-9.]*\).*/\1/p' go.mod 2>/dev/null | clean)"
mise_go="$(sed -n '/^\[tools\]/,/^\[/s/^go *= *"\([^"]*\)".*/\1/p' mise.toml 2>/dev/null | clean)"
if ! command -v go >/dev/null 2>&1; then
  record go true fail missing "" "$gomod_go"
else
  v="$(go version 2>/dev/null | head -1 | awk '{print $3}' | ver '^go[0-9]+(\.[0-9]+)*((rc|beta)[0-9]+)?')"
  if [ -z "$v" ]; then
    record go true fail missing "" "$gomod_go"
  elif [ "$v" = "$gomod_go" ]; then
    record go true ok "" "$v" "$gomod_go"
  elif older "${v#go}" 1.21; then
    record go true fail too_old "$v" "$gomod_go"
  else
    record go true warn wrong_version "$v" "$gomod_go"
  fi
fi
if [ "go$mise_go" = "$gomod_go" ]; then
  record go_pins true ok "" "go$mise_go" "$gomod_go"
else
  record go_pins true fail pins_disagree "${mise_go:+go$mise_go}" "$gomod_go"
fi

# The ordinary tools.
for tool in git make curl; do
  if command -v "$tool" >/dev/null 2>&1; then
    record "$tool" true ok "" "present" ""
  else
    record "$tool" true fail missing "" ""
  fi
done

# Docker: the command, then the engine behind it.
if ! command -v docker >/dev/null 2>&1; then
  record docker_cli true fail missing "" ""
  context=nocli
  record docker_daemon true fail not_running "" ""
else
  # docker --version never contacts the engine, so it cannot hang.
  v="$(docker --version 2>/dev/null | head -1 | ver '[0-9]+(\.[0-9]+)+')"
  record docker_cli true ok "" "$v" ""
  case "$(docker context show 2>/dev/null)" in
    colima*) context=colima ;;
    orbstack*) context=orbstack ;;
    *) context=other ;;
  esac
  out="$(mktemp)"
  docker info --format '{{.ServerVersion}}' >"$out" 2>/dev/null &
  dpid=$!
  waited=0
  while kill -0 "$dpid" 2>/dev/null && [ "$waited" -lt "$((TIMEOUT * 5))" ]; do
    sleep 0.2; waited=$((waited + 1))
  done
  if kill -0 "$dpid" 2>/dev/null; then
    kill "$dpid" 2>/dev/null; wait "$dpid" 2>/dev/null
    dstatus=124
  else
    wait "$dpid"; dstatus=$?
  fi
  server="$(head -1 "$out" | ver '^[0-9]+(\.[0-9]+)+')"
  rm -f "$out"
  if [ "$dstatus" -eq 0 ] && [ -n "$server" ]; then
    record docker_daemon true ok "" "$server" ""
  else
    record docker_daemon true fail not_running "" ""
  fi
fi

# k6, which make perf builds when it needs it.
k6_pin="$(sed -n 's/^[[:space:]]*go\.k6\.io\/k6 \(v[0-9][^ ]*\).*/\1/p' tools/perf/go.mod 2>/dev/null | head -1 | clean)"
k6_have=""
[ -x bin/k6 ] && k6_have="$(bin/k6 version 2>/dev/null | head -1 | awk '{print $2}' | ver '^v[0-9]+(\.[0-9]+)+')"
if [ -z "$k6_have" ]; then
  record k6 false warn missing "" "$k6_pin"
elif [ "$k6_have" != "$k6_pin" ]; then
  record k6 false warn wrong_version "$k6_have" "$k6_pin"
else
  record k6 false ok "" "$k6_have" "$k6_pin"
fi

if [ "$failed" -eq 0 ]; then
  write_report ok
  echo "make doctor: everything this project needs is in place. The full report is saved in $REPORT."
  exit 0
fi
write_report fail
echo "make doctor: something this project needs is missing; the lines above say how to fix each problem. The full report is saved in $REPORT."
exit 1
