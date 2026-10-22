package cardano

import (
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
)

func TestTokenRiotRemainingExactProgramPurposeVectors(t *testing.T) {
	f := tokenRiotTestFixture(t)
	program := common.PlutusV2Script(tokenRiotTestBytes(t, f.Programs["market"].CBOR))
	if program.Hash().String() != TokenRiotMarketHash {
		t.Fatal("wrong deployed program")
	}
	var fixture struct {
		ProtocolMajor uint
		Vectors       []struct {
			Name, Hash, DatumCbor, RedeemerCbor, ContextCbor string
			Expected                                         bool
		}
		ConfigurationSnapshot []struct {
			TxHash      string                 `json:"tx_hash"`
			Index       uint32                 `json:"tx_index"`
			PaymentCred string                 `json:"payment_cred"`
			DatumHash   string                 `json:"datum_hash"`
			Spent       bool                   `json:"is_spent"`
			Inline      struct{ Bytes string } `json:"inline_datum"`
		}
	}
	legacyFixture(t, "tokenriot-remaining-program-vectors.json", &fixture)
	if len(fixture.ConfigurationSnapshot) != 1 {
		t.Fatal("missing exact observed config")
	}
	snapshot := fixture.ConfigurationSnapshot[0]
	if snapshot.Spent || snapshot.TxHash != f.Configuration.TxHash || snapshot.Index != f.Configuration.Index || snapshot.PaymentCred != TokenRiotConfigHash || snapshot.DatumHash != f.Configuration.DatumHash || snapshot.Inline.Bytes != f.Configuration.DatumCBOR {
		t.Fatal("configuration observation differs from authenticated pinned datum")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV2"]
	params := make([]int64, len(model))
	for k := range params {
		var ok bool
		params[k], ok = model[strconv.Itoa(k)]
		if !ok {
			t.Fatal("missing V2 cost parameter")
		}
	}
	ec, err := common.PooledEvalContext(lang.LanguageVersionV2, fixture.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	for _, vector := range fixture.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			if vector.Hash != TokenRiotMarketHash {
				t.Fatal("cross-deployment vector")
			}
			decode := func(raw string) data.PlutusData {
				v, err := data.Decode(tokenRiotTestBytes(t, raw))
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			_, err := program.Evaluate(decode(vector.DatumCbor), decode(vector.RedeemerCbor), decode(vector.ContextCbor), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ec)
			if (err == nil) != vector.Expected {
				t.Fatal("per-purpose execution differs", err)
			}
		})
	}
}

