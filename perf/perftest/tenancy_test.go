package perftest

// Reviewer's tests for make perf on an app that declares teams (Gas #57),
// written from the design before the build. An app with teams refuses
// unsigned Remote-* headers, so make perf puts a signing stand-in for the
// gateway (perf/gateway) between k6 and the app, and starts the app with
// the teams settings. An app without teams runs exactly as before, and
// a stand-in that cannot run makes the run inconclusive, never a pass or a
// fail.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// standIn is the stand-in's package, as the design names it.
const standIn = "perf/gateway"

// tenanted declares teams in the copy's app.yaml, as the teams
// recipe does. The fake app does not read it; the script must.
func (r *repo) tenanted() {
	r.t.Helper()
	p := filepath.Join(r.dir, "app.yaml")
	b, err := os.ReadFile(p)
	must(r.t, err)
	s := string(b)
	if declaresTenancy(s) {
		// An app that already declares teams, such as one built on the
		// teams recipe, is run as it is.
		return
	}
	if !strings.Contains(s, "  - table: notes\n") {
		r.t.Skip("app.yaml declares no notes table, so there is no starter table to keep apart for each team; an app with its own tables declares teams itself")
	}
	if !strings.Contains(s, "\nrecords:\n") {
		r.t.Fatal("app.yaml has no records: section to add teams before")
	}
	s = strings.Replace(s, "\nrecords:\n", "\nteams:\n  label: Team\nrecords:\n", 1)
	s = strings.Replace(s, "  - table: notes\n", "  - table: notes\n    team: team\n", 1)
	must(r.t, os.WriteFile(p, []byte(s), 0o644))
	git(r.t, r.dir, "add", "-A")
	git(r.t, r.dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "teams")
}

var teamsDeclaration = regexp.MustCompile(`(?m)^(teams|tenancy):`)

// declaresTenancy accepts the same declaration spellings as scripts/perf.sh.
func declaresTenancy(appYAML string) bool {
	return teamsDeclaration.MatchString(appYAML)
}

func TestDeclaresTenancy(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		want       bool
	}{
		{"teams", "name: app\nteams:\n  label: Team\n", true},
		{"legacy", "name: app\ntenancy:\n  label: Team\n", true},
		{"comment", "name: app\n# teams:\n", false},
		{"none", "name: app\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := declaresTenancy(tc.yaml); got != tc.want {
				t.Errorf("declaresTenancy(%q) = %t, want %t", tc.yaml, got, tc.want)
			}
		})
	}
}

func (r *repo) fakeFile(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.fake, name))
	return string(b)
}

var baseRe = regexp.MustCompile(`-e BASE=(\S+)`)

// k6Bases lists the BASE addresses k6 was given for its runs.
func (r *repo) k6Bases() []string {
	var out []string
	for _, m := range baseRe.FindAllStringSubmatch(r.k6Log(), -1) {
		out = append(out, m[1])
	}
	return out
}

func usesStandIn(goLog string) bool {
	return strings.Contains(goLog, standIn)
}

// An app without teams is measured as before: no stand-in is built or
// run, k6 talks to the app directly, and the app gets no teams settings.
func TestPerfWithoutTenancyIsUnchanged(t *testing.T) {
	r := newRepo(t)
	if b, err := os.ReadFile(filepath.Join(r.dir, "app.yaml")); err == nil && declaresTenancy(string(b)) {
		t.Skip("app.yaml declares teams, so there is no run without it to check")
	}
	res := r.run()
	r.expect(res, "pass")
	if usesStandIn(r.goLog()) {
		t.Errorf("an app without teams built or ran the stand-in:\n%s", r.goLog())
	}
	addr := strings.TrimSpace(r.fakeFile("server.addr"))
	for _, b := range r.k6Bases() {
		if b != "http://"+addr {
			t.Errorf("k6 was pointed at %s, not the app at %s", b, addr)
		}
	}
	if env := r.fakeFile("server.env"); !strings.Contains(env, "GATEWAY_SENDS_TEAM=\n") {
		t.Errorf("an app without teams was started with teams settings:\n%s", env)
	}
}

