package brand

import (
	"os"
	"sort"
	"strings"
	"testing"
)

// The version 1 promise: for an app on its own palette or on a version 1
// pack, make generate writes exactly the brand.css, and copies exactly the
// files, that it did before version 2 packs existed. testdata/v1/ was
// written by the generator at 1b7a529. The colour method for version 2
// packs never runs on these.
func TestV1OutputUnchanged(t *testing.T) {
	for name, c := range goldenCases(t) {
		out, err := GenerateFrom(c.yaml, c.pack)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, err := os.ReadFile("testdata/v1/" + name + ".css")
		if err != nil {
			t.Fatal(err)
		}
		if string(out.CSS) != string(want) {
			t.Errorf("%s: brand.css differs from the version 1 output. The version 1 path must not change.", name)
		}
		var files []string
		for f, b := range out.Files {
			files = append(files, SHA256(b)+" "+f)
		}
		sort.Strings(files)
		wantFiles := ""
		if b, err := os.ReadFile("testdata/v1/" + name + ".files"); err == nil {
			wantFiles = strings.TrimSpace(string(b))
		}
		got := strings.Join(files, "\n")
		// The goldens list files by name; compare as sorted sets.
		w := strings.Split(wantFiles, "\n")
		sort.Strings(w)
		if strings.TrimSpace(got) != strings.TrimSpace(strings.Join(w, "\n")) {
			t.Errorf("%s: the copied files differ from the version 1 output:\n got %q\nwant %q", name, got, wantFiles)
		}
	}
}
