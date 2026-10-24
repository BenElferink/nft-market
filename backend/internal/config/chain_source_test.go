package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdderSourceRequiresExplicitCapabilityAndExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "adder-bridge")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	base := Config{HistorySource: "adder", AdderBridgePath: path, UTxORPCURL: "https://provider.example", UTxORPCKeyHeader: "dmtr-api-key", UTxORPCOriginalCBOR: true, UTxORPCMeteringVerified: true}
	if err := ValidateChainSource(&base); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"cbor", "metering", "relative", "missing", "directory", "userinfo", "query", "fragment", "plain-http", "header-name", "header-value"} {
		t.Run(kind, func(t *testing.T) {
			c := base
			switch kind {
			case "cbor":
				c.UTxORPCOriginalCBOR = false
			case "metering":
				c.UTxORPCMeteringVerified = false
			case "relative":
				c.AdderBridgePath = "./bridge"
			case "missing":
				c.AdderBridgePath = path + "missing"
			case "directory":
				c.AdderBridgePath = filepath.Dir(path)
			case "userinfo":
				c.UTxORPCURL = "https://secret@provider.example"
			case "query":
				c.UTxORPCURL += "?api-key=secret"
			case "fragment":
				c.UTxORPCURL += "#secret"
			case "plain-http":
				c.UTxORPCURL = "http://provider.example"
			case "header-name":
				c.UTxORPCKeyHeader = "invalid header"
			case "header-value":
				c.UTxORPCKey = "secret\r\nHost: evil"
			}
			if ValidateChainSource(&c) == nil {
				t.Fatal("invalid source configuration admitted")
			}
		})
	}
	legacy := Config{HistorySource: "ogmios"}
	if err := ValidateChainSource(&legacy); err != nil {
		t.Fatal("default requires new source", err)
	}
}
