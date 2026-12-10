package app

import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The kit's demonstration capabilities (teams, the coordinator's
// internal listener, email to a captured inbox, noticeboard events and being
// shown inside the Front desk) are each off until an app opts in. These
// tests hold the template to that: an app made from it that uses none of
// them starts, deploys and renders exactly as one made before they existed.
//
// An app that opts in to a capability removes its settings from offByDefault
// below, and its app.yaml keys from TestAppYAMLDeclaresNoCapability, in the
// same change as the recipe's other steps (docs/RECIPES.md).

// offByDefault are the settings the capabilities read. The server bundle's
// .env.example names each one, commented out, so that the platform owner can
// see it exists, and nothing sets any of them by default.
var offByDefault = []string{
	"GATEWAY_SENDS_TEAM",  // teams: the gateway signs a team claim
	"KIT_TEAM_TOKEN",      // the coordinator's usage and expire calls
	"KIT_INTERNAL_ADDR",   // the coordinator's listener, :8081 by default
	"MAIL_TRANSPORT",      // ses, capture or log, through the job queue
	"MAIL_CAPTURE_ADDR",   // the demonstration's inbox
	"MAIL_CAPTURE_DOMAIN", // the domain every captured address is at
	"EVENTS_URL",          // the noticeboard's endpoint
	"EVENTS_TOKEN",        // the noticeboard's credential
	"FRAME_ANCESTOR",      // the Front desk's origin, which may frame the app
	"BUILT_URL",           // the "How this was built" page
}

// Circuit refuses nonempty values for these retired settings. Keep them out
// of the starter bundle.
var legacyCapabilitySettings = map[string]string{
	"GATEWAY_SENDS_TEAM": "GATEWAY_SENDS_TENANT",
	"KIT_TEAM_TOKEN":     "KIT_TENANT_TOKEN",
}

func disabledCapabilitySettings() []string {
	names := make([]string, 0, len(offByDefault)+len(legacyCapabilitySettings))
	for _, name := range offByDefault {
		names = append(names, name)
		if legacy := legacyCapabilitySettings[name]; legacy != "" {
			names = append(names, legacy)
		}
	}
	return names
}

const (
	envExample  = "deploy/apps/starterapp/.env.example"
	composeFile = "deploy/apps/starterapp/docker-compose.yml"
	caddyFile   = "deploy/apps/starterapp/starterapp.caddy"
)

// TestCapabilitySettingsCommentedOut checks that .env.example names every
// capability setting only in a comment, as #NAME=, and never sets one.
func TestCapabilitySettingsCommentedOut(t *testing.T) {
	f, err := os.Open(envExample)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	commented := map[string]bool{}
	disabled := disabledCapabilitySettings()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		for _, name := range disabled {
			switch {
			case strings.HasPrefix(line, name+"="):
				t.Errorf("%s:%d sets %s; remove the assignment to keep the capability off", envExample, n, name)
			case strings.HasPrefix(line, "#"):
				rest := strings.TrimSpace(strings.TrimLeft(line, "#"))
				if strings.HasPrefix(rest, name+"=") {
					commented[name] = true
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for _, name := range offByDefault {
		if !commented[name] {
			t.Errorf("%s does not name %s; add it commented out (#%s=...) beside a line saying what it is for", envExample, name, name)
		}
	}
}

// TestComposePublishesNothing checks that the app's compose file publishes
// no port, joins no network of its own and sets no capability setting. Caddy
// reaches the app on the proxy network the server generates, and the server
// adds the internal networks the coordinator, the captured inbox and the
// noticeboard need; the internal listener is never published.
func TestComposePublishesNothing(t *testing.T) {
	b, err := os.ReadFile(composeFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
		Networks any                       `yaml:"networks"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Services) == 0 {
		t.Fatalf("%s declares no services", composeFile)
	}
	if doc.Networks != nil {
		t.Errorf("%s declares networks; the server generates every network the app joins", composeFile)
	}
	disabled := disabledCapabilitySettings()
	for name, svc := range doc.Services {
		for _, key := range []string{"ports", "networks", "network_mode", "extra_hosts"} {
			if _, ok := svc[key]; ok {
				t.Errorf("%s: service %s sets %s; the server decides how the app is reached", composeFile, name, key)
			}
		}
		for _, k := range environmentNames(svc["environment"]) {
			for _, off := range disabled {
				if k == off {
					t.Errorf("%s: service %s sets %s in environment; capability settings belong in .env, and are off by default", composeFile, name, k)
				}
			}
		}
		if files := envFiles(svc["env_file"]); len(files) != 1 || files[0] != "./.env" {
			t.Errorf("%s: service %s reads settings from %v; it reads ./.env only, which the deploy writes", composeFile, name, files)
		}
	}
	// The same names must not reach the file in any other form, such as a
	// command line or a label.
	for _, off := range disabled {
		if regexp.MustCompile(`(?m)^[^#]*\b` + off + `\b`).Match(b) {
			t.Errorf("%s names %s outside a comment", composeFile, off)
		}
	}
}

// environmentNames lists the names a service's environment sets, in either
// of compose's forms: a map, or a list of NAME=value.
func environmentNames(v any) []string {
	var out []string
	switch e := v.(type) {
	case map[string]any:
		for k := range e {
			out = append(out, k)
		}
	case []any:
		for _, item := range e {
			if s, ok := item.(string); ok {
				name, _, _ := strings.Cut(s, "=")
				out = append(out, strings.TrimSpace(name))
			}
		}
	}
	return out
}

// envFiles lists the paths a service's env_file names, in any of compose's
// forms: a string, a list of strings, or a list of {path, required}.
func envFiles(v any) []string {
	var out []string
	switch e := v.(type) {
	case string:
		out = append(out, e)
	case []any:
		for _, item := range e {
			switch f := item.(type) {
			case string:
				out = append(out, f)
			case map[string]any:
				if p, ok := f["path"].(string); ok {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// TestAppYAMLDeclaresNoCapability checks that app.yaml declares no teams,
// no team column, no shared baseline, no noticeboard events and no
// resources. Each would change what the app requires at start-up: teams
// refuses to start without GATEWAY_SENDS_TEAM=true and
// GATEWAY_ASSERTION=enforce.
func TestAppYAMLDeclaresNoCapability(t *testing.T) {
	m, err := Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if m.Teams != nil {
		t.Error("app.yaml declares teams")
	}
	for _, r := range m.Records {
		if r.Team != "" || r.Baseline {
			t.Errorf("app.yaml: records %s names a team column or a baseline", r.Table)
		}
	}
	if len(m.Events) != 0 {
		t.Errorf("app.yaml declares events %v", m.Events)
	}
	if len(m.Resources) != 0 {
		t.Errorf("app.yaml declares resources %v", m.Resources)
	}
}

// TestCaddyReachesNoInternalPath checks that the generated Caddy snippet
// names neither the coordinator's paths nor its listener, so the internal
// listener stays off the proxy.
func TestCaddyReachesNoInternalPath(t *testing.T) {
	b, err := os.ReadFile(caddyFile)
	if os.IsNotExist(err) {
		t.Skip("the app has no website, so it has no snippet")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"/_kit", ":8081"} {
		if strings.Contains(string(b), s) {
			t.Errorf("%s names %s; the coordinator's listener is reached only on the server's internal network", caddyFile, s)
		}
	}
}
