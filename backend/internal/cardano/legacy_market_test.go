package cardano

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/fxamacker/cbor/v2"
)

func legacyFixture(t *testing.T, file string, value any) {
	t.Helper()
	raw, err := os.ReadFile("../../../packages/tx/test-fixtures/" + file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatal(err)
	}
}

type legacyWitness struct {
	Profile, TxHash, ScriptHash, DatumHash, DatumCbor, RedeemerCbor string
	ValidContract                                                   bool
	Source                                                          UTxO
}

func legacyWitnesses(t *testing.T) []legacyWitness {
	t.Helper()
	var f struct{ Witnesses []legacyWitness }
	legacyFixture(t, "legacy-mainnet-witnesses.json", &f)
	for i := range f.Witnesses {
		w := &f.Witnesses[i]
		w.Source.Datum, w.Source.DatumType, w.Source.DatumHash = w.DatumCbor, "hash", w.DatumHash
	}
	return f.Witnesses
}
func TestLegacyPinnedProgramsAndDeployedExecutionVectors(t *testing.T) {
	var catalog struct {
		Profiles []struct{ ID, PaymentHash, CBOR, PublishedEnvelopeCbor string }
	}
	legacyFixture(t, "legacy-deployments.json", &catalog)
	programs := map[string]common.PlutusV1Script{}
	for _, profile := range catalog.Profiles {
		raw, err := hex.DecodeString(profile.CBOR)
		if err != nil {
			t.Fatal(err)
		}
		program := common.PlutusV1Script(raw)
		if program.Hash().String() != profile.PaymentHash || legacyMarketHashes[profile.ID] != profile.PaymentHash {
			t.Fatal("legacy script deployment mismatch", profile.ID)
		}
		programs[profile.PaymentHash] = program
		if profile.PublishedEnvelopeCbor != "" {
			envelope, err := hex.DecodeString(profile.PublishedEnvelopeCbor)
			if err != nil {
				t.Fatal(err)
			}
			var published []byte
			if err = Decode(envelope, &published); err != nil {
				t.Fatal(err)
			}
			if profile.ID == "jpg-legacy-buysell" {
				// Only the documented applied marketplace parameter differs.
				if len(raw) != len(published) || !bytes.Equal(raw[:len(raw)-30], published[:len(published)-30]) || !bytes.Equal(raw[len(raw)-2:], published[len(published)-2:]) || hex.EncodeToString(raw[len(raw)-30:len(raw)-2]) != LegacyJPGMarketplaceKey {
					t.Fatal("JPG source parameter proof differs")
				}
			} else if !bytes.Equal(raw, published) {
				t.Fatal("published source binary differs", profile.ID)
			}
		}
	}
	var fixture struct {
		ProtocolMajor uint
		Vectors       []struct {
			Name, Hash, DatumCBOR, RedeemerCBOR, ContextCBOR string
			Expected                                         bool
		}
	}
	legacyFixture(t, "legacy-program-vectors.json", &fixture)
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for i := range params {
		var ok bool
		params[i], ok = model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V1 cost model parameter")
		}
	}
	ctx, err := common.PooledEvalContext(lang.LanguageVersionV1, fixture.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	if len(fixture.Vectors) < 50 {
		t.Fatal("legacy success and rejection proof vectors missing")
	}
	for _, vector := range fixture.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			decode := func(raw string) data.PlutusData {
				b, err := hex.DecodeString(raw)
				if err != nil {
					t.Fatal(err)
				}
				value, err := data.Decode(b)
				if err != nil {
					t.Fatal(err)
				}
				return value
			}
			program, ok := programs[vector.Hash]
			if !ok {
				t.Fatal("missing deployed program")
			}
			_, err := program.Evaluate(decode(vector.DatumCBOR), decode(vector.RedeemerCBOR), decode(vector.ContextCBOR), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ctx)
			if (err == nil) != vector.Expected {
				t.Fatalf("unexpected program outcome: %v", err)
			}
		})
	}
}

