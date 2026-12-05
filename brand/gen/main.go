// Command gen writes brand/brand.css from brand/brand.yaml, copies the
// heading font of the organisation's pack (if brand.yaml names one) into
// brand/fonts/pack/, and prints any colour it had to change to keep text
// readable. Run it from the repository root with make generate.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/uppertoe/vps-app-template/brand"
)

func main() {
	in, err := os.ReadFile("brand/brand.yaml")
	if err != nil {
		fail(err)
	}
	out, err := brand.GenerateFrom(in, os.DirFS("brand/pack"))
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile("brand/brand.css", out.CSS, 0o644); err != nil {
		fail(err)
	}
	// The pack folder holds only what the current pack needs.
	if err := os.RemoveAll("brand/fonts/pack"); err != nil {
		fail(err)
	}
	for name, data := range out.Files {
		p := filepath.Join("brand", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			fail(err)
		}
	}
	for _, n := range out.Notes {
		fmt.Fprintln(os.Stderr, "brand.css: "+n)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
