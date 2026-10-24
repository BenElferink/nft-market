package config

import (
	"errors"
	"os"

	"github.com/benelferink/nft-market/backend/internal/archive"
)

type Archive struct {
	Enabled, EvictionEnabled bool
	Bucket, Prefix, Network  string
}

func LoadArchive(network string) (Archive, error) {
	c := Archive{Network: network, Bucket: os.Getenv("EVIDENCE_ARCHIVE_BUCKET"), Prefix: os.Getenv("EVIDENCE_ARCHIVE_PREFIX")}
	for _, v := range []struct {
		name   string
		target *bool
	}{{"EVIDENCE_ARCHIVE_ENABLED", &c.Enabled}, {"EVIDENCE_ARCHIVE_EVICTION_ENABLED", &c.EvictionEnabled}} {
		switch os.Getenv(v.name) {
		case "", "false":
		case "true":
			*v.target = true
		default:
			return c, errors.New(v.name + " must be true or false")
		}
	}
	if c.EvictionEnabled && !c.Enabled {
		return c, errors.New("archive eviction requires enabled verified read-through")
	}
	if c.Enabled {
		if err := (archive.Policy{Bucket: c.Bucket, Prefix: c.Prefix, Network: c.Network}).Validate(); err != nil {
			return c, err
		}
	}
	return c, nil
}
