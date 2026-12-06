//go:build !perf

package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The profiler belongs only in a build made with -tags perf (make perf).
// This test fails if an import ever brings it into the ordinary build,
// which is the one the image is made from.
func TestTheOrdinaryBuildHasNoProfiler(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list is not available: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "net/http/pprof" {
			t.Fatal("the ordinary build contains net/http/pprof; it belongs only in pprof_perf.go, built with -tags perf")
		}
	}
}
