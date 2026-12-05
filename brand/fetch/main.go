// Command fetch copies the brand pack that brand/brand.yaml names into
// brand/pack/, from the release of the module that brand.yaml names, and
// checks it against the brand pack contract. Run it from the repository
// root with make pack, then run make generate.
//
// make pack runs it twice: "fetch ref" prints module@version from
// brand.yaml, make pack downloads that release with go mod download -json,
// and "fetch copy" reads the download's JSON on standard input, checks the
// pack and copies it. The app itself never runs another program.
//
// It needs Go and the network. A pack in a private repository also needs
// Go to know the module is private and Git to sign in to GitHub:
//
//	go env -w GOPRIVATE=github.com/your-org
//	gh auth setup-git
//
// The app's builds read only the copy, so they need neither.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/uppertoe/vps-app-template/brand"
	brands "github.com/uppertoe/vps-site-brands"
	"github.com/uppertoe/vps-site-brands/contract"
	"gopkg.in/yaml.v3"
)

const dest = "brand/pack"

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "ref" && os.Args[1] != "copy") {
		fail(fmt.Errorf("usage: go run ./brand/fetch ref|copy (make pack runs both)"))
	}
	in, err := os.ReadFile("brand/brand.yaml")
	if err != nil {
		fail(err)
	}
	var info brand.Info
	if err := yaml.Unmarshal(in, &info); err != nil {
		fail(fmt.Errorf("brand/brand.yaml: %w", err))
	}
	ref := info.Pack
	if err := ref.Check(); err != nil {
		fail(err)
	}
	if os.Args[1] == "ref" {
		if ref.Name != "" {
			fmt.Println(ref.Module + "@" + ref.Version)
		}
		return
	}
	if ref.Name == "" {
		if err := clearCopy(); err != nil {
			fail(err)
		}
		fmt.Println("brand.yaml names no pack, so brand/pack/ holds no copy. The app uses its own palette.")
		return
	}

	dir, sum, err := downloaded(os.Stdin)
	if err != nil {
		owner := strings.Join(strings.SplitN(ref.Module, "/", 3)[:2], "/")
		fail(fmt.Errorf("could not download %s@%s: %v\nCheck that the module and version in brand.yaml are right. If the pack's repository is private, run go env -w GOPRIVATE=%s and gh auth setup-git, then run make pack again", ref.Module, ref.Version, err, owner))
	}
	mod := os.DirFS(dir)
	var problems []contract.Problem
	if ref.Module == brand.KitModule {
		sub, _ := fs.Sub(mod, path.Join("brands", ref.Name))
		if _, err := fs.Stat(mod, path.Join("brands", ref.Name, "brand.yaml")); err != nil {
			names, _ := contract.Names(mod)
			fail(fmt.Errorf("%s %s holds no pack named %s; it holds %s. An organisation's own pack comes from its own module: set pack.module to it", ref.Module, ref.Version, ref.Name, strings.Join(names, ", ")))
		}
		problems = contract.Pack(sub, ref.Name)
	} else {
		if _, err := fs.Stat(mod, path.Join("brands", ref.Name, "brand.yaml")); err != nil {
			names, _ := contract.Names(mod)
			fail(fmt.Errorf("%s %s holds no pack named %s; it holds %s", ref.Module, ref.Version, ref.Name, strings.Join(names, ", ")))
		}
		problems = contract.Module(mod)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, "  - "+p.String())
		}
		fail(fmt.Errorf("%s %s does not meet the brand pack contract, so nothing was copied. Fix the pack in its own repository and release it, then change pack.version", ref.Module, ref.Version))
	}

	// The previous copy goes only once the new one has passed.
	if err := clearCopy(); err != nil {
		fail(err)
	}
	src := brand.Source{Module: ref.Module, Version: ref.Version, Pack: ref.Name, Sum: sum, Files: map[string]string{}}
	copyFiles := append([]string{}, brands.Required...)
	if entries, err := fs.ReadDir(mod, path.Join("brands", ref.Name, contract.FontDir)); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				copyFiles = append(copyFiles, path.Join(contract.FontDir, e.Name()))
			}
		}
	}
	for _, f := range copyFiles {
		b, err := fs.ReadFile(mod, path.Join("brands", ref.Name, f))
		if err != nil {
			fail(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dest, f)), 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(filepath.Join(dest, filepath.FromSlash(f)), b, 0o644); err != nil {
			fail(err)
		}
		src.Files[f] = brand.SHA256(b)
	}
	if err := os.WriteFile(filepath.Join(dest, brand.SourceFile), src.Bytes(), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("Copied the pack %s from %s %s into %s/. Run make generate, then commit brand/.\n", ref.Name, ref.Module, ref.Version, dest)
}

// clearCopy removes the previous copy, keeping the README.
func clearCopy() error {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == "README.md" {
			continue
		}
		if e.IsDir() && e.Name() == contract.FontDir {
			fonts, err := os.ReadDir(filepath.Join(dest, e.Name()))
			if err != nil {
				return err
			}
			for _, f := range fonts {
				if err := os.Remove(filepath.Join(dest, e.Name(), f.Name())); err != nil {
					return err
				}
			}
		}
		if err := os.Remove(filepath.Join(dest, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// downloaded reads the JSON that go mod download -json printed for the
// pack's module, and returns the module's folder and checksum.
func downloaded(r io.Reader) (string, string, error) {
	var res struct{ Dir, Sum, Error string }
	if err := json.NewDecoder(r).Decode(&res); err != nil {
		return "", "", fmt.Errorf("go mod download printed nothing readable (%v)", err)
	}
	if res.Error != "" {
		return "", "", fmt.Errorf("%s", res.Error)
	}
	if res.Dir == "" {
		return "", "", fmt.Errorf("go mod download gave no folder")
	}
	return res.Dir, res.Sum, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "make pack: "+err.Error())
	os.Exit(1)
}
