package brand

import (
	"regexp"
	"strings"
	"testing"

	brands "github.com/uppertoe/vps-site-brands"
	"github.com/uppertoe/vps-site-brands/tokens"
)

// Every version 2 pack in the kit generates light and dark tokens, every
// pair of which meets its floor, with its faces and their licences copied.
func TestV2PacksGenerate(t *testing.T) {
	n := 0
	for _, name := range brands.Names() {
		packFS := kitPack(t, name)
		v, ok, err := packV2(packFS)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		n++
		out, err := GenerateFrom(packYAML(name), packFS)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		css := string(out.CSS)
		if !strings.Contains(css, "color-scheme: light dark;") || !strings.Contains(css, "@media (prefers-color-scheme: dark)") {
			t.Errorf("%s: brand.css does not follow the device into dark mode", name)
		}
		light, dark := splitModes(css)
		th := tokens.Theme{Light: setOf(light), Dark: setOf(dark)}
		for _, r := range tokens.Pairs(th) {
			if !r.OK() {
				t.Errorf("%s: %s", name, r)
			}
		}
		for _, fam := range []string{v.Type.Heading, v.Type.Body, v.Type.Figures} {
			if fam != "" && !strings.Contains(css, `font-family: "`+fam+`"`) {
				t.Errorf("%s: no @font-face for %s", name, fam)
			}
		}
		var fonts, lics int
		for p := range out.Files {
			if strings.HasSuffix(p, ".woff2") {
				fonts++
			} else if strings.HasSuffix(p, ".txt") {
				lics++
			}
		}
		if fonts == 0 || fonts != lics {
			t.Errorf("%s: %d fonts and %d licences copied", name, fonts, lics)
		}
		for _, tok := range []string{"--brand-radius-m", "--brand-control-h", "--brand-dur-med", "--brand-text-body"} {
			if !strings.Contains(css, tok+":") {
				t.Errorf("%s: %s is missing", name, tok)
			}
		}
		// dark_mode: false in brand.yaml keeps a version 2 app light.
		off, err := GenerateFrom(append(packYAML(name), []byte("dark_mode: false\n")...), packFS)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(off.CSS), "prefers-color-scheme") || !strings.Contains(string(off.CSS), "color-scheme: light;") {
			t.Errorf("%s: dark_mode: false did not keep the app light", name)
		}
	}
	if n != 4 {
		t.Errorf("%d version 2 packs in the kit, want 4", n)
	}
}

var tokRe = regexp.MustCompile(`--brand-([a-z0-9-]+):\s*(#[0-9a-f]{6});`)

func splitModes(css string) (light, dark string) {
	light, dark, _ = strings.Cut(css, "@media (prefers-color-scheme: dark)")
	return light, dark
}

func setOf(src string) tokens.Set {
	s := tokens.Set{Values: map[string]string{}}
	for _, m := range tokRe.FindAllStringSubmatch(src, -1) {
		s.Names = append(s.Names, m[1])
		s.Values[m[1]] = m[2]
	}
	return s
}
