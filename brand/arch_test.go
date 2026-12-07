package brand

import (
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"testing"
)

// The colour maths must give the same brand.css on every architecture
// (palette.go explains why). CI runs these tests on amd64 and on arm64, so
// a change that lets arm64 fuse a multiply and an add fails one of them.

// Each case is a mix whose exact answer lies halfway between two values,
// where a fused multiply-add rounds the other way.
func TestMixIsTheSameOnEveryArchitecture(t *testing.T) {
	cases := []struct {
		c, to rgb
		f     float64
		want  rgb
	}{
		{rgb{80, 80, 80}, white, 0.06, rgb{90, 90, 90}},
		{rgb{31, 43, 55}, rgb{6, 68, 130}, 0.06, rgb{29, 44, 59}},
		{rgb{17, 18, 42}, rgb{242, 93, 217}, 0.06, rgb{31, 23, 53}},
	}
	for _, k := range cases {
		if got := k.c.mix(k.to, k.f); got != k.want {
			t.Errorf("%v mixed into %v by %v is %v, want %v", k.c, k.to, k.f, got, k.want)
		}
	}
}

// archDigest is the SHA-256 of every token and contrast ratio derived from
// a fixed set of random palettes. It changes only when the colour method
// changes, and then it must be updated on purpose.
const archDigest = "a6785315632397b14618e79cf5abd46f872e35a9c800027d05600b605da5fb7a"

func TestDerivedTokensAreTheSameOnEveryArchitecture(t *testing.T) {
	r := rand.New(rand.NewPCG(20261207, 1))
	h := sha256.New()
	for range 400 {
		p := make([]string, 5)
		for i := range p {
			p[i] = fmt.Sprintf("#%06x", r.IntN(1<<24))
		}
		for lead := 1; lead <= 5; lead++ {
			th, err := Derive(p, lead)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(h, p, lead, th.Light, th.Notes)
			for _, pair := range TextPairs(th.Light) {
				fmt.Fprintf(h, "%.9f\n", Contrast(pair[0], pair[1]))
			}
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != archDigest {
		t.Fatalf("the derived tokens' digest is %s, want %s", got, archDigest)
	}
}
