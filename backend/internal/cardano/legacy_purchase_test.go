package cardano

import (
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	ledgercbor "github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/fxamacker/cbor/v2"
)

func legacyPurchaseHex(t *testing.T, raw string) []byte {
	t.Helper()
	b, err := hex.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func legacyPurchaseLedgerInput(t *testing.T, u UTxO) common.Utxo {
	t.Helper()
	a, err := Address(u.Address, "mainnet", false)
	if err != nil {
		t.Fatal(err)
	}
	address, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	coins, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || !coins.IsUint64() {
		t.Fatal("invalid test output quantity")
	}
	assets := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
	for _, asset := range u.Assets {
		policy := cbor.ByteString(string(legacyPurchaseHex(t, asset.Unit[:56])))
		name := cbor.ByteString(string(legacyPurchaseHex(t, asset.Unit[56:])))
		if assets[policy] == nil {
			assets[policy] = map[cbor.ByteString]*big.Int{}
		}
		quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok {
			t.Fatal("invalid test asset quantity")
		}
		assets[policy][name] = quantity
	}
	output := map[uint64]any{0: address, 1: []any{coins.Uint64(), assets}}
	if u.DatumType == "hash" {
		output[2] = []any{uint64(0), legacyPurchaseHex(t, u.DatumHash)}
	}
	raw, err := Encode(output)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := babbage.NewBabbageTransactionOutputFromCbor(raw)
	if err != nil {
		t.Fatal(err)
	}
	txHash := u.TxHash
	if txHash == "" {
		txHash = strings.Repeat("cc", 32)
	}
	return common.Utxo{Id: shelley.NewShelleyTransactionInput(txHash, int(u.Index)), Output: decoded}
}

// These execute the exact pinned deployed programs in language-correct V1
// contexts. They are deliberately separate from balanced browser/Go proofs and
// do not prove native-script witness authorization or live execution budgets.
func legacyPurchaseEvaluator(t *testing.T, profile string) func(UTxO, any, []UTxO, []string, bool, bool) error {
	t.Helper()
	var deployments struct {
		Profiles []struct{ ID, PaymentHash, CBOR string }
	}
	legacyFixture(t, "legacy-deployments.json", &deployments)
	var program common.PlutusV1Script
	for _, deployment := range deployments.Profiles {
		if deployment.ID == profile {
			program = common.PlutusV1Script(legacyPurchaseHex(t, deployment.CBOR))
			if program.Hash().String() != legacyMarketHashes[profile] || deployment.PaymentHash != legacyMarketHashes[profile] {
				t.Fatal("program identity mismatch")
			}
		}
	}
	if len(program) == 0 {
		t.Fatal("missing pinned program")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for i := range params {
		var ok bool
		params[i], ok = model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V1 cost parameter")
		}
	}
	evaluationContext, err := common.PooledEvalContext(lang.LanguageVersionV1, 11, params)
	if err != nil {
		t.Fatal(err)
	}
	return func(source UTxO, redeemer any, outputs []UTxO, signers []string, receipt, extraDatumInput bool) error {
		resolved := legacyPurchaseLedgerInput(t, source)
		datum, err := data.Decode(legacyPurchaseHex(t, source.Datum.(string)))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(redeemer)
		if err != nil {
			t.Fatal(err)
		}
		r, err := data.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		var hash common.Blake2b256
		copy(hash[:], legacyPurchaseHex(t, source.DatumHash))
		info := script.TxInfoV1{Inputs: []script.ResolvedInput{script.ResolvedInput(resolved)}, Fee: big.NewInt(200000), Data: script.KeyValuePairs[common.Blake2b256, data.PlutusData]{{Key: hash, Value: datum}}}
		if extraDatumInput {
			another := source
			another.TxHash = strings.Repeat("ee", 32)
			info.Inputs = append(info.Inputs, script.ResolvedInput(legacyPurchaseLedgerInput(t, another)))
		}
		for _, output := range outputs {
			info.Outputs = append(info.Outputs, legacyPurchaseLedgerInput(t, output).Output)
		}
		for _, signer := range signers {
			var key common.Blake2b224
			copy(key[:], legacyPurchaseHex(t, signer))
			info.Signatories = append(info.Signatories, key)
		}
		if receipt {
			unit := legacyPurchaseReceipt(t)
			var policy common.Blake2b224
			copy(policy[:], legacyPurchaseHex(t, unit[:56]))
			info.Mint = common.NewMultiAsset(map[common.Blake2b224]map[ledgercbor.ByteString]common.MultiAssetTypeMint{policy: {ledgercbor.NewByteString(legacyPurchaseHex(t, unit[56:])): big.NewInt(1)}})
		}
		ctx := script.NewScriptContextV1V2(info, script.ScriptPurposeSpending{Input: resolved, Datum: datum}).ToPlutusData()
		_, err = program.Evaluate(datum, r, ctx, common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, evaluationContext)
		return err
	}
}

func legacyPurchaseReceipt(t *testing.T) string {
	t.Helper()
	// A representative native requireSig policy. The root transaction validator
	// separately proves that the pinned private key's actual witness is required.
	raw, err := Encode([]any{uint64(0), legacyPurchaseHex(t, strings.Repeat("55", 28))})
	if err != nil {
		t.Fatal(err)
	}
	return KeyHash(append([]byte{0}, raw...)) + "414747524f"
}

func TestLegacyPurchaseOriginalPreimagesAndNativeReceiptTolerance(t *testing.T) {
	buyer := strings.Repeat("22", 28)
	buyerAddress, _ := FromKeys(buyer, strings.Repeat("77", 28), "mainnet")
	for _, witness := range legacyWitnesses(t) {
		if witness.Profile != "jpg-legacy-buysell" && witness.Profile != "genesis-v2" && witness.Profile != "genesis-v3" {
			continue
		}
		t.Run(witness.Profile, func(t *testing.T) {
			datum, err := DecodeLegacyMarket(witness.Source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			plan, err := PlanLegacyBuy(datum, witness.Source)
			if err != nil {
				t.Fatal(err)
			}
			if !plan.RequiresSingleScriptInput || !plan.ForbidsInlineDatums || !plan.ForbidsReferenceInputs {
				t.Fatal("V1 constraints missing")
			}
			outputs := []UTxO{{Address: buyerAddress, Lovelace: "2000000", Assets: witness.Source.Assets}}
			for _, payout := range plan.Payouts {
				outputs = append(outputs, UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()})
			}
			evaluate := legacyPurchaseEvaluator(t, witness.Profile)
			assert := func(name string, out []UTxO, signers []string, receipt, mixed, expected bool) {
				t.Helper()
				if err := evaluate(witness.Source, plan.Redeemer, out, signers, receipt, mixed); (err == nil) != expected {
					t.Fatalf("%s expected %v: %v", name, expected, err)
				}
			}
			assert("original preimage purchase", outputs, []string{buyer}, false, false, true)
			receiptOutputs := append([]UTxO(nil), outputs...)
			receiptOutputs[0].Assets = append(append([]Asset(nil), outputs[0].Assets...), Asset{Unit: legacyPurchaseReceipt(t), Quantity: "1"})
			assert("native receipt mint delivered with buyer NFT", receiptOutputs, []string{buyer}, true, false, true)
			assert("extra body signer remains forbidden with receipt", receiptOutputs, []string{buyer, strings.Repeat("55", 28)}, true, false, false)
			assert("no body signer", outputs, nil, false, false, false)
			assert("wrong body signer", outputs, []string{strings.Repeat("66", 28)}, false, false, false)
			assert("second datum input", outputs, []string{buyer}, false, true, false)
			wrongNFT := append([]UTxO(nil), outputs...)
			wrongNFT[0].Assets = []Asset{{Unit: datum.Sale.Policy + "42", Quantity: "1"}}
			assert("wrong delivered NFT", wrongNFT, []string{buyer}, false, false, false)
			for _, label := range []string{"Seller", "Venue fee", "Collection royalties"} {
				var underpaid []UTxO
				found := false
				for _, payout := range plan.Payouts {
					if payout.Label == "Source escrow returned to owner" {
						continue
					}
					coins := new(big.Int).Set(payout.Lovelace)
					if payout.Label == label {
						found = true
						if label == "Seller" {
							coins.Set(plan.ValidatorSellerMinimum)
							if coins.Sign() == 0 {
								continue
							}
						}
						coins.Sub(coins, big.NewInt(1))
					}
					underpaid = append(underpaid, UTxO{Address: payout.Address, Lovelace: coins.String()})
				}
				if found {
					underpaid = append(underpaid, outputs[0])
					assert("one-lovelace underpayment of "+label, underpaid, []string{buyer}, false, false, false)
				}
			}
			for _, bad := range []any{cbor.Tag{Number: 122, Content: []any{}}, cbor.Tag{Number: 123, Content: []any{}}, int64(0)} {
				if err := evaluate(witness.Source, bad, outputs, []string{buyer}, false, false); err == nil {
					t.Fatal("wrong purchase redeemer accepted")
				}
			}
			// The deployed decoder ignores surplus fields. The adapter's
			// final-body policy must enforce the canonical zero-field redeemer.
			if err := evaluate(witness.Source, cbor.Tag{Number: 121, Content: []any{int64(0)}}, outputs, []string{buyer}, false, false); err != nil {
				t.Fatal("deployed redeemer decoding boundary changed", err)
			}
		})
	}
}

func TestLegacyPurchaseRecipientAliasesExecuteExactPrograms(t *testing.T) {
	owner, royalty, fee, policy := strings.Repeat("11", 28), strings.Repeat("33", 28), LegacyJPGMarketplaceKey, strings.Repeat("aa", 28)
	buyer := strings.Repeat("22", 28)
	buyerAddress, _ := FromKeys(buyer, strings.Repeat("77", 28), "mainnet")
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v3"} {
		evaluate := legacyPurchaseEvaluator(t, profile)
		for _, aliases := range []struct{ name, owner, fee, royalty string }{
			{"distinct", owner, fee, royalty},
			{"seller-royalty", owner, fee, owner},
			{"seller-fee", fee, fee, royalty},
			{"fee-royalty", owner, fee, fee},
			{"all-seller", fee, fee, fee},
		} {
			t.Run(profile+"/"+aliases.name, func(t *testing.T) {
				fields := []any{legacyPurchaseHex(t, aliases.owner), int64(100_000_001), legacyPurchaseHex(t, policy), []byte{0x41}, legacyPurchaseHex(t, aliases.royalty), int64(25)}
				if profile == "genesis-v3" {
					fields = []any{legacyPurchaseHex(t, policy), []byte{0x41}, int64(100_000_001), legacyPurchaseHex(t, aliases.owner), int64(400), legacyPurchaseHex(t, aliases.fee), int64(200), legacyPurchaseHex(t, aliases.royalty)}
				}
				address, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, legacyPurchaseHex(t, legacyMarketHashes[profile]), nil)
				source := legacyPurchaseRebindDatum(t, UTxO{Address: address.String(), DatumType: "hash"}, cbor.Tag{Number: 121, Content: fields}, "2000000", []Asset{{Unit: policy + "41", Quantity: "1"}})
				datum, err := DecodeLegacyMarket(source, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				plan, err := PlanLegacyBuy(datum, source)
				if err != nil {
					t.Fatal(err)
				}
				outputs := []UTxO{{Address: buyerAddress, Lovelace: "2000000", Assets: []Asset{{Unit: policy + "41", Quantity: "1"}, {Unit: legacyPurchaseReceipt(t), Quantity: "1"}}}}
				for _, payout := range plan.Payouts {
					outputs = append(outputs, UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()})
				}
				if err := evaluate(source, plan.Redeemer, outputs, []string{buyer}, true, false); err != nil {
					t.Fatal("recipient alias underpaid deployed-program aggregate minimum", err)
				}
				if aliases.owner == aliases.royalty && plan.RoyaltyLovelace.Sign() != 0 || aliases.owner == aliases.fee && plan.VenueFeeLovelace.Sign() != 0 {
					t.Fatal("seller's aliased share charged twice")
				}
			})
		}
	}
}

