package api

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func TestSharedBrowserSignedMessageVectors(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/parity/signed-messages.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Kind, Message, Hex string
		Input              json.RawMessage
	}
	if err = json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var input struct {
			PolicyID   string `json:"policyId"`
			Timestamp  int64  `json:"timestamp"`
			Kind, Hash string
		}
		if err = json.Unmarshal(row.Input, &input); err != nil {
			t.Fatal(err)
		}
		var got string
		switch row.Kind {
		case "settings":
			var b settingsRequest
			if err = json.Unmarshal(row.Input, &b); err != nil {
				t.Fatal(err)
			}
			got = settingsMessage(input.PolicyID, b)
		case "resync":
			got = resyncMessage(input.PolicyID, input.Timestamp)
		case "upload":
			got = uploadMessage(input.PolicyID, input.Kind, input.Hash, input.Timestamp)
		default:
			t.Fatal("unknown vector", row.Kind)
		}
		if got != row.Message || hex.EncodeToString([]byte(got)) != row.Hex {
			t.Fatalf("%s browser/server message mismatch", row.Kind)
		}
		key := privateKey(77)
		for _, stake := range []string{"", keyHash(key)} {
			address, err := cardano.FromKeys(keyHash(key), stake, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if stake != "" {
				address = cardano.Stake(address)
			}
			proof := signProof(t, got, address, key, input.Timestamp)
			if !cardano.VerifyCOSE(got, proof.Signature, proof.Key, address) {
				t.Fatal("shared payload failed owner signature")
			}
			if cardano.VerifyCOSE(got+"!", proof.Signature, proof.Key, address) {
				t.Fatal("altered payload accepted")
			}
		}
	}
}
