package cardano

import (
	"encoding/hex"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func venueValueFixture(t *testing.T, profile string) UTxO {
	t.Helper()
	d := jabTestDatum(100000000)
	raw := jabTestDatumData(t, d)
	hash := JabInstantBuyHash
	if profile == "jab-offer" {
		hash = JabOfferHash
		_, f, _ := Constr(raw)
		raw = jabConstr(0, f[0], f[1], f[2], f[3], jabConstr(0, jabConstr(0, legacyPurchaseHex(t, strings.Repeat("ab", 28)), []byte{0x41})), f[4])
	}
	if profile == "wayup-ask" {
		hash = WayupScriptHash
		raw = wayupTestData(t, wayupTestDatum(t, 98000000))
	}
	wire, e := PlutusDataCBOR(raw)
	if e != nil {
		t.Fatal(e)
	}
	sum := blake2b.Sum256(wire)
	u := UTxO{Ref: Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: marketScriptAddress(t, hash), Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("cd", 28), Quantity: "18446744073709551615"}, {Unit: strings.Repeat("ab", 28) + "42", Quantity: "1"}, {Unit: strings.Repeat("ab", 28) + "41", Quantity: "1"}}, DatumType: "hash", Datum: hex.EncodeToString(wire), DatumHash: hex.EncodeToString(sum[:])}
	if profile == "jab-offer" {
		u.Lovelace = "120000000"
		u.Assets = []Asset{{Unit: strings.Repeat("ab", 28) + "41", Quantity: "18446744073709551615"}}
	}
	return u
}
func TestVenueValueCompleteBasketsAndMakerNativeEscrow(t *testing.T) {
	for _, profile := range []string{"jab-instant-buy", "jab-offer", "wayup-ask"} {
		t.Run(profile, func(t *testing.T) {
			u := venueValueFixture(t, profile)
			o, e := DecodeForeignOrder(u, "mainnet")
			if e != nil || o.VenueValue == nil || o.RecoveryOnly {
				t.Fatal("valid Value form did not retain trading admission", o, e)
			}
			v := o.VenueValue
			if v.Manifest.OrderID != profile+":"+u.Ref.String() || !reflect.DeepEqual(v.Manifest.Source.Value.Assets, VenueValueAssets(u.Assets)) {
				t.Fatal("complete source/canonical identity lost", v.Manifest)
			}
			actor, _ := FromKeys(strings.Repeat("77", 28), "", "mainnet")
			action := "buy"
			if profile == "jab-offer" {
				action = "accept-offer"
				if len(v.Manifest.Offered) != 0 || v.Price.String() != "100000000" {
					t.Fatal("native escrow became offered consideration", v)
				}
				terms := VenueValueTerms(v)
				if terms["depositLovelace"] != "20000000" || terms["escrowLovelace"] != "120000000" {
					t.Fatal("public offer refund/deposit metadata mixes economic ADA with escrow", terms)
				}
			}
			p, e := PlanVenueValue(u, "mainnet", action, actor, strings.Repeat("ab", 28)+"41")
			if e != nil {
				t.Fatal(e)
			}
			if e = ValidateMarketOrderManifest(p.Manifest); e != nil {
				t.Fatal(e)
			}
			if profile == "jab-offer" {
				last := p.Outputs[len(p.Outputs)-1]
				if last.Label != "Native escrow returned to maker" || !reflect.DeepEqual(last.Assets, VenueValueAssets(u.Assets)) || last.Address != v.Manifest.RefundAddress {
					t.Fatal("native escrow not refunded in full", last)
				}
				if p.Outputs[len(p.Outputs)-2].Assets[0].Quantity != "1" {
					t.Fatal("incoming NFT was merged into uint64 maximum source escrow")
				}
				sum := new(big.Int)
				for _, a := range p.Manifest.SourceAllocations {
					q, _ := new(big.Int).SetString(a.Value.Lovelace, 10)
					sum.Add(sum, q)
				}
				if sum.String() != u.Lovelace {
					t.Fatal("source ADA allocations do not partition escrow", sum)
				}
			} else {
				last := p.Outputs[len(p.Outputs)-1]
				if !reflect.DeepEqual(last.Assets, v.Manifest.Offered) || p.Refund.String() != u.Lovelace {
					t.Fatal("basket delivery/source refund lost", last)
				}
			}
			owner := v.Manifest.RefundAddress
			cancel := "unlist"
			if profile == "jab-offer" {
				cancel = "cancel-offer"
			}
			exit, e := PlanVenueValue(u, "mainnet", cancel, owner, "")
			if e != nil || !reflect.DeepEqual(exit.Outputs[0].Assets, VenueValueAssets(u.Assets)) || exit.Outputs[0].Lovelace.String() != u.Lovelace {
				t.Fatal("owner exit lost complete source", exit, e)
			}
			if _, e = PlanVenueValue(u, "mainnet", cancel, actor, ""); e == nil {
				t.Fatal("unrelated wallet gained owner authority")
			}
		})
	}
}
func TestVenueValueRejectsUncommittedAndMalformedFullValue(t *testing.T) {
	for _, profile := range []string{"jab-instant-buy", "jab-offer", "wayup-ask"} {
		for _, name := range []string{"datum", "value-zero", "value-overflow", "duplicate", "profile", "network", "refscript"} {
			t.Run(profile+"/"+name, func(t *testing.T) {
				u := venueValueFixture(t, profile)
				network := "mainnet"
				switch name {
				case "datum":
					u.DatumHash = strings.Repeat("00", 32)
				case "value-zero":
					u.Assets[0].Quantity = "0"
				case "value-overflow":
					u.Assets[0].Quantity = "18446744073709551616"
				case "duplicate":
					u.Assets = append(u.Assets, u.Assets[0])
				case "profile":
					u.Address = marketScriptAddress(t, JPGV2ScriptHash)
				case "network":
					network = "preprod"
				case "refscript":
					u.ReferenceScript = &Script{Language: "PlutusV2", CBOR: "00"}
				}
				if _, e := ParseVenueValueOrder(u, network); e == nil {
					t.Fatal("malformed source admitted", name)
				}
			})
		}
	}
}
