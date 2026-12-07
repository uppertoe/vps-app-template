// Package brand holds the app's branding: names, the palette, fonts, the
// logo and the icons. The template ships a default palette with every slot
// filled, so an unbranded app builds and deploys. brand.css is generated
// from the palette in brand.yaml by make generate; the other files are
// replaced by hand.
package brand

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed brand.css logo.svg icon.svg icon-32.png icon-180.png fonts
var files embed.FS

//go:embed brand.yaml
var brandYAML []byte

// packFiles is the copy of the organisation's pack that make pack writes
// into brand/pack/. Builds read only this copy, so they need no access to
// the pack's own repository.
//
//go:embed pack
var packFiles embed.FS

// KitModule is the kit's module of brand packs and fonts.
const KitModule = "github.com/uppertoe/vps-site-brands"

// PackRef names an organisation's shared brand pack: the pack, the Go
// module that holds it, and the release of that module to copy.
type PackRef struct {
	Name    string `yaml:"name"`
	Module  string `yaml:"module"`
	Version string `yaml:"version"`
}

// Info is brand.yaml.
type Info struct {
	Organisation string `yaml:"organisation"`
	ContactEmail string `yaml:"contact_email"`
	// Palette is five colours: a Coolors link, hex values on one line, or a
	// YAML list of hex values.
	Palette Palette `yaml:"palette"`
	// Lead (1 to 5) names the palette colour the app leads with.
	Lead int `yaml:"lead"`
	// DarkMode is accepted so that an older brand.yaml still reads, and is
	// not used: apps are light only until a reworked dark mode is approved.
	DarkMode *bool `yaml:"dark_mode"`
	// Pack names an organisation's shared brand pack. When its name is set,
	// the pack decides the palette, the heading font and the header band,
	// so that the app matches the organisation's sites. An empty name: the
	// app uses its own palette.
	Pack PackRef `yaml:"pack"`
}

// Palette is brand.yaml's palette as written: a Coolors link or hex values
// on one line, or a YAML list of hex values, which it joins with spaces.
type Palette string

// UnmarshalYAML accepts the palette as one line or as a list.
func (p *Palette) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*p = Palette(n.Value)
		return nil
	case yaml.SequenceNode:
		parts := make([]string, 0, len(n.Content))
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				return fmt.Errorf("brand.yaml: line %d: each colour in the palette must be one hex value, such as \"#2a9d8f\"", c.Line)
			}
			parts = append(parts, c.Value)
		}
		*p = Palette(strings.Join(parts, " "))
		return nil
	}
	return fmt.Errorf("brand.yaml: line %d: the palette must be a Coolors link, hex values on one line, or a list of hex values", n.Line)
}

var (
	packNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	moduleRe   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+(/[A-Za-z0-9._~-]+)+$`)
	versionRe  = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
)

// Check reports what is wrong with the reference itself, before any copy
// of the pack is looked at.
func (r PackRef) Check() error {
	if r.Name == "" {
		return nil
	}
	if !packNameRe.MatchString(r.Name) || r.Name == "fonts" || r.Name == "status" {
		return fmt.Errorf("brand.yaml: pack.name %q is not a pack name: lower-case letters, digits and hyphens, starting with a letter", r.Name)
	}
	if !moduleRe.MatchString(r.Module) {
		return fmt.Errorf("brand.yaml: pack.module %q must be the Go module that holds the pack, such as %s or github.com/your-org/site-brand", r.Module, KitModule)
	}
	if !versionRe.MatchString(r.Version) {
		return fmt.Errorf("brand.yaml: pack.version %q must be a release tag of %s, such as v0.2.0", r.Version, r.Module)
	}
	return nil
}

// Load parses brand.yaml. A pack reference that does not match the copy in
// brand/pack/ stops the app at start, rather than showing it in the wrong
// colours.
func Load() (Info, error) {
	var i Info
	if err := yaml.Unmarshal(brandYAML, &i); err != nil {
		return i, err
	}
	if err := i.Pack.Check(); err != nil {
		return i, err
	}
	if i.Pack.Name != "" {
		if err := checkCopy(PackFS(), i.Pack); err != nil {
			return i, err
		}
	}
	return i, nil
}

// PackFS is the copy of the pack in brand/pack/.
func PackFS() fs.FS {
	sub, _ := fs.Sub(packFiles, "pack")
	return sub
}

// HeadingFont is the path, under the brand files, of the font the headings
// use, for the layout's preload.
func (i Info) HeadingFont() string {
	if i.Pack.Name == "" {
		return "fonts/unbounded.woff2"
	}
	p, err := readPackInfo(PackFS())
	if err != nil {
		return ""
	}
	f, err := packHeadingFont(PackFS(), p.HeadingFont)
	if err != nil || f.File == "" {
		return ""
	}
	return packFontDir + "/" + f.File
}

// Files are served under /brand/ with content-hashed URLs.
func Files() fs.FS { return files }
