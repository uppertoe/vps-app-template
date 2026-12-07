// Command handover writes the app's handover: one JSON file that holds
// everything the platform owner needs to add the app to a server. make
// handover runs it through scripts/handover.sh, which finds the published
// image's digest and its labels; the server repo's register-app reads the
// result (the scaffold's scripts/server/register-app.py).
//
// The handover adds nothing new about the app. It carries
// deploy/declaration.json unchanged, the server bundle in deploy/apps/<name>/
// unchanged, the setting names from its .env.example, the address from
// app.yaml, and the author's answers in deploy/handover.yaml: who should hold
// each role, and the outside accounts the app uses.
//
//	go run ./cmd/handover -digest sha256:... [-image-json FILE] [-commit SHA] [-repository URL]
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/uppertoe/vps-app-kit/manifest"
)

// Version is the handover's format version; register-app refuses any other.
const Version = 1

const declarationLabel = "org.vps-app-kit.declaration"

var (
	digestRe  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	settingRe = regexp.MustCompile(`^#?\s*([A-Z][A-Z0-9_]*)=`)
	imageRe   = regexp.MustCompile(`(?m)^\s*image:\s*(ghcr\.io/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+):main\s*$`)
	roleRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	commitRe  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Account is one outside account the app uses, in the shape of the server
// repo's apps/<app>/accounts.yaml. The owner, the payer and the vault item
// are the organisation's facts, so the server repo adds them.
type Account struct {
	Provider string   `yaml:"provider" json:"provider"`
	Purpose  string   `yaml:"purpose" json:"purpose"`
	Settings []string `yaml:"settings" json:"settings"`
}

// Answers is deploy/handover.yaml.
type Answers struct {
	Roles    map[string]string `yaml:"roles"`
	Accounts []Account         `yaml:"accounts"`
}

// Settings are the setting names from the bundle's .env.example files.
type Settings struct {
	Required []string `json:"required"`
	Optional []string `json:"optional"`
	Backup   []string `json:"backup"`
}

// Handover is the file make handover writes. The fields are in the order
// they are written.
type Handover struct {
	Handover    int               `json:"handover"`
	App         string            `json:"app"`
	Repository  string            `json:"repository,omitempty"`
	Commit      string            `json:"commit,omitempty"`
	Image       string            `json:"image"`
	Host        string            `json:"host"`
	Declaration json.RawMessage   `json:"declaration"`
	Settings    Settings          `json:"settings"`
	Roles       map[string]string `json:"roles"`
	Accounts    []Account         `json:"accounts"`
	Bundle      map[string]string `json:"bundle"`
	Notes       []string          `json:"notes"`
}

func main() {
	digest := flag.String("digest", "", "the published image's digest, sha256:...")
	imageJSON := flag.String("image-json", "", "the image's configuration as docker buildx imagetools inspect --format '{{json .Image}}' prints it, to compare its declaration label")
	commit := flag.String("commit", "", "the commit the handover is made from")
	repo := flag.String("repository", "", "the app repository's address")
	root := flag.String("root", ".", "the app repository")
	flag.Parse()
	h, err := build(*root, *digest, *imageJSON, *commit, *repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, "handover:", err)
		os.Exit(1)
	}
	out, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "handover:", err)
		os.Exit(1)
	}
	os.Stdout.Write(append(out, '\n'))
}

