package brand

import (
	"io/fs"
	"os"
	"testing"
)

type goldenCase struct {
	yaml []byte
	pack fs.FS
}

// goldenCases are brand.yaml settings an existing app may have, each with
// the brand.css that the generator wrote before version 2 packs existed.
// testdata/v1/ holds that output, captured from the generator as it was
// at 1b7a529, and the version 1 path must still write it byte for byte.
func goldenCases(t *testing.T) map[string]goldenCase {
	t.Helper()
	def, err := os.ReadFile("brand.yaml")
	if err != nil {
		t.Fatal(err)
	}
	empty := os.DirFS("pack")
	return map[string]goldenCase{
		"template-default":      {def, empty},
		"palette-list-lead-3":   {[]byte("palette: [\"#264653\", \"#2a9d8f\", \"#e9c46a\", \"#f4a261\", \"#e76f51\"]\nlead: 3\n"), empty},
		"palette-pale-dark-off": {[]byte("palette: \"#fefae0 #faedcd #d4a373 #ccd5ae #e9edc9\"\ndark_mode: false\n"), empty},
		"palette-dark-on":       {[]byte("palette: https://coolors.co/0b132b-1c2541-3a506b-5bc0be-6fffe9\ndark_mode: true\n"), empty},
		"pack-example":          {packYAML("example"), kitPack(t, "example")},
		"pack-neutral":          {packYAML("neutral"), kitPack(t, "neutral")},
	}
}
