package transactions

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
)

func TestJPGSingletonAdvertisedManifestIsBoundWithoutChangingThinCompatibility(t *testing.T) {
	u, _ := foreignTestJPG(t, false)
	u.Address = foreignTestAddress(t, cardano.JPGV2ScriptHash)
	value := map[cbor.ByteString]any{"": constr(0, uint64(0), map[cbor.ByteString]any{"": uint64(100_000_000)})}
	u.Datum = hex.EncodeToString(enc(t, constr(0, bytes.Repeat([]byte{0x11}, 28), []any{constr(0, foreignTestDatumAddress(0x11), value)})))
	order, err := cardano.DecodeForeignOrder(u, "mainnet")
	if err != nil || order.JPGGeneralValue != nil {
		t.Fatal("fixture must use the established singleton payout builder", order, err)
	}
	original, err := cardano.ParseJPGPairedSource(u, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	l := Listing{Venue: order.Profile.Venue, MarketProfile: order.Profile.ID, MarketAddress: u.Address, Chain: "cardano", UTxO: u.Ref, Asset: Asset{Unit: order.Policy + order.Name, PolicyID: order.Policy, Name: order.Name, Quantity: "1"}, PolicyID: order.Policy, Seller: order.Seller, Price: order.Price.String(), MarketOwnerKey: order.Owner}
	if err := checkForeignListing(l, u, order); err != nil {
		t.Fatal("thin legacy singleton metadata regressed", err)
	}
	l.MarketOrder = &original.Manifest
	if err := checkForeignListing(l, u, order); err != nil {
		t.Fatal("authenticated public manifest rejected", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*cardano.MarketOrderManifest)
	}{
		{"datum", func(m *cardano.MarketOrderManifest) { m.Source.DatumHash = strings.Repeat("ff", 32) }},
		{"lovelace", func(m *cardano.MarketOrderManifest) { m.Source.Value.Lovelace = "1" }},
		{"offered", func(m *cardano.MarketOrderManifest) { m.Offered[0].Quantity = "2" }},
		{"refund", func(m *cardano.MarketOrderManifest) { m.RefundAddress = "wrong" }},
		{"obligation", func(m *cardano.MarketOrderManifest) { m.Obligations[0].Exact.Lovelace = "1" }},
		{"allocation", func(m *cardano.MarketOrderManifest) {
			m.SourceAllocations = []cardano.MarketOrderSourceAllocation{{Role: cardano.MarketOrderMaker, Address: m.RefundAddress, Value: m.Source.Value}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(original.Manifest)
			var changed cardano.MarketOrderManifest
			if err := json.Unmarshal(raw, &changed); err != nil {
				t.Fatal(err)
			}
			tc.change(&changed)
			l.MarketOrder = &changed
			if checkForeignListing(l, u, order) == nil {
				t.Fatal("altered advertised source review accepted")
			}
		})
	}
}
