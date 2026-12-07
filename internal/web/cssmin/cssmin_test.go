package cssmin

import "testing"

func TestMinify(t *testing.T) {
	for in, want := range map[string]string{
		"/* note */\n.a :is(b, c) {\n  color: red;\n}\n":                    ".a :is(b,c){color: red;}",
		`.x::after { content: "a  /* b */  c"; }`:                           `.x::after{content: "a  /* b */  c";}`,
		"@media (max-width: 699px) {\n  :root { --h: calc(1px + 2px); }\n}": "@media (max-width: 699px){:root{--h: calc(1px + 2px);}}",
	} {
		if got := string(Minify([]byte(in))); got != want {
			t.Errorf("Minify(%q) = %q, want %q", in, got, want)
		}
	}
}
