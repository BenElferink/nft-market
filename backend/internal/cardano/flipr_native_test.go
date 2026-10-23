package cardano

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	ledgercbor "github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func TestFliprNativeExactProgramAnd112Boundaries(t *testing.T) {
	var deployments struct {
		Profiles []struct{ ID, PaymentHash, CBOR string }
	}
	legacyFixture(t, "legacy-deployments.json", &deployments)
	var fixture struct {
		ProtocolMajor                                 uint
		Hash, ProgramCborSha256, DebruijnPrettySha256 string
		ProgramSize                                   int
		AST                                           struct {
			OnlyRedeemerConstructors         []int
			OnlyDatumConstructor, FieldCount int
			PaymentFields                    []int
		}
		Vectors []struct {
			Name, Hash, DatumCBOR, RedeemerCBOR, ContextCBOR string
			Expected                                         bool
		}
	}
	legacyFixture(t, "flipr-native-program-vectors.json", &fixture)
	var raw []byte
	for _, p := range deployments.Profiles {
		if p.ID == "flipr-v2" {
			raw = legacyPurchaseHex(t, p.CBOR)
		}
	}
	program := common.PlutusV1Script(raw)
	if program.Hash().String() != fixture.Hash || fixture.Hash != legacyMarketHashes["flipr-v2"] || len(raw) != fixture.ProgramSize || hex.EncodeToString(fliprNativeSHA(raw)) != fixture.ProgramCborSha256 {
		t.Fatal("native proof does not match complete deployed v2 bytes")
	}
	var flat []byte
	if err := Decode(raw, &flat); err != nil {
		t.Fatal(err)
	}
	p, err := syn.DecodeDeBruijn(flat)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(fliprNativeSHA([]byte(syn.Pretty(p)))) != fixture.DebruijnPrettySha256 || len(fixture.AST.OnlyRedeemerConstructors) != 2 || fixture.AST.OnlyRedeemerConstructors[0] != 0 || fixture.AST.OnlyRedeemerConstructors[1] != 1 || fixture.AST.OnlyDatumConstructor != 0 || fixture.AST.FieldCount != 10 || len(fixture.AST.PaymentFields) != 2 || fixture.AST.PaymentFields[0] != 6 || fixture.AST.PaymentFields[1] != 7 {
		t.Fatal("complete AST/dispatcher certificate differs")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for i := range params {
		var ok bool
		params[i], ok = model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("cost model incomplete")
		}
	}
	ctx, err := common.PooledEvalContext(lang.LanguageVersionV1, fixture.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	decoded := func(raw string) data.PlutusData {
		v, err := data.Decode(legacyPurchaseHex(t, raw))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if len(fixture.Vectors) != 112 {
		t.Fatal("native semantic boundaries missing")
	}
	seen := map[string]bool{}
	for _, v := range fixture.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			if v.Hash != fixture.Hash || seen[v.Name] {
				t.Fatal("duplicate or wrong-deployment vector")
			}
			seen[v.Name] = true
			_, err := program.Evaluate(decoded(v.DatumCBOR), decoded(v.RedeemerCBOR), decoded(v.ContextCBOR), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ctx)
			if (err == nil) != v.Expected {
				t.Fatalf("deployed native result changed: %v", err)
			}
		})
	}
}
func fliprNativeSHA(raw []byte) []byte { sum := sha256.Sum256(raw); return sum[:] }

func fliprNativeFixture(t *testing.T, price uint64, name string) (UTxO, string) {
	t.Helper()
	datum, u := fliprPurchaseFixture(t, "flipr-v2", price, 100, 5)
	u.Ref = Ref{TxHash: strings.Repeat("88", 32), Index: 0}
	fields := datum.Content.([]any)
	fields[6] = legacyPurchaseHex(t, strings.Repeat("aa", 28))
	if name == "" {
		fields[7] = []byte{}
	} else {
		fields[7] = legacyPurchaseHex(t, name)
	}
	u.Datum = hex.EncodeToString(encoded(t, cbor.Tag{Number: 121, Content: fields}))
	raw := legacyPurchaseHex(t, u.Datum.(string))
	hash := blake2b.Sum256(raw)
	u.DatumHash = hex.EncodeToString(hash[:])
	buyer, _ := FromKeys(strings.Repeat("66", 28), strings.Repeat("77", 28), "mainnet")
	return u, buyer
}