func TestLegacyRecoveryAuthenticatesEveryRecordedPreimageAndReturnsFullValue(t *testing.T) {
	for _, witness := range legacyWitnesses(t) {
		t.Run(witness.Profile, func(t *testing.T) {
			if !witness.ValidContract {
				t.Fatal("invalid historical contract fixture")
			}
			datum, err := DecodeLegacyMarket(witness.Source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if datum.Profile != witness.Profile || legacyMarketHashes[datum.Profile] != witness.ScriptHash {
				t.Fatal("wrong deployment")
			}
			owner, _ := FromKeys(datum.Owner, strings.Repeat("77", 28), "mainnet")
			plan, err := PlanLegacyRecovery(witness.Source, "mainnet", owner)
			if err != nil {
				t.Fatal(err)
			}
			if plan.RefundAddress != owner || plan.InputLovelace.String() != witness.Source.Lovelace || len(plan.InputAssets) != len(witness.Source.Assets) || !plan.RequiresSingleSigner || !plan.RequiresSingleScriptInput || !plan.ForbidsInlineDatums || !plan.ForbidsReferenceInputs || plan.Migration != "two-step" || plan.RequiresOwnerInput != (witness.Profile == "cnft-v2") {
				t.Fatal("incomplete legacy recovery plan", plan)
			}
			for i, asset := range plan.InputAssets {
				if asset != witness.Source.Assets[i] {
					t.Fatal("source asset changed")
				}
			}
			expected := uint64(0)
			if witness.Profile == "jpg-legacy-buysell" || witness.Profile == "genesis-v2" || witness.Profile == "genesis-v3" || strings.HasPrefix(witness.Profile, "flipr-") {
				expected = 1
			}
			index, fields, ok := Constr(plan.Redeemer)
			if !ok || index != expected || len(fields) != 0 {
				t.Fatal("wrong cancellation ABI")
			}
			if _, err := DecodeLegacyMarket(witness.Source, "preprod"); err == nil {
				t.Fatal("wrong network accepted")
			}
			wrong, _ := FromKeys(strings.Repeat("99", 28), "", "mainnet")
			if _, err := PlanLegacyRecovery(witness.Source, "mainnet", wrong); err == nil {
				t.Fatal("unowned destination accepted")
			}
			changed := witness.Source
			changed.DatumHash = strings.Repeat("00", 32)
			if _, err := PlanLegacyRecovery(changed, "mainnet", owner); err == nil {
				t.Fatal("changed original datum hash accepted")
			}
			changed = witness.Source
			changed.DatumType = "inline"
			if _, err := PlanLegacyRecovery(changed, "mainnet", owner); err == nil {
				t.Fatal("inline source accepted")
			}
		})
	}
}

func legacySaleFixture(t *testing.T, profile string, price, royalty int64) (*LegacyMarketDatum, UTxO) {
	t.Helper()
	owner, fee, r, policy := bytes.Repeat([]byte{0x11}, 28), bytes.Repeat([]byte{0x22}, 28), bytes.Repeat([]byte{0x33}, 28), bytes.Repeat([]byte{0xaa}, 28)
	fields := []any{owner, price, policy, []byte{0x41}, r, royalty}
	if profile == "genesis-v2" {
		fields = []any{policy, []byte{0x41}, price, owner, int64(400), fee}
	}
	if profile == "genesis-v3" {
		fields = []any{policy, []byte{0x41}, price, owner, int64(400), fee, royalty, r}
	}
	datum, err := ParseLegacyMarketDatum(cbor.Tag{Number: 121, Content: fields}, profile, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return datum, UTxO{Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("aa", 28) + "41", Quantity: "1"}}}
}
func TestLegacyBuyExactRationalAndDenominatorMath(t *testing.T) {
	for _, row := range []struct {
		profile                                  string
		price, royalty                           int64
		fee, royaltyPaid, seller, minimum, total string
	}{
		{"jpg-legacy-buysell", 100_000_000, 0, "2000000", "0", "98000000", "97000000", "100000000"},
		{"jpg-legacy-buysell", 100_000_001, 25, "2000001", "2500001", "95500001", "95500001", "100000003"},
		{"genesis-v3", 100_000_001, 200, "2500000", "5000000", "92500001", "92500001", "100000001"},
		{"genesis-v3", 1_000_000, 0, "1000000", "0", "1000000", "1000000", "2000000"},
		{"genesis-v2", 100_000_001, 0, "2500000", "0", "97500001", "97500001", "100000001"},
		{"genesis-v2", 1_000_000, 0, "1000000", "0", "1000000", "1000000", "2000000"},
	} {
		t.Run(row.profile+"-"+strconv.FormatInt(row.royalty, 10), func(t *testing.T) {
			datum, u := legacySaleFixture(t, row.profile, row.price, row.royalty)
			plan, err := PlanLegacyBuy(datum, u)
			if err != nil {
				t.Fatal(err)
			}
			if plan.VenueFeeLovelace.String() != row.fee || plan.RoyaltyLovelace.String() != row.royaltyPaid || plan.SellerLovelace.String() != row.seller || plan.ValidatorSellerMinimum.String() != row.minimum || plan.Price.String() != row.total || plan.DepositLovelace.String() != "2000000" || !plan.RequiresSingleSigner || plan.AggroFeeSignerCompatible {
				t.Fatal("legacy math or signer boundary changed", plan)
			}
		})
	}
	datum, u := legacySaleFixture(t, "jpg-legacy-buysell", 100_000_000, 50)
	datum.Owner = datum.Sale.FeeKey
	aliased, err := PlanLegacyBuy(datum, u)
	if err != nil || aliased.Price.String() != "100000000" || aliased.SellerLovelace.String() != "95000000" || aliased.VenueFeeLovelace.Sign() != 0 {
		t.Fatal("seller fee share charged twice", err)
	}
	datum, u = legacySaleFixture(t, "jpg-legacy-buysell", 100_000_000, 50)
	u.Assets[0].Unit = strings.Repeat("aa", 28) + "42"
	if _, err := PlanLegacyBuy(datum, u); err == nil {
		t.Fatal("wrong NFT accepted")
	}
}

