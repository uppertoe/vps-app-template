package brand

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

// The palette in brand.yaml becomes the colour tokens in brand.css. Each
// colour has a role: the lead colour is the app's main colour, the next is
// the highlight, and the other three are accents. A colour that carries
// text is darkened (or, in dark mode, lightened) a step at a time until its
// text reaches 4.5:1, and the generator says which colours it changed.

// MinText is the contrast every text colour must reach against its
// background (WCAG 2.2 AA for body text).
const MinText = 4.5

// minFill is the contrast a coloured shape must reach against the page in
// dark mode, so that it reads as a shape (WCAG 2.2 non-text contrast).
const minFill = 3.0

type rgb [3]float64

var (
	white    = rgb{255, 255, 255}
	black    = rgb{0, 0, 0}
	safeInk  = rgb{0x16, 0x16, 0x1d}
	hexGroup = regexp.MustCompile(`[0-9a-fA-F]{6}`)
)

func parseHex(s string) rgb {
	var c rgb
	for i := range 3 {
		var v int
		fmt.Sscanf(s[i*2:i*2+2], "%02x", &v)
		c[i] = float64(v)
	}
	return c
}

func (c rgb) hex() string {
	return fmt.Sprintf("#%02x%02x%02x", int(math.Round(c[0])), int(math.Round(c[1])), int(math.Round(c[2])))
}

// mix moves c towards t by the fraction f.
func (c rgb) mix(t rgb, f float64) rgb {
	var o rgb
	for i := range 3 {
		o[i] = math.Round(c[i]*(1-f) + t[i]*f)
	}
	return o
}

