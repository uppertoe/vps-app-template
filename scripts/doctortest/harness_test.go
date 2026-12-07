package doctortest

// The harness for the make doctor contract tests. Each test copies the
// repository into a temporary directory and runs scripts/doctor.sh (or make
// doctor) there with a PATH it controls entirely:
//
//   - fakebin: fake go, mise, docker, git, make and curl, shell scripts
//     whose behaviour comes from FAKE_* variables and which log every call
//     to $FAKE_DIR/calls.log. A test removes a fake to make the tool
//     missing.
//   - sysbin: links to every program in /bin, /usr/bin, /sbin and /usr/sbin
//     except the tools above, so that a tool the test removed cannot be
//     found anywhere else. On a Mac its bash is /bin/bash, version 3.2.
//
// Nothing here needs the network, Docker, mise or Go beyond the Go running
// the tests.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var repoRoot string

// The tools the doctor checks. sysbin never links them.
var faked = []string{"go", "gofmt", "mise", "docker", "git", "make", "curl", "k6", "colima", "orbctl"}

func TestMain(m *testing.M) {
	var err error
	repoRoot, err = filepath.Abs("../..")
	if err != nil {
		panic(err)
	}
	sysbinDir, err = makeSysbin()
	if err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(sysbinDir)
	os.Exit(code)
}

const fakeGo = `#!/bin/sh
echo "go GOTOOLCHAIN=${GOTOOLCHAIN:-unset} $*" >> "$FAKE_DIR/calls.log"
v="${FAKE_GO_VERSION:-go1.27.4}"
case "$*" in
  "env GOVERSION") echo "$v" ;;
  version) echo "go version $v ${FAKE_GO_PLATFORM:-darwin/arm64}" ;;
  "env "*) for a in "$@"; do [ "$a" = GOVERSION ] && echo "$v"; done ;;
  *) echo "fake go: this test does not allow: go $*" >&2; exit 1 ;;
esac
`

const fakeMise = `#!/bin/sh
echo "mise $*" >> "$FAKE_DIR/calls.log"
case "$*" in
  --version|version) echo "${FAKE_MISE_VERSION:-2026.11.3} macos-arm64 (2026-11-20)" ;;
  *) echo "fake mise: this test does not allow: mise $*" >&2; exit 1 ;;
esac
`

const fakeDocker = `#!/bin/sh
echo "docker $*" >> "$FAKE_DIR/calls.log"
down() {
  echo "Cannot connect to the Docker daemon at unix://${HOME}/.colima/default/docker.sock. Is the docker daemon running?" >&2
  exit 1
}
case "$1" in
  info)
    case "${FAKE_DOCKER_DAEMON:-up}" in
      up) echo "${FAKE_DOCKER_SERVER:-29.1.0}" ;;
      hang) touch "$FAKE_DIR/docker-hanging"; sleep 60; exit 1 ;;
      *) down ;;
    esac ;;
  version)
    # Like the real CLI, docker version prints the client and then asks the
    # engine, so a hung engine hangs it too.
    echo "${FAKE_DOCKER_CLIENT:-29.1.0}"
    case "${FAKE_DOCKER_DAEMON:-up}" in
      up) ;;
      hang) sleep 60; exit 1 ;;
      *) down ;;
    esac ;;
  --version)
    echo "Docker version ${FAKE_DOCKER_CLIENT:-29.1.0}, build fake" ;;
  context)
    echo "${FAKE_DOCKER_CONTEXT:-colima}" ;;
  *) echo "fake docker: this test does not allow: docker $*" >&2; exit 1 ;;
esac
`

// A tool that only reports its version.
func fakeVersion(name, line string) string {
	return fmt.Sprintf(`#!/bin/sh
echo "%s $*" >> "$FAKE_DIR/calls.log"
echo "%s"
`, name, line)
}

func fakeK6(version string) string {
	return fmt.Sprintf(`#!/bin/sh
echo "k6 $*" >> "$FAKE_DIR/calls.log"
case "$1" in
  version|--version) echo "k6 %s (commit/fake, go1.27.4, darwin/arm64)" ;;
  *) echo "fake k6: this test does not allow: k6 $*" >&2; exit 1 ;;
esac
`, version)
}

