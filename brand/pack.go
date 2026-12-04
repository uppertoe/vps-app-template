package brand

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"

	brands "github.com/uppertoe/vps-site-brands"
)

// A pack is an organisation's shared brand from github.com/uppertoe/vps-site-brands:
// its colours, heading font and header motif, the same as its static sites
// use. brand.yaml names one with pack; an app without a pack uses its own
// palette.

// packFontDir is where make generate copies the pack's heading font, so that
// the app serves it from its own files under the CSP.
const packFontDir = "fonts/pack"

var cssVarRe = regexp.MustCompile(`--(brand-[a-z0-9-]+):\s*([^;]+);`)

// packCSS reads one block of the pack's brand.css: light, or dark when dark
// is true (the block a pack keeps for apps that follow the device).
func packCSS(name string, dark bool) (map[string]string, error) {
	b, err := fs.ReadFile(brands.Files(), path.Join("brands", name, "brand.css"))
	if err != nil {
		return nil, err
	}
	light, darkBlock, _ := strings.Cut(string(b), "@media (prefers-color-scheme: dark)")
	src := light
	if dark {
		src = darkBlock
	}
	m := map[string]string{}
	for _, v := range cssVarRe.FindAllStringSubmatch(src, -1) {
		m[v[1]] = strings.TrimSpace(strings.Join(strings.Fields(v[2]), " "))
	}
	return m, nil
}

// packPalette makes the five-colour palette the app's theme is derived
// from: the pack's main colour, its highlight, its other section colours,
// and its darkest band colour, which becomes the ink.
func packPalette(name string) ([]string, brands.Info, error) {
	info, err := brands.Load(name)
	if err != nil {
		return nil, info, err
	}
	m, err := packCSS(name, false)
	if err != nil {
		return nil, info, err
	}
	hex := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	pick := func(k string) (string, error) {
		v := strings.ToLower(m[k])
		if !hex.MatchString(v) {
			return "", fmt.Errorf("pack %s: --%s is not a #rrggbb colour", name, k)
		}
		return v, nil
	}
	main, err := pick("brand-accent")
	if err != nil {
		return nil, info, err
	}
	hi, err := pick("brand-highlight")
	if err != nil {
		return nil, info, err
	}
	ink, err := pick("brand-footer")
	if err != nil {
		return nil, info, err
	}
	pal := []string{main, hi}
	for _, c := range info.SectionColours {
		c = strings.ToLower(c)
		if c != main && c != hi && len(pal) < 4 {
			pal = append(pal, c)
		}
	}
	if len(pal) < 4 {
		return nil, info, fmt.Errorf("pack %s: needs two section colours besides its main colour and highlight", name)
	}
	return append(pal, ink), info, nil
}

// packFontFile is the woff2 file fonts.css names for a family, or "" when
// the pack has no heading font of its own.
func packFontFile(family string) (string, error) {
	if family == "" {
		return "", nil
	}
	b, err := fs.ReadFile(brands.Files(), "brands/fonts/fonts.css")
	if err != nil {
		return "", err
	}
	for _, block := range strings.Split(string(b), "@font-face") {
		if strings.Contains(block, `font-family: "`+family+`"`) && strings.Contains(block, "font-style: normal") {
			if m := regexp.MustCompile(`url\("([^"]+\.woff2)"\)`).FindStringSubmatch(block); m != nil {
				return m[1], nil
			}
		}
	}
	return "", fmt.Errorf("the brand packs have no font file for %q", family)
}

// packLicence is the licence file that sits beside a pack font.
func packLicence(family string) string {
	return "OFL-" + strings.ReplaceAll(strings.ToLower(family), " ", "-") + ".txt"
}
