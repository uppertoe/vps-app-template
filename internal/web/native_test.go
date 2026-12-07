package web

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// nativeSite is an app's settings before the pack's choices are added.
var nativeSite = Site{Title: "Starter app", Organisation: "Org", ContactEmail: "help@example.org", AuthURL: "https://auth.example.org", DataClass: "none", Pack: "example", HeadingFont: "fonts/pack/Figtree-Variable.woff2"}

// With a version 2 pack, the layout opts in to the native structure: the
// stylesheet and script, the pack's choices on <body>, the small title, the
// tab bar and the account sheet. Signed out, there is no tab bar.
func TestNativeShell(t *testing.T) {
	site := nativeSite
	site.Pack, site.Native, site.BodyFont = "sailcloth", true, "fonts/pack/AtkinsonHyperlegibleNext-Variable.woff2"
	site.Material, site.Navigation, site.Texture, site.States, site.Units, site.Masthead = "layers", "top", "none", "symbols", "plain", "plain"
	h := newServer(t, site)
	body := get(h, "/notes", "ann@example.org", "user").Body.String()
	for _, want := range []string{
		`/static/native.min.css?v=`, `/static/js/native.js?v=`,
		`class="layout layout--pack native" data-material="layers" data-nav="top" data-texture="none" data-states="symbols" data-masthead="plain"`,
		`<p class="bar-title" aria-hidden="true">Shared notes</p>`,
		`<nav class="tabbar" aria-label="Sections">`, `href="/notes" aria-current="page"`,
		`popovertarget="account"`, `<div class="sheet" id="account" popover`,
		`href="/brand/fonts/pack/AtkinsonHyperlegibleNext-Variable.woff2`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the native shell lacks %q", want)
		}
	}
	if strings.Contains(body, "/static/app.css") {
		t.Error("the native shell loads app.css as well as the bundle")
	}
	if strings.Contains(body, "fonts/atkinson-hyperlegible-next.woff2") {
		t.Error("the native shell still preloads the version 1 body font")
	}
	if strings.Contains(get(h, "/", "", "").Body.String(), `class="tabbar"`) {
		t.Error("a signed-out page shows the tab bar")
	}
}

// A version 2 pack with masthead: band keeps its header band in the bar,
// and native.css draws the band, the motif and the line only then.
func TestNativeMastheadBand(t *testing.T) {
	site := nativeSite
	site.Pack, site.Native = "acme", true
	site.Material, site.Navigation, site.Texture, site.States, site.Units, site.Masthead = "paper", "top", "edge", "symbols", "plain", "band"
	body := get(newServer(t, site), "/notes", "ann@example.org", "user").Body.String()
	if !strings.Contains(body, `data-masthead="band"`) {
		t.Error("the layout does not mark the band masthead")
	}
	css, err := embedded.ReadFile("static/native.min.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`[data-masthead="band"] .masthead{`, `background: var(--brand-band)`} {
		if !strings.Contains(string(css), want) {
			t.Errorf("native.min.css lacks %q", want)
		}
	}
}

func TestPercent(t *testing.T) {
	if got := percent(61, "si"); got != "61 %" {
		t.Errorf("si: %q", got)
	}
	if got := percent(61.5, "plain"); got != "61.5%" {
		t.Errorf("plain: %q", got)
	}
}

// A page on a version 2 pack stays within the weight budget for its own
// stylesheet, symbols and script: 60 KB, and 15 KB compressed (principle
// 21), counting the largest version 2 brand.css at 5 KB. The vendored htmx
// and Alpine are counted separately (docs/DESIGN.md).
func TestNativeWeight(t *testing.T) {
	var raw, gz int
	for _, f := range []string{"native.min.css", "js/native.js", "js/ux.js", "js/app.js", "icons.svg"} {
		b, err := embedded.ReadFile("static/" + f)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		w.Write(b)
		w.Close()
		raw += len(b)
		gz += buf.Len()
	}
	raw += 5 << 10
	gz += 1600
	if raw > 60<<10 || gz > 15<<10 {
		t.Errorf("a version 2 page carries %.1f KB (%.1f KB compressed) of its own CSS, symbols and script, over the 60 KB (15 KB) budget", float64(raw)/1024, float64(gz)/1024)
	}
	t.Logf("%.1f KB, %.1f KB compressed", float64(raw)/1024, float64(gz)/1024)
}