type repo struct {
	t      *testing.T
	dir    string
	fake   string
	bin    string
	report string
	env    []string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	root := t.TempDir()
	r := &repo{t: t, dir: filepath.Join(root, "repo"), fake: filepath.Join(root, "fake"), bin: filepath.Join(root, "fakebin")}
	for _, d := range []string{r.dir, r.fake, r.bin} {
		must(t, os.MkdirAll(d, 0o755))
	}
	copyRepo(t, repoRoot, r.dir)
	for _, f := range []string{"mise.toml", "scripts/doctor.sh", "tools/perf/go.mod"} {
		if _, err := os.Stat(filepath.Join(r.dir, f)); err != nil {
			t.Fatalf("contract: %s must exist", f)
		}
	}
	r.tool("go", fakeGo)
	r.tool("mise", fakeMise)
	r.tool("docker", fakeDocker)
	r.tool("git", fakeVersion("git", "git version 2.50.1 (Apple Git-155)"))
	r.tool("make", fakeVersion("make", "GNU Make 3.81"))
	r.tool("curl", fakeVersion("curl", "curl 8.7.1 (x86_64-apple-darwin25.0) libcurl/8.7.1"))
	// bin/k6 at the pinned version, so a clean machine is all ok.
	r.k6(pinnedK6(t, r.dir))
	t.Cleanup(func() { exec.Command("pkill", "-f", r.fake).Run() })
	return r
}

func (r *repo) tool(name, script string) {
	must(r.t, os.WriteFile(filepath.Join(r.bin, name), []byte(script), 0o755))
}

func (r *repo) remove(name string) {
	must(r.t, os.Remove(filepath.Join(r.bin, name)))
}

func (r *repo) k6(version string) {
	if version == "" {
		os.Remove(filepath.Join(r.dir, "bin/k6"))
		return
	}
	must(r.t, os.MkdirAll(filepath.Join(r.dir, "bin"), 0o755))
	must(r.t, os.WriteFile(filepath.Join(r.dir, "bin/k6"), []byte(fakeK6(version)), 0o755))
}

// sysbin links every system program except the faked tools. It is shared
// by every test, since it never changes.
var sysbinDir string

func sysbin(t *testing.T) string { return sysbinDir }

func makeSysbin() (string, error) {
	dir, err := os.MkdirTemp("", "doctortest-sysbin-")
	if err != nil {
		return "", err
	}
	skip := map[string]bool{}
	for _, f := range faked {
		skip[f] = true
	}
	for _, src := range []string{"/usr/local/sbin", "/usr/sbin", "/sbin", "/usr/bin", "/bin"} {
		entries, _ := os.ReadDir(src)
		for _, e := range entries {
			if skip[e.Name()] {
				continue
			}
			// Later directories win, so /bin and /usr/bin come last.
			os.Remove(filepath.Join(dir, e.Name()))
			os.Symlink(filepath.Join(src, e.Name()), filepath.Join(dir, e.Name()))
		}
	}
	return dir, nil
}

type result struct {
	code   int
	output string
	report map[string]any
	raw    string
	took   time.Duration
}

func (r *repo) environ(extra ...string) []string {
	env := []string{
		"PATH=" + r.bin + string(os.PathListSeparator) + sysbin(r.t),
		"HOME=" + os.Getenv("HOME"),
		"USER=" + os.Getenv("USER"),
		"TMPDIR=" + os.TempDir(),
		"LANG=C",
		"FAKE_DIR=" + r.fake,
	}
	env = append(env, r.env...)
	return append(env, extra...)
}

// run runs scripts/doctor.sh. The report goes to DOCTOR_REPORT when the test
// sets it, and otherwise to doctor.json at the copy's root.
func (r *repo) run(extra ...string) result {
	r.t.Helper()
	return r.exec([]string{filepath.Join(r.dir, "scripts/doctor.sh")}, extra...)
}

func (r *repo) make(extra ...string) result {
	r.t.Helper()
	// make itself is faked out of PATH, so run the real one by its path.
	mk, err := exec.LookPath("make")
	if err != nil {
		r.t.Skip("make is not installed, so make doctor cannot be run")
	}
	r.tool("make", fakeVersion("make", "GNU Make 3.81"))
	return r.exec([]string{mk, "doctor"}, extra...)
}

