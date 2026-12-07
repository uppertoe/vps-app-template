package perftest

// The harness for the make perf script tests. Each test copies the
// repository into a temporary Git repository, replaces perf/k6/ with fixture
// scenarios, and runs scripts/perf.sh (or make perf) there with:
//
//   - a fake `go` first on PATH. A `go build` or `go install` that names
//     go.k6.io/k6, or whose -o ends in /k6, writes a fake k6 of the pinned
//     version (or fails, as offline, when FAKE_GO_K6=fail). One whose -o ends
//     in /perf-server, or that names ./cmd/server, copies the fake app from
//     testdata/fakeserver. Every other go command runs the real Go.
//   - a fake k6, a shell script whose behaviour for each scenario comes from
//     $FAKE_DIR/plan/<scenario>.{summary.json,exit,action,inspect.json}. It
//     logs every call, with the copy's role (built, path or stale), to
//     $FAKE_DIR/k6.log.
//
// Nothing here needs the network or a real k6. The tests do need the real
// Go, because the script builds and runs Go code of its own; the one test
// that needs a real k6 is skipped unless PERF_REAL_K6=1.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	realGo        string
	repoRoot      string
	fakeServerBin string
)

// harnessOn is true when PERF_HARNESS=1. The script tests take about a
// minute, so an ordinary go test skips them, saying so; CI and make ci set
// the variable.
var harnessOn = os.Getenv("PERF_HARNESS") == "1"

const harnessOff = "set PERF_HARNESS=1 to run the make perf harness tests"

func TestMain(m *testing.M) {
	var err error
	repoRoot, err = filepath.Abs("../..")
	if err != nil {
		panic(err)
	}
	if !harnessOn {
		os.Exit(m.Run())
	}
	realGo, err = exec.LookPath("go")
	if err != nil {
		fmt.Fprintln(os.Stderr, "perftest: the script tests need Go on PATH:", err)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "perftest-bin-")
	if err != nil {
		panic(err)
	}
	fakeServerBin = filepath.Join(tmp, "fakeserver")
	cmd := exec.Command(realGo, "build", "-o", fakeServerBin, "./testdata/fakeserver")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "perftest: build the fake server: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

// pinnedK6 reads the version of go.k6.io/k6 that tools/perf/go.mod pins.
func pinnedK6(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "tools/perf/go.mod"))
	if err != nil {
		t.Fatalf("contract 1: tools/perf/go.mod must pin go.k6.io/k6: %v", err)
	}
	m := regexp.MustCompile(`(?m)^\s*(?:require\s+)?go\.k6\.io/k6\s+(v\d+\.\d+\.\d+)(?:\s*//.*)?$`).FindSubmatch(b)
	if m == nil {
		t.Fatalf("contract 1: tools/perf/go.mod does not pin go.k6.io/k6 to an exact version")
	}
	sum, err := os.ReadFile(filepath.Join(repoRoot, "tools/perf/go.sum"))
	if err != nil || !bytes.Contains(sum, []byte("go.k6.io/k6 "+string(m[1])+" h1:")) {
		t.Fatalf("contract 1: tools/perf/go.sum has no hash for go.k6.io/k6 %s", m[1])
	}
	return string(m[1])
}

const fakeK6 = `#!/bin/sh
VERSION='__VERSION__'
ROLE='__ROLE__'
FD="${FAKE_DIR:?FAKE_DIR is not set}"
printf '%s %s\n' "$ROLE" "$*" >> "$FD/k6.log"
cmd=$1
last=""
for a in "$@"; do last=$a; done
name=$(basename "$last" .js)
case "$cmd" in
version|--version) echo "k6 $VERSION (commit/fake, go1.27.4, darwin/arm64)"; exit 0 ;;
inspect) cat "$FD/plan/$name.inspect.json" 2>/dev/null || echo '{}'; exit 0 ;;
run) ;;
*) echo "fake k6: unknown command $cmd" >&2; exit 2 ;;
esac
export_path="${K6_SUMMARY_EXPORT:-}"
prev=""
for a in "$@"; do
  case "$prev" in --summary-export) export_path=$a ;; esac
  case "$a" in --summary-export=*) export_path=${a#--summary-export=} ;; esac
  prev=$a
done
echo "$ROLE $name" >> "$FD/k6-runs.log"
echo "fake k6: Remote-Email canary-person@example.invalid"
action=$(cat "$FD/plan/$name.action" 2>/dev/null || true)
code=$(cat "$FD/plan/$name.exit" 2>/dev/null || echo 0)
case "$action" in
hang) touch "$FD/k6-hanging"; sleep 60; exit 0 ;;
crash) sleep 1; echo "panic: runtime error: invalid memory address or nil pointer dereference" >&2; kill -SEGV $$; sleep 5; exit 139 ;;
kill-app) sleep 0.5; kill "$(cat "$FD/server.pid")"; sleep 1 ;;
*) sleep "${FAKE_K6_SLEEP:-1.5}" ;;
esac
if [ -n "$export_path" ] && [ -f "$FD/plan/$name.summary.json" ]; then
  cp "$FD/plan/$name.summary.json" "$export_path"
fi
exit "$code"
`

