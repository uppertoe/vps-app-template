package store

import (
	"testing"

	"github.com/uppertoe/vps-app-kit/testkit"
)

// TestMigrationsKeepData runs each migration against a database that
// already holds rows, and fails when one loses them. A migration meant to
// destroy data carries a destroys-data line, and the decisions log in
// design-docs/_index.md names it; AGENTS.md says how.
func TestMigrationsKeepData(t *testing.T) {
	testkit.Migrations(t, Migrations(), testkit.MigrationOptions{
		Decisions: "../../design-docs/_index.md",
	})
}