func (r *repo) exec(argv []string, extra ...string) result {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir = r.dir
	c.Env = r.environ(extra...)
	c.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	start := time.Now()
	err := c.Run()
	res := result{output: out.String(), took: time.Since(start)}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	case errors.Is(err, exec.ErrWaitDelay):
	default:
		r.t.Fatalf("run %v: %v\n%s", argv, err, out.String())
	}
	if ctx.Err() != nil {
		r.t.Fatalf("%v did not finish within 90 s\n%s", argv, out.String())
	}
	path := filepath.Join(r.dir, "doctor.json")
	for _, kv := range append(append([]string{}, r.env...), extra...) {
		if v, ok := strings.CutPrefix(kv, "DOCTOR_REPORT="); ok {
			path = v
		}
	}
	b, err := os.ReadFile(path)
	if err == nil {
		res.raw = string(b)
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			res.report = m
		}
	}
	return res
}

func (r *repo) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.fake, "calls.log"))
	return string(b)
}

// check returns the check with the given id, failing the test if absent.
func check(t *testing.T, res result, id string) map[string]any {
	t.Helper()
	for _, c := range checks(t, res) {
		if c["id"] == id {
			return c
		}
	}
	t.Fatalf("the report has no %q check:\n%s", id, res.raw)
	return nil
}

func checks(t *testing.T, res result) []map[string]any {
	t.Helper()
	if res.report == nil {
		t.Fatalf("doctor.json is missing or not JSON (%q)\n--- output\n%s", res.raw, res.output)
	}
	raw, ok := res.report["checks"].([]any)
	if !ok {
		t.Fatalf("the report has no checks array:\n%s", res.raw)
	}
	var out []map[string]any
	for _, c := range raw {
		m, ok := c.(map[string]any)
		if !ok {
			t.Fatalf("a check is not an object: %v", c)
		}
		out = append(out, m)
	}
	return out
}

// expectCheck asserts a check's status and problem; problem "" means null.
func expectCheck(t *testing.T, res result, id, status, problem string) map[string]any {
	t.Helper()
	c := check(t, res, id)
	if c["status"] != status {
		t.Errorf("%s: status %v, want %s (check %v)", id, c["status"], status, c)
	}
	if problem == "" {
		if c["problem"] != nil {
			t.Errorf("%s: problem %v, want null", id, c["problem"])
		}
	} else if c["problem"] != problem {
		t.Errorf("%s: problem %v, want %s", id, c["problem"], problem)
	}
	if status == "ok" && c["fix"] != nil {
		t.Errorf("%s: fix %v on an ok check, want null", id, c["fix"])
	}
	if status != "ok" {
		if fix, _ := c["fix"].(string); strings.TrimSpace(fix) == "" {
			t.Errorf("%s: a %s check has no fix text", id, status)
		}
	}
	return c
}

func expectOutcome(t *testing.T, res result, outcome string, code int) {
	t.Helper()
	if res.code != code {
		t.Errorf("exit code %d, want %d\n--- output\n%s", res.code, code, res.output)
	}
	if res.report == nil {
		t.Fatalf("doctor.json is missing or not JSON (%q)\n--- output\n%s", res.raw, res.output)
	}
	if res.report["outcome"] != outcome {
		t.Errorf("outcome %v, want %s", res.report["outcome"], outcome)
	}
	if res.report["schema"] != "backbar.doctor/1" {
		t.Errorf("schema %v, want backbar.doctor/1", res.report["schema"])
	}
}

var goModToolchain = regexp.MustCompile(`(?m)^toolchain\s+(go\d+\.\d+\.\d+)\s*$`)

func goModWanted(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	must(t, err)
	m := goModToolchain.FindSubmatch(b)
	if m == nil {
		t.Fatal("go.mod has no toolchain line")
	}
	return string(m[1])
}

func pinnedK6(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "tools/perf/go.mod"))
	if err != nil {
		t.Fatalf("tools/perf/go.mod: %v", err)
	}
	m := regexp.MustCompile(`(?m)^\s*(?:require\s+)?go\.k6\.io/k6\s+(v\d+\.\d+\.\d+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("tools/perf/go.mod does not pin go.k6.io/k6")
	}
	return string(m[1])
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
		if rel == "" || strings.HasPrefix(rel, "bin/") || rel == "doctor.json" {
			continue
		}
		src := filepath.Join(from, rel)
		fi, err := os.Lstat(src)
		if err != nil || !fi.Mode().IsRegular() {
			continue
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

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
