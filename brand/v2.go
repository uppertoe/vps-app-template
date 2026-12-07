package brand

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"

	brands "github.com/uppertoe/vps-site-brands"
	"github.com/uppertoe/vps-site-brands/contract"
	"github.com/uppertoe/vps-site-brands/tokens"
)

// Version 2 packs. A pack whose brand.yaml says contract: 2 declares seed
// colours and choices of type, corners, density, motion, material and
// texture, and this file turns it into brand.css with the OKLCH colour
// method, in light and in dark. Everything else in this package is the
// version 1 path, which is unchanged: an app on its own palette, or on a
// version 1 pack, gets exactly the brand.css it always did
// (v1_golden_test.go holds it to that).

// packV2 reads the pack copy's brand.yaml as version 2, or reports that it
// is not one.
func packV2(packFS fs.FS) (brands.V2, bool, error) {
	b, err := fs.ReadFile(packFS, "brand.yaml")
	if err != nil {
		return brands.V2{}, false, nil
	}
	if c, err := brands.ContractOf(b); err != nil || c != 2 {
		return brands.V2{}, false, nil
	}
	v, err := brands.ParseV2(b)
	return v, true, err
}

// v2Face is one font a version 2 pack uses, as make generate copies it.
type v2Face struct {
	Family, File, Weight string
	Data, Licence        []byte
	LicenceName          string
}

var kitFaceRe = regexp.MustCompile(`(?s)font-family:\s*"([^"]+)";\s*src:\s*url\("([^"]+\.woff2)"\)[^;]*;\s*font-weight:\s*([0-9 ]+);\s*font-style:\s*normal;`)

// v2Font finds a family in the pack's own fonts folder or in the kit's.
func v2Font(packFS fs.FS, family string) (v2Face, error) {
	if css, err := fs.ReadFile(packFS, "brand.css"); err == nil {
		for _, f := range contract.FontFaces(string(css)) {
			if f.Family != family || f.Style != "normal" || f.File == "" {
				continue
			}
			data, err := fs.ReadFile(packFS, f.File)
			if err != nil {
				return v2Face{}, fmt.Errorf("brand/pack/%s is missing: run make pack", f.File)
			}
			lp := contract.FontLicence(packFS, family)
			lic, err := fs.ReadFile(packFS, lp)
			if lp == "" || err != nil {
				return v2Face{}, fmt.Errorf("the pack has no licence for %q beside its font: run make pack", family)
			}
			return v2Face{family, path.Base(f.File), f.Weight, data, lic, path.Base(lp)}, nil
		}
	}
	kit, err := fs.ReadFile(brands.Files(), "brands/fonts/fonts.css")
	if err != nil {
		return v2Face{}, err
	}
	for _, m := range kitFaceRe.FindAllStringSubmatch(string(kit), -1) {
		if m[1] != family {
			continue
		}
		data, err := fs.ReadFile(brands.Files(), "brands/fonts/"+m[2])
		if err != nil {
			return v2Face{}, err
		}
		ln := packLicence(family)
		lic, err := fs.ReadFile(brands.Files(), "brands/fonts/"+ln)
		if err != nil {
			return v2Face{}, fmt.Errorf("the licence for %q is missing from vps-site-brands: %w", family, err)
		}
		return v2Face{family, m[2], strings.TrimSpace(m[3]), data, lic, ln}, nil
	}
	return v2Face{}, fmt.Errorf("neither the pack nor vps-site-brands serves the font %q", family)
}

