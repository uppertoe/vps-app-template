package brand

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	brands "github.com/uppertoe/vps-site-brands"
	"github.com/uppertoe/vps-site-brands/contract"
)

// A pack is an organisation's shared brand: its colours, heading font and
// header motif, the same as its static sites use. brand.yaml names one with
// pack; make pack copies it into brand/pack/, and everything here reads
// that copy. The fonts come from vps-site-brands, which every pack shares.

// packFontDir is where make generate copies the pack's heading font, so that
// the app serves it from its own files under the CSP.
const packFontDir = "fonts/pack"

// SourceFile records, in brand/pack/, where the copy came from.
const SourceFile = "SOURCE"

// keptFiles are the files in brand/pack/ that are not the pack's own.
var keptFiles = []string{"README.md", SourceFile}

var cssVarRe = regexp.MustCompile(`--(brand-[a-z0-9-]+):\s*([^;]+);`)

// Source is brand/pack/SOURCE.
type Source struct {
	Module, Version, Pack, Sum string
	// Files maps each copied file to its SHA-256.
	Files map[string]string
}

// Bytes writes SOURCE.
func (s Source) Bytes() []byte {
	var b bytes.Buffer
	b.WriteString("# Copied by make pack from the release below. Do not edit: run make pack.\n")
	fmt.Fprintf(&b, "module %s\nversion %s\npack %s\nsum %s\n", s.Module, s.Version, s.Pack, s.Sum)
	names := make([]string, 0, len(s.Files))
	for n := range s.Files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "file %s %s\n", n, s.Files[n])
	}
	return b.Bytes()
}

// ReadSource parses SOURCE.
func ReadSource(fsys fs.FS) (Source, error) {
	s := Source{Files: map[string]string{}}
	b, err := fs.ReadFile(fsys, SourceFile)
	if err != nil {
		return s, err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch {
		case f[0] == "module" && len(f) == 2:
			s.Module = f[1]
		case f[0] == "version" && len(f) == 2:
			s.Version = f[1]
		case f[0] == "pack" && len(f) == 2:
			s.Pack = f[1]
		case f[0] == "sum" && len(f) == 2:
			s.Sum = f[1]
		case f[0] == "file" && len(f) == 3:
			s.Files[f[1]] = f[2]
		default:
			return s, fmt.Errorf("brand/pack/SOURCE: cannot read the line %q", sc.Text())
		}
	}
	return s, sc.Err()
}