const fakeGo = `#!/bin/sh
FD="${FAKE_DIR:?FAKE_DIR is not set}"
printf '%s | %s\n' "$PWD" "$*" >> "$FD/go.log"
# go -C dir <command> ...: the directory may come before the command.
dir=""
case "$1" in
  -C) dir=$2; sub=$3 ;;
  -C=*) dir=${1#-C=}; sub=$2 ;;
  *) sub=$1 ;;
esac
if [ "$sub" = build ] || [ "$sub" = install ]; then
  out=""; k6=0; server=0; prev=""
  for a in "$@"; do
    case "$prev" in -o) out=$a ;; -C) dir=$a ;; esac
    case "$a" in
      go.k6.io/k6|go.k6.io/k6@*) k6=1 ;;
      ./cmd/server|*/cmd/server) server=1 ;;
      -o=*) out=${a#-o=} ;;
      -C=*) dir=${a#-C=} ;;
    esac
    prev=$a
  done
  case "$out" in k6|*/k6) k6=1 ;; perf-server|*/perf-server) server=1 ;; esac
  if [ -n "$dir" ]; then cd "$dir" || exit 1; fi
  if [ $k6 = 1 ]; then
    echo "K6-BUILD" >> "$FD/go.log"
    if [ "${FAKE_GO_K6:-}" = fail ]; then
      echo 'go: go.k6.io/k6@'"$FAKE_K6_PIN"': Get "https://proxy.golang.org/go.k6.io/k6/@v/list": dial tcp: lookup proxy.golang.org: no such host' >&2
      exit 1
    fi
    if [ -z "$out" ]; then
      if [ "$sub" = install ]; then out="${GOBIN:-$("$REAL_GO" env GOPATH)/bin}/k6"; else out=k6; fi
    fi
    if [ -d "$out" ]; then out="$out/k6"; fi
    sed -e "s/__VERSION__/$FAKE_K6_PIN/" -e "s/__ROLE__/built/" "$FD/k6.tmpl" > "$out" && chmod +x "$out"
    exit $?
  fi
  if [ $server = 1 ]; then
    if [ -z "$out" ]; then out=server; fi
    if [ -d "$out" ]; then out="$out/perf-server"; fi
    cp "$FAKE_SERVER_BIN" "$out"
    exit $?
  fi
fi
# FAKE_GO_SEED=fail makes any go command naming cmd/seed fail, as a seed
# that cannot be built or run.
case "$*" in
  *cmd/seed*)
    if [ "${FAKE_GO_SEED:-}" = fail ]; then
      echo "fake go: cmd/seed refused, as the test asked" >&2
      exit 1
    fi ;;
esac
exec "$REAL_GO" "$@"
`

// repo is one copy of the repository with its fakes.
type repo struct {
	t      *testing.T
	dir    string // the copy
	fake   string // FAKE_DIR
	bin    string // the directory of fakes first on PATH
	pathK6 string // a directory holding a k6 on PATH, or ""
	pin    string
	env    []string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	if !harnessOn {
		t.Skip(harnessOff)
	}
	pin := pinnedK6(t)
	root := t.TempDir()
	r := &repo{t: t, dir: filepath.Join(root, "repo"), fake: filepath.Join(root, "fake"), bin: filepath.Join(root, "fakebin"), pin: pin}
	for _, d := range []string{r.dir, filepath.Join(r.fake, "plan"), r.bin} {
		must(t, os.MkdirAll(d, 0o755))
	}
	copyRepo(t, repoRoot, r.dir)
	// Fixture scenarios in place of the real ones.
	old, _ := filepath.Glob(filepath.Join(r.dir, "perf/k6/*.js"))
	for _, f := range old {
		must(t, os.Remove(f))
	}
	must(t, os.MkdirAll(filepath.Join(r.dir, "perf/k6"), 0o755))
	for _, name := range []string{"alpha", "beta"} {
		r.scenario(name, goodMetrics(), 0, "")
	}
	git(t, r.dir, "init", "-q")
	git(t, r.dir, "add", "-A")
	git(t, r.dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "fixture")

	must(t, os.WriteFile(filepath.Join(r.fake, "k6.tmpl"), []byte(fakeK6), 0o755))
	must(t, os.WriteFile(filepath.Join(r.bin, "go"), []byte(fakeGo), 0o755))

	t.Cleanup(r.killLeftovers)
	return r
}

