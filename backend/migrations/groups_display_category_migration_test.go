package migrations

import (
	"io/fs"
	"strings"
	"testing"
)

func TestMigration905GroupsDisplayCategory(t *testing.T) {
	const name = "905_groups_display_category.sql"

	raw, err := fs.ReadFile(FS, name)
	if err != nil {
		t.Fatalf("expected migration %s to exist in embedded FS: %v", name, err)
	}
	content := string(raw)

	if !containsActiveLockTimeout(content) {
		t.Fatalf("migration %s must contain an active SET LOCAL lock_timeout statement", name)
	}
	if !strings.Contains(content, "ALTER TABLE groups") {
		t.Fatalf("migration %s must alter groups table", name)
	}
	if !strings.Contains(content, "ADD COLUMN IF NOT EXISTS display_category VARCHAR(32) NOT NULL DEFAULT '';") {
		t.Fatalf("migration %s must add display_category VARCHAR(32) NOT NULL DEFAULT '' column", name)
	}
	if violations := validateNewMigrations(FS, migrationGuardBaseline); len(violations) > 0 {
		t.Fatalf("migration guard violations:\n- %s", strings.Join(violations, "\n- "))
	}
}
