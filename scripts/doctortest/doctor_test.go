package doctortest

// Contract tests for make doctor (scripts/doctor.sh) and mise.toml. The
// rule they all serve: a missing or unusable tool never looks like a pass.

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

var wantIDs = []string{"os", "mise", "go", "go_pins", "git", "make", "curl", "docker_cli", "docker_daemon", "k6"}

var required = map[string]bool{
	"os": true, "go": true, "go_pins": true, "git": true, "make": true, "curl": true,
	"docker_cli": true, "docker_daemon": true, "mise": false, "k6": false,
}

func TestCleanMachineIsOK(t *testing.T) {
	t.Parallel()
	for _, osName := range []string{"mac", "wsl", "linux"} {
		t.Run(osName, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			res := r.run("DOCTOR_OS=" + osName)
			expectOutcome(t, res, "ok", 0)
			if res.report["os"] != osName {
				t.Errorf("os %v, want %s", res.report["os"], osName)
			}
			if a := res.report["arch"]; a != "x86_64" && a != "arm64" {
				t.Errorf("arch %v, want x86_64 or arm64", a)
			}
			ts, _ := res.report["generated_at"].(string)
			if g, err := time.Parse(time.RFC3339, ts); err != nil || !strings.HasSuffix(ts, "Z") || time.Since(g) > time.Hour {
				t.Errorf("generated_at %q, want an RFC 3339 UTC time from this run", ts)
			}
			cs := checks(t, res)
			var ids []string
			for _, c := range cs {
				ids = append(ids, c["id"].(string))
				for _, k := range []string{"id", "required", "status", "problem", "found", "wanted", "fix"} {
					if _, ok := c[k]; !ok {
						t.Errorf("check %v has no %q key", c["id"], k)
					}
				}
				if req, ok := c["required"].(bool); !ok || req != required[c["id"].(string)] {
					t.Errorf("check %v: required %v, want %v", c["id"], c["required"], required[c["id"].(string)])
				}
				expectCheck(t, res, c["id"].(string), "ok", "")
			}
			if strings.Join(ids, ",") != strings.Join(wantIDs, ",") {
				t.Errorf("check ids %v, want %v in that order", ids, wantIDs)
			}
			gw := goModWanted(t, r.dir)
			g := check(t, res, "go")
			if g["found"] != gw || g["wanted"] != gw {
				t.Errorf("go found %v wanted %v, want both %s", g["found"], g["wanted"], gw)
			}
			if m := check(t, res, "mise"); m["found"] != "2026.11.3" {
				t.Errorf("mise found %v, want 2026.11.3", m["found"])
			}
			if d := check(t, res, "docker_daemon"); d["found"] != "29.1.0" {
				t.Errorf("docker_daemon found %v, want the server version 29.1.0", d["found"])
			}
			if k := check(t, res, "k6"); k["found"] == nil || !strings.Contains(k["found"].(string), strings.TrimPrefix(pinnedK6(t, r.dir), "v")) {
				t.Errorf("k6 found %v, want the pinned %s", k["found"], pinnedK6(t, r.dir))
			}
		})
	}
}

// A required tool that is missing fails the run, whatever else is fine.
func TestMissingRequiredToolFails(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"git", "make", "curl", "go"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			r.remove(tool)
			res := r.run("DOCTOR_OS=mac")
			expectOutcome(t, res, "fail", 1)
			c := expectCheck(t, res, tool, "fail", "missing")
			if c["found"] != nil {
				t.Errorf("%s found %v, want null", tool, c["found"])
			}
			fix, _ := c["fix"].(string)
			if fix != "" && !strings.Contains(res.output, firstLine(fix)) {
				t.Errorf("the terminal output does not show the fix for %s:\n%s", tool, res.output)
			}
		})
	}
}

