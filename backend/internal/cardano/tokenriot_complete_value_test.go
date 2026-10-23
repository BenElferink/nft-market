package cardano

import (
	"encoding/json"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func TestTokenRiotCompleteSourcePlansExecutePinnedProgram(t *testing.T) {
	f := tokenRiotTestFixture(t)
	base, cfg := f.Witnesses[0].Input.utxo(), f.Configuration.utxo()
	validity := tokenRiotTestValidity()
	buyer := tokenRiotTestAddress(t, tokenRiotTestBuyer())
	program := f.Programs["market"].CBOR
	for _, name := range []string{"basket-ada", "fungible-ada", "native", "wildcard-empty", "same-unit-payment", "unlist", "locked", "paired-native"} {
		t.Run(name, func(t *testing.T) {
			source := base
			source.Assets = []Asset{{Unit: strings.Repeat("ab", 28) + "41", Quantity: "17"}, {Unit: strings.Repeat("cd", 28), Quantity: "18446744073709551615"}}
			if name == "fungible-ada" {
				source.Assets = source.Assets[:1]
			}
			if name == "native" || name == "wildcard-empty" || name == "same-unit-payment" {
				policy := strings.Repeat("ef", 28)
				token := []byte{0x41}
				wild := uint64(0)
				if name == "wildcard-empty" {
					token = []byte{}
					wild = 1
				}
				if name == "same-unit-payment" {
					policy = strings.Repeat("ab", 28)
				}
				source = tokenRiotTestRewrite(t, source, 1, tokenRiotConstr(0, tokenRiotTestBytes(t, policy), token, uint64(100), wild))
			}
			auth, err := AuthenticateTokenRiotOrder(source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			owner := tokenRiotTestAddress(t, auth.Datum.Owner)
			var plan *TokenRiotCompletePlan
			var config *UTxO
			inputs := []UTxO{source}
			selected := ""
			if name == "wildcard-empty" {
				selected = strings.Repeat("ef", 28)
			}
			switch name {
			case "unlist":
				plan, err = PlanTokenRiotCompleteRemove(source, nil, owner, validity, "mainnet")
			case "locked":
				source = tokenRiotTestRewrite(t, source, 2, tokenRiotConstr(0, new(big.Int).Sub(validity.From, big.NewInt(1)), new(big.Int).Add(validity.Until, big.NewInt(1))))
				inputs = []UTxO{source}
				plan, err = PlanTokenRiotCompleteRemove(source, &cfg, owner, validity, "mainnet")
				config = &cfg
			case "paired-native":
				offer := tokenRiotTestOffer(t, source, 1, tokenRiotTestBuyer())
				offer.Assets = []Asset{{Unit: strings.Repeat("ab", 28) + "41", Quantity: "5"}, {Unit: strings.Repeat("ef", 28), Quantity: "18446744073709551615"}}
				plan, err = PlanTokenRiotCompleteOffer(source, offer, cfg, owner, &validity, "mainnet")
				inputs = append(inputs, offer)
				config = &cfg
			default:
				plan, err = PlanTokenRiotCompleteBuy(source, cfg, buyer, selected, &validity, "mainnet")
				config = &cfg
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(plan.Manifest.Source.Value.Assets, source.Assets) && name != "paired-native" {
				t.Fatal("complete source changed", plan.Manifest)
			}
			if len(plan.Manifest.SourceAllocations) != 1 {
				t.Fatal("source partition missing", plan.Manifest)
			}
			for _, err := range tokenRiotTestEvaluate(t, program, plan.TokenRiotPlan, inputs, config) {
				if err != nil {
					t.Fatal("pinned complete-Value execution failed", err)
				}
			}
			if name == "paired-native" {
				if plan.TargetManifest == nil || len(plan.TargetManifest.Offered) != 2 || !reflect.DeepEqual(plan.PriceAssets, inputs[1].Assets) {
					t.Fatal("paired full Values lost", plan)
				}
			}
			if name == "native" || name == "wildcard-empty" || name == "same-unit-payment" {
				if plan.Price.Sign() != 0 || len(plan.PriceAssets) != 1 || plan.PriceAssets[0].Quantity != "100" {
					t.Fatal("raw native price became ADA", plan)
				}
			}
		})
	}
}

func TestTokenRiotCompleteValueRejectsWrongAuthorityWireAndSelection(t *testing.T) {
	f := tokenRiotTestFixture(t)
	source, cfg := f.Witnesses[0].Input.utxo(), f.Configuration.utxo()
	validity := tokenRiotTestValidity()
	buyer := tokenRiotTestAddress(t, tokenRiotTestBuyer())
	source.Assets = []Asset{{Unit: strings.Repeat("ab", 28), Quantity: "17"}}
	auth, _ := AuthenticateTokenRiotOrder(source, "mainnet")
	owner := tokenRiotTestAddress(t, auth.Datum.Owner)
	if _, err := PlanTokenRiotCompleteBuy(source, cfg, owner, "", &validity, "mainnet"); err == nil {
		t.Fatal("owner bought own source")
	}
	if _, err := PlanTokenRiotCompleteRemove(source, nil, buyer, validity, "mainnet"); err == nil {
		t.Fatal("stranger recovered source")
	}
	native := tokenRiotTestRewrite(t, source, 1, tokenRiotConstr(0, tokenRiotTestBytes(t, strings.Repeat("ef", 28)), []byte{}, uint64(100), uint64(1)))
	for _, unit := range []string{"", strings.Repeat("ab", 28), strings.Repeat("EF", 28)} {
		if _, err := PlanTokenRiotCompleteBuy(native, cfg, buyer, unit, &validity, "mainnet"); err == nil {
			t.Fatal("invalid explicit token selection admitted", unit)
		}
	}
	for _, kind := range []string{"duplicate", "zero", "negative", "overflow", "hash", "network", "reference-script"} {
		t.Run(kind, func(t *testing.T) {
			u := source
			network := "mainnet"
			switch kind {
			case "duplicate":
				u.Assets = append(append([]Asset{}, u.Assets...), u.Assets...)
			case "zero":
				u.Assets = []Asset{{Unit: source.Assets[0].Unit, Quantity: "0"}}
			case "negative":
				u.Assets = []Asset{{Unit: source.Assets[0].Unit, Quantity: "-1"}}
			case "overflow":
				u.Assets = []Asset{{Unit: source.Assets[0].Unit, Quantity: "18446744073709551616"}}
			case "hash":
				u.DatumHash = strings.Repeat("00", 32)
			case "network":
				network = "preprod"
			case "reference-script":
				u.ReferenceScript = &Script{Language: "PlutusV2", CBOR: "00"}
			}
			if _, err := ParseTokenRiotValueOrder(u, nil, network); err == nil {
				t.Fatal("unauthenticated Value admitted")
			}
		})
	}
	offer := tokenRiotTestOffer(t, source, 0, tokenRiotTestBuyer())
	if _, err := PlanTokenRiotCompleteOffer(source, offer, cfg, owner, &validity, "mainnet"); err == nil {
		t.Fatal("foreign continuation enabled")
	}
}

func TestTokenRiotCompleteManifestJSONRoundTrip(t *testing.T) {
	f := tokenRiotTestFixture(t)
	source := f.Witnesses[0].Input.utxo()
	source.Assets = []Asset{{Unit: strings.Repeat("ab", 28), Quantity: "17"}}
	cfg := f.Configuration.utxo()
	validity := tokenRiotTestValidity()
	auth, err := AuthenticateTokenRiotOrder(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	owner := tokenRiotTestAddress(t, auth.Datum.Owner)
	offer := tokenRiotTestOffer(t, source, 1, tokenRiotTestBuyer())
	offer.Assets = nil
	buy, err := PlanTokenRiotCompleteBuy(source, cfg, tokenRiotTestAddress(t, tokenRiotTestBuyer()), "", &validity, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	exit, err := PlanTokenRiotCompleteRemove(source, nil, owner, validity, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := PlanTokenRiotCompleteOffer(source, offer, cfg, owner, &validity, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	cancel, err := PlanTokenRiotCompleteRemove(offer, nil, tokenRiotTestAddress(t, tokenRiotTestBuyer()), validity, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*TokenRiotCompletePlan{buy, exit, pair, cancel} {
		raw, err := json.Marshal(p.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		var decoded MarketOrderManifest
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decoded, p.Manifest) {
			t.Fatalf("complete manifest changed through wire round trip: %s", raw)
		}
	}
}

func TestTokenRiotZeroPriceNativeOwnerBranchesAndRawADARecovery(t *testing.T) {
	f := tokenRiotTestFixture(t)
	cfg := f.Configuration.utxo()
	validity := tokenRiotTestValidity()
	for _, kind := range []string{"zero-unlist", "zero-locked", "zero-pair", "negative-unlist", "negative-locked", "negative-pair", "overflow-unlist", "unused-unlist", "unused-locked", "unused-pair", "ada-only-owner"} {
		t.Run(kind, func(t *testing.T) {
			source := f.Witnesses[0].Input.utxo()
			source.Assets = []Asset{{Unit: strings.Repeat("ab", 28), Quantity: "17"}, {Unit: strings.Repeat("cd", 28) + "41", Quantity: "18446744073709551615"}}
			price := new(big.Int)
			if strings.HasPrefix(kind, "negative-") {
				price.SetInt64(-1)
			}
			if kind == "overflow-unlist" {
				price.Lsh(big.NewInt(1), 64)
			}
			source = tokenRiotTestRewrite(t, source, 1, tokenRiotConstr(0, []byte{}, []byte{}, price, uint64(0)))
			if strings.HasPrefix(kind, "unused-") {
				source = tokenRiotTestRewrite(t, source, 1, tokenRiotConstr(0, []byte{0xaa}, []byte{0xbb}, int64(1), int64(-1)))
				source = tokenRiotTestRewrite(t, source, 3, tokenRiotConstr(0, []any{tokenRiotConstr(0, []byte{0xcc}, []byte{0xdd})}, []any{int64(-1), new(big.Int).Lsh(big.NewInt(1), 100)}))
			}
			auth, err := AuthenticateTokenRiotCompleteOrder(source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			owner := tokenRiotTestAddress(t, auth.Datum.Owner)
			if _, err = PlanTokenRiotCompleteBuy(source, cfg, tokenRiotTestAddress(t, tokenRiotTestBuyer()), "", &validity, "mainnet"); err == nil {
				t.Fatal("intrinsically zero C6 price was enabled")
			}
			var plan *TokenRiotCompletePlan
			inputs := []UTxO{source}
			var reference *UTxO
			switch kind {
			case "zero-locked", "negative-locked", "unused-locked":
				source = tokenRiotTestRewrite(t, source, 2, tokenRiotConstr(0, new(big.Int).Sub(validity.From, big.NewInt(1)), new(big.Int).Add(validity.Until, big.NewInt(1))))
				inputs[0] = source
				plan, err = PlanTokenRiotCompleteRemove(source, &cfg, owner, validity, "mainnet")
				reference = &cfg
			case "zero-pair", "negative-pair", "unused-pair":
				offer := tokenRiotTestOffer(t, source, 1, tokenRiotTestBuyer())
				offer.Assets = []Asset{{Unit: strings.Repeat("ef", 28), Quantity: "23"}}
				inputs = append(inputs, offer)
				plan, err = PlanTokenRiotCompleteOffer(source, offer, cfg, owner, &validity, "mainnet")
				reference = &cfg
			case "ada-only-owner":
				source.Assets = nil
				inputs[0] = source
				plan, err = PlanTokenRiotCompleteRemove(source, nil, owner, validity, "mainnet")
				listing, offer, docErr := TokenRiotValueMarketDocuments(source, nil, "mainnet")
				if docErr != nil || listing != nil || offer != nil {
					t.Fatal("ADA-only protocol peer became fictional native merchandise", listing, offer, docErr)
				}
			default:
				plan, err = PlanTokenRiotCompleteRemove(source, nil, owner, validity, "mainnet")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, er := range tokenRiotTestEvaluate(t, f.Programs["market"].CBOR, plan.TokenRiotPlan, inputs, reference) {
				if er != nil {
					t.Fatal("zero-owner pinned branch failed", er)
				}
			}
			if kind != "ada-only-owner" {
				order, er := ParseForeignTokenRiot(source, "mainnet")
				if er != nil || !order.RecoveryOnly || TokenRiotNativePrice(order.TokenRiot) != nil {
					t.Fatal("zero price source was presented as a purchasable ask", order, er)
				}
			}
		})
	}
}
