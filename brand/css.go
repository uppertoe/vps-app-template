package brand

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// GenerateCSS turns brand.yaml into brand.css. It returns the stylesheet
// and the notes on any colour it changed; make generate prints the notes,
// and the stylesheet repeats them in its opening comment.
func GenerateCSS(brandYAML []byte) ([]byte, []string, error) {
	var i Info
	if err := yaml.Unmarshal(brandYAML, &i); err != nil {
		return nil, nil, err
	}
	palette, err := ParsePalette(i.Palette)
	if err != nil {
		return nil, nil, err
	}
	lead := i.Lead
	if lead == 0 {
		lead = 1
	}
	th, err := Derive(palette, lead)
	if err != nil {
		return nil, nil, err
	}
	dark := i.DarkMode == nil || *i.DarkMode

	var b bytes.Buffer
	b.WriteString("/* Generated from brand.yaml by make generate. Change brand.yaml, not this\n   file: CI fails when the two disagree.\n\n")
	fmt.Fprintf(&b, "   Palette: %s. Lead colour: %d.\n", strings.Join(palette, " "), lead)
	if len(th.Notes) == 0 {
		b.WriteString("   No colour needed changing to keep text readable.\n")
	} else {
		b.WriteString("   Changes made to keep text readable:\n")
		for _, n := range th.Notes {
			fmt.Fprintf(&b, "   - %s\n", n)
		}
	}
	b.WriteString("*/\n\n")
	b.WriteString(`@font-face {
  font-family: "Unbounded";
  src: url("/brand/fonts/unbounded.woff2?v=__ASSET_V__") format("woff2");
  font-weight: 200 900;
  font-display: swap;
}
@font-face {
  font-family: "Atkinson Hyperlegible Next";
  src: url("/brand/fonts/atkinson-hyperlegible-next.woff2?v=__ASSET_V__") format("woff2");
  font-weight: 200 800;
  font-display: swap;
}

`)
	scheme := "light"
	if dark {
		scheme = "light dark"
	}
	fmt.Fprintf(&b, ":root {\n  color-scheme: %s;\n", scheme)
	b.WriteString("  --brand-font-body: \"Atkinson Hyperlegible Next\", system-ui, -apple-system, \"Segoe UI\", sans-serif;\n")
	b.WriteString("  --brand-font-heading: \"Unbounded\", \"Atkinson Hyperlegible Next\", system-ui, sans-serif;\n")
	for _, t := range th.Light {
		fmt.Fprintf(&b, "  --brand-%s: %s;\n", t.Name, t.Value)
	}
	b.WriteString("}\n")
	if dark {
		b.WriteString("\n@media (prefers-color-scheme: dark) {\n  :root {\n")
		for _, t := range th.Dark {
			fmt.Fprintf(&b, "    --brand-%s: %s;\n", t.Name, t.Value)
		}
		b.WriteString("  }\n}\n")
	}
	return b.Bytes(), th.Notes, nil
}