func TestGoVersions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		version, status, problem string
		code                     int
	}{
		{"go1.25.0", "warn", "wrong_version", 0},
		{"go1.21.0", "warn", "wrong_version", 0},
		{"go1.28.1", "warn", "wrong_version", 0},
		{"go1.20.14", "fail", "too_old", 1},
		{"go1.19", "fail", "too_old", 1},
	} {
		t.Run(c.version, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			res := r.run("DOCTOR_OS=linux", "FAKE_GO_VERSION="+c.version)
			outcome := map[int]string{0: "ok", 1: "fail"}[c.code]
			expectOutcome(t, res, outcome, c.code)
			g := expectCheck(t, res, "go", c.status, c.problem)
			if g["found"] != c.version {
				t.Errorf("go found %v, want %s", g["found"], c.version)
			}
			if g["wanted"] != goModWanted(t, r.dir) {
				t.Errorf("go wanted %v, want %s", g["wanted"], goModWanted(t, r.dir))
			}
		})
	}
}

func TestGoPinsDisagree(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	p := filepath.Join(r.dir, "mise.toml")
	b, err := os.ReadFile(p)
	must(t, err)
	re := regexp.MustCompile(`(?m)^(\s*go\s*=\s*")[^"]+(")`)
	if !re.Match(b) {
		t.Fatalf("mise.toml pins no go version:\n%s", b)
	}
	must(t, os.WriteFile(p, re.ReplaceAll(b, []byte("${1}1.26.0${2}")), 0o644))
	res := r.run("DOCTOR_OS=mac")
	expectOutcome(t, res, "fail", 1)
	c := expectCheck(t, res, "go_pins", "fail", "pins_disagree")
	if f, _ := c["found"].(string); !strings.Contains(f, "1.26.0") {
		t.Errorf("go_pins found %v, want mise.toml's 1.26.0", c["found"])
	}
	if w, _ := c["wanted"].(string); !strings.Contains(w, strings.TrimPrefix(goModWanted(t, r.dir), "go")) {
		t.Errorf("go_pins wanted %v, want go.mod's %s", c["wanted"], goModWanted(t, r.dir))
	}
}

// mise is optional: missing or old, it warns, and the run is still ok.
func TestMise(t *testing.T) {
	t.Parallel()
	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.remove("mise")
		res := r.run("DOCTOR_OS=mac")
		expectOutcome(t, res, "ok", 0)
		c := expectCheck(t, res, "mise", "warn", "missing")
		if c["found"] != nil {
			t.Errorf("mise found %v, want null", c["found"])
		}
	})
	t.Run("too old", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		res := r.run("DOCTOR_OS=mac", "FAKE_MISE_VERSION=2025.1.9")
		expectOutcome(t, res, "ok", 0)
		expectCheck(t, res, "mise", "warn", "too_old")
	})
	t.Run("same month, older day", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		res := r.run("DOCTOR_OS=mac", "FAKE_MISE_VERSION=2025.5.30")
		expectCheck(t, res, "mise", "warn", "too_old")
	})
	t.Run("newer by the numbers, not the text", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		res := r.run("DOCTOR_OS=mac", "FAKE_MISE_VERSION=2025.10.0")
		expectCheck(t, res, "mise", "ok", "")
	})
}

func TestDocker(t *testing.T) {
	t.Parallel()
	t.Run("no CLI", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.remove("docker")
		res := r.run("DOCTOR_OS=mac")
		expectOutcome(t, res, "fail", 1)
		expectCheck(t, res, "docker_cli", "fail", "missing")
		d := expectCheck(t, res, "docker_daemon", "fail", "not_running")
		if d["found"] != nil {
			t.Errorf("docker_daemon found %v, want null", d["found"])
		}
	})
	t.Run("daemon down", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		res := r.run("DOCTOR_OS=mac", "FAKE_DOCKER_DAEMON=down", "FAKE_DOCKER_CLIENT=28.4.0")
		expectOutcome(t, res, "fail", 1)
		c := expectCheck(t, res, "docker_cli", "ok", "")
		if c["found"] != nil && c["found"] != "28.4.0" {
			t.Errorf("docker_cli found %v, want 28.4.0 or null", c["found"])
		}
		d := expectCheck(t, res, "docker_daemon", "fail", "not_running")
		if d["found"] != nil {
			t.Errorf("docker_daemon found %v with the daemon down, want null", d["found"])
		}
	})
	t.Run("daemon hangs", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		res := r.run("DOCTOR_OS=mac", "FAKE_DOCKER_DAEMON=hang", "DOCTOR_DOCKER_TIMEOUT=2")
		expectOutcome(t, res, "fail", 1)
		expectCheck(t, res, "docker_daemon", "fail", "not_running")
		if res.took > 20*time.Second {
			t.Errorf("make doctor took %v with DOCTOR_DOCKER_TIMEOUT=2", res.took)
		}
	})
}

