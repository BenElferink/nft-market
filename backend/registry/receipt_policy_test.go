package registry

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFeeAuthorizationHistory(t *testing.T) {
	key := strings.Repeat("ab", 28)
	document := func(keys any) []byte {
		raw, err := json.Marshal(map[string]any{"version": 1, "networks": map[string]any{"mainnet": keys, "preprod": []string{}, "preview": []string{}}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	history, err := parseFeeAuthorizationHistory(document([]string{key}))
	if err != nil || len(history["mainnet"]) != 1 || history["mainnet"][0] != key || len(history["preprod"]) != 0 {
		t.Fatalf("reviewed keys were not network scoped: %v %v", history, err)
	}
	for name, raw := range map[string][]byte{
		"malformed":       []byte("{"),
		"version":         []byte(`{"version":2,"networks":{"mainnet":[],"preprod":[],"preview":[]}}`),
		"missing network": []byte(`{"version":1,"networks":{"mainnet":[],"preprod":[]}}`),
		"unknown network": []byte(`{"version":1,"networks":{"mainnet":[],"preprod":[],"other":[]}}`),
		"unknown field":   []byte(`{"version":1,"networks":{"mainnet":[],"preprod":[],"preview":[]},"key":"unreviewed"}`),
		"short key":       document([]string{"ab"}),
		"uppercase key":   document([]string{strings.ToUpper(key)}),
		"duplicate":       document([]string{key, key}),
		"null keys":       document(nil),
		"trailing data":   append(document([]string{key}), []byte(` {}`)...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseFeeAuthorizationHistory(raw); err == nil {
				t.Fatal("accepted invalid reviewed history")
			}
		})
	}
}

func TestCompiledFeeAuthorizationHistory(t *testing.T) {
	history, err := parseFeeAuthorizationHistory(feeAuthorizationHistory)
	if err != nil {
		t.Fatal(err)
	}
	for _, network := range []string{"mainnet", "preprod", "preview", "unknown"} {
		keys := FeeAuthorizationKeys(network)
		if len(keys) != len(history[network]) {
			t.Fatalf("compiled history differs for %s", network)
		}
		for i, key := range keys {
			if key != history[network][i] {
				t.Fatalf("compiled history key differs for %s", network)
			}
		}
		if len(keys) > 0 {
			keys[0] = "caller mutation"
			if FeeAuthorizationKeys(network)[0] != history[network][0] {
				t.Fatal("caller mutated the reviewed archive")
			}
		}
	}
}