func TestLegacyJPGOriginalOfferFullExpectedMapsAndReceiptTolerance(t *testing.T) {
	var witness legacyWitness
	for _, w := range legacyWitnesses(t) {
		if w.Profile == "jpg-legacy-offers" {
			witness = w
		}
	}
	order, err := ParseLegacyJPGOrder(witness.Source, "mainnet")
	if err != nil || order.Kind != "asset" {
		t.Fatal("original exact NFT offer unavailable", err)
	}
	seller := strings.Repeat("22", 28)
	sellerAddress, _ := FromKeys(seller, strings.Repeat("77", 28), "mainnet")
	var outputs []UTxO
	fees := new(big.Int)
	for _, payout := range order.Payouts {
		output := UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()}
		for policy := range payout.Expected {
			if policy != "" {
				output.Assets = []Asset{{Unit: order.Policy + order.Name, Quantity: "1"}}
				output.Lovelace = "2000000"
			}
		}
		coins, ok := new(big.Int).SetString(output.Lovelace, 10)
		if !ok || !payout.Expected.Covers(coins, output.Assets) {
			t.Fatal("expected value was lost")
		}
		outputs = append(outputs, output)
		fees.Add(fees, payout.Lovelace)
	}
	outputs = append(outputs, UTxO{Address: sellerAddress, Lovelace: new(big.Int).Sub(order.Price, fees).String()})
	if order.Payouts[1].Label != "Venue fee" || order.Payouts[1].Lovelace.String() != "990000" || !strings.HasPrefix(order.Payouts[1].Address, "addr1q") {
		t.Fatal("legacy fee classification or full address lost")
	}
	redeemer, err := LegacyMarketRedeemer("jpg-legacy-offers", "fill")
	if err != nil {
		t.Fatal(err)
	}
	evaluate := legacyPurchaseEvaluator(t, "jpg-legacy-offers")
	assert := func(name string, out []UTxO, signers []string, receipt, mixed, expected bool) {
		t.Helper()
		if err := evaluate(witness.Source, redeemer, out, signers, receipt, mixed); (err == nil) != expected {
			t.Fatalf("%s expected %v: %v", name, expected, err)
		}
	}
	assert("original offer acceptance", outputs, []string{seller}, false, false, true)
	withoutSeller := append([]UTxO(nil), outputs[:len(outputs)-1]...)
	assert("missing seller proceeds with same sole body actor", withoutSeller, []string{seller}, false, false, true)
	unrelatedChange := append([]UTxO(nil), outputs...)
	unrelatedChange[len(unrelatedChange)-1].Address, _ = FromKeys(strings.Repeat("66", 28), strings.Repeat("88", 28), "mainnet")
	assert("seller proceeds redirected to unrelated change with same body actor", unrelatedChange, []string{seller}, false, false, true)
	if err := evaluate(witness.Source, cbor.Tag{Number: 122, Content: []any{int64(0)}}, outputs, []string{seller}, false, false); err != nil {
		t.Fatal("deployed acceptance decoder boundary changed", err)
	}
	assert("extra body signer", outputs, []string{seller, strings.Repeat("55", 28)}, false, false, false)
	assert("no body signer", outputs, nil, false, false, false)
	assert("second datum input", outputs, []string{seller}, false, true, false)
	receiptOutputs := append([]UTxO(nil), outputs...)
	receiptOutputs[len(receiptOutputs)-1].Assets = []Asset{{Unit: legacyPurchaseReceipt(t), Quantity: "1"}}
	assert("unrelated native mint in acceptance", receiptOutputs, []string{seller}, true, false, true)
	receiptOutputs = append([]UTxO(nil), outputs...)
	receiptOutputs[2].Assets = append(append([]Asset(nil), outputs[2].Assets...), Asset{Unit: legacyPurchaseReceipt(t), Quantity: "1"})
	assert("native mint beside exact requested NFT", receiptOutputs, []string{seller}, true, false, true)
	for _, bad := range []any{cbor.Tag{Number: 121, Content: []any{}}, cbor.Tag{Number: 123, Content: []any{}}, int64(0)} {
		if err := evaluate(witness.Source, bad, outputs, []string{seller}, false, false); err == nil {
			t.Fatal("wrong acceptance redeemer accepted")
		}
	}
	for index, payout := range order.Payouts {
		changed := append([]UTxO(nil), outputs...)
		if len(changed[index].Assets) > 0 {
			changed[index].Assets = nil
		} else {
			changed[index].Lovelace = new(big.Int).Sub(payout.Lovelace, big.NewInt(1)).String()
		}
		assert("underpaid expected map", changed, []string{seller}, false, false, false)
		// A different stake credential with the same payment key is not the
		// expected full address and must not satisfy this original payout.
		a, _ := Address(payout.Address, "mainnet", false)
		key := a.PayloadPayload().(common.AddressPayloadKeyHash).Hash.String()
		changed = append([]UTxO(nil), outputs...)
		changed[index].Address, _ = FromKeys(key, strings.Repeat("88", 28), "mainnet")
		assert("changed exact payout stake", changed, []string{seller}, false, false, false)
	}
}

