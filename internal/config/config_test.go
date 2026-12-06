package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	t.Setenv("PUBLIC_URL", "https://starter.example.org/")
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