func TestK6(t *testing.T) {
	t.Parallel()
	t.Run("absent", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.k6("")
		res := r.run("DOCTOR_OS=mac")
		expectOutcome(t, res, "ok", 0)
		expectCheck(t, res, "k6", "warn", "missing")
	})
	t.Run("stale", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.k6("v0.0.1")
		res := r.run("DOCTOR_OS=mac")
		expectOutcome(t, res, "ok", 0)
		expectCheck(t, res, "k6", "warn", "wrong_version")
	})
	t.Run("k6 on PATH does not count", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.k6("")
		r.tool("k6", fakeK6(pinnedK6(t, r.dir)))
		res := r.run("DOCTOR_OS=mac")
		expectCheck(t, res, "k6", "warn", "missing")
	})
}

func TestUnsupportedOS(t *testing.T) {
	t.Parallel()
	for _, osName := range []string{"other", "windows", "MINGW64_NT-10.0"} {
		t.Run(osName, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			res := r.run("DOCTOR_OS=" + osName)
			expectOutcome(t, res, "unsupported", 2)
			if res.report["os"] != "other" {
				t.Errorf("os %v, want other", res.report["os"])
			}
			cs := checks(t, res)
			if len(cs) != 1 {
				t.Errorf("%d checks, want only the os check", len(cs))
			}
			c := expectCheck(t, res, "os", "fail", "unsupported_os")
			if fix, _ := c["fix"].(string); !strings.Contains(fix, "WSL") {
				t.Errorf("the unsupported-OS fix does not point at WSL: %q", fix)
			}
		})
	}
}

func TestDetectsThisOS(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	res := r.run()
	want := map[string]string{"darwin": "mac", "linux": "linux"}[runtime.GOOS]
	if runtime.GOOS == "linux" {
		if b, _ := os.ReadFile("/proc/version"); regexp.MustCompile(`(?i)microsoft|wsl`).Match(b) {
			want = "wsl"
		}
	}
	if want == "" {
		t.Skipf("no expected os for %s", runtime.GOOS)
	}
	if res.report["os"] != want {
		t.Errorf("os %v on %s, want %s", res.report["os"], runtime.GOOS, want)
	}
}

// The fix text is the owner's to word; the tests ask only that it exists,
// suits the platform, and points at make doctor or mise.
func TestFixTextSuitsThePlatform(t *testing.T) {
	t.Parallel()
	fixes := map[string]map[string]string{} // id -> os -> fix
	for _, osName := range []string{"mac", "wsl", "linux"} {
		for _, setup := range []struct {
			name string
			prep func(r *repo)
			env  string
		}{
			{"no docker", func(r *repo) { r.remove("docker") }, ""},
			{"daemon down", func(r *repo) {}, "FAKE_DOCKER_DAEMON=down"},
			{"nothing", func(r *repo) {
				for _, tool := range []string{"go", "git", "make", "curl", "mise", "docker"} {
					r.remove(tool)
				}
				r.k6("")
			}, ""},
		} {
			r := newRepo(t)
			setup.prep(r)
			res := r.run("DOCTOR_OS="+osName, setup.env)
			for _, c := range checks(t, res) {
				fix, _ := c["fix"].(string)
				if c["status"] == "ok" {
					continue
				}
				if strings.TrimSpace(fix) == "" {
					t.Errorf("%s %s on %s: no fix text", setup.name, c["id"], osName)
					continue
				}
				if !strings.Contains(fix, "make doctor") && !strings.Contains(fix, "mise") {
					t.Errorf("%s %s on %s: the fix names neither make doctor nor mise: %q", setup.name, c["id"], osName, fix)
				}
				if !strings.Contains(res.output, firstLine(fix)) {
					t.Errorf("%s %s on %s: the fix is not in the terminal output", setup.name, c["id"], osName)
				}
				key := setup.name + " " + c["id"].(string)
				if fixes[key] == nil {
					fixes[key] = map[string]string{}
				}
				fixes[key][osName] = fix
			}
		}
	}
	for _, key := range []string{"no docker docker_cli", "daemon down docker_daemon"} {
		f := fixes[key]
		if f["mac"] == "" || f["wsl"] == "" || f["linux"] == "" {
			t.Errorf("%s: fix text missing for some platform: %v", key, f)
			continue
		}
		if f["mac"] == f["wsl"] || f["mac"] == f["linux"] || f["wsl"] == f["linux"] {
			t.Errorf("%s: the fix text is the same on two platforms: %v", key, f)
		}
	}
}

