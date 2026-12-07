package estatetest

// Script tests for scripts/estate.sh and make estate, with a fake docker
// on a PATH that hides the real one. Gated by PERF_HARNESS=1; make estate
// itself never runs in CI.
//
// The fake docker logs every call to $FAKE_DIR/docker.log and is steered
// by FAKE_* variables:
//
//	FAKE_DOCKER_INFO=down         docker info fails, as with no daemon
//	FAKE_MEMTOTAL=<bytes>         docker info's MemTotal (default 16 GiB)
//	FAKE_PRIVILEGED=refused       docker run --privileged fails as rootless Docker does
//	FAKE_BOX=fail                 the box container does not start
//	FAKE_MEMORY_MAX=<value>       what the box reports for memory.max
//	                              (default: the --memory it was given, in bytes)
//	FAKE_HANG=k6|inner            hang in the k6 container, or in the first
//	                              docker command run inside the box
//	FAKE_CURRENT / FAKE_INACTIVE  the box's memory.current and memory.stat
//	                              inactive_file, in bytes (300 and 100 MiB)
//	FAKE_PEAK                     the box's lifetime memory.peak (default
//	                              its whole limit, as file cache leaves it)
//	FAKE_BOX_OOM=1                the box's memory.events oom_kill rises by
//	                              one on each read
//	FAKE_OOM_CONTAINER=<name>     inner docker inspect reports that
//	                              container OOM-killed
//	FAKE_INTERLOCK=fail           the gateway's docker run -d fails
//	FAKE_K6_SECONDS               how long docker wait takes for k6 (2)
//
// A k6 docker run writes $FAKE_DIR/summary.json, when present, to the host
// path its --summary-export names through its -v …:/out mount, and docker
// wait answers 0.
//
// docker run prints a container ID: its --name when it has one, otherwise
// box-<n> for the dind box, k6-<n> for the k6 container, and c-<n> for
// anything else.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const harnessOff = "set PERF_HARNESS=1 to run the estate script tests"

var harnessOn = os.Getenv("PERF_HARNESS") == "1"