func legacyPurchaseRebindDatum(t *testing.T, source UTxO, datum any, coins string, assets []Asset) UTxO {
	t.Helper()
	raw, err := PlutusDataCBOR(datum)
	if err != nil {
		t.Fatal(err)
	}
	source.Datum = hex.EncodeToString(raw)
	source.DatumHash = common.Blake2b256Hash(raw).String()
	source.Lovelace, source.Assets = coins, assets
	return source
}

func legacyPurchaseADAMap(coins int64) any {
	return map[any]any{cbor.ByteString(""): cbor.Tag{Number: 121, Content: []any{int64(0), map[any]any{cbor.ByteString(""): coins}}}}
}

func TestLegacyJPGOffersAskAndCollectionDeployedPrograms(t *testing.T) {
	var witness legacyWitness
	for _, w := range legacyWitnesses(t) {
		if w.Profile == "jpg-legacy-offers" {
			witness = w
		}
	}
	original, err := ParseLegacyJPGOrder(witness.Source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	v, err := Datum(witness.Source.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, originalFields, _ := Constr(v)
	rows := originalFields[1].([]any)
	copyDatum := func(expected any) any {
		copiedRows := append([]any(nil), rows...)
		_, payout, _ := Constr(rows[2])
		copiedRows[2] = cbor.Tag{Number: 121, Content: []any{payout[0], expected}}
		return cbor.Tag{Number: 121, Content: []any{originalFields[0], copiedRows}}
	}
	buyer := strings.Repeat("22", 28)
	buyerAddress, _ := FromKeys(buyer, strings.Repeat("77", 28), "mainnet")
	evaluate := legacyPurchaseEvaluator(t, "jpg-legacy-offers")
	redeemer, _ := LegacyMarketRedeemer("jpg-legacy-offers", "buy")
	unit := original.Policy + original.Name
	ask := legacyPurchaseRebindDatum(t, witness.Source, copyDatum(legacyPurchaseADAMap(100_000_000)), "2000000", []Asset{{Unit: unit, Quantity: "1"}})
	order, err := ParseLegacyJPGOrder(ask, "mainnet")
	if err != nil || order.Kind != "ask" || order.Price.String() != "102490000" {
		t.Fatal("synthetic exact-payout ADA ask unavailable", err)
	}
	outputs := []UTxO{{Address: buyerAddress, Lovelace: "2000000", Assets: []Asset{{Unit: unit, Quantity: "1"}, {Unit: legacyPurchaseReceipt(t), Quantity: "1"}}}}
	for _, payout := range order.Payouts {
		outputs = append(outputs, UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()})
	}
	outputs = append(outputs, UTxO{Address: order.Seller, Lovelace: ask.Lovelace})
	if err := evaluate(ask, redeemer, outputs, []string{buyer}, true, false); err != nil {
		t.Fatal("legacy JPG ask rejects native receipt minted beside buyer NFT", err)
	}
	if err := evaluate(ask, redeemer, outputs, []string{buyer, strings.Repeat("55", 28)}, true, false); err == nil {
		t.Fatal("legacy JPG ask accepted extra body signer")
	}
	for _, mutation := range []string{"no-signer", "mixed-input", "missing-fee"} {
		changed := append([]UTxO(nil), outputs...)
		signers, mixed := []string{buyer}, false
		switch mutation {
		case "no-signer":
			signers = nil
		case "mixed-input":
			mixed = true
		case "missing-fee":
			changed[2].Lovelace = "0"
		}
		if err := evaluate(ask, redeemer, changed, signers, true, mixed); err == nil {
			t.Fatal("unsafe legacy JPG ask accepted", mutation)
		}
	}
	// This general swap program checks its requested payouts, not delivery of
	// the source NFT to the caller. Final-body validation must enforce delivery
	// and conservation independently; synthetic V1 contexts do not do so.
	missingNFT := append([]UTxO(nil), outputs...)
	missingNFT[0].Assets = missingNFT[0].Assets[1:]
	if err := evaluate(ask, redeemer, missingNFT, []string{buyer}, true, false); err != nil {
		t.Fatal("generic expected-value program's delivery boundary changed", err)
	}

	wildcard := map[any]any{cbor.ByteString(string(legacyPurchaseHex(t, original.Policy))): cbor.Tag{Number: 121, Content: []any{int64(1), map[any]any{}}}}
	collection := legacyPurchaseRebindDatum(t, witness.Source, copyDatum(wildcard), witness.Source.Lovelace, nil)
	collectionOrder, err := ParseLegacyJPGOrder(collection, "mainnet")
	if err != nil || collectionOrder.Kind != "collection" || collectionOrder.Policy != original.Policy {
		t.Fatal("strict collection offer unavailable", err)
	}
	var fillOutputs []UTxO
	fees := new(big.Int)
	for _, payout := range collectionOrder.Payouts {
		out := UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()}
		if _, wantsNFT := payout.Expected[original.Policy]; wantsNFT {
			out.Assets, out.Lovelace = []Asset{{Unit: original.Policy + "42", Quantity: "1"}}, "2000000"
		}
		fees.Add(fees, payout.Lovelace)
		fillOutputs = append(fillOutputs, out)
	}
	fillOutputs = append(fillOutputs, UTxO{Address: buyerAddress, Lovelace: new(big.Int).Sub(collectionOrder.Price, fees).String()})
	if err := evaluate(collection, redeemer, fillOutputs, []string{buyer}, false, false); err != nil {
		t.Fatal("legacy JPG collection wildcard rejects supported NFT", err)
	}
	fillOutputs[2].Assets = []Asset{{Unit: strings.Repeat("aa", 28) + "42", Quantity: "1"}}
	if err := evaluate(collection, redeemer, fillOutputs, []string{buyer}, false, false); err == nil {
		t.Fatal("collection wildcard accepted a different policy")
	}
}

