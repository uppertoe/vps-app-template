package brand

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"strings"

	brands "github.com/uppertoe/vps-site-brands"
	"gopkg.in/yaml.v3"
)

// Output is what make generate writes: brand.css, the files it copies from
// the pack (its heading font and that font's licence, under fonts/pack/),
// and the notes on any colour it changed.
type Output struct {
	CSS   []byte
	Files map[string][]byte
	Notes []string
}

// GenerateCSS turns brand.yaml into brand.css. It returns the stylesheet
// and the notes on any colour it changed; make generate prints the notes,
// and the stylesheet repeats them in its opening comment.
func GenerateCSS(brandYAML []byte) ([]byte, []string, error) {
	o, err := Generate(brandYAML)
	return o.CSS, o.Notes, err
}

// Generate turns brand.yaml into brand.css and the pack files it needs,
// reading the pack from the copy built into the app.
func Generate(brandYAML []byte) (Output, error) {
	return GenerateFrom(brandYAML, PackFS())
}

// GenerateFrom is Generate with the pack read from packFS: make generate
// passes brand/pack/ on disk, and the tests pass each of the kit's packs.
func GenerateFrom(brandYAML []byte, packFS fs.FS) (Output, error) {
	var i Info
	if err := yaml.Unmarshal(brandYAML, &i); err != nil {
		return Output{}, err
	}
	if err := i.Pack.Check(); err != nil {
		return Output{}, err
	}
	var (
		palette  []string
		lead     = i.Lead
		pack     brands.Info
		packFont string
		err      error
	)
	if i.Pack.Name != "" {
		pack, err = readPackInfo(packFS)
		if err != nil {
			return Output{}, err
		}
		if pack.Name != i.Pack.Name {
			return Output{}, fmt.Errorf("brand.yaml names the pack %s, but brand/pack/ holds %s. Run make pack", i.Pack.Name, pack.Name)
		}
		palette, pack, err = packPalette(packFS)
		if err != nil {
			return Output{}, err
		}
		lead = 1
		if packFont, err = packFontFile(pack.HeadingFont); err != nil {
			return Output{}, err
		}
	} else {
		palette, err = ParsePalette(i.Palette)
		if err != nil {
			return Output{}, err
		}
		if lead == 0 {
			lead = 1
		}
	}
	th, err := Derive(palette, lead)
	if err != nil {
		return Output{}, err
	}
	dark := i.DarkMode == nil || *i.DarkMode
	out := Output{Files: map[string][]byte{}, Notes: th.Notes}

	var b bytes.Buffer
	b.WriteString("/* Generated from brand.yaml by make generate. Change brand.yaml, not this\n   file: CI fails when the two disagree.\n\n")
	if i.Pack.Name != "" {
		fmt.Fprintf(&b, "   Pack: %s (%s),\n   from %s %s. The pack sets the palette,\n   the heading font and the header band; brand.yaml's palette and lead are\n   not used.\n", pack.Name, pack.Organisation, i.Pack.Module, i.Pack.Version)
	}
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

	heading := `"Unbounded", "Atkinson Hyperlegible Next", system-ui, sans-serif`
	if i.Pack.Name == "" {
		b.WriteString(`@font-face {
  font-family: "Unbounded";
  src: url("/brand/fonts/unbounded.woff2?v=__ASSET_V__") format("woff2");
  font-weight: 200 900;
  font-display: swap;
}
`)
	} else if packFont != "" {
		data, err := fs.ReadFile(brands.Files(), path.Join("brands/fonts", packFont))
		if err != nil {
			return Output{}, err
		}
		lic, err := fs.ReadFile(brands.Files(), path.Join("brands/fonts", packLicence(pack.HeadingFont)))
		if err != nil {
			return Output{}, fmt.Errorf("the licence for %q is missing from vps-site-brands: %w", pack.HeadingFont, err)
		}
		out.Files[path.Join(packFontDir, packFont)] = data
		out.Files[path.Join(packFontDir, packLicence(pack.HeadingFont))] = lic
		fmt.Fprintf(&b, `@font-face {
  font-family: %q;
  src: url("/brand/%s/%s?v=__ASSET_V__") format("woff2");
  font-weight: 100 900;
  font-display: swap;
}
`, pack.HeadingFont, packFontDir, packFont)
		heading = fmt.Sprintf(`%q, "Atkinson Hyperlegible Next", system-ui, sans-serif`, pack.HeadingFont)
	} else {
		heading = `"Atkinson Hyperlegible Next", system-ui, sans-serif`
	}
	b.WriteString(`@font-face {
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
	fmt.Fprintf(&b, "  --brand-font-heading: %s;\n", heading)
	for _, t := range th.Light {
		fmt.Fprintf(&b, "  --brand-%s: %s;\n", t.Name, t.Value)
	}
	band, err := bandTokens(i.Pack.Name, packFS, th, false)
	if err != nil {
		return Output{}, err
	}
	for _, t := range band {
		fmt.Fprintf(&b, "  --brand-%s: %s;\n", t.Name, t.Value)
	}
	b.WriteString("}\n")
	if dark {
		b.WriteString("\n@media (prefers-color-scheme: dark) {\n  :root {\n")
		for _, t := range th.Dark {
			fmt.Fprintf(&b, "    --brand-%s: %s;\n", t.Name, t.Value)
		}
		band, err := bandTokens(i.Pack.Name, packFS, th, true)
		if err != nil {
			return Output{}, err
		}
		for _, t := range band {
			fmt.Fprintf(&b, "    --brand-%s: %s;\n", t.Name, t.Value)
		}
		b.WriteString("  }\n}\n")
	}
	out.CSS = b.Bytes()
	return out, nil
}

// bandTokens are the header band's colour, its text colour, its one motif
// and the line beneath it. A pack brings its own; an app without a pack uses
// its main colour and no motif.
func bandTokens(pack string, packFS fs.FS, th Theme, dark bool) ([]Token, error) {
	if pack == "" {
		toks := th.Light
		if dark {
			toks = th.Dark
		}
		get := func(n string) string {
			for _, t := range toks {
				if t.Name == n {
					return t.Value
				}
			}
			return ""
		}
		return []Token{
			{"band", get("primary")}, {"on-band", get("on-primary")},
			{"motif", "none"}, {"line", get("primary")},
		}, nil
	}
	light, err := packCSS(packFS, false)
	if err != nil {
		return nil, err
	}
	m := light
	if dark {
		d, err := packCSS(packFS, true)
		if err != nil {
			return nil, err
		}
		m = map[string]string{}
		for k, v := range light {
			m[k] = v
		}
		for k, v := range d {
			m[k] = v
		}
	}
	return []Token{
		{"band", m["brand-band"]}, {"on-band", m["brand-band-ink"]},
		{"motif", m["brand-motif"]}, {"line", m["brand-line"]},
	}, nil
}