// SHA256 is a file's checksum as SOURCE records it.
func SHA256(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// checkCopy confirms that brand/pack/ holds the pack that ref names,
// unchanged since make pack copied it, and that the pack meets the brand
// pack contract.
func checkCopy(fsys fs.FS, ref PackRef) error {
	again := "Run make pack, then make generate, and commit brand/."
	src, err := ReadSource(fsys)
	if err != nil {
		return fmt.Errorf("brand.yaml names the pack %s from %s %s, but brand/pack/ holds no copy of it. %s", ref.Name, ref.Module, ref.Version, again)
	}
	if src.Module != ref.Module || src.Version != ref.Version || src.Pack != ref.Name {
		return fmt.Errorf("brand.yaml names the pack %s from %s %s, but brand/pack/ holds %s from %s %s. %s", ref.Name, ref.Module, ref.Version, src.Pack, src.Module, src.Version, again)
	}
	for _, f := range brands.Required {
		b, err := fs.ReadFile(fsys, f)
		if err != nil {
			return fmt.Errorf("brand/pack/%s is missing. %s", f, again)
		}
		if SHA256(b) != src.Files[f] {
			return fmt.Errorf("brand/pack/%s differs from the copy that make pack made. Change the pack in its own repository, not here. %s", f, again)
		}
	}
	entries, _ := fs.ReadDir(fsys, ".")
	for _, e := range entries {
		if src.Files[e.Name()] == "" && !contains(keptFiles, e.Name()) {
			return fmt.Errorf("brand/pack/%s is not part of the pack. %s", e.Name(), again)
		}
	}
	if problems := contract.Pack(fsys, ref.Name); len(problems) > 0 {
		var lines []string
		for _, p := range problems {
			lines = append(lines, "  - "+p.String())
		}
		return fmt.Errorf("the pack %s from %s %s does not meet the brand pack contract:\n%s\nFix it in the pack's own repository and release it, then change pack.version and run make pack", ref.Name, ref.Module, ref.Version, strings.Join(lines, "\n"))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func readPackInfo(fsys fs.FS) (brands.Info, error) {
	b, err := fs.ReadFile(fsys, "brand.yaml")
	if err != nil {
		return brands.Info{}, fmt.Errorf("brand/pack/brand.yaml is missing: run make pack")
	}
	return contract.ReadInfo(b)
}

// packCSS reads one block of the pack's brand.css: light, or dark when dark
// is true (the block a pack keeps for apps that follow the device).
func packCSS(fsys fs.FS, dark bool) (map[string]string, error) {
	b, err := fs.ReadFile(fsys, "brand.css")
	if err != nil {
		return nil, fmt.Errorf("brand/pack/brand.css is missing: run make pack")
	}
	light, darkBlock, _ := strings.Cut(string(b), contract.DarkQuery)
	src := light
	if dark {
		src = darkBlock
	}
	m := map[string]string{}
	for _, v := range cssVarRe.FindAllStringSubmatch(src, -1) {
		m[v[1]] = strings.TrimSpace(strings.Join(strings.Fields(v[2]), " "))
	}
	return m, nil
}

// packPalette makes the five-colour palette the app's theme is derived
// from: the pack's main colour, its highlight, its other section colours,
// and its darkest band colour, which becomes the ink.
func packPalette(fsys fs.FS) ([]string, brands.Info, error) {
	info, err := readPackInfo(fsys)
	if err != nil {
		return nil, info, err
	}
	m, err := packCSS(fsys, false)
	if err != nil {
		return nil, info, err
	}
	hex := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	pick := func(k string) (string, error) {
		v := strings.ToLower(m[k])
		if !hex.MatchString(v) {
			return "", fmt.Errorf("pack %s: --%s is not a #rrggbb colour", info.Name, k)
		}
		return v, nil
	}
	main, err := pick("brand-accent")
	if err != nil {
		return nil, info, err
	}
	hi, err := pick("brand-highlight")
	if err != nil {
		return nil, info, err
	}
	ink, err := pick("brand-footer")
	if err != nil {
		return nil, info, err
	}
	pal := []string{main, hi}
	for _, c := range info.SectionColours {
		c = strings.ToLower(c)
		if c != main && c != hi && len(pal) < 4 {
			pal = append(pal, c)
		}
	}
	if len(pal) < 4 {
		return nil, info, fmt.Errorf("pack %s: needs two section colours besides its main colour and highlight", info.Name)
	}
	return append(pal, ink), info, nil
}

// packFontFile is the woff2 file the kit's fonts.css names for a family,
// or "" when the pack has no heading font of its own.
func packFontFile(family string) (string, error) {
	if family == "" {
		return "", nil
	}
	b, err := fs.ReadFile(brands.Files(), "brands/fonts/fonts.css")
	if err != nil {
		return "", err
	}
	for _, block := range strings.Split(string(b), "@font-face") {
		if strings.Contains(block, `font-family: "`+family+`"`) && strings.Contains(block, "font-style: normal") {
			if m := regexp.MustCompile(`url\("([^"]+\.woff2)"\)`).FindStringSubmatch(block); m != nil {
				return m[1], nil
			}
		}
	}
	return "", fmt.Errorf("vps-site-brands has no font file for %q", family)
}

// packLicence is the licence file that sits beside a pack font.
func packLicence(family string) string {
	return "OFL-" + strings.ReplaceAll(strings.ToLower(family), " ", "-") + ".txt"
}
