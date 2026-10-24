package config

import "testing"

func TestArchiveConfigurationDefaultsOffAndFailsClosed(t *testing.T) {
	names := []string{"EVIDENCE_ARCHIVE_ENABLED", "EVIDENCE_ARCHIVE_EVICTION_ENABLED", "EVIDENCE_ARCHIVE_BUCKET", "EVIDENCE_ARCHIVE_PREFIX"}
	for _, name := range names {
		t.Setenv(name, "")
	}
	c, err := LoadArchive("mainnet")
	if err != nil || c.Enabled || c.EvictionEnabled {
		t.Fatal(c, err)
	}
	t.Setenv("EVIDENCE_ARCHIVE_EVICTION_ENABLED", "true")
	if _, err = LoadArchive("mainnet"); err == nil {
		t.Fatal("eviction enabled without verified read-through")
	}
	t.Setenv("EVIDENCE_ARCHIVE_EVICTION_ENABLED", "false")
	t.Setenv("EVIDENCE_ARCHIVE_ENABLED", "true")
	if _, err = LoadArchive("mainnet"); err == nil {
		t.Fatal("missing private target accepted")
	}
	t.Setenv("EVIDENCE_ARCHIVE_BUCKET", "private-evidence-test")
	t.Setenv("EVIDENCE_ARCHIVE_PREFIX", "evidence/")
	if c, err = LoadArchive("mainnet"); err != nil || !c.Enabled || c.EvictionEnabled {
		t.Fatal(c, err)
	}
	for _, prefix := range []string{"../", "http://other/", "/absolute/"} {
		t.Setenv("EVIDENCE_ARCHIVE_PREFIX", prefix)
		if _, err = LoadArchive("mainnet"); err == nil {
			t.Fatal("invalid prefix", prefix)
		}
	}
	t.Setenv("EVIDENCE_ARCHIVE_ENABLED", "yes")
	if _, err = LoadArchive("mainnet"); err == nil {
		t.Fatal("ambiguous enablement")
	}
}
