package brand

import (
	"bytes"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// brand.css must be what make generate writes from brand.yaml today.
func TestCSSIsCurrent(t *testing.T) {
	want, _, err := GenerateCSS(brandYAML)
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(files, "brand.css")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("brand/brand.css differs from brand.yaml's palette; run make generate and commit the result")
	}
	// The pack's font files must be the ones make generate copies today,
	// and nothing else may sit in fonts/pack/.
	out, err := Generate(brandYAML)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range out.Files {
		have, err := fs.ReadFile(files, name)
		if err != nil || !bytes.Equal(have, data) {
			t.Errorf("brand/%s is missing or out of date; run make generate and commit the result", name)
		}
	}
	_ = fs.WalkDir(files, "fonts/pack", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && out.Files[p] == nil {
			t.Errorf("brand/%s is not part of the current pack; run make generate", p)
		}
		return nil
	})
}

// Every palette, whatever its colours, must give readable text in both
// modes, with every colour leading in turn.
func TestEveryPaletteIsReadable(t *testing.T) {
	palettes := []string{
		"https://coolors.co/2a9d8f-e9c46a-f4a261-e76f51-264653",
		"https://coolors.co/1982c4-ffca3a-ff595e-8ac926-6a4c93",
		"https://coolors.co/ffadad-ffd6a5-fdffb6-caffbf-9bf6ff", // pastels only
		"https://coolors.co/000000-14213d-fca311-e5e5e5-ffffff",
		"https://coolors.co/03071e-370617-6a040f-9d0208-d00000", // dark reds only
		"https://coolors.co/ffffff-fefefe-fdfdfd-fcfcfc-fbfbfb", // all white
		"https://coolors.co/39ff14-ff00ff-00ffff-ffff00-ff6700", // neon
		"808080 7f7f7f 818181 7e7e7e 828282",                    // mid greys
	}
	for _, p := range palettes {
		colours, err := ParsePalette(p)
		if err != nil {
			t.Fatal(err)
		}
		for lead := 1; lead <= 5; lead++ {
			th, err := Derive(colours, lead)
			if err != nil {
				t.Fatal(err)
			}
			for mode, tokens := range map[string][]Token{"light": th.Light, "dark": th.Dark} {
				for _, pair := range TextPairs(tokens) {
					if c := Contrast(pair[0], pair[1]); c < MinText {
						t.Errorf("%s lead %d %s: %s on %s is %.2f:1", p, lead, mode, pair[0], pair[1], c)
					}
				}
			}
			v := map[string]string{}
			for _, tk := range th.Dark {
				v[tk.Name] = tk.Value
			}
			for _, n := range []string{"primary", "highlight", "accent-1", "accent-2", "accent-3"} {
				if c := Contrast(v[n], v["ground"]); c < minFill {
					t.Errorf("%s lead %d dark: %s does not stand out from the page (%.2f:1)", p, lead, n, c)
				}
			}
		}
	}
}

func TestPaletteNeedsFiveColours(t *testing.T) {
	if _, err := ParsePalette("https://coolors.co/2a9d8f-e9c46a"); err == nil {
		t.Fatal("two colours accepted")
	}
	got, _ := ParsePalette("#2A9D8F, e9c46a; f4a261 e76f51 264653 ffffff")
	if fmt.Sprint(got) != "[#2a9d8f #e9c46a #f4a261 #e76f51 #264653]" {
		t.Fatalf("parsed %v", got)
	}
	if _, err := Derive(got, 6); err == nil {
		t.Fatal("lead 6 accepted")
	}
}

// brand.yaml's palette may be written as the docs say: a Coolors link, hex
// values on one line, or a YAML list. Each gives the same five colours.
func TestPaletteForms(t *testing.T) {
	want := "#2a9d8f #e9c46a #f4a261 #e76f51 #264653"
	for name, doc := range map[string]string{
		"coolors": "palette: https://coolors.co/2a9d8f-e9c46a-f4a261-e76f51-264653\n",
		"line":    "palette: \"#2a9d8f #e9c46a #f4a261 #e76f51 #264653\"\n",
		"flow":    "palette: [\"#2a9d8f\", \"#e9c46a\", \"#f4a261\", \"#e76f51\", \"#264653\"]\n",
		"block":   "palette:\n  - \"#2a9d8f\"\n  - \"#e9c46a\"\n  - \"#f4a261\"\n  - \"#e76f51\"\n  - \"#264653\"\n",
	} {
		var i Info
		if err := yaml.Unmarshal([]byte(doc), &i); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got, err := ParsePalette(string(i.Palette))
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	// Unquoted, the # starts a comment, and the message says so.
	var i Info
	_ = yaml.Unmarshal([]byte("palette: #2a9d8f #e9c46a #f4a261 #e76f51 #264653\n"), &i)
	if _, err := ParsePalette(string(i.Palette)); err == nil || err.Error() != `brand.yaml's palette is empty. Put the colours in quotes, such as palette: "#2a9d8f …", because YAML treats an unquoted # as the start of a comment.` {
		t.Errorf("an unquoted palette: %v", err)
	}
}
