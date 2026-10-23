package cardano

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func namedRecoverySource(t *testing.T, profile string, invalidBuy, incidental bool) UTxO {
	t.Helper()
	witnesses := legacyWitnesses(t)
	var extra struct{ Transactions []legacyWitness }
	legacyFixture(t, "genesis-remaining-mainnet.json", &extra)
	witnesses = append(witnesses, extra.Transactions...)
	for _, w := range witnesses {
		if w.Profile != profile {
			continue
		}
		source := w.Source
		source.Assets = append([]Asset{}, source.Assets...)
		source.DatumType, source.Datum, source.DatumHash = "hash", w.DatumCbor, w.DatumHash
		if invalidBuy {
			v, err := Datum(w.DatumCbor)
			if err != nil {
				t.Fatal(err)
			}
			_, fields, ok := Constr(v)
			if !ok {
				t.Fatal("missing named datum")
			}
			fields = append([]any{}, fields...)
			if profile == "jpg-legacy-buysell" {
				fields[1], fields[5] = uint64(^uint64(0)), uint64(1000)
			} else {
				fields[2], fields[4] = uint64(^uint64(0)), uint64(1)
			}
			raw, err := Encode(cbor.Tag{Number: 121, Content: fields})
			if err != nil {
				t.Fatal(err)
			}
			hash := blake2b.Sum256(raw)
			source.Datum, source.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
		}
		if incidental {
			source.Assets = append(source.Assets, Asset{Unit: strings.Repeat("00", 28), Quantity: "18446744073709551615"})
		}
		return source
	}
	t.Fatal("missing named fixture", profile)
	return UTxO{}
}

func TestLegacyNamedInvalidBuyArithmeticKeepsCompleteOwnerRecovery(t *testing.T) {
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4"} {
		t.Run(profile, func(t *testing.T) {
			u := namedRecoverySource(t, profile, true, true)
			datum, err := DecodeLegacyMarket(u, "mainnet")
			if err != nil {
				t.Fatal("strict original datum rejected", err)
			}
			if _, err = PlanLegacyBuy(datum, u); err == nil {
				t.Fatal("invalid buy fixture did not exercise arithmetic rejection")
			}
			o, err := DecodeForeignOrder(u, "mainnet")
			if err != nil || !o.RecoveryOnly || o.Price.Sign() != 0 || o.LegacyNamedValue == nil {
				t.Fatal("owner recovery disappeared with buy arithmetic", o, err)
			}
			m := o.LegacyNamedValue
			if len(m.Offered) != 0 || len(m.Obligations) != 0 || len(m.Source.Value.Assets) != len(u.Assets) || m.Source.Value.Lovelace != u.Lovelace {
				t.Fatal("recovery inferred a trade or lost original source", m)
			}
			owner, _ := FromKeys(datum.Owner, strings.Repeat("77", 28), "mainnet")
			plan, err := PlanLegacyRecovery(u, "mainnet", owner)
			if err != nil || len(plan.InputAssets) != len(u.Assets) || plan.InputLovelace.Cmp(u.Quantity("lovelace")) != 0 {
				t.Fatal("full owner recovery failed", plan, err)
			}
			listing, _, err := DecodeMarket(o.Profile.Venue, u, "mainnet", nil)
			if err != nil || listing["recoveryOnly"] != true || listing["priceLovelace"] != "0" || listing["marketOrder"] == nil {
				t.Fatal("recovery mode absent from indexed listing", listing, err)
			}
			wrong, _ := FromKeys(strings.Repeat("11", 28), "", "mainnet")
			if _, err = PlanLegacyRecovery(u, "mainnet", wrong); err == nil {
				t.Fatal("invalid price removed owner authorization")
			}
		})
	}
}

func TestLegacyNamedFallbackPreservesValidSalesAndExistingPureNFTDecoding(t *testing.T) {
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4"} {
		t.Run(profile, func(t *testing.T) {
			for _, incidental := range []bool{false, true} {
				u := namedRecoverySource(t, profile, false, incidental)
				o, err := DecodeForeignOrder(u, "mainnet")
				if err != nil || o.RecoveryOnly || o.Price.Cmp(big.NewInt(0)) <= 0 || (o.LegacyNamedValue != nil) != incidental {
					t.Fatal("valid sale or pure NFT reclassified", incidental, o, err)
				}
				if incidental && (len(o.LegacyNamedValue.Offered) != 1 || len(o.LegacyNamedValue.Obligations) == 0) {
					t.Fatal("valid named trade lost its economic terms", o.LegacyNamedValue)
				}
			}
			// The fallback is introduced only for incidental-source manifests.
			// Existing pure-NFT decoding retains its previous policy unchanged.
			o, err := DecodeForeignOrder(namedRecoverySource(t, profile, true, false), "mainnet")
			if err != nil || o.RecoveryOnly || o.LegacyNamedValue != nil {
				t.Fatal("existing pure-NFT path was reclassified", o, err)
			}
		})
	}
}
