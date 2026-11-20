package config

import (
	"errors"
	"os"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/nftcdn"
)

// loadMediaCDN reads the nftcdn account key. An unset or empty value leaves the image
// proxy off on mainnet. Errors are constant: the value is never reflected.
func (c *Config) loadMediaCDN() error {
	value := os.Getenv("NFTCDN_KEY")
	if value == "" {
		return nil
	}
	// Set but blank after trimming is a mistake, not "off".
	key, err := nftcdn.DecodeKey(strings.TrimSpace(value))
	if err != nil || c.Public.Network != "mainnet" {
		return errors.New("NFTCDN_KEY is invalid or not allowed for this network")
	}
	c.NFTCDNKey = key
	return nil
}
