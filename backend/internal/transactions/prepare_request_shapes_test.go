package transactions

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func prepareShapeRequest(t *testing.T, request PrepareRequest) PrepareRequest {
	t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var decoded PrepareRequest
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestMigrationPreparationRejectsMissingOrUnrelatedSources(t *testing.T) {
	for _, extra := range []string{"none", "offer", "listings", "listing-and-offer", "listing-and-listings"} {
		t.Run(extra, func(t *testing.T) {
			f := newFixture(t)
			b := &Build{Action: "migrate", Items: []Item{{Unit: f.unit, Quantity: "1", Price: "50000000"}}}
			if strings.HasPrefix(extra, "listing-and-") {
				b.Listing = &Listing{Venue: "jpg-v2"}
			}
			if strings.HasSuffix(extra, "offer") {
				b.Offer = &Offer{Venue: "jpg-v2"}
			}
			if strings.HasSuffix(extra, "listings") {
				b.Listings = []Listing{{Venue: "jpg-v2"}}
			}
			request := prepareShapeRequest(t, PrepareRequest{Wallet: f.request.Wallet, Intent: Intent{Kind: "migrate", Venue: "jpg-v2", Build: b}})
			if _, err := f.service.Prepare(context.Background(), request); err == nil || !strings.Contains(err.Error(), "exactly one source listing") {
				t.Fatalf("expected migration source-shape rejection, got %v", err)
			}
			if f.provider.evaluations != 0 || f.provider.submissions != 0 {
				t.Fatal("malformed preparation reached evaluation or submission")
			}
		})
	}
	for _, items := range [][]Item{nil, {{Unit: strings.Repeat("aa", 28), Quantity: "1", Price: "50000000"}}} {
		if err := validateBuildOperands(&Build{Action: "migrate", Listing: &Listing{Venue: "jpg-v2"}, Items: items}); err != nil {
			t.Fatal("single source migration admission changed", err)
		}
	}
}

func tokenRiotShapeListing(t *testing.T, source cardano.UTxO) Listing {
	t.Helper()
	live, err := cardano.ForeignTokenRiotValueOrder(source, nil, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	a := source.Assets[0]
	return Listing{ID: live.TokenRiotValue.Manifest.OrderID, Venue: "tokenriot", Chain: "cardano", UTxO: source.Ref, MarketProfile: "tokenriot-market", MarketAddress: source.Address, MarketOwnerKey: live.Owner, MarketOrder: &live.TokenRiotValue.Manifest, Seller: live.Seller, Price: live.Price.String(), NativePrice: cardano.TokenRiotNativePrice(live.TokenRiot), PolicyID: a.Unit[:56], Asset: Asset{Unit: a.Unit, PolicyID: a.Unit[:56], Name: a.Unit[56:], Quantity: a.Quantity}}
}

func TestTokenRiotPreparationRejectsOfferingAsListing(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(map[bool]string{false: "ADA commercial record", true: "native commercial record"}[native], func(t *testing.T) {
			f := newFixture(t)
			f.provider.tip = 4492801
			source, configuration := tokenRiotInputs(t)
			owner, err := cardano.TokenRiotPayToData(cardano.TokenRiotPayTo{Payment: strings.Repeat("22", 28)})
			if err != nil {
				t.Fatal(err)
			}
			target := constr(0, decodeHex(t, source.TxHash), uint64(source.Index))
			paymentPolicy := []byte{}
			if native {
				paymentPolicy = decodeHex(t, strings.Repeat("ef", 28))
			}
			source.Ref = cardano.Ref{TxHash: strings.Repeat("cd", 32), Index: 3}
			source.Datum = hex.EncodeToString(enc(t, constr(2, owner, target, constr(0, uint64(1)), constr(0, paymentPolicy, []byte{}, uint64(100), uint64(0)))))
			source.DatumHash, source.DatumType = "", "inline"
			source.Assets = []cardano.Asset{{Unit: f.unit, Quantity: "17"}}
			listing := tokenRiotShapeListing(t, source)
			f.provider.rows = append(f.provider.rows, source, configuration)
			request := prepareShapeRequest(t, PrepareRequest{Wallet: f.request.Wallet, Intent: Intent{Kind: "buy", Venue: "tokenriot", Chain: "cardano", Build: &Build{Action: "buy", Listings: []Listing{listing}}}})
			if _, err := f.service.Prepare(context.Background(), request); err == nil || !strings.Contains(err.Error(), "Swappable ask") {
				t.Fatalf("expected Offering kind rejection, got %v", err)
			}
			if f.provider.evaluations != 0 || f.provider.submissions != 0 {
				t.Fatal("invalid purchase reached evaluation or submission")
			}
		})
	}
}

func TestTokenRiotCompletePaymentRequiresOriginalAskObligation(t *testing.T) {
	source, _ := tokenRiotInputs(t)
	raw, err := cardano.Datum(source.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, ok := cardano.Constr(raw)
	if !ok {
		t.Fatal("fixture datum")
	}
	fields[1] = constr(0, decodeHex(t, strings.Repeat("ef", 28)), []byte{}, uint64(100), uint64(0))
	source.Datum = hex.EncodeToString(enc(t, constr(0, fields...)))
	source.DatumHash, source.DatumType = "", "inline"
	source.Assets = []cardano.Asset{{Unit: strings.Repeat("aa", 28), Quantity: "17"}}
	order, err := cardano.ForeignTokenRiotValueOrder(source, nil, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if unit, err := tokenRiotCompletePaymentUnit(&Build{Action: "buy"}, order); err != nil || unit != strings.Repeat("ef", 28) {
		t.Fatal("valid native ask lost its original payment", unit, err)
	}
	order.TokenRiotValue.Manifest.Obligations = []cardano.MarketOrderObligation{}
	if _, err := tokenRiotCompletePaymentUnit(&Build{Action: "buy"}, order); err == nil || !strings.Contains(err.Error(), "no original payment obligation") {
		t.Fatalf("missing original obligation accepted: %v", err)
	}
	order.TokenRiot.Kind = "offer"
	if _, err := tokenRiotCompletePaymentUnit(&Build{Action: "buy"}, order); err == nil || !strings.Contains(err.Error(), "Swappable ask") {
		t.Fatalf("Offering payment helper accepted: %v", err)
	}
}
