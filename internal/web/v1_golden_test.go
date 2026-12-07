package web

import (
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"
)

// assetV is the cache key on every asset and brand URL. The kit hashes all
// the static files together, so adding any file (native.css, the icon
// sprite) changes it on every link, as every release does. The browser uses
// it only to decide whether its cached copy is current, so the comparison
// leaves it out; everything else must match byte for byte.
var assetV = regexp.MustCompile(`\?v=[0-9a-f]{12}`)

func normalise(s string) string { return assetV.ReplaceAllString(s, "?v=…") }

var updateV1 = flag.Bool("update-v1-goldens", false, "rewrite testdata/v1 (only from the commit before version 2 packs)")

// v1Pages are pages an existing app shows, rendered with the settings an
// app on a version 1 pack, or on no pack, has.
var v1Pages = []struct{ name, path, email, roles string }{
	{"home", "/", "", ""},
	{"privacy", "/privacy", "", ""},
	{"notes", "/notes", "ann@example.org", "user"},
	{"admin", "/admin", "ann@example.org", "user,admin"},
	{"refused", "/admin", "ann@example.org", "user"},
	{"signin", "/notes", "", ""},
}

var v1Sites = map[string]Site{
	"palette": {Title: "Starter app", Organisation: "Org", ContactEmail: "help@example.org", AuthURL: "https://auth.example.org", DataClass: "none"},
	"pack":    {Title: "Starter app", Organisation: "Org", ContactEmail: "help@example.org", AuthURL: "https://auth.example.org", DataClass: "none", Pack: "example", HeadingFont: "fonts/pack/Figtree-Variable.woff2"},
}

// The version 1 promise: an app on a version 1 pack, or on its own
// palette, renders exactly the HTML it rendered before version 2 packs
// existed. testdata/v1/ was written by the templates at 1b7a529.
func TestV1PagesUnchanged(t *testing.T) {
	for sname, site := range v1Sites {
		h := newServer(t, site)
		for _, p := range v1Pages {
			got := get(h, p.path, p.email, p.roles).Body.String()
			file := "testdata/v1/" + sname + "-" + p.name + ".html"
			if *updateV1 {
				if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if normalise(got) != normalise(string(want)) {
				t.Errorf("%s %s renders differently from before version 2 packs. A version 1 app must render exactly as it did; put any change behind .Site.Native.\n%s", sname, p.name, firstDiff(normalise(string(want)), normalise(got)))
			}
		}
	}
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return "line " + itoa(i+1) + ":\n  was: " + x + "\n  now: " + y
		}
	}
	return ""
}

func itoa(i int) string {
	s := ""
	for i > 0 || s == "" {
		s = string(rune('0'+i%10)) + s
		i /= 10
	}
	return s
}
