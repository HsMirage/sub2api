package migrations

import (
	"io/fs"
	"strings"
	"testing"
)

func TestMigration906SubsiteDocSettings(t *testing.T) {
	const name = "906_subsite_doc_settings.sql"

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
	if !strings.Contains(content, "ADD COLUMN IF NOT EXISTS doc_url VARCHAR(512) NOT NULL DEFAULT ''") {
		t.Fatalf("migration %s must add doc_url VARCHAR(512) column with empty default", name)
	}
	if !strings.Contains(content, "ADD COLUMN IF NOT EXISTS doc_content TEXT NOT NULL DEFAULT ''") {
		t.Fatalf("migration %s must add doc_content TEXT column with empty default", name)
	}
	if violations := validateNewMigrations(FS, migrationGuardBaseline); len(violations) > 0 {
		t.Fatalf("migration guard violations:\n- %s", strings.Join(violations, "\n- "))
	}
}
