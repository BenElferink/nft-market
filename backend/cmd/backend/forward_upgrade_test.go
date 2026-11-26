package main

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/config"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestUpgradeOwnerFileIsFixedBoundedAndPrivate(t *testing.T) {
	const good = "postgresql://aggro_owner:leak-canary@dpg-dbiv2bcs728c738d67f0-a/aggro"
	for _, tc := range []struct {
		name, value string
		mode        os.FileMode
		valid       bool
	}{
		{"readable platform file", good, 0644, true}, {"newline", good + "\n", 0600, true},
		{"wrong host", strings.Replace(good, "dpg-dbiv2bcs728c738d67f0-a", "external.example", 1), 0600, false},
		{"wrong owner", strings.Replace(good, "aggro_owner", "aggro_api", 1), 0600, false},
		{"query override", good + "?sslmode=disable", 0600, false}, {"wrong database", good + "x", 0600, false},
		{"empty password", strings.Replace(good, ":leak-canary", "", 1), 0600, false},
		{"oversize", strings.Repeat("leak-canary", 1000), 0600, false},
		{"writable", good, 0666, false}, {"empty", "", 0600, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "database-owner.url")
			if err := os.WriteFile(p, []byte(tc.value), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, tc.mode); err != nil {
				t.Fatal(err)
			}
			got, err := readUpgradeOwnerURL(root)
			if tc.valid {
				if err != nil || got != good {
					t.Fatal("valid owner file rejected", err)
				}
			} else if err == nil || got != "" || strings.Contains(err.Error(), "leak-canary") {
				t.Fatal("invalid file accepted or leaked")
			}
		})
	}
	for _, kind := range []string{"directory", "fifo", "escape", "projected"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "database-owner.url")
			switch kind {
			case "directory":
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(p, 0600); err != nil {
					t.Fatal(err)
				}
			case "escape":
				outside := filepath.Join(t.TempDir(), "secret")
				os.WriteFile(outside, []byte(good), 0600)
				if err := os.Symlink(outside, p); err != nil {
					t.Fatal(err)
				}
			case "projected":
				os.Mkdir(filepath.Join(root, "..data"), 0700)
				os.WriteFile(filepath.Join(root, "..data", "url"), []byte(good), 0644)
				if err := os.Symlink("..data/url", p); err != nil {
					t.Fatal(err)
				}
			}
			got, err := readUpgradeOwnerURL(root)
			if kind == "projected" {
				if err != nil || got != good {
					t.Fatal(err)
				}
			} else if err == nil || got != "" {
				t.Fatal("nonregular or escaping file accepted")
			}
		})
	}
}
func TestUpgradeDeadlineAdmission(t *testing.T) {
	now := time.Unix(2000000000, 0)
	for _, raw := range []string{"", "leak-canary", "2000000000", "1999999999", "2000001801", "+2000000001", "02000000001"} {
		t.Setenv("DATABASE_UPGRADE_DEADLINE_UNIX", raw)
		if _, err := upgradeDeadline(now); err == nil || strings.Contains(err.Error(), raw) && raw != "" {
			t.Fatal("invalid deadline accepted or reflected", raw)
		}
	}
	for _, delta := range []int64{1, 1200, 1800} {
		t.Setenv("DATABASE_UPGRADE_DEADLINE_UNIX", strconv.FormatInt(now.Unix()+delta, 10))
		if _, err := upgradeDeadline(now); err != nil {
			t.Fatal(err)
		}
	}
}
func TestUpgradeCommandRejectsConflictingInputsBeforeConnection(t *testing.T) {
	t.Setenv("DATABASE_OWNER_URL_FILE", ownerURLFile)
	c := config.Config{DatabaseURL: "postgresql://leak-canary@localhost/unused"}
	for _, args := range [][]string{{"upgrade-provider-recovery-v1"}, {"upgrade-provider-recovery-v1", "arbitrary.sql"}, {"install-collection-trait-facets-v1"}, {"install-collection-trait-facets-v1", "arbitrary.sql"}, {"install-metadata-datum-index-v1"}, {"install-metadata-datum-index-v1", "arbitrary.sql"}, {"upgrade-retire-console-v1"}, {"upgrade-retire-console-v1", "arbitrary.sql"}, {"check-retire-console-v1"}, {"check-retire-console-v1", "arbitrary.sql"}, {"provision-retired-console-group-v1"}, {"provision-retired-console-group-v1", "arbitrary.sql"}, {"upgrade-utxorpc-reclaim-v1"}, {"upgrade-utxorpc-reclaim-v1", "arbitrary.sql"}, {"revert-utxorpc-reclaim-v1"}, {"revert-utxorpc-reclaim-v1", "arbitrary.sql"}, {assetsDeskIndexInstall}, {assetsDeskIndexInstall, "arbitrary.sql"}, {assetImageIndexInstall}, {assetImageIndexInstall, "arbitrary.sql"}, {"maintenance-status"}} {
		err := runOperator(context.Background(), c, args)
		if err == nil || strings.Contains(err.Error(), "leak-canary") {
			t.Fatal("conflicting owner inputs accepted or leaked")
		}
	}
}

// The desk index build (#267) outlasts the fixed window, so it is an ordinary
// owner operator command: no owner URL file, no deadline, and no arguments.
func TestAssetsDeskIndexInstallIsNotAFixedUpgrade(t *testing.T) {
	// The latest-mint media index (#257) is built the same way.
	for _, name := range []string{assetsDeskIndexInstall, assetImageIndexInstall} {
		if fixedUpgrade(name) {
			t.Fatal("index build would be cut at the fixed 56 s window", name)
		}
		c := config.Config{DatabaseURL: "postgresql://leak-canary@localhost/unused"}
		err := runOperator(context.Background(), c, []string{name, "--force"})
		if err == nil || !strings.Contains(err.Error(), "accepts no arguments") {
			t.Fatal("arguments accepted", name, err)
		}
	}
}