func TestLegacyAskProjectionAndRecoveryValueBoundaries(t *testing.T) {
	for _, witness := range legacyWitnesses(t) {
		if witness.Profile == "jpg-legacy-offers" {
			if _, err := LegacyMarketAskPrice(witness.Source, "mainnet"); err == nil {
				t.Fatal("offer interpreted as ask")
			}
			continue
		}
		price, err := LegacyMarketAskPrice(witness.Source, "mainnet")
		if err != nil || price.Sign() <= 0 {
			t.Fatal(witness.Profile, price, err)
		}
	}
	w := legacyWitnesses(t)[0]
	datum, err := DecodeLegacyMarket(w.Source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := FromKeys(datum.Owner, "", "mainnet")
	w.Source.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "17"}, {Unit: strings.Repeat("aa", 28) + "41", Quantity: "3"}}
	plan, err := PlanLegacyRecovery(w.Source, "mainnet", owner)
	if err != nil || len(plan.InputAssets) != 2 {
		t.Fatal("full-value recovery failed", err)
	}
	w.Source.Assets = append(w.Source.Assets, w.Source.Assets[0])
	if _, err := PlanLegacyRecovery(w.Source, "mainnet", owner); err == nil {
		t.Fatal("duplicate source asset accepted")
	}
	if _, err := LegacyMarketRedeemer("cnft-v3-direct", "buy"); err == nil {
		t.Fatal("unverified CNFT buy accepted")
	}
	if _, err := LegacyMarketRedeemer("genesis-v0", "cancel"); err == nil {
		t.Fatal("unknown Genesis version accepted")
	}
	if _, err := ParseLegacyMarketDatum(cbor.Tag{Number: 121, Content: []any{}}, "cnft-v2", "mainnet"); err == nil {
		t.Fatal("wrong arity accepted")
	}
	if n := legacyCeil(big.NewInt(-1), big.NewInt(1000)); n.Sign() != 0 {
		t.Fatal("negative rational ceiling changed")
	}
}