func build(root, digest, imageJSON, commit, repo string) (*Handover, error) {
	m, err := manifest.Load(filepath.Join(root, "app.yaml"))
	if err != nil {
		return nil, err
	}
	if !digestRe.MatchString(digest) {
		return nil, fmt.Errorf("the image digest %q is not sha256: followed by 64 hex digits", digest)
	}
	if commit != "" && !commitRe.MatchString(commit) {
		return nil, fmt.Errorf("the commit %q is not a full commit id", commit)
	}
	h := &Handover{Handover: Version, App: m.Name, Repository: repo, Commit: commit, Host: m.SiteHost(),
		Bundle: map[string]string{}, Notes: []string{}}

	// The declaration, exactly as the image carries it.
	declRaw, err := os.ReadFile(filepath.Join(root, "deploy", "declaration.json"))
	if err != nil {
		return nil, fmt.Errorf("deploy/declaration.json: %w; run make generate", err)
	}
	var decl struct {
		Schema          int      `json:"schema"`
		Name            string   `json:"name"`
		Roles           []string `json:"roles"`
		CardRoles       []string `json:"card_roles"`
		HardUnconfirmed []string `json:"hard_unconfirmed"`
	}
	if err := json.Unmarshal(declRaw, &decl); err != nil || decl.Schema != 1 {
		return nil, fmt.Errorf("deploy/declaration.json is not a schema 1 declaration; run make generate")
	}
	if decl.Name != m.Name {
		return nil, fmt.Errorf("deploy/declaration.json names %q and app.yaml %q; run make generate", decl.Name, m.Name)
	}
	if len(decl.HardUnconfirmed) > 0 {
		return nil, fmt.Errorf("the declaration lists hard-to-undo decisions that nobody has confirmed (%s); the app may not be handed over until a person has confirmed them", strings.Join(decl.HardUnconfirmed, "; "))
	}
	h.Declaration = json.RawMessage(bytes.TrimSpace(declRaw))
	if imageJSON != "" {
		label, err := labelOf(imageJSON)
		if err != nil {
			return nil, err
		}
		if label != string(h.Declaration) {
			return nil, fmt.Errorf("the published image's declaration differs from deploy/declaration.json; wait for CI on main to publish this commit, or hand over the commit the image was built from")
		}
	} else {
		h.Notes = append(h.Notes, "The image's declaration label was not compared with deploy/declaration.json.")
	}

	// The server bundle, unchanged.
	dir := filepath.Join(root, "deploy", "apps", m.Name)
	for _, f := range []string{"docker-compose.yml", m.Name + ".caddy", ".env.example", "backup.env.example"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if os.IsNotExist(err) && f == "backup.env.example" {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("the server bundle: %w", err)
		}
		h.Bundle[f] = string(b)
	}
	im := imageRe.FindStringSubmatch(h.Bundle["docker-compose.yml"])
	if im == nil {
		return nil, fmt.Errorf("deploy/apps/%s/docker-compose.yml has no image line of the form image: ghcr.io/<owner>/<repo>:main", m.Name)
	}
	// Written in two parts, because init.sh renames the whole string.
	if im[1] == "ghcr.io/"+"OWNER/REPO" {
		return nil, fmt.Errorf("the bundle still names the template's placeholder image; run scripts/init.sh")
	}
	if im[1] != strings.ToLower(im[1]) {
		return nil, fmt.Errorf("the image %s must be named in lower case, as GHCR names it", im[1])
	}
	h.Image = im[1] + ":main@" + digest

	// The setting names, never their values. A commented-out name is
	// optional.
	h.Settings = Settings{Required: []string{}, Optional: []string{}, Backup: []string{}}
	h.Settings.Required, h.Settings.Optional = names(h.Bundle[".env.example"])
	if b, ok := h.Bundle["backup.env.example"]; ok {
		req, _ := names(b)
		h.Settings.Backup = req
	}
	known := map[string]bool{}
	for _, s := range append(append([]string{}, h.Settings.Required...), h.Settings.Optional...) {
		known[s] = true
	}

	// The author's answers.
	var a Answers
	ab, err := os.ReadFile(filepath.Join(root, "deploy", "handover.yaml"))
	if err != nil {
		return nil, fmt.Errorf("deploy/handover.yaml: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(ab))
	dec.KnownFields(true)
	if err := dec.Decode(&a); err != nil {
		return nil, fmt.Errorf("deploy/handover.yaml: %w", err)
	}
	roles := append([]string{"user"}, decl.Roles...)
	roles = append(roles, decl.CardRoles...)
	declared := map[string]bool{}
	for _, r := range roles {
		declared[r] = true
	}
	h.Roles = map[string]string{}
	var problems []string
	for r := range a.Roles {
		if !roleRe.MatchString(r) || !declared[r] {
			problems = append(problems, fmt.Sprintf("deploy/handover.yaml gives holders for %q, which the app does not declare", r))
		}
	}
	for _, r := range roles {
		who := strings.TrimSpace(a.Roles[r])
		if who == "" {
			problems = append(problems, fmt.Sprintf("deploy/handover.yaml does not say who should hold the role %q; write TODO if the platform owner should decide", r))
			continue
		}
		if strings.ContainsAny(who, "\n\r") {
			problems = append(problems, fmt.Sprintf("deploy/handover.yaml: the holders of %q must be on one line", r))
		}
		if strings.EqualFold(who, "TODO") {
			h.Notes = append(h.Notes, fmt.Sprintf("Nobody has said who should hold the role %s.", r))
		}
		h.Roles[r] = who
	}
	h.Accounts = []Account{}
	for i, acct := range a.Accounts {
		if strings.TrimSpace(acct.Provider) == "" || strings.TrimSpace(acct.Purpose) == "" || len(acct.Settings) == 0 {
			problems = append(problems, fmt.Sprintf("deploy/handover.yaml: account %d needs a provider, a purpose and its settings", i+1))
			continue
		}
		for _, s := range acct.Settings {
			if !known[s] {
				problems = append(problems, fmt.Sprintf("deploy/handover.yaml: the account %s names the setting %s, which deploy/apps/%s/.env.example does not list", acct.Provider, s, m.Name))
			}
		}
		h.Accounts = append(h.Accounts, acct)
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("%s", strings.Join(problems, "\nhandover: "))
	}
	return h, nil
}

// names returns the setting names in an .env.example: those set, and those
// commented out.
func names(env string) (set, commented []string) {
	set, commented = []string{}, []string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(env, "\n") {
		t := strings.TrimSpace(line)
		mm := settingRe.FindStringSubmatch(t)
		if mm == nil || seen[mm[1]] {
			continue
		}
		seen[mm[1]] = true
		if strings.HasPrefix(t, "#") {
			commented = append(commented, mm[1])
		} else {
			set = append(set, mm[1])
		}
	}
	return set, commented
}

// labelOf reads the declaration label from the image's configuration, as
// the kit's publish job does: one value across every platform.
func labelOf(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	type config struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	var one config
	var configs []config
	if err := json.Unmarshal(b, &one); err == nil && one.Config.Labels != nil {
		configs = []config{one}
	} else {
		var many map[string]config
		if err := json.Unmarshal(b, &many); err != nil {
			return "", fmt.Errorf("the image's configuration could not be read: %w", err)
		}
		for _, c := range many {
			configs = append(configs, c)
		}
	}
	label := ""
	for i, c := range configs {
		v := c.Config.Labels[declarationLabel]
		if i > 0 && v != label {
			return "", fmt.Errorf("the image's platforms carry different declarations")
		}
		label = v
	}
	if label == "" {
		return "", fmt.Errorf("the published image carries no declaration")
	}
	return label, nil
}