// Nothing about the person, the computer or its paths reaches the report.
func TestReportHoldsNothingPersonal(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	home := filepath.Join(t.TempDir(), "secretmarkerhome")
	must(t, os.MkdirAll(home, 0o755))
	r.tool("git", fakeVersion("git", "git version 2.50.1 /Users/secretmarkergit"))
	res := r.run(
		"DOCTOR_OS=mac",
		"HOME="+home,
		"USER=secretmarkeruser",
		"LOGNAME=secretmarkeruser",
		"SECRET_TOKEN=secretmarkertoken",
		"FAKE_GO_VERSION=go1.25.0/Users/secretmarkergo",
		"FAKE_DOCKER_SERVER=29.1.0 unix:///Users/secretmarkersock/docker.sock",
		"FAKE_DOCKER_CONTEXT=secretmarkerctx",
		"FAKE_MISE_VERSION=2026.11.3/home/secretmarkermise",
	)
	if res.report == nil {
		t.Fatalf("no report:\n%s", res.output)
	}
	bad := []string{"secretmarker", r.dir, home, "/Users/", "/home/", sysbin(t), r.bin}
	if h, err := os.Hostname(); err == nil && len(h) > 3 {
		bad = append(bad, h, strings.SplitN(h, ".", 2)[0])
	}
	if u := os.Getenv("USER"); len(u) > 3 {
		bad = append(bad, u)
	}
	for _, b := range bad {
		if b != "" && strings.Contains(res.raw, b) {
			t.Errorf("doctor.json contains %q:\n%s", b, res.raw)
		}
	}
	valid := regexp.MustCompile(`^[0-9A-Za-z._+-]{0,40}$`)
	for _, c := range checks(t, res) {
		for _, k := range []string{"found", "wanted"} {
			if s, ok := c[k].(string); ok && !valid.MatchString(s) {
				t.Errorf("%s %s %q is not a plain version", c["id"], k, s)
			}
		}
	}
}

// The doctor only reads: no install, no download, no build, Go pinned to
// the local toolchain, and nothing in the repository changed.
func TestDoctorOnlyReads(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.k6("")
	before := snapshot(t, r.dir)
	res := r.run("DOCTOR_OS=mac", "FAKE_GO_VERSION=go1.25.0", "FAKE_DOCKER_DAEMON=down")
	if res.report == nil {
		t.Fatalf("no report:\n%s", res.output)
	}
	after := snapshot(t, r.dir)
	delete(after, "doctor.json")
	for f, h := range after {
		if before[f] != h {
			t.Errorf("make doctor changed or added %s", f)
		}
	}
	for f := range before {
		if _, ok := after[f]; !ok {
			t.Errorf("make doctor removed %s", f)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(r.calls()), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "go":
			if len(f) < 2 || f[1] != "GOTOOLCHAIN=local" {
				t.Errorf("go ran without GOTOOLCHAIN=local: %q", line)
			}
			if len(f) > 2 && f[2] != "env" && f[2] != "version" {
				t.Errorf("go ran something other than env or version: %q", line)
			}
		case "mise":
			if line != "mise --version" {
				t.Errorf("mise ran something other than --version: %q", line)
			}
		case "docker":
			if len(f) > 1 && f[1] != "info" && f[1] != "version" && f[1] != "--version" && f[1] != "context" {
				t.Errorf("docker ran %q", line)
			}
		}
	}
}

func TestReportPathOverride(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	p := filepath.Join(t.TempDir(), "elsewhere", "report.json")
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	res := r.run("DOCTOR_OS=mac", "DOCTOR_REPORT="+p)
	expectOutcome(t, res, "ok", 0)
	if _, err := os.Stat(filepath.Join(r.dir, "doctor.json")); err == nil {
		t.Errorf("doctor.json was written at the repo root although DOCTOR_REPORT was set")
	}
}

