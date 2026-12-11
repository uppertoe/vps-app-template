// Package headless is a demonstration service: a signed HTTP API that stores
// readings, and a daily digest of them, started only when service.yaml asks
// for them. It carries no templates, styles, fonts or scripts.
package headless

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/uppertoe/vps-app-kit/manifest"

	"github.com/uppertoe/vps-app-template/internal/sched"
)

//go:embed app.yaml
var manifestYAML []byte

//go:embed service.yaml
var serviceYAML []byte

//go:embed migrations/*.sql
var migrations embed.FS

// Migrations is the service's schema.
func Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

// Manifest parses app.yaml with the kit's own parser.
func Manifest() (*manifest.Manifest, error) { return manifest.Parse(manifestYAML) }

// The capabilities a service may have.
const (
	CapAPI      = "api"
	CapSchedule = "schedule"
)

// Decl is service.yaml.
type Decl struct {
	Capabilities []string       `yaml:"capabilities"`
	Schedules    []ScheduleDecl `yaml:"schedules"`
}

// ScheduleDecl declares one schedule.
type ScheduleDecl struct {
	Name       string `yaml:"name"`
	At         string `yaml:"at"`
	Zone       string `yaml:"zone"`
	Every      string `yaml:"every"`
	Missed     string `yaml:"missed"`
	MaxCatchUp string `yaml:"max_catch_up"`
	Overlap    string `yaml:"overlap"`
	Attempts   int    `yaml:"attempts"`
}

// Has reports whether the service has the capability.
func (s Decl) Has(c string) bool {
	for _, x := range s.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

// ParseService reads service.yaml strictly: an unknown key is an error, and
// so is a schedule without the capability, or the capability without one.
func ParseService(b []byte) (Decl, error) {
	var s Decl
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("service.yaml: %w", err)
	}
	for _, c := range s.Capabilities {
		if c != CapAPI && c != CapSchedule {
			return s, fmt.Errorf("service.yaml: unknown capability %q (api or schedule)", c)
		}
	}
	if len(s.Capabilities) == 0 {
		return s, fmt.Errorf("service.yaml: list at least one capability")
	}
	if s.Has(CapSchedule) != (len(s.Schedules) > 0) {
		return s, fmt.Errorf("service.yaml: the schedule capability and the schedules list go together")
	}
	return s, nil
}

// Load reads the embedded service.yaml.
func Load() (Decl, error) { return ParseService(serviceYAML) }

// Rule builds the declaration's rule.
func (d ScheduleDecl) Rule() (sched.Rule, error) {
	switch {
	case d.At != "" && d.Every != "":
		return nil, fmt.Errorf("schedule %s: give at or every, not both", d.Name)
	case d.At != "":
		return sched.NewDaily(d.At, d.Zone)
	case d.Every != "":
		iv, err := time.ParseDuration(d.Every)
		if err != nil || iv < time.Minute {
			return nil, fmt.Errorf("schedule %s: every must be a duration of a minute or more", d.Name)
		}
		return sched.Every{Interval: iv}, nil
	}
	return nil, fmt.Errorf("schedule %s: give at (with a zone) or every", d.Name)
}

// Apply fills a Spec's policy from the declaration.
func (d ScheduleDecl) Apply(sp *sched.Spec) error {
	r, err := d.Rule()
	if err != nil {
		return err
	}
	sp.Name, sp.Rule = d.Name, r
	sp.Missed, sp.Overlap, sp.Attempts = sched.Missed(d.Missed), sched.Overlap(d.Overlap), d.Attempts
	if d.MaxCatchUp != "" {
		if sp.MaxCatchUp, err = time.ParseDuration(d.MaxCatchUp); err != nil {
			return fmt.Errorf("schedule %s: max_catch_up: %w", d.Name, err)
		}
	}
	return nil
}
