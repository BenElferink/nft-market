package main

import (
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

const ownerURLFile = "/etc/secrets/database-owner.url"
const upgradeDatabase = "dpg-dbiv2bcs728c738d67f0-a"

// This fixed file is consumed only by the named owner upgrade command. Runtime
// configuration and database pools never resolve an owner secret file.
func upgradeOwnerURL(c config.Config) (string, error) {
	if os.Getenv("DATABASE_OWNER_URL_FILE") != ownerURLFile || c.DatabaseURL != "" || c.Runtime.Platform != config.RuntimeRender || c.Runtime.Mode != config.DatabaseRenderTLS || c.DatabaseServerName != upgradeDatabase || c.Public.Network != "mainnet" {
		return "", errors.New("fixed owner upgrade configuration required")
	}
	return readUpgradeOwnerURL("/etc/secrets")
}

func readUpgradeOwnerURL(mount string) (string, error) {
	refused := errors.New("owner upgrade secret unavailable or invalid")
	root, err := os.OpenRoot(mount)
	if err != nil {
		return "", refused
	}
	defer root.Close()
	// Root.Open follows Render's relative projected-secret symlink but cannot escape.
	file, err := root.OpenFile(filepath.Base(ownerURLFile), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", refused
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > 8192 {
		return "", refused
	}
	raw, err := io.ReadAll(io.LimitReader(file, 8193))
	if err != nil || len(raw) == 0 || len(raw) > 8192 {
		return "", refused
	}
	value := strings.TrimSuffix(string(raw), "\n")
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "postgresql" && u.Scheme != "postgres" || u.Hostname() != upgradeDatabase || (u.Port() != "" && u.Port() != "5432") || u.Path != "/aggro" || u.User == nil || u.User.Username() != "aggro_owner" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", refused
	}
	password, ok := u.User.Password()
	if !ok || password == "" {
		return "", refused
	}
	return value, nil
}

// Deadline is public admission metadata, never a reusable standing authority.
func upgradeDeadline(now time.Time) (time.Time, error) {
	raw := os.Getenv("DATABASE_UPGRADE_DEADLINE_UNIX")
	unix, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || strconv.FormatInt(unix, 10) != raw {
		return time.Time{}, errors.New("bounded upgrade deadline required")
	}
	deadline := time.Unix(unix, 0)
	if !deadline.After(now) || deadline.After(now.Add(30*time.Minute)) {
		return time.Time{}, errors.New("bounded upgrade deadline required")
	}
	return deadline, nil
}
