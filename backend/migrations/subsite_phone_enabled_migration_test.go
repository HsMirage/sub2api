package migrations

import (
	"io/fs"
	"strings"
	"testing"
)

func TestMigration903SubsitePhoneEnabled(t *testing.T) {
	const name = "903_subsite_phone_enabled.sql"

	raw, err := fs.ReadFile(FS, name)
	if err != nil {
		t.Fatalf("expected migration %s to exist in embedded FS: %v", name, err)
	}
	content := string(raw)

	if !containsActiveLockTimeout(content) {
		t.Fatalf("migration %s must contain an active SET LOCAL lock_timeout statement", name)
	}
	if !strings.Contains(content, "ALTER TABLE subsites") {
		t.Fatalf("migration %s must alter subsites table", name)
	}
	if !strings.Contains(content, "ADD COLUMN IF NOT EXISTS phone_enabled BOOLEAN NOT NULL DEFAULT TRUE") {
		t.Fatalf("migration %s must add phone_enabled BOOLEAN column with TRUE default", name)
	}
	if violations := validateNewMigrations(FS, migrationGuardBaseline); len(violations) > 0 {
		t.Fatalf("migration guard violations:\n- %s", strings.Join(violations, "\n- "))
	}
}
