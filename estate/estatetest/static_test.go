package estatetest

// Static checks for the estate benchmark. Always run.
//
//   - make estate and make estate-fit exist, and no CI workflow runs them;
//   - --privileged appears only in scripts/estate.sh;
//   - the gateway assertion is switched off only under estate/ (and in
//     scripts/estate.sh), never in deploy/ or the app's own files;
//   - every container image the estate names is pinned by digest.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var repoRoot = func() string {
	p, err := filepath.Abs("../..")
	if err != nil {
		panic(err)
	}
	return p
}()

// tracked lists the repository's files, tracked or new, as paths relative
// to the root.
func tracked(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", repoRoot, "ls-files", "-co", "--exclude-standard").Output()
	if err != nil {
		var files []string
		filepath.Walk(repoRoot, func(p string, fi os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(repoRoot, p)
			if fi.IsDir() && (rel == ".git" || rel == "bin" || rel == "data" || strings.HasPrefix(rel, "perf/out") || strings.HasPrefix(rel, "estate/out")) {
				return filepath.SkipDir
			}
			if !fi.IsDir() {
				files = append(files, rel)
			}
			return nil
		})
		return files
	}
	return strings.Fields(string(out))
}

func read(t *testing.T, rel string) string {
	b, err := os.ReadFile(filepath.Join(repoRoot, rel))
	if err != nil {
		return ""
	}
	return string(b)
}

func inEstate(rel string) bool {
	return strings.HasPrefix(rel, "estate/") || rel == "scripts/estate.sh"
}

// prose and tests may name the flags they check for.
func exempt(rel string) bool {
	return strings.HasSuffix(rel, "_test.go") || strings.HasSuffix(rel, ".md")
}

func TestMakeTargets(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	// make's own dry run: a missing target fails, and a target that is not
	// phony reads as up to date when a file of the same name exists.
	dir := t.TempDir()
	for _, target := range []string{"estate", "estate-fit"} {
		if err := os.WriteFile(filepath.Join(dir, target), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{"estate", "estate-fit"} {
		cmd := exec.Command("make", "-n", "-C", repoRoot, "-f", filepath.Join(repoRoot, "Makefile"), target)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("make -n %s fails, so the Makefile has no such target: %v\n%s", target, err, out)
			continue
		}
		if regexp.MustCompile(`up to date|Nothing to be done`).Match(out) {
			t.Errorf("make treats %s as a file, so it is not phony:\n%s", target, out)
		}
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "scripts/estate.sh")); err != nil {
		t.Errorf("no scripts/estate.sh")
	}
	// Guards against CI configuration, which cannot be run here: reading the
	// workflows for a call to the estate is the only way to know that none
	// of them starts the privileged benchmark.
	for _, f := range tracked(t) {
		if !strings.HasPrefix(f, ".github/") {
			continue
		}
		src := read(t, f)
		if regexp.MustCompile(`make\s+estate|scripts/estate\.sh`).MatchString(src) {
			t.Errorf("%s runs the estate benchmark, which needs privileged Docker and is never run in CI", f)
		}
	}
}

// Guards against a privileged container anywhere but scripts/estate.sh.
// Nothing here can start a container, so every tracked file is read.
func TestPrivilegedOnlyInTheEstateScript(t *testing.T) {
	for _, f := range tracked(t) {
		if f == "scripts/estate.sh" || exempt(f) {
			continue
		}
		if strings.Contains(read(t, f), "--privileged") || regexp.MustCompile(`(?m)^\s*privileged:\s*true`).MatchString(read(t, f)) {
			t.Errorf("%s asks for a privileged container; only scripts/estate.sh may", f)
		}
	}
}

var assertionOff = regexp.MustCompile(`(?i)GATEWAY_ASSERTION["']?\s*[:=]\s*["']?(off|false|0|no|disabled|none)\b`)

// Guards the placement of the test-only switch that turns the gateway
// assertion off; the switch is spelt differently in shell, YAML and env
// files, so every tracked file is read for it.
func TestAssertionOffOnlyUnderEstate(t *testing.T) {
	found := false
	for _, f := range tracked(t) {
		if exempt(f) {
			continue
		}
		if !assertionOff.MatchString(read(t, f)) {
			continue
		}
		if inEstate(f) {
			found = true
			continue
		}
		// The standalone profile runs the app without the platform's
		// gateway, behind Authelia, which sends no assertion; it was there
		// before the estate and is not a test-only switch.
		if f == "deploy/standalone/app.env.example" || f == "scripts/standalone-check.sh" {
			continue
		}
		t.Errorf("%s switches the gateway assertion off; only the estate benchmark and the standalone profile may", f)
	}
	if !found {
		t.Errorf("no file under estate/ switches the assertion off, so the contract's test-only switch is not where it should be")
	}
}

// An image reference: a name with a tag, then perhaps a digest.
var imageRef = regexp.MustCompile(`(?m)(?:^|[\s"'=(])((?:[a-z0-9.-]+\.[a-z]{2,}/)?[a-z0-9][a-z0-9_.-]*(?:/[a-z0-9][a-z0-9_.-]*)*):([A-Za-z0-9][A-Za-z0-9_.-]{0,127})(@sha256:[0-9a-f]{64})?`)

// Image names the estate may run. A name:tag of one of these without a
// digest is unpinned.
var imageNames = regexp.MustCompile(`^(?:(?:docker\.io|ghcr\.io|quay\.io)/.+|docker|library/docker|caddy|library/caddy|golang|alpine|busybox|debian|ubuntu|grafana/k6|[a-z0-9-]+/interlock|interlock|.+/vps-[a-z-]+)$`)

// Guards the digest pin on every image the estate names. The images are
// pulled only on a privileged Docker box, so the references are read as text.
func TestEstateImagesPinned(t *testing.T) {
	files := []string{"scripts/estate.sh"}
	for _, f := range tracked(t) {
		if strings.HasPrefix(f, "estate/") && !exempt(f) && !strings.HasPrefix(f, "estate/out/") {
			files = append(files, f)
		}
	}
	seen := 0
	for _, f := range files {
		src := read(t, f)
		for _, m := range imageRef.FindAllStringSubmatch(src, -1) {
			name := m[1]
			if !imageNames.MatchString(name) {
				continue
			}
			seen++
			if m[3] == "" {
				t.Errorf("%s names %s:%s without a digest", f, name, m[2])
			}
		}
	}
	if seen == 0 {
		t.Errorf("no image reference found in scripts/estate.sh or estate/; the box (docker:dind) and Caddy must be named, pinned by digest")
	}
	if src := read(t, "scripts/estate.sh"); !strings.Contains(src, "dind") {
		t.Errorf("scripts/estate.sh does not name the docker:dind box image")
	}
}
