package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPinataGatewayTokenRemainsPrivate(t *testing.T) {
	cleanEnv(t)
	t.Setenv("PINATA_GATEWAY_TOKEN", "  private-test-key  ")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.PinataGatewayToken != "private-test-key" {
		t.Fatal("private key not loaded")
	}
	public, err := json.Marshal(c.Public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "private-test-key") || strings.Contains(string(public), "pinata") {
		t.Fatal("private gateway configuration leaked")
	}
}
