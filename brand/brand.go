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

	brands "github.com/uppertoe/vps-site-brands"
	"gopkg.in/yaml.v3"
)

//go:embed brand.css logo.svg icon.svg icon-32.png icon-180.png fonts
var files embed.FS

//go:embed brand.yaml
var brandYAML []byte

// Info is brand.yaml.
type Info struct {
	Organisation string `yaml:"organisation"`
	ContactEmail string `yaml:"contact_email"`
	// Palette is five colours: a Coolors link or a list of hex values.
	Palette string `yaml:"palette"`
	// Lead (1 to 5) names the palette colour the app leads with.
	Lead int `yaml:"lead"`
	// DarkMode follows the reader's device when true or left out.
	DarkMode *bool `yaml:"dark_mode"`
	// Pack names an organisation's shared brand pack (rch, mch or neutral)
	// from github.com/uppertoe/vps-site-brands. When set, the pack decides the
	// palette, the heading font and the header band, so that the app matches
	// the organisation's sites. Empty: the app uses its own palette.
	Pack string `yaml:"pack"`
}

// Load parses brand.yaml. A pack that does not exist stops the app at
// start, rather than showing it in the wrong colours.
func Load() (Info, error) {
	var i Info
	if err := yaml.Unmarshal(brandYAML, &i); err != nil {
		return i, err
	}
	if i.Pack != "" {
		if _, err := brands.Load(i.Pack); err != nil {
			return i, fmt.Errorf("brand.yaml: %w", err)
		}
	}
	return i, nil
}

// HeadingFont is the path, under the brand files, of the font the headings
// use, for the layout's preload.
func (i Info) HeadingFont() string {
	if i.Pack == "" {
		return "fonts/unbounded.woff2"
	}
	p, _ := brands.Load(i.Pack)
	f, err := packFontFile(p.HeadingFont)
	if err != nil || f == "" {
		return ""
	}
	return packFontDir + "/" + f
}

// Files are served under /brand/ with content-hashed URLs.
func Files() fs.FS { return files }
