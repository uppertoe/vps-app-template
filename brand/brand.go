// Package brand holds the app's branding: names, the palette, fonts, the
// logo and the icons. The template ships a default palette with every slot
// filled, so an unbranded app builds and deploys. brand.css is generated
// from the palette in brand.yaml by make generate; the other files are
// replaced by hand.
package brand

import (
	"embed"
	"io/fs"

	"gopkg.in/yaml.v3"
)

//go:embed brand.css logo.svg icon.svg icon-32.png icon-180.png fonts/*.woff2 fonts/*.txt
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
}

// Load parses brand.yaml.
func Load() (Info, error) {
	var i Info
	err := yaml.Unmarshal(brandYAML, &i)
	return i, err
}

// Files are served under /brand/ with content-hashed URLs.
func Files() fs.FS { return files }
