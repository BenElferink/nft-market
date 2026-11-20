package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A synthetic 32-byte value, not a real credential.
const testNFTCDNKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func TestNFTCDNKeyOffWhenEmptyAndBlankIsRefused(t *testing.T) {
	cleanEnv(t)
	t.Setenv("NFTCDN_KEY", "")
	if c, err := Load(); err != nil || len(c.NFTCDNKey) != 0 {
		t.Fatalf("empty: key=%d err=%v", len(c.NFTCDNKey), err)
	}
	for _, value := range []string{" ", "  \n\t"} {
		t.Setenv("NFTCDN_KEY", value)
		if _, err := Load(); err == nil {
			t.Fatalf("blank %q accepted", value)
		}
	}
	// A blank value is refused on every role, including through the Render gate.
	cleanRenderEnv(t)
	t.Setenv("NFTCDN_KEY", " ")
	for _, command := range []string{"api", "broker", "fee-authorizer", "baseline", "backup", "operator"} {
		if _, err := load(command); err == nil {
			t.Errorf("%s loaded a blank key", command)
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
	for _, command := range []string{"broker", "fee-authorizer", "baseline", "backup", "operator"} {
		err := (&Config{HistorySource: "adder"}).ConfigureRuntime(command)
		if err == nil {
			t.Fatalf("%s accepted NFTCDN_KEY", command)
		}
		if strings.Contains(err.Error(), testNFTCDNKey) {
			t.Fatal("refusal reflects the key")
		}
	}
}
