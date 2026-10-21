package registry

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sync"
)

// feeAuthorizationHistory retains reviewed authorization keys after rotation so
// receipts from an earlier release remain recognizable protocol assets.
//
//go:embed fee-authorization-history.json
var feeAuthorizationHistory []byte

func parseFeeAuthorizationHistory(raw []byte) (map[string][]string, error) {
	var document struct {
		Version  int                 `json:"version"`
		Networks map[string][]string `json:"networks"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode fee authorization history: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF || document.Version != 1 || len(document.Networks) != 3 {
		return nil, fmt.Errorf("invalid fee authorization history version or networks")
	}
	keyPattern := regexp.MustCompile(`^[a-f0-9]{56}$`)
	for _, network := range []string{"mainnet", "preprod", "preview"} {
		keys, ok := document.Networks[network]
		if !ok || keys == nil {
			return nil, fmt.Errorf("missing fee authorization history for %s", network)
		}
		seen := map[string]bool{}
		for _, key := range keys {
			if !keyPattern.MatchString(key) || seen[key] {
				return nil, fmt.Errorf("invalid or duplicate fee authorization key for %s", network)
			}
			seen[key] = true
		}
	}
	return document.Networks, nil
}

var loadFeeAuthorizationHistory = sync.OnceValue(func() map[string][]string {
	history, err := parseFeeAuthorizationHistory(feeAuthorizationHistory)
	if err != nil {
		panic(err)
	}
	return history
})

// FeeAuthorizationKeys returns reviewed historical keys for the exact network.
// The active approved release is checked separately by callers.
func FeeAuthorizationKeys(network string) []string {
	return append([]string(nil), loadFeeAuthorizationHistory()[network]...)
}
