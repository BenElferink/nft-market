package config

import (
	"errors"
	"os"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/nftcdn"
)

// loadMediaCDN reads the nftcdn account key. An empty value leaves the image
// proxy off on mainnet. Errors are constant: the value is never reflected.
func (c *Config) loadMediaCDN() error {
	raw := strings.TrimSpace(os.Getenv("NFTCDN_KEY"))
	if raw == "" {
		return nil
	}
	key, err := nftcdn.DecodeKey(raw)
	if err != nil || c.Public.Network != "mainnet" {
		return errors.New("NFTCDN_KEY is invalid or not allowed for this network")
	}
	c.NFTCDNKey = key
	return nil
}