func TestLegacyJPGPurchaseAuthenticationAndRedeemerBoundaries(t *testing.T) {
	var source UTxO
	for _, witness := range legacyWitnesses(t) {
		if witness.Profile == "jpg-legacy-offers" {
			source = witness.Source
		}
	}
	for _, mutation := range []struct {
		name   string
		change func(*UTxO)
	}{
		{"changed hash", func(u *UTxO) { u.DatumHash = strings.Repeat("00", 32) }},
		{"inline source", func(u *UTxO) { u.DatumType = "inline" }},
		{"wrong deployment", func(u *UTxO) { u.Address = LegacyJPGAddress }},
		{"invalid escrow", func(u *UTxO) { u.Lovelace = "0" }},
		{"token-swap source", func(u *UTxO) { u.Assets = []Asset{{Unit: strings.Repeat("aa", 28) + "41", Quantity: "1"}} }},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			changed := source
			mutation.change(&changed)
			if _, err := ParseLegacyJPGOrder(changed, "mainnet"); err == nil {
				t.Fatal("unsupported order authenticated")
			}
		})
	}
	if _, err := ParseLegacyJPGOrder(source, "preprod"); err == nil {
		t.Fatal("wrong-network order authenticated")
	}
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v3", "jpg-legacy-offers"} {
		for _, action := range []string{"buy", "fill", "accept"} {
			redeemer, err := LegacyMarketRedeemer(profile, action)
			if action != "buy" && profile != "jpg-legacy-offers" {
				if err == nil {
					t.Fatal("unsupported profile action returned a redeemer")
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			index, fields, ok := Constr(redeemer)
			want := uint64(0)
			if profile == "jpg-legacy-offers" {
				want = 1
			}
			if !ok || index != want || len(fields) != 0 {
				t.Fatal("noncanonical purchase redeemer")
			}
		}
	}
}