func TestTokenRiotRemainingPlansExecuteAgainstDeployedProgram(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask, cfg := f.Witnesses[0].Input.utxo(), f.Configuration.utxo()
	owner, err := AuthenticateTokenRiotOrder(ask, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	seller := tokenRiotTestAddress(t, owner.Datum.Owner)
	buyer := tokenRiotTestAddress(t, tokenRiotTestBuyer())
	validity := tokenRiotTestValidity()
	program := f.Programs["market"].CBOR
	execute := func(label string, plan *TokenRiotPlan, inputs []UTxO, configuration *UTxO) {
		t.Helper()
		for _, err := range tokenRiotTestEvaluate(t, program, plan, inputs, configuration) {
			if err != nil {
				t.Fatal(label, err)
			}
		}
	}
	locked := tokenRiotTestRewrite(t, ask, 2, tokenRiotConstr(0, new(big.Int).Sub(validity.From, big.NewInt(1)), new(big.Int).Add(validity.Until, big.NewInt(1))))
	cancel, err := TokenRiotPlanCancelTimeLock(locked, cfg, seller, validity, "mainnet")
	if err != nil || cancel.VenueFeeLovelace.String() != "5000000" || cancel.Outputs[0].Lovelace.String() != ask.Lovelace || len(cancel.Outputs[0].Assets) != 1 || cancel.ConfigurationRef == nil {
		t.Fatal("paid lock recovery differs", cancel, err)
	}
	execute("paid lock recovery", cancel, []UTxO{locked}, &cfg)
	if _, err := TokenRiotPlanCancelTimeLock(ask, cfg, seller, validity, "mainnet"); err == nil {
		t.Fatal("unlocked ask charged cancellation fee")
	}
	if _, err := TokenRiotPlanCancelTimeLock(locked, cfg, buyer, validity, "mainnet"); err == nil {
		t.Fatal("unauthorized lock cancellation")
	}
	policy := strings.Repeat("cd", 28)
	unit := policy + "41"
	native := tokenRiotTestRewrite(t, ask, 1, tokenRiotConstr(0, tokenRiotTestBytes(t, policy), []byte{0x41}, uint64(100), uint64(0)))
	buy, err := TokenRiotPlanTokenBuy(native, cfg, buyer, "", validity, "mainnet")
	if err != nil || buy.Price.Sign() != 0 || buy.PriceLovelace.Sign() != 0 || buy.PaymentUnit != unit || buy.PaymentQuantity.String() != "100" || len(buy.PriceAssets) != 1 || buy.PriceAssets[0].Quantity != "100" || buy.Outputs[0].ExactLovelace || buy.VenueFeeLovelace.String() != "1000000" {
		t.Fatal("native quantity was converted to ADA", buy, err)
	}
	execute("native purchase", buy.TokenRiotPlan, []UTxO{native}, &cfg)
	wildcard := tokenRiotTestRewrite(t, native, 1, tokenRiotConstr(0, tokenRiotTestBytes(t, policy), []byte{}, uint64(100), uint64(1)))
	if _, err := TokenRiotPlanTokenBuy(wildcard, cfg, buyer, "", validity, "mainnet"); err == nil {
		t.Fatal("wildcard accepted without explicit payment unit")
	}
	chosen, err := TokenRiotPlanTokenBuy(wildcard, cfg, buyer, unit, validity, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	execute("selected native token", chosen.TokenRiotPlan, []UTxO{wildcard}, &cfg)
	empty, err := TokenRiotPlanTokenBuy(wildcard, cfg, buyer, policy, validity, "mainnet")
	if err != nil || empty.PaymentUnit != policy {
		t.Fatal("empty token name rejected", err)
	}
	execute("empty asset name", empty.TokenRiotPlan, []UTxO{wildcard}, &cfg)
	if _, err := TokenRiotPlanTokenBuy(wildcard, cfg, buyer, strings.Repeat("ab", 28)+"41", validity, "mainnet"); err == nil {
		t.Fatal("wrong policy selected")
	}
	if _, err := TokenRiotPlanTokenBuy(native, cfg, buyer, policy+"42", validity, "mainnet"); err == nil {
		t.Fatal("exact payment changed")
	}
	offer := tokenRiotTestOffer(t, ask, 1, tokenRiotTestBuyer())
	offer.Lovelace = "2000000"
	offer.Assets = []Asset{{Unit: unit, Quantity: "500"}}
	accepted, err := TokenRiotPlanValueOffer(ask, offer, cfg, seller, validity, "mainnet")
	if err != nil || accepted.Price.String() != "2000000" || len(accepted.PriceAssets) != 1 || accepted.PriceAssets[0].Quantity != "500" || accepted.Outputs[0].Assets[0].Quantity != "500" || accepted.RoyaltyLovelace.Sign() != 0 {
		t.Fatal("full offered Value lost", accepted, err)
	}
	execute("native Value offer", accepted.TokenRiotPlan, []UTxO{ask, offer}, &cfg)
	removed, err := TokenRiotPlanCancelValueOffer(offer, buyer, "mainnet")
	if err != nil || removed.ConfigurationRef != nil || removed.VenueFeeLovelace.Sign() != 0 || removed.Outputs[0].Lovelace.String() != offer.Lovelace || removed.Outputs[0].Assets[0].Quantity != "500" {
		t.Fatal("native Value offer refund differs", removed, err)
	}
	execute("native Value offer cancellation", removed, []UTxO{offer}, nil)
	stale := tokenRiotTestRewrite(t, offer, 1, tokenRiotConstr(0, tokenRiotTestBytes(t, ask.TxHash), uint64(ask.Index+1)))
	if _, err := TokenRiotPlanValueOffer(ask, stale, cfg, seller, validity, "mainnet"); err == nil {
		t.Fatal("stale target accepted")
	}
	if _, err := TokenRiotPlanCancelValueOffer(stale, buyer, "mainnet"); err != nil {
		t.Fatal("stale offer recovery disabled", err)
	}
	if _, err := TokenRiotPlanCancelValueOffer(offer, seller, "mainnet"); err == nil {
		t.Fatal("wrong owner cancelled offer")
	}
}

func TestTokenRiotRemainingOrderProjection(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask := f.Witnesses[0].Input.utxo()
	policy := strings.Repeat("cd", 28)
	priced := tokenRiotTestRewrite(t, ask, 1, tokenRiotConstr(0, tokenRiotTestBytes(t, policy), []byte{}, uint64(9007199254740993), uint64(1)))
	listing, offer, err := TokenRiotMarketDocuments(priced, nil, "mainnet")
	if err != nil || listing == nil || offer != nil || listing["priceLovelace"] != "0" || listing["priceAssets"] != nil {
		t.Fatal("wildcard native terms were valued as ADA or auto-selected", listing, offer, err)
	}
	native, ok := listing["nativePrice"].(*NativePrice)
	if !ok || native.PolicyID != policy || native.Name != "" || native.Quantity != "9007199254740993" || !native.AnyToken {
		t.Fatal("raw native price lost precision", native)
	}
	original := ask
	bound := tokenRiotTestOffer(t, ask, 1, tokenRiotTestBuyer())
	bound.Assets = []Asset{{Unit: policy, Quantity: "500"}}
	listing, offer, err = TokenRiotMarketDocuments(bound, &original, "mainnet")
	if err != nil || listing != nil || offer == nil || offer["kind"] != "asset" || offer["policyId"] != ask.Assets[0].Unit[:56] || offer["recoveryOnly"] != false {
		t.Fatal("bound offer target projection", listing, offer, err)
	}
	original.SpentSlot = 1
	_, offer, err = TokenRiotMarketDocuments(bound, &original, "mainnet")
	if err != nil || offer["recoveryOnly"] != true {
		t.Fatal("stale target remained fillable", offer, err)
	}
	bound.Assets = nil
	_, offer, err = TokenRiotMarketDocuments(bound, &original, "mainnet")
	if err != nil || offer["amountAssets"] != nil {
		t.Fatal("ADA offer emitted null/empty native amount", offer, err)
	}
	if _, _, err = TokenRiotMarketDocuments(bound, nil, "mainnet"); err == nil {
		t.Fatal("unresolved target invented an NFT classification")
	}
	wrong := original
	wrong.Ref.Index++
	if _, _, err = TokenRiotMarketDocuments(bound, &wrong, "mainnet"); err == nil {
		t.Fatal("wrong original ask accepted")
	}
}
