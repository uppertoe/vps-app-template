package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	t.Setenv("PUBLIC_URL", "https://starter.example.org/")
	t.Setenv("TIME_ZONE", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicURL != "https://starter.example.org" || c.AuthURL != "https://auth.example.org" {
		t.Fatalf("%+v", c)
	}
	if c.Zone.String() != "UTC" {
		t.Fatalf("the zone without TIME_ZONE is %v, want UTC", c.Zone)
	}
	t.Setenv("TIME_ZONE", "Australia/Melbourne")
	if c, err := Load(); err != nil || c.Zone.String() != "Australia/Melbourne" {
		t.Fatalf("TIME_ZONE: %v %v", c.Zone, err)
	}
}

func TestZone(t *testing.T) {
	for _, name := range []string{"UTC", "Australia/Melbourne", "Europe/London", " Pacific/Auckland "} {
		if z, err := Zone(name); err != nil || z.String() != strings.TrimSpace(name) {
			t.Errorf("Zone(%q) = %v, %v", name, z, err)
		}
	}
	for _, name := range []string{"", "Local", "Australia/Nowhere", "Melbourne", "AEST", "../../etc/passwd"} {
		if _, err := Zone(name); err == nil {
			t.Errorf("Zone(%q) accepted", name)
		} else if !strings.Contains(err.Error(), "Australia/Melbourne") {
			t.Errorf("Zone(%q): the refusal gives no example: %v", name, err)
		}
	}
}

// Without TIME_ZONE the app runs in UTC and logs exactly one warning, which
// names the setting; with it, the app logs none.
func TestZoneUnsetWarning(t *testing.T) {
	t.Setenv("PUBLIC_URL", "https://starter.example.org")
	for _, v := range []string{"", "   "} {
		t.Setenv("TIME_ZONE", v)
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.Zone.String() != "UTC" || !c.ZoneUnset {
			t.Fatalf("TIME_ZONE=%q: zone %v, unset %v", v, c.Zone, c.ZoneUnset)
		}
		if w := c.Warnings(); len(w) != 1 || w[0] != ZoneUnsetWarning || !strings.Contains(w[0], "TIME_ZONE") {
			t.Fatalf("TIME_ZONE=%q: warnings %q", v, w)
		}
	}
	for _, v := range []string{"UTC", "Australia/Melbourne"} {
		t.Setenv("TIME_ZONE", v)
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.ZoneUnset || len(c.Warnings()) != 0 {
			t.Fatalf("TIME_ZONE=%s: unset %v, warnings %q", v, c.ZoneUnset, c.Warnings())
		}
	}
}

func TestRefusals(t *testing.T) {
	cases := map[string]map[string]string{
		"no public url":        {"PUBLIC_URL": ""},
		"placeholder":          {"PUBLIC_URL": "https://x.example.org", "EMAIL_BACKEND": "smtp", "SMTP_HOST": "h", "SMTP_USER": "u", "SMTP_PASS": "CHANGE_ME"},
		"smtp missing":         {"PUBLIC_URL": "https://x.example.org", "EMAIL_BACKEND": "smtp"},
		"bad backend":          {"PUBLIC_URL": "https://x.example.org", "EMAIL_BACKEND": "carrier-pigeon"},
		"bad from":             {"PUBLIC_URL": "http://127.0.0.1:8080", "EMAIL_BACKEND": "log", "EMAIL_FROM": "not an address"},
		"http on a server":     {"PUBLIC_URL": "http://starter.example.org"},
		"path":                 {"PUBLIC_URL": "https://starter.example.org/app"},
		"credentials":          {"PUBLIC_URL": "https://u:p@starter.example.org"},
		"query":                {"PUBLIC_URL": "https://starter.example.org/?x=1"},
		"log mail on a server": {"PUBLIC_URL": "https://starter.example.org", "EMAIL_BACKEND": "log", "EMAIL_FROM": "A <a@example.org>"},
		"unknown zone":         {"PUBLIC_URL": "https://starter.example.org", "TIME_ZONE": "Australia/Nowhere"},
		"server's own zone":    {"PUBLIC_URL": "https://starter.example.org", "TIME_ZONE": "Local"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			if _, err := Load(); err == nil {
				t.Fatal("accepted")
			} else if name == "placeholder" && !strings.Contains(err.Error(), "SMTP_PASS") {
				t.Fatalf("error does not name the setting: %v", err)
			}
		})
	}
}

func TestLocalDevelopment(t *testing.T) {
	t.Setenv("PUBLIC_URL", "http://127.0.0.1:8080")
	t.Setenv("EMAIL_BACKEND", "log")
	t.Setenv("EMAIL_FROM", "Dev <dev@example.org>")
	if _, err := Load(); err != nil {
		t.Fatalf("local development settings refused: %v", err)
	}
}
