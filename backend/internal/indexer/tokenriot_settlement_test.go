package indexer

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// Until NFT-176 retains a spending transaction's authenticated historical
// configuration, a current configuration must not manufacture historical sales.
func TestTokenRiotHistoricalBuyReconcilesWithoutUnprovenSale(t *testing.T) {
	raw, err := os.ReadFile("../cardano/testdata/tokenriot-mainnet.json")
	if err != nil {
		t.Fatal(err)
	}
	type wire struct {
		cardano.Ref
		Address, Lovelace, DatumType, DatumCbor, DatumHash string
		Assets                                             []cardano.Asset
	}
	var fixture struct {
		Witnesses []struct {
			TxHash, RedeemerCbor string
			Input                wire
			Outputs              []wire
		}
	}
	if err = json.Unmarshal(raw, &fixture); err != nil || len(fixture.Witnesses) == 0 {
		t.Fatal(err)
	}
	witness := fixture.Witnesses[0]
	match := func(value wire) provider.Match {
		row := provider.Match{TxHash: value.TxHash, Index: value.Index, Address: value.Address, DatumType: value.DatumType, DatumHash: value.DatumHash}
		if value.DatumCbor != "" {
			row.Datum = value.DatumCbor
		}
		row.Value.Coins = json.Number(value.Lovelace)
		row.Value.Assets = map[string]json.Number{}
		for _, asset := range value.Assets {
			row.Value.Assets[asset.Unit] = json.Number(asset.Quantity)
		}
		return row
	}
	source := match(witness.Input)
	source.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 106613707, Hash: strings.Repeat("a", 64)}, TxHash: witness.TxHash, Redeemer: witness.RedeemerCbor}
	outputs := make([]provider.Match, 0, len(witness.Outputs))
	for _, output := range witness.Outputs {
		outputs = append(outputs, match(output))
	}
	order, err := cardano.DecodeForeignOrder(source.UTxO(), "mainnet")
	if err != nil || order.TokenRiot == nil {
		t.Fatal("historical order must remain understood", err)
	}
	proof, err := legacyJPGEngine().spendEvidence(context.Background(), source, "tokenriot", outputs)
	if err != nil || proof.Action != "" {
		t.Fatal("historical configuration gap created an unproven sale", proof, err)
	}
}
