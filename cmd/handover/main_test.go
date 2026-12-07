package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/uppertoe/vps-app-kit/manifest"
)

const digest = "sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// app copies app.yaml and deploy/ from the template into a temporary
// directory, with the image named as init.sh names it.
func app(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	copyFile(t, "../../app.yaml", filepath.Join(root, "app.yaml"))
	for _, f := range []string{"declaration.json", "handover.yaml"} {
		copyFile(t, "../../deploy/"+f, filepath.Join(root, "deploy", f))
	}
	entries, err := os.ReadDir("../../deploy/apps/starterapp")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		copyFile(t, "../../deploy/apps/starterapp/"+e.Name(), filepath.Join(root, "deploy/apps/starterapp", e.Name()))
	}
	compose := filepath.Join(root, "deploy/apps/starterapp/docker-compose.yml")
	b, _ := os.ReadFile(compose)
	setImage(t, compose, "ghcr.io/example-owner/notes")
	_ = b
	return root
}

// setImage puts image, tagged main, on the compose file's image line, as
// init.sh does for the app's own image.
func setImage(t *testing.T, compose, image string) {
	t.Helper()
	b, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^(\s*image:\s*)\S+$`)
	write(t, compose, re.ReplaceAllString(string(b), "${1}"+image+":main"))
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHandover(t *testing.T) {
	root := app(t)
	write(t, filepath.Join(root, "deploy/handover.yaml"), "roles:\n  user: everyone at example.org\n  admin: TODO\naccounts:\n  - provider: Example\n    purpose: Sends text messages\n    settings: [SMTP_PASS]\n")
	h, err := build(root, digest, "", strings.Repeat("a", 40), "https://github.com/example-owner/notes")
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Load(filepath.Join(root, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if h.Image != "ghcr.io/example-owner/notes:main@"+digest || h.App != "starterapp" || h.Host != m.Subdomain+".{$DOMAIN}" {
		t.Errorf("image %q, app %q, host %q", h.Image, h.App, h.Host)
	}
	decl, _ := os.ReadFile(filepath.Join(root, "deploy/declaration.json"))
	if string(h.Declaration) != strings.TrimSpace(string(decl)) {
		t.Errorf("the declaration was changed:\n%s", h.Declaration)
	}
	for _, f := range []string{"docker-compose.yml", "starterapp.caddy", ".env.example", "backup.env.example"} {
		want, _ := os.ReadFile(filepath.Join(root, "deploy/apps/starterapp", f))
		if h.Bundle[f] != string(want) {
			t.Errorf("the bundle's %s was changed or left out", f)
		}
	}
	if !contains(h.Settings.Required, "PUBLIC_URL") || !contains(h.Settings.Required, "EMAIL_BACKEND") || contains(h.Settings.Required, "SMTP_PASS") {
		t.Errorf("required settings %v", h.Settings.Required)
	}
	if !contains(h.Settings.Optional, "SMTP_PASS") || !contains(h.Settings.Backup, "RESTIC_PASSWORD") {
		t.Errorf("optional %v, backup %v", h.Settings.Optional, h.Settings.Backup)
	}
	if h.Roles["user"] != "everyone at example.org" || h.Roles["admin"] != "TODO" {
		t.Errorf("roles %v", h.Roles)
	}
	if len(h.Notes) != 2 {
		t.Errorf("notes %v: want the label note and the TODO role", h.Notes)
	}
	if _, err := json.Marshal(h); err != nil {
		t.Fatal(err)
	}
}

func TestHandoverRefuses(t *testing.T) {
	cases := map[string]struct {
		edit func(root string)
		want string
	}{
		"a role nobody named": {func(root string) {
			write(t, filepath.Join(root, "deploy/handover.yaml"), "roles:\n  user: everyone\n")
		}, `who should hold the role "admin"`},
		"an undeclared role": {func(root string) {
			write(t, filepath.Join(root, "deploy/handover.yaml"), "roles:\n  user: a\n  admin: b\n  editor: c\n")
		}, `"editor", which the app does not declare`},
		"an unknown setting": {func(root string) {
			write(t, filepath.Join(root, "deploy/handover.yaml"), "roles:\n  user: a\n  admin: b\naccounts:\n  - provider: X\n    purpose: Y\n    settings: [X_API_KEY]\n")
		}, "X_API_KEY, which deploy/apps/starterapp/.env.example does not list"},
		"an unconfirmed hard decision": {func(root string) {
			p := filepath.Join(root, "deploy/declaration.json")
			b, _ := os.ReadFile(p)
			write(t, p, strings.Replace(string(b), `"schema":1`, `"hard_unconfirmed":["design-docs/_index.md: personal"],"schema":1`, 1))
		}, "hard-to-undo decisions that nobody has confirmed"},
		"an image init.sh has not named": {func(root string) {
			setImage(t, filepath.Join(root, "deploy/apps/starterapp/docker-compose.yml"), "ghcr.io/"+"OWNER/REPO")
		}, "run scripts/init.sh"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := app(t)
			c.edit(root)
			_, err := build(root, digest, "", "", "")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error containing %q", err, c.want)
			}
		})
	}
	if _, err := build(app(t), "sha256:short", "", "", ""); err == nil {
		t.Error("a malformed digest was accepted")
	}
}

// The published image's label must match the committed declaration.
func TestHandoverComparesTheLabel(t *testing.T) {
	root := app(t)
	write(t, filepath.Join(root, "deploy/handover.yaml"), "roles:\n  user: a\n  admin: b\n")
	decl, _ := os.ReadFile(filepath.Join(root, "deploy/declaration.json"))
	img := func(label string) string {
		b, _ := json.Marshal(map[string]any{"linux/amd64": map[string]any{"config": map[string]any{"Labels": map[string]string{declarationLabel: label}}}})
		p := filepath.Join(t.TempDir(), "image.json")
		write(t, p, string(b))
		return p
	}
	if _, err := build(root, digest, img(strings.TrimSpace(string(decl))), "", ""); err != nil {
		t.Errorf("a matching label was refused: %v", err)
	}
	if _, err := build(root, digest, img(`{"schema":1}`), "", ""); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Errorf("a different label was accepted: %v", err)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
