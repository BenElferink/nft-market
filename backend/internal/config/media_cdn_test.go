package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A synthetic 32-byte value, not a real credential.
const testNFTCDNKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func TestNFTCDNKeyOffWhenEmptyOrWhitespace(t *testing.T) {
	for _, value := range []string{"", "  \n\t"} {
		cleanEnv(t)
		t.Setenv("NFTCDN_KEY", value)
		c, err := Load()
		if err != nil || len(c.NFTCDNKey) != 0 {
			t.Fatalf("%q: key=%d err=%v", value, len(c.NFTCDNKey), err)
		}
	}
}

func TestNFTCDNKeyAcceptedOnMainnetOnlyAndNeverPrinted(t *testing.T) {
	cleanEnv(t)
	t.Setenv("NFTCDN_KEY", " "+testNFTCDNKey+"\n")
	c, err := Load()
	if err != nil || len(c.NFTCDNKey) != 32 {
		t.Fatalf("valid key rejected: %v", err)
	}
	out := fmt.Sprintf("%v %+v %#v", c.NFTCDNKey, c, c)
	j, _ := json.Marshal(c)
	if strings.Contains(out+string(j), testNFTCDNKey) || strings.Contains(out+string(j), "AAECAwQF") {
		t.Fatal("key reflected in formatted configuration")
	}
}

func TestNFTCDNKeyRefusals(t *testing.T) {
	for name, test := range map[string]struct{ key, network string }{
		"not base64":      {"not-base64!!", ""},
		"wrong length":    {"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8A", ""},
		"unpadded":        {strings.TrimRight(testNFTCDNKey, "="), ""},
		"url alphabet":    {strings.NewReplacer("+", "-", "/", "_").Replace("+/+/" + testNFTCDNKey[4:]), ""},
		"short":           {"AAEC", ""},
		"preprod network": {testNFTCDNKey, "preprod"},
		"preview network": {testNFTCDNKey, "preview"},
	} {
		t.Run(name, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("NFTCDN_KEY", test.key)
			t.Setenv("NETWORK", test.network)
			_, err := Load()
			if err == nil {
				t.Fatal("unsafe NFTCDN_KEY accepted")
			}
			if strings.Contains(err.Error(), test.key) || strings.Contains(err.Error(), "AAEC") {
				t.Fatalf("error reflects the value: %v", err)
			}
		})
	}
}

func TestNFTCDNKeyIsAPIOnly(t *testing.T) {
	cleanRenderEnv(t)
	t.Setenv("NFTCDN_KEY", testNFTCDNKey)
	if err := (&Config{HistorySource: "adder"}).ConfigureRuntime("api"); err != nil {
		t.Fatalf("API refused its own key: %v", err)
	}
	for _, command := range []string{"broker", "fee-authorizer", "baseline", "backup"} {
		err := (&Config{HistorySource: "adder"}).ConfigureRuntime(command)
		if err == nil {
			t.Fatalf("%s accepted NFTCDN_KEY", command)
		}
		if strings.Contains(err.Error(), testNFTCDNKey) {
			t.Fatal("refusal reflects the key")
		}
	}
}
