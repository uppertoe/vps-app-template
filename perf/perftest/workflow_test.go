package perftest

// A static check of .github/workflows/perf-baseline.yml, which measures the
// baselines in CI: it is started by hand or by a release tag, runs make perf
// 3 to 10 times, holds a read-only token, writes nothing back to the
// repository, and pins every action by SHA. Always runs.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Guards the CI workflow's trigger, token and pinning rules. A workflow runs
// only on GitHub, so reading the file is the only way to check it here.
func TestPerfBaselineWorkflow(t *testing.T) {
	path := filepath.Join(repoRoot, ".github/workflows/perf-baseline.yml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no perf-baseline workflow: %v", err)
	}
	src := string(b)
	var wf map[string]any
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatalf("the workflow is not YAML: %v", err)
	}

	// Triggers: workflow_dispatch with a runs input defaulting to 5, and a
	// push of a v* tag. Nothing that runs on someone else's change.
	on, _ := wf["on"].(map[string]any)
	if on == nil {
		t.Fatalf("the workflow has no on: map")
	}
	for k := range on {
		if k != "workflow_dispatch" && k != "push" {
			t.Errorf("the workflow also runs on %s", k)
		}
	}
	wd, _ := on["workflow_dispatch"].(map[string]any)
	inputs, _ := wd["inputs"].(map[string]any)
	runs, _ := inputs["runs"].(map[string]any)
	if runs == nil {
		t.Errorf("workflow_dispatch has no runs input")
	} else if d := runs["default"]; d != 5 && d != "5" {
		t.Errorf("runs defaults to %v, want 5", d)
	}
	push, _ := on["push"].(map[string]any)
	tags, _ := push["tags"].([]any)
	if len(tags) != 1 || tags[0] != "v*" {
		t.Errorf("push triggers on tags %v, want [v*]", tags)
	}
	if _, ok := push["branches"]; ok {
		t.Errorf("push also triggers on branches")
	}
	// The run count is checked against 3 and 10 before anything runs.
	if !strings.Contains(src, "inputs.runs") || !regexp.MustCompile(`\b3\b`).MatchString(src) || !regexp.MustCompile(`\b10\b`).MatchString(src) {
		t.Errorf("the workflow does not check inputs.runs against 3 and 10")
	}

	// A read-only token, at the top and in every job.
	readOnly := func(where string, p any) {
		switch v := p.(type) {
		case nil:
			t.Errorf("%s sets no permissions, so it gets the default token", where)
		case string:
			if v != "read-all" && v != "{}" {
				t.Errorf("%s permissions %q", where, v)
			}
		case map[string]any:
			for scope, level := range v {
				if level != "read" && level != "none" {
					t.Errorf("%s gives %s: %v", where, scope, level)
				}
			}
		default:
			t.Errorf("%s permissions %v", where, v)
		}
	}
	readOnly("the workflow", wf["permissions"])
	jobs, _ := wf["jobs"].(map[string]any)
	if len(jobs) == 0 {
		t.Fatal("the workflow has no jobs")
	}
	for name, j := range jobs {
		job, _ := j.(map[string]any)
		if p, ok := job["permissions"]; ok {
			readOnly("job "+name, p)
		}
	}

	// Every action pinned by its full commit SHA.
	uses := regexp.MustCompile(`(?m)^\s*-?\s*uses:\s*([^\s#]+)`).FindAllStringSubmatch(src, -1)
	if len(uses) == 0 {
		t.Errorf("the workflow uses no actions")
	}
	for _, u := range uses {
		ref := u[1]
		if strings.HasPrefix(ref, "./") {
			continue
		}
		if !regexp.MustCompile(`@[0-9a-f]{40}$`).MatchString(ref) {
			t.Errorf("action %s is not pinned by SHA", ref)
		}
	}

	// It writes nothing back, and holds no secret.
	for _, bad := range []string{"git push", "gh pr create", "gh release", "contents: write", "pull-requests: write", "persist-credentials: true"} {
		if strings.Contains(src, bad) {
			t.Errorf("the workflow contains %q", bad)
		}
	}
	for _, s := range regexp.MustCompile(`secrets\.([A-Za-z_]+)`).FindAllStringSubmatch(src, -1) {
		t.Errorf("the workflow reads secrets.%s", s[1])
	}

	// What it does: seed, run, aggregate, upload; with k6 cached by go.sum.
	for _, want := range []string{"make seed SIZE=10k", "DATA=10k", "perf/baseline", "variance", "upload-artifact", "tools/perf/go.sum"} {
		if !strings.Contains(src, want) {
			t.Errorf("the workflow never mentions %q", want)
		}
	}
}