// scenario writes perf/k6/<name>.js and the fake k6's plan for it: the
// summary it writes, its exit code and an action (hang, crash or kill-app).
func (r *repo) scenario(name string, metrics []metricSpec, exit int, action string) {
	r.t.Helper()
	must(r.t, os.WriteFile(filepath.Join(r.dir, "perf/k6", name+".js"), []byte(scenarioJS(name)), 0o644))
	r.plan(name, summaryJSON(metrics, nil), exit, action)
}

func (r *repo) plan(name string, summary []byte, exit int, action string) {
	r.t.Helper()
	p := filepath.Join(r.fake, "plan", name)
	if summary == nil {
		os.Remove(p + ".summary.json")
	} else {
		must(r.t, os.WriteFile(p+".summary.json", summary, 0o644))
	}
	must(r.t, os.WriteFile(p+".exit", []byte(fmt.Sprint(exit)), 0o644))
	must(r.t, os.WriteFile(p+".action", []byte(action), 0o644))
	inspect, _ := json.Marshal(map[string]any{
		"scenarios":  map[string]any{name: map[string]any{"executor": "constant-arrival-rate", "rate": 20, "timeUnit": "1s", "duration": "30s", "preAllocatedVUs": 20}},
		"thresholds": declared(),
	})
	must(r.t, os.WriteFile(p+".inspect.json", inspect, 0o644))
}

// withPathK6 puts a k6 of the pinned version on PATH; using it is a fault.
func (r *repo) withPathK6() {
	r.pathK6 = filepath.Join(filepath.Dir(r.bin), "pathk6")
	must(r.t, os.MkdirAll(r.pathK6, 0o755))
	r.writeK6(filepath.Join(r.pathK6, "k6"), r.pin, "path")
}

func (r *repo) writeK6(path, version, role string) {
	s := strings.NewReplacer("__VERSION__", version, "__ROLE__", role).Replace(fakeK6)
	must(r.t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(r.t, os.WriteFile(path, []byte(s), 0o755))
}

type runResult struct {
	code   int
	output string
	record map[string]any
	raw    string
}

func (r *repo) environ(extra ...string) []string {
	var path []string
	path = append(path, r.bin)
	if r.pathK6 != "" {
		path = append(path, r.pathK6)
	}
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if fi, err := os.Stat(filepath.Join(p, "go")); err == nil && !fi.IsDir() {
			// The real Go is reached only through the fake (go test adds
			// GOROOT/bin too). Where Go shares a directory with bash and the
			// other tools, as /usr/bin does on some Linux systems, the
			// directory is replaced by links to everything in it but Go.
			path = append(path, r.withoutGo(p))
			continue
		}
		path = append(path, p)
	}
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "PATH", "SCENARIO", "PERF_PORT", "PPROF_PORT", "MAKEFLAGS", "MAKELEVEL", "GOFLAGS", "K6_SUMMARY_EXPORT":
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"PATH="+strings.Join(path, string(os.PathListSeparator)),
		"FAKE_DIR="+r.fake,
		"FAKE_K6_PIN="+r.pin,
		"FAKE_SERVER_BIN="+fakeServerBin,
		"REAL_GO="+realGo,
		"GOTOOLCHAIN=local",
		"PERF_PORT="+freePort(r.t),
		"PPROF_PORT="+freePort(r.t),
	)
	env = append(env, r.env...)
	return append(env, extra...)
}

// withoutGo returns a directory of links to every entry in dir except go.
func (r *repo) withoutGo(dir string) string {
	shadow, err := os.MkdirTemp(r.fake, "path-")
	must(r.t, err)
	entries, err := os.ReadDir(dir)
	must(r.t, err)
	for _, e := range entries {
		if e.Name() == "go" {
			continue
		}
		must(r.t, os.Symlink(filepath.Join(dir, e.Name()), filepath.Join(shadow, e.Name())))
	}
	return shadow
}

// run runs scripts/perf.sh and reads perf/out/result.json.
func (r *repo) run(extra ...string) runResult {
	r.t.Helper()
	return r.exec(exec.Command(filepath.Join(r.dir, "scripts/perf.sh")), extra...)
}

// makeTarget runs make with the given arguments, such as "seed SIZE=100".
func (r *repo) makeTarget(args []string, extra ...string) runResult {
	r.t.Helper()
	return r.exec(exec.Command("make", args...), extra...)
}

func (r *repo) make(extra ...string) runResult {
	r.t.Helper()
	return r.exec(exec.Command("make", "perf"), extra...)
}