const fakeDocker = `#!/bin/sh
FD="${FAKE_DIR:?}"
echo "docker $*" >> "$FD/docker.log"
n=$(wc -l < "$FD/docker.log" | tr -d ' ')
sub=$1
case "$sub" in
  version)
    case "$*" in *Server*) [ "${FAKE_DOCKER_INFO:-up}" = down ] && { echo "Cannot connect to the Docker daemon" >&2; exit 1; }; echo "29.1.0" ;; *) echo "29.1.0" ;; esac ;;
  info)
    if [ "${FAKE_DOCKER_INFO:-up}" = down ]; then echo "Cannot connect to the Docker daemon at unix:///var/run/docker.sock" >&2; exit 1; fi
    case "$*" in
      *MemTotal*) echo "${FAKE_MEMTOTAL:-17179869184}" ;;
      *NCPU*) echo 4 ;;
      *) echo "Server Version: 29.1.0"; echo "Total Memory: 16GiB"; echo "CPUs: 4" ;;
    esac ;;
  run)
    name=""; prev=""
    for a in "$@"; do
      case "$prev" in --name) name=$a ;; esac
      case "$a" in --name=*) name=${a#--name=} ;; esac
      prev=$a
    done
    case "$*" in
      *--privileged*)
        if [ "${FAKE_PRIVILEGED:-ok}" = refused ]; then echo "docker: Error response from daemon: privileged mode is incompatible with user namespaces." >&2; exit 125; fi
        if [ "${FAKE_BOX:-ok}" = fail ]; then echo "docker: Error response from daemon: failed to start the box" >&2; exit 125; fi
        mem=""; prev=""
        for a in "$@"; do
          case "$prev" in --memory|-m) mem=$a ;; esac
          case "$a" in --memory=*) mem=${a#--memory=} ;; esac
          prev=$a
        done
        echo "$mem" > "$FD/box.memory"
        echo "${name:-box-$n}" | tee -a "$FD/started" ;;
      *k6*)
        echo "${name:-k6-$n}" >> "$FD/started"
        if [ "${FAKE_HANG:-}" = k6 ]; then touch "$FD/k6-hanging"; sleep 120; exit 1; fi
        outdir=""; export=""; prev=""
        for a in "$@"; do
          case "$prev" in
            -v|--volume) case "$a" in *:/out) outdir=${a%:/out} ;; *:/out:*) outdir=${a%%:/out:*} ;; esac ;;
            --summary-export) export=$a ;;
          esac
          case "$a" in --summary-export=*) export=${a#--summary-export=} ;; esac
          prev=$a
        done
        if [ -n "$outdir" ] && [ -n "$export" ] && [ -f "$FD/summary.json" ]; then
          cp "$FD/summary.json" "$outdir/${export#/out/}"
        fi
        echo "${name:-k6-$n}" ;;
      *) echo "c-$n" ;;
    esac ;;
  exec)
    case "$*" in
      *memory.max*)
        if [ -n "${FAKE_MEMORY_MAX:-}" ]; then echo "$FAKE_MEMORY_MAX"; else
          m=$(cat "$FD/box.memory" 2>/dev/null)
          case "$m" in *m|*M) echo $(( ${m%?} * 1048576 )) ;; *g|*G) echo $(( ${m%?} * 1073741824 )) ;; *) echo "$m" ;; esac
        fi ;;
      *memory.current*) echo "${FAKE_CURRENT:-314572800}" ;;
      *memory.stat*) printf 'anon 104857600\nfile 209715200\nactive_file 104857600\ninactive_file %s\n' "${FAKE_INACTIVE:-104857600}" ;;
      *memory.peak*)
        if [ -n "${FAKE_PEAK:-}" ]; then echo "$FAKE_PEAK"; else
          m=$(cat "$FD/box.memory" 2>/dev/null)
          case "$m" in *m|*M) echo $(( ${m%?} * 1048576 )) ;; *) echo 536870912 ;; esac
        fi ;;
      *memory.events*)
        k=$(cat "$FD/box.oom" 2>/dev/null || echo 0)
        printf 'low 0\nhigh 0\nmax 0\noom %s\noom_kill %s\n' "$k" "$k"
        [ "${FAKE_BOX_OOM:-}" = 1 ] && echo $(( k + 1 )) > "$FD/box.oom" ;;
      *OOMKilled*)
        case "$*" in *" ${FAKE_OOM_CONTAINER:-none}"*) echo true ;; *) echo false ;; esac ;;
      *vps-scaffold-auth*|*interlock*)
        case "$*" in *" -d "*) [ "${FAKE_INTERLOCK:-ok}" = fail ] && { echo "docker: Error response from daemon: the gateway failed" >&2; exit 125; } ;; esac ;;
      *)
        if [ "${FAKE_HANG:-}" = inner ]; then touch "$FD/inner-hanging"; sleep 120; exit 1; fi ;;
    esac ;;
  save)
    prev=""
    for a in "$@"; do case "$prev" in -o|--output) : > "$a" ;; esac; prev=$a; done ;;
  inspect)
    case "$*" in *OOMKilled*) echo false ;; *) echo "sha256:$(printf 'e%.0s' $(seq 1 64))" ;; esac ;;
  wait) sleep "${FAKE_K6_SECONDS:-2}"; echo 0 ;;
  stats) echo "c-1 10MiB / 512MiB" ;;
  *) : ;;
esac
exit 0
`

type env struct {
	t    *testing.T
	dir  string
	fake string
	bin  string
}

func newEnv(t *testing.T, withDocker bool) *env {
	t.Helper()
	if !harnessOn {
		t.Skip(harnessOff)
	}
	root := t.TempDir()
	e := &env{t: t, dir: filepath.Join(root, "repo"), fake: filepath.Join(root, "fake"), bin: filepath.Join(root, "bin")}
	for _, d := range []string{e.dir, e.fake, e.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	copyRepo(t, e.dir)
	if withDocker {
		if err := os.WriteFile(filepath.Join(e.bin, "docker"), []byte(fakeDocker), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { exec.Command("pkill", "-f", e.fake).Run() })
	return e
}

// path hides every real docker: fakes first, then each PATH entry with any
// docker binary in it shadowed by links to everything else.
func (e *env) path() string {
	parts := []string{e.bin}
	for i, p := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(p, "docker")); err != nil {
			parts = append(parts, p)
			continue
		}
		shadow := filepath.Join(e.fake, fmt.Sprintf("path-%d", i))
		os.MkdirAll(shadow, 0o755)
		entries, _ := os.ReadDir(p)
		for _, en := range entries {
			if en.Name() != "docker" && !strings.HasPrefix(en.Name(), "docker-") && !strings.HasPrefix(en.Name(), "com.docker") {
				os.Symlink(filepath.Join(p, en.Name()), filepath.Join(shadow, en.Name()))
			}
		}
		parts = append(parts, shadow)
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

func (e *env) environ(extra ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "PATH", "APPS", "BOX", "BOX_MEMORY_MIB", "BOX_CPUS", "RATE_PER_APP", "NOISY_FACTOR", "DOCKER_HOST", "MAKEFLAGS", "MAKELEVEL":
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "PATH="+e.path(), "FAKE_DIR="+e.fake, "DOCKER_HOST=unix:///nonexistent/docker.sock")
	return append(out, extra...)
}

type result struct {
	code   int
	output string
	record map[string]any
	raw    string
}

func (e *env) exec(argv []string, extra ...string) result {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir = e.dir
	c.Env = e.environ(extra...)
	c.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	r := result{output: out.String()}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		r.code = ee.ExitCode()
	} else if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		e.t.Fatalf("%v: %v\n%s", argv, err, out.String())
	}
	r.record, r.raw = e.readRecord()
	return r
}