func (c rgb) lum() float64 {
	var l [3]float64
	for i, v := range c {
		v /= 255
		if v <= 0.03928 {
			l[i] = v / 12.92
		} else {
			l[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*l[0] + 0.7152*l[1] + 0.0722*l[2]
}

// Contrast is the WCAG contrast ratio of two colours.
func Contrast(a, b string) float64 {
	return contrast(parseHex(strings.TrimPrefix(a, "#")), parseHex(strings.TrimPrefix(b, "#")))
}

func contrast(a, b rgb) float64 {
	x, y := a.lum(), b.lum()
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

// emptyPalette is the error for a palette YAML read as empty, which is
// almost always one written without quotes.
const emptyPalette = `brand.yaml's palette is empty. Put the colours in quotes, such as palette: "#2a9d8f …", because YAML treats an unquoted # as the start of a comment.`

// sentence is an error whose text is a complete sentence for the author,
// shown exactly as written, full stop included.
type sentence string

func (s sentence) Error() string { return string(s) }

// ParsePalette reads five colours from a Coolors link
// (https://coolors.co/2a9d8f-e9c46a-…), hex values on one line, or any text
// holding six-digit hex groups. Extra colours are ignored.
func ParsePalette(raw string) ([]string, error) {
	found := hexGroup.FindAllString(raw, -1)
	if strings.TrimSpace(raw) == "" {
		return nil, sentence(emptyPalette)
	}
	if len(found) < 5 {
		return nil, fmt.Errorf("brand.yaml's palette needs five colours, and %d were found in %q", len(found), raw)
	}
	out := make([]string, 5)
	for i, h := range found[:5] {
		out[i] = "#" + strings.ToLower(h)
	}
	return out, nil
}

// Token is one CSS custom property.
type Token struct{ Name, Value string }

// Theme is the result of deriving the tokens from a palette.
type Theme struct {
	Light, Dark []Token
	// Notes say which colours were changed to keep text readable.
	Notes []string
}

var roleNames = []string{"the main colour", "the highlight", "accent 1", "accent 2", "accent 3"}

// Derive works out every colour token from the five palette colours. lead
// (1 to 5) names the colour that leads; the others follow in palette order,
// so apps sharing a palette can each lead with a different colour.
func Derive(palette []string, lead int) (Theme, error) {
	if len(palette) != 5 {
		return Theme{}, fmt.Errorf("the palette needs five colours, not %d", len(palette))
	}
	if lead < 1 || lead > 5 {
		return Theme{}, fmt.Errorf("brand.yaml's lead must be a number from 1 to 5, not %d", lead)
	}
	var raw [5]rgb
	var pos [5]int // the colour's place in the palette, for the notes
	for i := range 5 {
		p := (lead - 1 + i) % 5
		raw[i] = parseHex(palette[p][1:])
		pos[i] = p + 1
	}
	var th Theme
	note := func(format string, a ...any) { th.Notes = append(th.Notes, fmt.Sprintf(format, a...)) }

	// Light mode. Ink is the palette's darkest colour when that is dark
	// enough for body text (7:1), and a near-black otherwise.
	darkest := raw[0]
	for _, c := range raw[1:] {
		if c.lum() < darkest.lum() {
			darkest = c
		}
	}
	ink := safeInk
	if contrast(darkest, white) >= 7 {
		ink = darkest
	} else {
		note("No palette colour is dark enough for body text, so text uses %s.", ink.hex())
	}
	on := func(bg rgb) rgb {
		if contrast(bg, white) >= contrast(bg, ink) {
			return white
		}
		return ink
	}
	fit := func(i int) rgb {
		b := raw[i]
		for n := 0; n < 40 && math.Max(contrast(b, white), contrast(b, ink)) < MinText; n++ {
			b = b.mix(black, 0.06)
		}
		if b != raw[i] {
			note("Colour %d (%s), %s, is darkened to %s in light mode so that text on it reaches 4.5:1.", pos[i], raw[i].hex(), roleNames[i], b.hex())
		}
		return b
	}
	tint := func(c rgb) rgb { return c.mix(white, 0.88) }
	readable := func(start, against rgb, most float64, others ...rgb) rgb {
		// Moves a quiet text colour towards its background, at most by the
		// fraction most, and stops before it would fall below 4.5:1 against
		// the background or any of the others.
		f := 0.0
		for f+0.02 <= most {
			n := start.mix(against, f+0.02)
			ok := contrast(n, against) >= MinText
			for _, o := range others {
				ok = ok && contrast(n, o) >= MinText
			}
			if !ok {
				break
			}
			f += 0.02
		}
		return start.mix(against, f)
	}

	fills := [5]rgb{}
	for i := range 5 {
		fills[i] = fit(i)
	}
	tints := [5]rgb{}
	for i := range 5 {
		tints[i] = tint(raw[i])
	}
	muted := readable(ink, white, 0.22, tints[0])
	th.Light = []Token{
		{"ground", white.hex()},
		{"surface", white.hex()},
		{"ink", ink.hex()},
		{"muted", muted.hex()},
		{"rule", ink.mix(white, 0.8).hex()},
		{"shadow", ink.hex()},
	}
	names := []string{"primary", "highlight", "accent-1", "accent-2", "accent-3"}
	for i, n := range names {
		th.Light = append(th.Light,
			Token{n, fills[i].hex()},
			Token{"on-" + n, on(fills[i]).hex()},
			Token{n + "-tint", tints[i].hex()},
		)
	}
	// Status colours are fixed, so a red palette never reads as an error.
	th.Light = append(th.Light,
		Token{"success", "#1e7d4f"}, Token{"success-ink", "#14532d"}, Token{"success-tint", "#e3f4ea"},
		Token{"warning", "#b7791f"}, Token{"warning-ink", "#4a2f00"}, Token{"warning-tint", "#fff3d1"},
		Token{"danger", "#b42318"}, Token{"on-danger", "#ffffff"}, Token{"danger-ink", "#7f1d1d"}, Token{"danger-tint", "#fde4e4"},
	)

	// Dark mode, from the same palette: the page is the ink colour taken
	// most of the way to black, text is the main colour taken almost to
	// white, and each fill is lightened until it stands out from the page
	// and its text reaches 4.5:1.
	ground := ink.mix(black, 0.6)
	surface := ground.mix(white, 0.07)
	text := raw[0].mix(white, 0.92)
	donor := func(bg rgb) rgb {
		if contrast(bg, ground) >= contrast(bg, white) {
			return ground
		}
		return white
	}
	fitDark := func(i int) rgb {
		b := raw[i]
		for n := 0; n < 40 && (contrast(b, ground) < minFill || math.Max(contrast(b, white), contrast(b, ground)) < MinText); n++ {
			b = b.mix(white, 0.06)
		}
		if b != raw[i] {
			note("Colour %d (%s), %s, is lightened to %s in dark mode so that it stands out from the page.", pos[i], raw[i].hex(), roleNames[i], b.hex())
		}
		return b
	}
	darkTints := [5]rgb{}
	for i := range 5 {
		darkTints[i] = raw[i].mix(ground, 0.78)
	}
	darkMuted := readable(text, surface, 0.35, ground, darkTints[0])
	th.Dark = []Token{
		{"ground", ground.hex()},
		{"surface", surface.hex()},
		{"ink", text.hex()},
		{"muted", darkMuted.hex()},
		{"rule", text.mix(ground, 0.75).hex()},
	}
	darkFills := [5]rgb{}
	for i := range 5 {
		darkFills[i] = fitDark(i)
	}
	th.Dark = append(th.Dark, Token{"shadow", darkFills[1].hex()})
	for i, n := range names {
		th.Dark = append(th.Dark,
			Token{n, darkFills[i].hex()},
			Token{"on-" + n, donor(darkFills[i]).hex()},
			Token{n + "-tint", darkTints[i].hex()},
		)
	}
	th.Dark = append(th.Dark,
		Token{"success", "#4ade80"}, Token{"success-ink", "#bbf7d0"}, Token{"success-tint", "#12301f"},
		Token{"warning", "#fbbf24"}, Token{"warning-ink", "#fde68a"}, Token{"warning-tint", "#3a2a05"},
		Token{"danger", "#f97066"}, Token{"on-danger", "#1a0505"}, Token{"danger-ink", "#fecaca"}, Token{"danger-tint", "#3d1414"},
	)
	return th, nil
}

// TextPairs lists every text-on-background pair the stylesheet uses, so a
// test can hold each one to 4.5:1.
func TextPairs(tokens []Token) [][2]string {
	v := map[string]string{}
	for _, t := range tokens {
		v[t.Name] = t.Value
	}
	pairs := [][2]string{
		{"ink", "ground"}, {"ink", "surface"}, {"muted", "ground"}, {"muted", "surface"},
		{"ink", "primary-tint"}, {"muted", "primary-tint"},
		{"success-ink", "success-tint"}, {"warning-ink", "warning-tint"}, {"danger-ink", "danger-tint"},
		{"danger-ink", "surface"}, {"on-danger", "danger"}, {"success-ink", "surface"},
	}
	for _, n := range []string{"primary", "highlight", "accent-1", "accent-2", "accent-3"} {
		pairs = append(pairs, [2]string{"on-" + n, n}, [2]string{"ink", n + "-tint"})
	}
	out := make([][2]string, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, [2]string{v[p[0]], v[p[1]]})
	}
	return out
}