// An old report must never stand for this run.
func TestOldReportIsReplaced(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	must(t, os.WriteFile(filepath.Join(r.dir, "doctor.json"), []byte(`{"schema":"backbar.doctor/1","outcome":"ok","checks":[]}`), 0o644))
	r.remove("git")
	res := r.run("DOCTOR_OS=mac")
	expectOutcome(t, res, "fail", 1)
}

// GNU make exits 2 for any failed recipe; its "Error N" line carries the
// doctor's own code.
func TestMakeDoctor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		prep func(r *repo)
		env  string
		code int
	}{
		{"ok", func(r *repo) {}, "DOCTOR_OS=mac", 0},
		{"fail", func(r *repo) { r.remove("curl") }, "DOCTOR_OS=mac", 1},
		{"unsupported", func(r *repo) {}, "DOCTOR_OS=other", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			c.prep(r)
			res := r.make(c.env)
			if c.code == 0 {
				if res.code != 0 {
					t.Errorf("make doctor exit %d on a clean machine\n%s", res.code, res.output)
				}
				return
			}
			if res.code == 0 {
				t.Errorf("make doctor exit 0 for %s", c.name)
			}
			if !regexp.MustCompile(`Error ` + string(rune('0'+c.code)) + `\b`).MatchString(res.output) {
				t.Errorf("make doctor did not report the doctor's exit %d:\n%s", c.code, res.output)
			}
			if res.report == nil || res.report["outcome"] == "ok" {
				t.Errorf("doctor.json is missing or ok for %s", c.name)
			}
		})
	}
}

// The pins themselves: mise.toml and go.mod name the same Go, mise.toml
// sets a minimum mise, the report is ignored by Git, and make has a target.
func TestPinsAndWiring(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot, "mise.toml"))
	if err != nil {
		t.Fatalf("mise.toml: %v", err)
	}
	m := regexp.MustCompile(`(?m)^\s*go\s*=\s*"([^"]+)"`).FindSubmatch(b)
	if m == nil {
		t.Fatalf("mise.toml pins no go:\n%s", b)
	}
	if "go"+string(m[1]) != goModWanted(t, repoRoot) {
		t.Errorf("mise.toml pins go %s, go.mod's toolchain is %s", m[1], goModWanted(t, repoRoot))
	}
	if !regexp.MustCompile(`(?m)^\s*\[tools\]`).Match(b) {
		t.Errorf("mise.toml has no [tools] table")
	}
	if !regexp.MustCompile(`(?m)^\s*min_version\s*=\s*"\d{4}\.\d+\.\d+"`).Match(b) {
		t.Errorf("mise.toml sets no min_version")
	}
	// Read .gitignore rather than ask Git, so that the check also works
	// before an app's first commit.
	gi, _ := os.ReadFile(filepath.Join(repoRoot, ".gitignore"))
	if !regexp.MustCompile(`(?m)^/?doctor\.json\s*$`).Match(gi) {
		t.Errorf(".gitignore does not ignore doctor.json")
	}
	mk, err := os.ReadFile(filepath.Join(repoRoot, "Makefile"))
	must(t, err)
	if !regexp.MustCompile(`(?m)^doctor:`).Match(mk) || !regexp.MustCompile(`(?m)^\.PHONY:.*\bdoctor\b`).Match(mk) {
		t.Errorf("the Makefile has no phony doctor target")
	}
	sh, err := os.ReadFile(filepath.Join(repoRoot, "scripts/doctor.sh"))
	if err != nil {
		t.Fatalf("scripts/doctor.sh: %v", err)
	}
	// bash 3.2, as on a Mac: no associative arrays, mapfile or ${x,,}.
	for _, bad := range []string{"declare -A", "mapfile", "readarray", ",,}", "^^}"} {
		if strings.Contains(string(sh), bad) {
			t.Errorf("scripts/doctor.sh uses %q, which bash 3.2 lacks", bad)
		}
	}
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		out[rel] = fi.Mode().String() + string(b)
		return nil
	})
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}
