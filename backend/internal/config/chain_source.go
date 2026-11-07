package config

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// ValidateChainSource refuses unqualified native endpoints. These flags record the
// operator's target-specific capability/metering receipts; defaults never enable
// a source or assert production qualification.
func ValidateChainSource(c *Config) error {
	if c.HistorySource != "adder" {
		return nil
	}
	if !c.UTxORPCOriginalCBOR || !c.UTxORPCMeteringVerified {
		return errors.New("Adder requires original-CBOR and stream-metering qualification")
	}
	return ValidateChainSourceEndpoint(c)
}

// ValidateChainSourceEndpoint checks transport inputs only. It grants no source
// qualification; production callers must use ValidateChainSource instead.
func ValidateChainSourceEndpoint(c *Config) error {
	u, err := url.Parse(c.UTxORPCURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && Loopback(u.Hostname()))) {
		return errors.New("invalid UTXORPC_URL")
	}
	if !filepath.IsAbs(c.AdderBridgePath) {
		return errors.New("ADDER_BRIDGE_PATH must be an absolute executable path")
	}
	f, err := os.Stat(c.AdderBridgePath)
	if err != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0111 == 0 {
		return errors.New("ADDER_BRIDGE_PATH is not an executable regular file")
	}
	if !httpguts.ValidHeaderFieldName(c.UTxORPCKeyHeader) || !httpguts.ValidHeaderFieldValue(c.UTxORPCKey) || strings.ContainsAny(c.UTxORPCKey, "\r\n") {
		return errors.New("invalid UTXORPC credential header")
	}
	return nil
}
