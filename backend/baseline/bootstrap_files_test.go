package baseline

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const fixturePassword = "synthetic_password_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func TestRenderProjectedPasswordFiles(t *testing.T) {
	for _, role := range []string{"api", "broker", "authorizer", "console", "backup"} {
		t.Run(role, func(t *testing.T) {
			mount := t.TempDir()
			version := filepath.Join(mount, "..2026_10_31")
			if err := os.Mkdir(version, 0700); err != nil {
				t.Fatal(err)
			}
			name := "baseline-" + role + ".password"
			if err := os.WriteFile(filepath.Join(version, name), []byte(fixturePassword+"\n"), 0640); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("..2026_10_31", filepath.Join(mount, "..data")); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(mount, name)
			if err := os.Symlink("..data/"+name, path); err != nil {
				t.Fatal(err)
			}
			got, err := readPasswordFileFromMount(path, mount, "render")
			if err != nil || got != fixturePassword {
				t.Fatal("valid projected password refused", err)
			}
			for _, platform := range []string{"", "legacy"} {
				if _, err := readPasswordFileFromMount(path, mount, platform); err == nil {
					t.Fatal("projection admitted outside Render")
				}
			}
			// Even the Render environment cannot enable projections at another mount.
			t.Setenv("RUNTIME_PLATFORM", "render")
			if _, err := readPasswordFile(path); err == nil {
				t.Fatal("generic symlink admitted")
			}
		})
	}
}

func TestRenderProjectedPasswordFilesRejectUnsafeTargets(t *testing.T) {
	for _, kind := range []string{"relative-escape", "absolute-escape", "absolute-inside", "intermediate-escape", "unknown-name", "alias-path", "loop", "directory", "fifo", "group-write", "other-write", "oversize", "invalid-password"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			mount := filepath.Join(base, "mount")
			if err := os.Mkdir(mount, 0700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(mount, "projected")
			outside := filepath.Join(base, "outside")
			if err := os.WriteFile(outside, []byte(fixturePassword), 0600); err != nil {
				t.Fatal(err)
			}
			mode, content := os.FileMode(0640), fixturePassword
			switch kind {
			case "group-write":
				mode = 0660
			case "other-write":
				mode = 0642
			case "oversize":
				content = strings.Repeat("a", 131)
			case "invalid-password":
				content = "bad password"
			}
			if kind == "directory" {
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			} else if kind == "fifo" {
				if err := syscall.Mkfifo(target, 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(target, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(target, mode); err != nil {
					t.Fatal(err)
				}
			}
			path, link := filepath.Join(mount, "baseline-api.password"), "projected"
			switch kind {
			case "relative-escape":
				link = "../outside"
			case "absolute-escape":
				link = outside
			case "absolute-inside":
				link = target
			case "intermediate-escape":
				if err := os.Symlink("..", filepath.Join(mount, "..data")); err != nil {
					t.Fatal(err)
				}
				link = "..data/outside"
			case "unknown-name":
				path = filepath.Join(mount, "arbitrary.password")
			case "loop":
				link = "baseline-api.password"
			}
			if err := os.Symlink(link, path); err != nil {
				t.Fatal(err)
			}
			if kind == "alias-path" {
				path = mount + "/./baseline-api.password"
			}
			if _, err := readPasswordFileFromMount(path, mount, "render"); err == nil || strings.Contains(err.Error(), fixturePassword) {
				t.Fatal("unsafe projection admitted or password exposed")
			}
		})
	}
}

func TestGenericPasswordFileRemainsSupported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(path, []byte(fixturePassword), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readPasswordFile(path)
	if err != nil || got != fixturePassword {
		t.Fatal("regular password refused", err)
	}
}
