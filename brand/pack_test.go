package brand

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	brands "github.com/uppertoe/vps-site-brands"
)

// kitPack is one of the kit's packs as a folder of its own, as make pack
// would copy it.
func kitPack(t *testing.T, name string) fs.FS {
	t.Helper()
	sub, err := fs.Sub(brands.Files(), "brands/"+name)
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

func packYAML(name string) []byte {
	return []byte("pack:\n  name: " + name + "\n  module: " + KitModule + "\n  version: v0.2.0\n")
}

// Every pack in the kit must generate a readable theme, with its heading
// font and the font's licence copied, and a header band whose text reaches
// 4.5:1 in both modes. An organisation's own pack passes the same contract.
func TestEveryPackGenerates(t *testing.T) {
	for _, name := range brands.Names() {
		packFS := kitPack(t, name)
		out, err := GenerateFrom(packYAML(name), packFS)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		pal, info, err := packPalette(packFS)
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

// The copy in brand/pack/ must be the pack that brand.yaml names, as make
// pack copied it, and nothing else.
func TestPackCopyMatchesBrandYAML(t *testing.T) {
	i, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if i.Pack.Name != "" {
		return // Load has checked the copy against the reference.
	}
	entries, _ := fs.ReadDir(PackFS(), ".")
	for _, e := range entries {
		if e.Name() != "README.md" {
			t.Errorf("brand.yaml names no pack, but brand/pack/%s exists. Run make pack, which empties brand/pack/, and commit the result.", e.Name())
		}
	}
}

// A copy that differs from its SOURCE, or from the reference, is refused
// with the command to run.
func TestCopyRefused(t *testing.T) {
	ref := PackRef{Name: "example", Module: KitModule, Version: "v0.2.0"}
	good := func() fstest.MapFS {
		m := fstest.MapFS{}
		src := Source{Module: ref.Module, Version: ref.Version, Pack: ref.Name, Sum: "h1:x", Files: map[string]string{}}
		for _, f := range brands.Required {
			b, err := fs.ReadFile(brands.Files(), "brands/example/"+f)
			if err != nil {
				t.Fatal(err)
			}
			m[f] = &fstest.MapFile{Data: b}
			src.Files[f] = SHA256(b)
		}
		m[SourceFile] = &fstest.MapFile{Data: src.Bytes()}
		return m
	}
	if err := checkCopy(good(), ref); err != nil {
		t.Fatalf("a fresh copy was refused: %v", err)
	}
	cases := map[string]struct {
		change func(fstest.MapFS) PackRef
		want   string
	}{
		"no copy": {func(m fstest.MapFS) PackRef { delete(m, SourceFile); return ref }, "holds no copy"},
		"other version": {func(m fstest.MapFS) PackRef {
			r := ref
			r.Version = "v0.3.0"
			return r
		}, "but brand/pack/ holds example from"},
		"edited by hand": {func(m fstest.MapFS) PackRef {
			m["brand.css"] = &fstest.MapFile{Data: append(m["brand.css"].Data, ' ')}
			return ref
		}, "differs from the copy that make pack made"},
		"extra file": {func(m fstest.MapFS) PackRef {
			m["extra.svg"] = &fstest.MapFile{Data: []byte("<svg/>")}
			return ref
		}, "is not part of the pack"},
	}
	for name, c := range cases {
		m := good()
		r := c.change(m)
		err := checkCopy(m, r)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "make pack") {
			t.Errorf("%s: want an error containing %q and naming make pack, got %v", name, c.want, err)
		}
	}
}

func TestReferenceChecked(t *testing.T) {
	for _, r := range []PackRef{
		{Name: "Acme", Module: KitModule, Version: "v0.2.0"},
		{Name: "acme", Module: "site-brand", Version: "v0.2.0"},
		{Name: "acme", Module: KitModule, Version: "latest"},
		{Name: "acme", Module: KitModule},
	} {
		if r.Check() == nil {
			t.Errorf("%+v was accepted", r)
		}
	}
	if _, err := GenerateFrom([]byte("pack:\n  name: nowhere\n  module: "+KitModule+"\n  version: v0.2.0\n"), kitPack(t, "neutral")); err == nil {
		t.Fatal("a pack name that differs from the copy generated a stylesheet")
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
