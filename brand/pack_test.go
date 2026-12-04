package brand

import (
	"regexp"
	"strings"
	"testing"

	brands "github.com/uppertoe/vps-site-brands"
)

// Every organisation's pack must generate a readable theme, with its
// heading font and the font's licence copied, and a header band whose text
// reaches 4.5:1 in both modes.
func TestEveryPackGenerates(t *testing.T) {
	for _, name := range brands.Names() {
		out, err := Generate([]byte("pack: " + name + "\n"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		pal, info, err := packPalette(name)
		if err != nil {
			t.Fatal(err)
		}
		th, err := Derive(pal, 1)
		if err != nil {
			t.Fatal(err)
		}
		for mode, tokens := range map[string][]Token{"light": th.Light, "dark": th.Dark} {
			for _, pair := range TextPairs(tokens) {
				if c := Contrast(pair[0], pair[1]); c < MinText {
					t.Errorf("%s %s: %s on %s is %.2f:1", name, mode, pair[0], pair[1], c)
				}
			}
		}
		css := string(out.CSS)
		light, dark, _ := strings.Cut(css, "@media (prefers-color-scheme: dark)")
		for mode, block := range map[string]string{"light": light, "dark": dark} {
			band := cssToken(block, "band")
			on := cssToken(block, "on-band")
			if band == "" || on == "" {
				t.Errorf("%s %s: the band tokens are missing", name, mode)
				continue
			}
			if c := Contrast(on, band); c < MinText {
				t.Errorf("%s %s: band text %s on %s is %.2f:1", name, mode, on, band, c)
			}
		}
		if info.HeadingFont != "" {
			if !strings.Contains(css, `font-family: "`+info.HeadingFont+`"`) {
				t.Errorf("%s: brand.css has no @font-face for %s", name, info.HeadingFont)
			}
			var font, lic bool
			for p := range out.Files {
				font = font || strings.HasSuffix(p, ".woff2")
				lic = lic || strings.HasSuffix(p, ".txt")
			}
			if !font || !lic {
				t.Errorf("%s: the heading font or its licence is not copied (%v)", name, out.Files)
			}
		}
	}
}

func TestUnknownPackRefused(t *testing.T) {
	if _, err := Generate([]byte("pack: nowhere\n")); err == nil {
		t.Fatal("an unknown pack generated a stylesheet")
	}
}

var hexTokenRe = regexp.MustCompile(`--brand-([a-z0-9-]+): (#[0-9a-f]{6});`)

func cssToken(block, name string) string {
	for _, m := range hexTokenRe.FindAllStringSubmatch(block, -1) {
		if m[1] == name {
			return m[2]
		}
	}
	return ""
}
