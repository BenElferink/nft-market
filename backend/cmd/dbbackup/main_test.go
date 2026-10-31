package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReconstructionRejectsMalformedLocatorBeforeCredentials(t *testing.T) {
	t.Setenv("BACKUP_RESTORE_OUTPUT_FILE", filepath.Join(t.TempDir(), "restore.dump"))
	for _, body := range []string{`{}`, `{"bucket":"private","key":"database/x","versionId":"null","sha256":"a","size":1}`, `{"extra":"unknown"}`} {
		path := filepath.Join(t.TempDir(), "locator.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("BACKUP_RESTORE_LOCATOR_FILE", path)
		if err := reconstruct(); err == nil || err.Error() != "invalid restore locator" {
			t.Fatal("invalid locator boundary", err)
		}
	}
}
func TestBackupRejectsArguments(t *testing.T) {
	previous := os.Args
	defer func() { os.Args = previous }()
	os.Args = []string{"dbbackup", "unexpected"}
	if err := run(); err == nil {
		t.Fatal("unexpected argument accepted")
	}
}