// v2Faces are the pack's heading, body and figure faces, each once.
func v2Faces(packFS fs.FS, v brands.V2) ([]v2Face, error) {
	var out []v2Face
	seen := map[string]bool{}
	for _, fam := range []string{v.Type.Body, v.Type.Heading, v.Type.Figures} {
		if fam == "" || seen[fam] {
			continue
		}
		seen[fam] = true
		f, err := v2Font(packFS, fam)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

const sansStack = `system-ui, -apple-system, "Segoe UI", sans-serif`

// generateV2 writes brand.css for a version 2 pack.
func generateV2(i Info, packFS fs.FS, v brands.V2) (Output, error) {
	if problems := contract.Pack(packFS, v.Name); len(problems) > 0 {
		var lines []string
		for _, p := range problems {
			lines = append(lines, "  - "+p.String())
		}
		return Output{}, fmt.Errorf("the pack %s does not meet the brand pack contract:\n%s", v.Name, strings.Join(lines, "\n"))
	}
	th := tokens.Derive(contract.Seeds(v))
	dark := v.FollowsDark() && (i.DarkMode == nil || *i.DarkMode)
	faces, err := v2Faces(packFS, v)
	if err != nil {
		return Output{}, err
	}
	out := Output{Files: map[string][]byte{}}

	var b bytes.Buffer
	b.WriteString("/* Generated from brand.yaml by make generate. Change brand.yaml, not this\n   file: CI fails when the two disagree.\n\n")
	fmt.Fprintf(&b, "   Pack: %s (%s),\n   from %s %s.\n   A version 2 pack: every colour is derived from the pack's seeds in\n   OKLCH, in light and in dark, and every pair meets its floor (text\n   4.5:1, muted text 5:1 in light and 6:1 in dark, edges 3:1).\n", v.Name, v.Organisation, i.Pack.Module, i.Pack.Version)
	if dark {
		b.WriteString("   The app follows the device into dark mode.\n")
	} else if !v.FollowsDark() {
		b.WriteString("   The pack keeps apps light (dark: false).\n")
	} else {
		b.WriteString("   brand.yaml keeps the app light (dark_mode: false).\n")
	}
	low := map[string]tokens.Result{}
	for _, r := range tokens.Pairs(th) {
		if l, ok := low[r.Mode+r.Kind]; !ok || r.Ratio < l.Ratio {
			low[r.Mode+r.Kind] = r
		}
	}
	b.WriteString("   The lowest pair of each kind:\n")
	for _, m := range []string{"light", "dark"} {
		if m == "dark" && !dark {
			continue
		}
		for _, k := range []string{"text", "muted", "non-text"} {
			r := low[m+k]
			fmt.Fprintf(&b, "   - %s, %s: %s on %s, %.2f:1\n", m, k, r.Fg, r.Bg, r.Ratio)
		}
	}
	b.WriteString("*/\n\n")

	for _, f := range faces {
		out.Files[path.Join(packFontDir, f.File)] = f.Data
		out.Files[path.Join(packFontDir, f.LicenceName)] = f.Licence
		fmt.Fprintf(&b, "@font-face {\n  font-family: %q;\n  src: url(\"/brand/%s/%s?v=__ASSET_V__\") format(\"woff2\");\n  font-weight: %s;\n  font-display: swap;\n}\n", f.Family, packFontDir, f.File, f.Weight)
	}
	scheme := "light"
	if dark {
		scheme = "light dark"
	}
	fmt.Fprintf(&b, "\n:root {\n  color-scheme: %s;\n", scheme)
	fmt.Fprintf(&b, "  --brand-font-body: %s;\n", contract.FontStack(v.Type.Body, sansStack))
	fmt.Fprintf(&b, "  --brand-font-heading: %s;\n", contract.FontStack(v.Type.Heading, "var(--brand-font-body)"))
	if v.Type.Figures != "" {
		fmt.Fprintf(&b, "  --brand-font-figures: %s;\n", contract.FontStack(v.Type.Figures, "ui-monospace, monospace"))
	}
	for _, n := range th.Light.Names {
		fmt.Fprintf(&b, "  --brand-%s: %s;\n", n, th.Light.Get(n))
	}
	fmt.Fprintf(&b, "  --brand-motif: %s;\n  --brand-line: %s;\n", contract.MotifValue(v.Motif), contract.LineValue(v.LineColours))
	for _, t := range contract.LayoutTokens(v) {
		fmt.Fprintf(&b, "  --%s: %s;\n", t.Name, t.Value)
	}
	b.WriteString("}\n")
	if dark {
		b.WriteString("\n@media (prefers-color-scheme: dark) {\n  :root {\n")
		for _, n := range th.Dark.Names {
			fmt.Fprintf(&b, "    --brand-%s: %s;\n", n, th.Dark.Get(n))
		}
		b.WriteString("    --brand-motif: none;\n  }\n}\n")
	}
	out.CSS = b.Bytes()
	return out, nil
}

// PackV2 is the version 2 pack in brand/pack/, if the app names one.
func (i Info) PackV2() (brands.V2, bool) {
	if i.Pack.Name == "" {
		return brands.V2{}, false
	}
	v, ok, err := packV2(PackFS())
	if err != nil || !ok {
		return brands.V2{}, false
	}
	return v, true
}

// BodyFont is the body font's path under the brand files, for the
// layout's preload, when a version 2 pack chooses the body face; "" keeps
// the layout's version 1 preload of Atkinson Hyperlegible Next.
func (i Info) BodyFont() string {
	v, ok := i.PackV2()
	if !ok {
		return ""
	}
	f, err := v2Font(PackFS(), v.Type.Body)
	if err != nil {
		return ""
	}
	return packFontDir + "/" + f.File
}