func (e *env) readRecord() (map[string]any, string) {
	b, err := os.ReadFile(filepath.Join(e.dir, "estate/out/result.json"))
	if err != nil {
		return nil, ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil, string(b)
	}
	return m, string(b)
}

func (e *env) script(extra ...string) result {
	return e.exec([]string{filepath.Join(e.dir, "scripts/estate.sh")}, extra...)
}

func (e *env) dockerLog() string {
	b, _ := os.ReadFile(filepath.Join(e.fake, "docker.log"))
	return string(b)
}

func expectOutcome(t *testing.T, r result, outcome string, code int) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit %d, want %d\n%s", r.code, code, tail(r.output))
	}
	if r.record == nil {
		t.Fatalf("no estate/out/result.json (%q)\n%s", r.raw, tail(r.output))
	}
	if r.record["outcome"] != outcome || r.record["schema"] != "backbar.estate/1" {
		t.Errorf("outcome %v schema %v, want %s", r.record["outcome"], r.record["schema"], outcome)
	}
	if reason, _ := r.record["reason"].(string); outcome != "pass" && strings.TrimSpace(reason) == "" {
		t.Errorf("no reason")
	}
}

func TestSkipReasons(t *testing.T) {
	cases := []struct {
		name   string
		docker bool
		env    []string
	}{
		{"docker missing", false, nil},
		{"daemon down", true, []string{"FAKE_DOCKER_INFO=down"}},
		{"privileged refused (rootless)", true, []string{"FAKE_PRIVILEGED=refused"}},
		{"the box does not start", true, []string{"FAKE_BOX=fail"}},
		{"the box limit is not applied", true, []string{"FAKE_MEMORY_MAX=max"}},
		{"the box limit is wrong", true, []string{"FAKE_MEMORY_MAX=1073741824"}},
		{"too little host memory", true, []string{"FAKE_MEMTOTAL=1073741824"}},
		{"APPS=0", true, []string{"APPS=0"}},
		{"APPS=13", true, []string{"APPS=13"}},
		{"APPS=abc", true, []string{"APPS=abc"}},
		{"APPS=6;touch pwned", true, []string{"APPS=6;touch pwned"}},
		{"BOX=medium", true, []string{"BOX=medium"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !harnessOn {
				t.Skip(harnessOff)
			}
			t.Parallel()
			e := newEnv(t, c.docker)
			r := e.script(c.env...)
			expectOutcome(t, r, "skipped", 2)
			if strings.Contains(e.dockerLog(), "k6") {
				t.Errorf("k6 ran although the estate was skipped")
			}
			if _, err := os.Stat(filepath.Join(e.dir, "pwned")); err == nil {
				t.Errorf("a value in APPS ran as a command")
			}
			if ps, _ := r.record["phases"].(map[string]any); ps != nil && (ps["idle"] != nil || ps["mixed"] != nil || ps["noisy"] != nil) {
				t.Errorf("a skipped run records phases: %v", ps)
			}
		})
	}
}