// An app with teams is started with the three settings, and k6 goes
// through the stand-in rather than straight to the app.
func TestPerfWithTenancyGoesThroughTheStandIn(t *testing.T) {
	r := newRepo(t)
	r.tenanted()
	res := r.run()
	r.expect(res, "pass")
	if !usesStandIn(r.goLog()) {
		t.Errorf("an app with teams did not build the stand-in %s:\n%s", standIn, r.goLog())
	}
	env := r.fakeFile("server.env")
	for _, want := range []string{"GATEWAY_SENDS_TEAM=true\n", "GATEWAY_ASSERTION=enforce\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("the app was not started with %q:\n%s", strings.TrimSpace(want), env)
		}
	}
	keys := regexp.MustCompile(`(?m)^GATEWAY_SIGNING_KEYS_FILE=(.*)$`).FindStringSubmatch(env)
	if keys == nil || keys[1] == "" {
		t.Errorf("the app was given no signing key set:\n%s", env)
	}
	addr := strings.TrimSpace(r.fakeFile("server.addr"))
	bases := r.k6Bases()
	if len(bases) == 0 {
		t.Fatalf("k6 ran no scenario:\n%s", r.k6Log())
	}
	for _, b := range bases {
		if b == "http://"+addr {
			t.Errorf("k6 was pointed straight at the app (%s), past the stand-in", b)
		}
	}
}

// A stand-in that cannot be built or started makes the run inconclusive:
// never a pass, never a fail, and never a fall-back to unsigned headers
// straight to the app.
func TestPerfWithTenancyStandInMissingIsInconclusive(t *testing.T) {
	r := newRepo(t)
	r.tenanted()
	must(t, os.RemoveAll(filepath.Join(r.dir, standIn)))
	git(t, r.dir, "add", "-A")
	git(t, r.dir, "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "no stand-in")
	res := r.run()
	r.expect(res, "inconclusive")
	addr := strings.TrimSpace(r.fakeFile("server.addr"))
	for _, b := range r.k6Bases() {
		if addr != "" && b == "http://"+addr {
			t.Errorf("with no stand-in, k6 was pointed straight at the app (%s)", b)
		}
	}
}

// The stand-in never reaches the app's image: the server's build does not
// depend on it, nor on the kit's testkit, which holds the signing helpers.
func TestStandInIsNotInTheServerBuild(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	for _, tags := range []string{"", "perf"} {
		args := []string{"list", "-deps"}
		if tags != "" {
			args = append(args, "-tags", tags)
		}
		args = append(args, "./cmd/server")
		out := runGo(t, args...)
		for _, l := range strings.Split(out, "\n") {
			if strings.HasSuffix(l, "/"+standIn) || strings.Contains(l, "/perf/") || strings.HasSuffix(l, "vps-app-kit/testkit") {
				t.Errorf("the server's build (tags %q) depends on %s", tags, l)
			}
		}
	}
}

func runGo(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(realGo, args...)
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// The stand-in refuses to start without its settings: run with none, it
// exits with an error rather than serving, or passing as an empty test run.
func TestStandInRefusesToStartWithoutSettings(t *testing.T) {
	if !harnessOn {
		t.Skip(harnessOff)
	}
	bin := filepath.Join(t.TempDir(), "standin")
	// A test binary (go test -c) or a command; either way it must refuse.
	build := exec.Command(realGo, "test", "-c", "-o", bin, "./"+standIn)
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil || !fileExists(bin) {
		build = exec.Command(realGo, "build", "-o", bin, "./"+standIn)
		build.Dir = repoRoot
		if out2, err := build.CombinedOutput(); err != nil {
			t.Fatalf("the stand-in %s did not build: %v\n%s\n%s", standIn, err, out, out2)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the stand-in kept running with no settings:\n%s", out)
	}
	if err == nil {
		t.Errorf("the stand-in exited 0 with no settings:\n%s", out)
	}
	if strings.TrimSpace(string(out)) == "" || strings.Contains(string(out), "no tests to run") {
		t.Errorf("the stand-in did not say which setting it needs:\n%s", out)
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