func (r *repo) exec(cmd *exec.Cmd, extra ...string) runResult {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	c.Dir = r.dir
	c.Env = r.environ(extra...)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	res := runResult{output: out.String()}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	default:
		r.t.Fatalf("run %v: %v\n%s", cmd.Args, err, out.String())
	}
	if ctx.Err() != nil {
		r.t.Fatalf("%v did not finish within 3 minutes\n%s", cmd.Args, out.String())
	}
	res.record, res.raw = r.readRecord()
	return res
}

func (r *repo) readRecord() (map[string]any, string) {
	b, err := os.ReadFile(filepath.Join(r.dir, "perf/out/result.json"))
	if err != nil {
		return nil, ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil, string(b)
	}
	return m, string(b)
}

// expect checks the exit code, that result.json exists and is valid, and
// that its outcome matches the exit code.
func (r *repo) expect(res runResult, outcome string) {
	r.t.Helper()
	want := map[string]int{"pass": 0, "fail": 1, "skipped": 2, "inconclusive": 3}[outcome]
	if res.code != want {
		r.t.Errorf("exit code %d, want %d (%s)\n--- output\n%s", res.code, want, outcome, tail(res.output))
	}
	if res.record == nil {
		r.t.Fatalf("perf/out/result.json is missing or not JSON (%q)\n--- output\n%s", res.raw, tail(res.output))
	}
	if got, _ := res.record["outcome"].(string); got != outcome {
		r.t.Errorf("result.json outcome %q, want %q (reason %q)", got, outcome, res.record["reason"])
	}
	if s, _ := res.record["schema"].(string); s != "backbar.perf/1" {
		r.t.Errorf("result.json schema %q, want backbar.perf/1", s)
	}
	if reason, _ := res.record["reason"].(string); outcome != "pass" && strings.TrimSpace(reason) == "" {
		r.t.Errorf("a %s record has no reason", outcome)
	}
}

func (r *repo) k6Log() string {
	b, _ := os.ReadFile(filepath.Join(r.fake, "k6.log"))
	return string(b)
}

func (r *repo) goLog() string {
	b, _ := os.ReadFile(filepath.Join(r.fake, "go.log"))
	return string(b)
}

// noPathK6 fails the test if the k6 on PATH, or a stale bin/k6, ran.
func (r *repo) noForeignK6() {
	r.t.Helper()
	for _, line := range strings.Split(r.k6Log(), "\n") {
		if strings.HasPrefix(line, "path ") {
			r.t.Errorf("the k6 on PATH was used: %q", line)
		}
		if strings.HasPrefix(line, "stale run") {
			r.t.Errorf("a stale bin/k6 ran a scenario: %q", line)
		}
	}
}

func (r *repo) serverPid() int {
	b, err := os.ReadFile(filepath.Join(r.fake, "server.pid"))
	if err != nil {
		return 0
	}
	var pid int
	fmt.Sscan(string(b), &pid)
	return pid
}

func alive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

func (r *repo) killLeftovers() {
	if pid := r.serverPid(); alive(pid) {
		r.t.Errorf("the app (pid %d) was still running after the script ended", pid)
		syscall.Kill(pid, syscall.SIGKILL)
	}
	// Any fake k6 still sleeping.
	exec.Command("pkill", "-f", r.fake).Run()
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

func copyRepo(t *testing.T, from, to string) {
	t.Helper()
	var rels []string
	if out, err := exec.Command("git", "-C", from, "ls-files", "-co", "--exclude-standard", "-z").Output(); err == nil {
		rels = strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	} else {
		// Not a Git work tree yet, as when scripts/init.sh runs the tests
		// before the app's first commit: copy every file but the build
		// outputs and local data.
		must(t, filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(from, p)
			if d.IsDir() {
				switch rel {
				case ".git", "bin", "data", "perf/out":
					return filepath.SkipDir
				}
				return nil
			}
			rels = append(rels, filepath.ToSlash(rel))
			return nil
		}))
	}
	for _, rel := range rels {
		if rel == "" || strings.HasPrefix(rel, "perf/out/") || strings.HasPrefix(rel, "bin/") {
			continue
		}
		src := filepath.Join(from, rel)
		fi, err := os.Lstat(src)
		if err != nil || !fi.Mode().IsRegular() {
			continue // deleted in the work tree, or a link
		}
		dst := filepath.Join(to, rel)
		must(t, os.MkdirAll(filepath.Dir(dst), 0o755))
		in, err := os.Open(src)
		must(t, err)
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
		must(t, err)
		_, err = io.Copy(f, in)
		must(t, err)
		in.Close()
		must(t, f.Close())
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=perftest", "GIT_AUTHOR_EMAIL=perftest@example.invalid",
		"GIT_COMMITTER_NAME=perftest", "GIT_COMMITTER_EMAIL=perftest@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tail(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	return strings.Join(lines, "\n")
}