// The box is started with the limit the contract names, and a skipped box
// is removed again.
func TestBoxLimits(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	for _, c := range []struct {
		env  []string
		want string
	}{
		{nil, "512"},
		{[]string{"BOX=large"}, "2048"},
		{[]string{"BOX_MEMORY_MIB=640"}, "640"},
	} {
		e := newEnv(t, true)
		e.script(append(c.env, "FAKE_MEMORY_MAX=max")...) // skips right after starting the box
		log := e.dockerLog()
		var run string
		for _, l := range strings.Split(log, "\n") {
			if strings.Contains(l, " run ") && strings.Contains(l, "--privileged") {
				run = l
			}
		}
		if run == "" {
			t.Errorf("%v: the box was never started:\n%s", c.env, log)
			continue
		}
		if !strings.Contains(run, c.want) || !strings.Contains(run, "--cpus") || !strings.Contains(run, "dind") {
			t.Errorf("%v: the box ran as %q, want --memory %s MiB, --cpus and the dind image", c.env, run, c.want)
		}
		if !strings.Contains(log, "box-") || !regexpRemoved(log, "box-") {
			t.Errorf("%v: the box was not removed after the skip:\n%s", c.env, log)
		}
	}
}

func regexpRemoved(log, prefix string) bool {
	for _, l := range strings.Split(log, "\n") {
		if (strings.Contains(l, " rm ") || strings.Contains(l, " kill ") || strings.Contains(l, " stop ")) && strings.Contains(l, prefix) {
			return true
		}
	}
	return false
}

func TestExitCodeThroughMake(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	mk, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make is not installed")
	}
	for _, target := range []string{"estate", "estate-fit"} {
		e := newEnv(t, true)
		r := e.exec([]string{mk, target}, "BOX=medium")
		if r.code == 0 || !strings.Contains(r.output, "Error 2") {
			t.Errorf("make %s with BOX=medium: exit %d, want make's \"Error 2\" (skipped)\n%s", target, r.code, tail(r.output))
		}
	}
}

// An interrupt removes the box and the k6 container, and the record says
// inconclusive.
func TestInterruptCleansUp(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	for _, hang := range []string{"inner", "k6"} {
		t.Run(hang, func(t *testing.T) {
			e := newEnv(t, true)
			cmd := exec.Command(filepath.Join(e.dir, "scripts/estate.sh"))
			cmd.Dir = e.dir
			cmd.Env = e.environ("FAKE_HANG="+hang, "SECRET_TOKEN=canary-env-secret", "REMOTE_EMAIL=canary-person@example.invalid")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.WaitDelay = 3 * time.Second
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			marker := filepath.Join(e.fake, hang+"-hanging")
			deadline := time.Now().Add(4 * time.Minute)
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the run never reached the %s step with the fake docker; adapt the fake to the script's commands\n%s\n%s", hang, tail(out.String()), e.dockerLog())
				}
				time.Sleep(200 * time.Millisecond)
			}
			cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-done:
			case <-time.After(60 * time.Second):
				t.Fatalf("the script did not end within 60 s of SIGTERM\n%s", tail(out.String()))
			}
			if code := cmd.ProcessState.ExitCode(); code != 3 {
				t.Errorf("exit %d after SIGTERM, want 3", code)
			}
			rec, raw := e.readRecord()
			if rec == nil || rec["outcome"] != "inconclusive" {
				t.Errorf("record after SIGTERM: %s", raw)
			}
			log := e.dockerLog()
			started, _ := os.ReadFile(filepath.Join(e.fake, "started"))
			for _, id := range strings.Fields(string(started)) {
				if !regexpRemoved(log, id) {
					t.Errorf("container %s was not removed after the interrupt:\n%s", id, log)
				}
			}
			for _, bad := range []string{"canary", "@example"} {
				if strings.Contains(raw, bad) {
					t.Errorf("the record holds %q", bad)
				}
			}
		})
	}
}

func copyRepo(t *testing.T, dst string) {
	t.Helper()
	for _, rel := range tracked(t) {
		if strings.HasPrefix(rel, "estate/out/") || strings.HasPrefix(rel, "perf/out/") || strings.HasPrefix(rel, "bin/") {
			continue
		}
		src := filepath.Join(repoRoot, rel)
		fi, err := os.Lstat(src)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		d := filepath.Join(dst, rel)
		os.MkdirAll(filepath.Dir(d), 0o755)
		in, err := os.Open(src)
		if err != nil {
			t.Fatal(err)
		}
		o, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(o, in)
		in.Close()
		o.Close()
	}
}

func tail(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	return strings.Join(lines, "\n")
}
