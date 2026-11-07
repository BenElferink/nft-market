package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQualificationArguments(t *testing.T) {
	id := "b3ff93f0-bb6a-41b8-a0b1-299c4bd8383a"
	for _, tc := range []struct {
		args []string
		want string
		ok   bool
	}{
		{nil, "", true}, {[]string{"--qualification", id}, id, true},
		{[]string{"--force"}, "", false}, {[]string{id}, "", false},
		{[]string{"--qualification"}, "", false}, {[]string{"--qualification", id, "extra"}, "", false},
		{[]string{"--qualification=" + id}, "", false}, {[]string{"--qualification", "B3FF93F0-BB6A-41B8-A0B1-299C4BD8383A"}, "", false},
		{[]string{"--qualification", "b3ff93f0bb6a41b8a0b1299c4bd8383a"}, "", false},
		{[]string{"--qualification", "00000000-0000-0000-0000-000000000000"}, "", false},
		{[]string{"--qualification", "../../escape"}, "", false},
	} {
		got, err := qualificationArgument(tc.args)
		if (err == nil) != tc.ok || got != tc.want {
			t.Fatalf("arguments %q: got %q, err %v", tc.args, got, err)
		}
	}
}
func TestQualificationCannotReconstruct(t *testing.T) {
	before := os.Args
	defer func() { os.Args = before }()
	os.Args = []string{"dbbackup", "--qualification", "b3ff93f0-bb6a-41b8-a0b1-299c4bd8383a"}
	t.Setenv("BACKUP_RESTORE_LOCATOR_FILE", "/must-not-be-read")
	if err := run(); err == nil || err.Error() != "qualification cannot reconstruct a backup" {
		t.Fatal(err)
	}
}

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
