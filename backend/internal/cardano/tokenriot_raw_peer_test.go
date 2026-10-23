package cardano

import (
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func TestTokenRiotRawPeerPinnedDirectionAndTypedIgnoredTerms(t *testing.T) {
	f := tokenRiotTestFixture(t)
	cfg := f.Configuration.utxo()
	validity := tokenRiotTestValidity()
	for _, kind := range []string{"native", "one-raw-unit", "signed-flag", "unused-commercial-fields"} {
		t.Run(kind, func(t *testing.T) {
			ask := f.Witnesses[0].Input.utxo()
			ask.Assets = nil
			ask.Lovelace = "60000000"
			auth, e := AuthenticateTokenRiotCompleteOrder(ask, "mainnet")
			if e != nil {
				t.Fatal(e)
			}
			offer := tokenRiotTestOffer(t, ask, 1, tokenRiotTestBuyer())
			offer.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "17"}, {Unit: strings.Repeat("bb", 28) + "41", Quantity: "5"}}
			if kind == "one-raw-unit" {
				offer.Assets = offer.Assets[:1]
				offer.Assets[0].Quantity = "1"
			}
			if kind == "signed-flag" {
				offer = tokenRiotTestRewrite(t, offer, 2, tokenRiotConstr(0, int64(-1)))
			}
			if kind == "unused-commercial-fields" {
				ask = tokenRiotTestRewrite(t, ask, 1, tokenRiotConstr(0, []byte{0xaa}, make([]byte, 40), int64(-1), int64(-2)))
				ask = tokenRiotTestRewrite(t, ask, 3, tokenRiotConstr(0, []any{tokenRiotConstr(0, []byte{1}, []byte{2})}, []any{int64(-1), new(big.Int).Lsh(big.NewInt(1), 100)}))
				offer = tokenRiotTestRewrite(t, offer, 3, tokenRiotConstr(0, []byte{0xaa}, make([]byte, 40), int64(-3), int64(-4)))
			}
			a, b, e := TokenRiotRawPeer(ask, offer, "mainnet")
			if e != nil || len(a.Manifest.Offered) != 0 || !reflect.DeepEqual(b.Manifest.Offered, offer.Assets) {
				t.Fatal("raw peer preimages lost", e, a, b)
			}
			owner := tokenRiotTestAddress(t, auth.Datum.Owner)
			plan, e := PlanTokenRiotCompleteOffer(ask, offer, cfg, owner, &validity, "mainnet")
			if e != nil {
				t.Fatal(e)
			}
			if plan.Outputs[0].Address != owner || !reflect.DeepEqual(plan.Outputs[0].Assets, offer.Assets) || plan.Outputs[1].Lovelace.String() != ask.Lovelace || len(plan.Outputs[1].Assets) != 0 || plan.Manifest.Source.Ref != offer.Ref || plan.TargetManifest.Source.Ref != ask.Ref {
				t.Fatal("native/ADA direction or source identity changed", plan)
			}
			for _, e = range tokenRiotTestEvaluate(t, f.Programs["market"].CBOR, plan.TokenRiotPlan, []UTxO{ask, offer}, &cfg) {
				if e != nil {
					t.Fatal("original C7/C4 program rejected raw peer", e)
				}
			}
			listing, document, e := TokenRiotMarketDocuments(offer, &ask, "mainnet")
			if e != nil || listing != nil || document == nil || document["targetSourceOrder"] == nil {
				t.Fatal("raw peer was not published without a fabricated listing", e, listing, document)
			}
			listing, document, e = TokenRiotMarketDocuments(ask, nil, "mainnet")
			if e != nil || listing != nil || document != nil {
				t.Fatal("ADA peer fabricated an NFT order", e, listing, document)
			}
		})
	}
}
func TestTokenRiotRawPeerRejectsCreationAndWrongOriginalPeer(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask := f.Witnesses[0].Input.utxo()
	ask.Assets = nil
	offer := tokenRiotTestOffer(t, ask, 1, tokenRiotTestBuyer())
	offer.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "7"}}
	for _, kind := range []string{"flag-zero", "wrong-ref", "native-peer", "empty-offering", "wrong-hash", "reference-script"} {
		t.Run(kind, func(t *testing.T) {
			a, b := ask, offer
			switch kind {
			case "flag-zero":
				b = tokenRiotTestRewrite(t, b, 2, tokenRiotConstr(0, uint64(0)))
			case "wrong-ref":
				a.Index++
			case "native-peer":
				a.Assets = b.Assets
			case "empty-offering":
				b.Assets = nil
			case "wrong-hash":
				b.DatumHash = strings.Repeat("0", 64)
			case "reference-script":
				a.ReferenceScript = &Script{Language: "PlutusV2", CBOR: "00"}
			}
			if _, _, e := TokenRiotRawPeer(a, b, "mainnet"); e == nil {
				t.Fatal("invalid raw peer admitted", kind)
			}
		})
	}
}
