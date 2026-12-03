// Command gen writes brand/brand.css from the palette in brand/brand.yaml
// and prints any colour it had to change to keep text readable. Run it from
// the repository root with make generate.
package main

import (
	"fmt"
	"os"

	"github.com/uppertoe/vps-app-template/brand"
)

func main() {
	in, err := os.ReadFile("brand/brand.yaml")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	css, notes, err := brand.GenerateCSS(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile("brand/brand.css", css, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "brand.css: "+n)
	}
}
