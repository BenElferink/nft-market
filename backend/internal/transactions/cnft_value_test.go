package transactions

import (
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"testing"
)

func TestCNFTExplicitEmptyReceiveSelectionSurvivesPreparationWire(t *testing.T) {
	for _, specified := range []bool{false, true} {
		b := Build{Action: "accept-offer"}
		if specified {
			b.SelectedReceives = []cardano.Asset{}
		}
		raw, e := json.Marshal(b)
		if e != nil {
			t.Fatal(e)
		}
		var got Build
		if e = json.Unmarshal(raw, &got); e != nil {
			t.Fatal(e)
		}
		if (got.SelectedReceives != nil) != specified {
			t.Fatal("explicit empty receive selection was lost", string(raw))
		}
	}
	if e := bindCNFTSelection(&cardano.ForeignOrder{CNFT: &cardano.CNFTOrder{}}, &Build{Action: "buy", MigrationOrder: &cardano.MarketOrderManifest{}}); e == nil {
		t.Fatal("unrelated migration operands accepted")
	}
}