func TestFliprNativeAuthenticatedValuePlansAndMinima(t *testing.T) {
	for _, name := range []string{"bb", ""} {
		u, buyer := fliprNativeFixture(t, 9007199254740993, name)
		p, err := PlanFliprNativePurchase(u, buyer, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if p.PriceLovelace.Sign() != 0 || p.NativePrice.Quantity != "9007199254740993" || p.NativePrice.Name != name || p.NativePrice.AnyToken || p.PriceAssets[0].Quantity != p.NativePrice.Quantity || p.PriceAssets[0].Unit != strings.Repeat("aa", 28)+name || p.FixedVenueFeeQuantity.String() != "135107988821114" || p.ExtraFeeQuantity.String() != "45035996273704" || p.RoyaltyQuantity.String() != "900719925474099" {
			t.Fatal("native quantities rounded or converted to ADA", p)
		}
		if !p.RequiresSingleSigner || !p.RequiresSourceNFT || !p.RequiresBuyerDelivery || !p.RequiresSingleScriptInput || !p.ForbidsInlineDatums || !p.ForbidsReferenceInputs || !p.RequiresFeeReceipt {
			t.Fatal("missing independent safety policy")
		}
		normalized, err := NormalizeFliprNativeBuy(p, "4310", strings.Repeat("ab", 28))
		if err != nil {
			t.Fatal(err)
		}
		if p.PriceLovelace.Sign() != 0 || normalized.PriceLovelace.Sign() <= 0 || normalized.PriceLovelace.Cmp(big.NewInt(10000000)) >= 0 || normalized.FundingLovelace.Cmp(new(big.Int).Add(normalized.PriceLovelace, normalized.NFTDepositLovelace)) != 0 {
			t.Fatal("native ADA funding includes raw price", normalized.PriceLovelace)
		}
		for _, output := range normalized.Payouts {
			if output.Lovelace.Sign() <= 0 {
				t.Fatal("native output missing ADA minimum")
			}
			if output.Label == "Source escrow returned to owner" && output.Lovelace.Cmp(p.SourceLovelace) < 0 {
				t.Fatal("source ADA was consumed")
			}
			if output.Label == "NFT delivery" && (len(output.Assets) != 2 || output.Assets[1].Unit != normalized.Receipt.Unit) {
				t.Fatal("buyer NFT/receipt delivery missing", output)
			}
		}
		if err := ValidateLegacyFeeReceipt(legacyFeeTransaction(t, normalized.Receipt, nil), normalized.Receipt); err != nil {
			t.Fatal("exact native fee policy rejected", err)
		}
		owner, _ := FromKeys(p.Datum.Owner, "", "mainnet")
		if _, err = PlanFliprNativePurchase(u, owner, "mainnet"); err == nil {
			t.Fatal("owner self-purchase accepted")
		}
		for _, scenario := range []string{"hash", "inline", "wrong-network", "wrong-deployment", "source-nft", "source-quantity", "source-extra-zero"} {
			changed := u
			network := "mainnet"
			changed.Assets = append([]Asset(nil), u.Assets...)
			switch scenario {
			case "hash":
				changed.DatumHash = strings.Repeat("00", 32)
			case "inline":
				changed.DatumType = "inline"
			case "wrong-network":
				network = "preview"
			case "wrong-deployment":
				changed.Address = tokenRiotTestAddress(t, tokenRiotTestBuyer())
			case "source-nft":
				changed.Assets[0].Unit = strings.Repeat("cd", 28)
			case "source-quantity":
				changed.Assets[0].Quantity = "2"
			case "source-extra-zero":
				changed.Assets = append(changed.Assets, Asset{Unit: strings.Repeat("cd", 28), Quantity: "0"})
			}
			if _, err = PlanFliprNativePurchase(changed, buyer, network); err == nil {
				t.Fatal("invalid native source accepted", scenario)
			}
		}
	}
}

func TestFliprNativeRejectsInvalidPriceAndParameterDomains(t *testing.T) {
	u, buyer := fliprNativeFixture(t, 100000001, "bb")
	d, err := ParseFliprNativeDatum(u.Datum, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"price-zero", "royalty-high", "extra-high", "malformed-payment-policy", "malformed-payment-name"} {
		copy := *d
		switch scenario {
		case "price-zero":
			copy.Quantity = new(big.Int)
		case "royalty-high":
			copy.RoyaltyParameter = big.NewInt(981)
		case "extra-high":
			copy.ExtraFeeParameter = big.NewInt(21)
		case "malformed-payment-policy":
			copy.PaymentPolicy = "aa"
		case "malformed-payment-name":
			copy.PaymentName = "f"
		}
		if _, err = PlanFliprNativeBuy(&copy, u, buyer, "mainnet"); err == nil {
			t.Fatal("unsupported native terms admitted", scenario)
		}
	}
}

// Evaluate the normalized helper outputs with their actual source-bound mint
// in a language-correct V1 context. Final body/wallet integration remains a
// separate acceptance gate; this does not sign or submit a transaction.
func TestFliprNativeNormalizedPlanExecutesWithExactReceipt(t *testing.T) {
	u, buyer := fliprNativeFixture(t, 100000000, "bb")
	pure, err := PlanFliprNativePurchase(u, buyer, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := NormalizeFliprNativeBuy(pure, "4310", strings.Repeat("ab", 28))
	if err != nil {
		t.Fatal(err)
	}
	var deployments struct{ Profiles []struct{ ID, CBOR string } }
	legacyFixture(t, "legacy-deployments.json", &deployments)
	var program common.PlutusV1Script
	for _, p := range deployments.Profiles {
		if p.ID == "flipr-v2" {
			program = common.PlutusV1Script(legacyPurchaseHex(t, p.CBOR))
		}
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for i := range params {
		params[i] = model[strconv.Itoa(i)]
	}
	eval, err := common.PooledEvalContext(lang.LanguageVersionV1, 11, params)
	if err != nil {
		t.Fatal(err)
	}
	check := func(payouts []FliprNativePayout, source UTxO) error {
		datum, err := data.Decode(legacyPurchaseHex(t, u.Datum.(string)))
		if err != nil {
			t.Fatal(err)
		}
		redeemer, err := data.Decode(encoded(t, plan.Redeemer))
		if err != nil {
			t.Fatal(err)
		}
		resolved := legacyPurchaseLedgerInput(t, source)
		var hash common.Blake2b256
		copy(hash[:], legacyPurchaseHex(t, u.DatumHash))
		funding := UTxO{Ref: Ref{TxHash: strings.Repeat("99", 32)}, Address: buyer, Lovelace: "1000000000", Assets: []Asset{{Unit: plan.PriceAssets[0].Unit, Quantity: plan.Quantity.String()}}}
		var signer common.Blake2b224
		copy(signer[:], legacyPurchaseHex(t, plan.RequiredSigner))
		info := script.TxInfoV1{Inputs: []script.ResolvedInput{script.ResolvedInput(resolved), script.ResolvedInput(legacyPurchaseLedgerInput(t, funding))}, Fee: big.NewInt(200000), Data: script.KeyValuePairs[common.Blake2b256, data.PlutusData]{{Key: hash, Value: datum}}, Signatories: []common.Blake2b224{signer}}
		for _, payout := range payouts {
			out := UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String(), Assets: payout.Assets}
			info.Outputs = append(info.Outputs, legacyPurchaseLedgerInput(t, out).Output)
		}
		change := new(big.Int).Sub(big.NewInt(999800000), plan.FundingLovelace)
		info.Outputs = append(info.Outputs, legacyPurchaseLedgerInput(t, UTxO{Address: buyer, Lovelace: change.String()}).Output)
		var policy common.Blake2b224
		copy(policy[:], legacyPurchaseHex(t, plan.Receipt.Policy))
		info.Mint = common.NewMultiAsset(map[common.Blake2b224]map[ledgercbor.ByteString]common.MultiAssetTypeMint{policy: {ledgercbor.NewByteString(legacyPurchaseHex(t, plan.Receipt.Unit[56:])): big.NewInt(1)}})
		context := script.NewScriptContextV1V2(info, script.ScriptPurposeSpending{Input: resolved, Datum: datum}).ToPlutusData()
		_, err = program.Evaluate(datum, redeemer, context, common.ExUnits{Memory: 100000000, Steps: 100000000000}, eval)
		return err
	}
	if err = check(plan.Payouts, u); err != nil {
		t.Fatal("normalized native plan/receipt rejected", err)
	}
	for _, label := range []string{"Seller", "Venue fee", "Collection royalties"} {
		changed := append([]FliprNativePayout(nil), plan.Payouts...)
		for i, output := range changed {
			if output.Label == label {
				changed[i].Assets = append([]Asset(nil), output.Assets...)
				n, _ := new(big.Int).SetString(output.Assets[0].Quantity, 10)
				changed[i].Assets[0].Quantity = n.Sub(n, big.NewInt(1)).String()
				break
			}
		}
		if err = check(changed, u); err == nil {
			t.Fatal("native threshold underpayment accepted", label)
		}
	}
	changed := u
	changed.Assets = []Asset{{Unit: strings.Repeat("34", 28) + "44", Quantity: "1"}}
	if err = check(plan.Payouts, changed); err == nil {
		t.Fatal("wrong own source NFT passed")
	}
	if _, err = NormalizeFliprNativeBuy(plan, "4310", strings.Repeat("ab", 28)); err == nil {
		t.Fatal("normalized receipt duplicated")
	}
	if _, err = NormalizeFliprNativeBuy(pure, "4310", pure.RequiredSigner); err == nil {
		t.Fatal("private key became a buyer signatory")
	}
}

func TestFliprNativeZeroSellerWithFullRoyaltyAndFee(t *testing.T) {
	u, buyer := fliprNativeFixture(t, 1000, "bb")
	d, err := ParseFliprNativeDatum(u.Datum, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	d.RoyaltyParameter = big.NewInt(980)
	plan, err := PlanFliprNativeBuy(d, u, buyer, "mainnet")
	if err != nil || plan.SellerQuantity.Sign() != 0 || plan.Quantity.String() != "1000" || plan.RoyaltyQuantity.String() != "980" {
		t.Fatal("valid zero-seller native branch rejected", plan, err)
	}
	for _, p := range plan.Payouts {
		if p.Label == "Seller" {
			t.Fatal("zero token seller created an artificial native output")
		}
	}
}
