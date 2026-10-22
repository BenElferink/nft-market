package cardano

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jabLegacyTestAddress(t *testing.T, pay, stake string) string {
	t.Helper()
	a, e := FromKeys(pay, stake, "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func jabLegacyTestDatum(t *testing.T, price int64, bps *int64, seller, royalty string) any {
	t.Helper()
	s, e := JabAddressFromBech32(seller)
	if e != nil {
		t.Fatal(e)
	}
	sd, e := JabAddressData(s)
	if e != nil {
		t.Fatal(e)
	}
	p, _ := hex.DecodeString(strings.Repeat("33", 28))
	r := marketC(1)
	if bps != nil {
		a, e := JabAddressFromBech32(royalty)
		if e != nil {
			t.Fatal(e)
		}
		ad, e := JabAddressData(a)
		if e != nil {
			t.Fatal(e)
		}
		r = marketC(0, marketC(0, *bps, ad))
	}
	return marketC(0, sd, price, marketC(0, p, []byte{0x44}), r)
}
func jabLegacyTestSource(t *testing.T, datum any) UTxO {
	t.Helper()
	raw := encoded(t, datum)
	sum := blake2b.Sum256(raw)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("aa", 32), Index: 0}, Address: marketScriptAddress(t, JabLegacyHash), Datum: hex.EncodeToString(raw), DatumType: "hash", DatumHash: hex.EncodeToString(sum[:]), Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}}
}
func jabLegacyProofProgram(t *testing.T) common.PlutusV1Script {
	t.Helper()
	var f struct {
		PaymentHash, CBOR, BytecodeSha256 string
		SerializedBytes                   int
	}
	legacyFixture(t, "jab-legacy-deployment.json", &f)
	raw, e := hex.DecodeString(f.CBOR)
	if e != nil {
		t.Fatal(e)
	}
	p := common.PlutusV1Script(raw)
	sha := sha256.Sum256(raw)
	if f.PaymentHash != JabLegacyHash || p.Hash().String() != JabLegacyHash || f.SerializedBytes != 4705 || len(raw) != 4705 || hex.EncodeToString(sha[:]) != f.BytecodeSha256 {
		t.Fatal("JOB legacy binary identity differs")
	}
	return p
}
func jabLegacyProofParams(t *testing.T) []int64 {
	t.Helper()
	var f struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &f)
	m := f.CostModels["PlutusV1"]
	if len(m) == 0 {
		t.Fatal("missing V1 cost model")
	}
	params := make([]int64, len(m))
	for i := range params {
		v, ok := m[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V1 parameter")
		}
		params[i] = v
	}
	return params
}
func jabLegacyPlutus(t *testing.T, raw []byte) data.PlutusData {
	t.Helper()
	v, e := data.Decode(raw)
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestJabLegacyExactDeployedProgramBoundaries(t *testing.T) {
	p := jabLegacyProofProgram(t)
	ctx, e := common.PooledEvalContext(lang.LanguageVersionV1, 11, jabLegacyProofParams(t))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		ProtocolMajor uint
		ScriptHash    string
		Vectors       []struct {
			Name, DatumCBOR, RedeemerCBOR, ContextCBOR string
			Expected                                   bool
		}
	}
	legacyFixture(t, "jab-legacy-program-vectors.json", &fixture)
	if fixture.ProtocolMajor != 11 || fixture.ScriptHash != JabLegacyHash || len(fixture.Vectors) != 60 {
		t.Fatal("JOB boundary proof vectors missing")
	}
	seen := map[string]bool{}
	accepted := 0
	for _, v := range fixture.Vectors {
		if seen[v.Name] {
			t.Fatal("duplicate vector", v.Name)
		}
		seen[v.Name] = true
		t.Run(v.Name, func(t *testing.T) {
			decode := func(s string) data.PlutusData {
				b, e := hex.DecodeString(s)
				if e != nil {
					t.Fatal(e)
				}
				return jabLegacyPlutus(t, b)
			}
			units, e := p.Evaluate(decode(v.DatumCBOR), decode(v.RedeemerCBOR), decode(v.ContextCBOR), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ctx)
			if (e == nil) != v.Expected {
				t.Fatal("exact JOB program outcome differs", e)
			}
			if units.Memory <= 0 || units.Steps <= 0 {
				t.Fatal("program did not execute")
			}
		})
		if v.Expected {
			accepted++
		}
	}
	if accepted != 35 {
		t.Fatal("missing success/control evidence")
	}
	for _, name := range []string{"buy-aggro-hash-service-marker", "buy-seller-wrong-stake", "buy-treasury-wrong-stake", "buy-seller-split-across-two-outputs", "buy-royalty-and-treasury-alias-5000000", "cancel-no-returned-value", "cancel-negative-price", "cancel-pointer-seller-stake", "cancel-two-script-inputs", "unrecognized-offer-redeemer-constructor"} {
		if !seen[name] {
			t.Fatal("missing decisive branch proof", name)
		}
	}
}

func TestJabLegacyPlannersAndFinalPayoutShapesExecuteExactProgram(t *testing.T) {
	p := jabLegacyProofProgram(t)
	eval, e := common.PooledEvalContext(lang.LanguageVersionV1, 11, jabLegacyProofParams(t))
	if e != nil {
		t.Fatal(e)
	}
	seller := jabLegacyTestAddress(t, strings.Repeat("11", 28), strings.Repeat("22", 28))
	royalty := jabLegacyTestAddress(t, strings.Repeat("55", 28), strings.Repeat("66", 28))
	var f struct {
		Vectors []struct{ Name, ContextCBOR string }
	}
	legacyFixture(t, "jab-legacy-program-vectors.json", &f)
	contextRaw := f.Vectors[0].ContextCBOR
	bps500, bps99, bps100 := int64(500), int64(99), int64(100)
	for _, row := range []struct {
		name            string
		price           int64
		bps             *int64
		seller, royalty string
		fee, r, sale    string
	}{
		{"normal", 100000001, &bps500, seller, royalty, "2000000", "5000000", "93000001"},
		{"small", 2000000, nil, seller, royalty, "0", "0", "2000000"},
		{"fee-before-threshold", 49999999, nil, seller, royalty, "0", "0", "49999999"},
		{"fee-at-threshold", 50000000, nil, seller, royalty, "1000000", "0", "49000000"},
		{"fee-truncation", 50000050, nil, seller, royalty, "1000001", "0", "49000049"},
		{"royalty-below-threshold", 100000000, &bps99, seller, royalty, "2000000", "0", "98000000"},
		{"royalty-at-threshold", 100000000, &bps100, seller, royalty, "2000000", "1000000", "97000000"},
		{"self-royalty", 100000000, &bps500, seller, seller, "2000000", "0", "98000000"},
		{"royalty-treasury-alias", 100000000, &bps500, seller, JabLegacyTreasuryAddress(), "2000000", "5000000", "93000000"},
		{"seller-treasury-alias", 100000000, &bps500, JabLegacyTreasuryAddress(), royalty, "0", "5000000", "95000000"},
	} {
		t.Run(row.name, func(t *testing.T) {
			datum := jabLegacyTestDatum(t, row.price, row.bps, row.seller, row.royalty)
			u := jabLegacyTestSource(t, datum)
			plan, e := PlanJabLegacyPurchase(u, "mainnet")
			if e != nil {
				t.Fatal(e)
			}
			if plan.VenueFeeLovelace.String() != row.fee || plan.RoyaltyLovelace.String() != row.r || plan.SellerLovelace.String() != row.sale || !plan.CombinesSellerAndEscrow || !plan.RequiresUniquePayoutAddresses || !plan.ForbidsPubkeyOutputDatums || !plan.RequiresSourceNFT || !plan.RequiresBuyerDelivery || !plan.ProgramAllowsAdditionalSigners || !plan.ForbidsInlineDatums || !plan.ForbidsReferenceInputs || !plan.RequiresSingleSigner || plan.AggroFeeSignerCompatible {
				t.Fatal("incorrect economics or boundaries", plan)
			}
			if new(big.Int).Add(plan.SellerLovelace, plan.DepositLovelace).Cmp(plan.SellerPayoutLovelace) != 0 {
				t.Fatal("source deposit not in seller's single payout")
			}
			sum := new(big.Int)
			seen := map[string]bool{}
			outs := []any{}
			for _, payout := range plan.Payouts {
				if seen[payout.Address] {
					t.Fatal("duplicate full payout address")
				}
				seen[payout.Address] = true
				sum.Add(sum, payout.Lovelace)
				a, e := JabAddressFromBech32(payout.Address)
				if e != nil {
					t.Fatal(e)
				}
				ad, e := JabAddressData(a)
				if e != nil {
					t.Fatal(e)
				}
				outs = append(outs, marketC(0, ad, map[cbor.ByteString]any{"": map[cbor.ByteString]any{"": payout.Lovelace}}, marketC(1)))
			}
			if sum.Cmp(new(big.Int).Add(plan.Price, plan.DepositLovelace)) != 0 {
				t.Fatal("price/escrow accounting mismatch")
			}
			// The deployed program does not check buyer delivery; this correct buyer
			// output is an independent adapter obligation in the final transaction.
			a, _ := JabAddressFromBech32(jabLegacyTestAddress(t, strings.Repeat("77", 28), strings.Repeat("88", 28)))
			ad, _ := JabAddressData(a)
			policy, _ := hex.DecodeString(strings.Repeat("33", 28))
			outs = append(outs, marketC(0, ad, map[cbor.ByteString]any{"": map[cbor.ByteString]any{"": uint64(2000000)}, cbor.ByteString(string(policy)): map[cbor.ByteString]any{cbor.ByteString(string([]byte{0x44})): uint64(1)}}, marketC(1)))
			cb, _ := hex.DecodeString(contextRaw)
			var value any
			if e = Decode(cb, &value); e != nil {
				t.Fatal(e)
			}
			_, root, _ := Constr(value)
			_, info, _ := Constr(root[0])
			info[1] = outs
			rawContext := encoded(t, value)
			rawDatum := encoded(t, datum)
			rawRedeemer := encoded(t, plan.Redeemer)
			if _, e = p.Evaluate(jabLegacyPlutus(t, rawDatum), jabLegacyPlutus(t, rawRedeemer), jabLegacyPlutus(t, rawContext), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, eval); e != nil {
				t.Fatal("planned single-output settlement fails exact program", e)
			}
		})
	}
}

func TestJabLegacyMinimalOwnerRecoveryPreservesNonstandardActualValue(t *testing.T) {
	seller := jabLegacyTestAddress(t, strings.Repeat("11", 28), strings.Repeat("22", 28))
	royalty := jabLegacyTestAddress(t, strings.Repeat("55", 28), strings.Repeat("66", 28))
	negative := int64(-100)
	raw := jabLegacyTestDatum(t, -1, &negative, seller, royalty)
	_, f, _ := Constr(raw)
	owner, _ := hex.DecodeString(strings.Repeat("11", 28))
	f[0] = marketC(0, marketC(0, owner), marketC(0, marketC(1, int64(1), int64(2), int64(3))))
	f[2] = marketC(0, []byte{1}, []byte{})
	u := jabLegacyTestSource(t, raw)
	u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("aa", 28), Quantity: "7"})
	if _, e := PlanJabLegacyPurchase(u, "mainnet"); e == nil {
		t.Fatal("nonstandard metadata enabled purchase")
	}
	plan, e := PlanJabLegacyRecovery(u, "mainnet", seller)
	if e != nil {
		t.Fatal(e)
	}
	if plan.InputLovelace.String() != u.Lovelace || len(plan.InputAssets) != 2 || plan.InputAssets[1].Quantity != "7" || plan.RefundAddress != seller || plan.Migration != "two-step" || !plan.ForbidsPubkeyOutputDatums {
		t.Fatal("full recovery value lost")
	}
	plan.InputAssets[0].Quantity = "2"
	if u.Assets[0].Quantity != "1" {
		t.Fatal("recovery plan aliases source assets")
	}
	wrong := jabLegacyTestAddress(t, strings.Repeat("22", 28), "")
	if _, e = PlanJabLegacyRecovery(u, "mainnet", wrong); e == nil {
		t.Fatal("stake-only owner accepted")
	}
	for _, change := range []func(*UTxO){func(x *UTxO) { x.DatumHash = strings.Repeat("00", 32) }, func(x *UTxO) { x.DatumType = "inline" }, func(x *UTxO) { x.Address = seller }, func(x *UTxO) { x.Assets = append(x.Assets, x.Assets[0]) }} {
		changed := u
		change(&changed)
		if _, e = PlanJabLegacyRecovery(changed, "mainnet", seller); e == nil {
			t.Fatal("unauthenticated/malformed recovery source accepted")
		}
	}
	if _, e = PlanJabLegacyRecovery(u, "preprod", seller); e == nil {
		t.Fatal("wrong network accepted")
	}
	if _, e = JabLegacyRedeemer("accept-offer"); e == nil {
		t.Fatal("invented offer branch")
	}
	if _, e = ParseJabLegacyRecoveryDatum(marketC(0, append(f, uint64(0))...), "mainnet"); e == nil {
		t.Fatal("extra recovery field accepted")
	}
}

func TestJabLegacyOriginalMainnetPreimagesRemainAuthenticated(t *testing.T) {
	var fixture struct {
		Witnesses []struct {
			TxHash, DatumHash, DatumCbor, RedeemerCbor, ScriptHash string
			ValidContract                                          bool
			Source                                                 UTxO
		}
	}
	legacyFixture(t, "jab-legacy-mainnet.json", &fixture)
	if len(fixture.Witnesses) != 3 {
		t.Fatal("original witnesses missing")
	}
	for _, w := range fixture.Witnesses {
		u := w.Source
		u.Datum, u.DatumType, u.DatumHash = w.DatumCbor, "hash", w.DatumHash
		d, e := ParseJabLegacyRecoveryDatum(u.Datum, "mainnet")
		if e != nil {
			t.Fatal(e)
		}
		owner, _ := FromKeys(d.Owner, "", "mainnet")
		plan, e := PlanJabLegacyRecovery(u, "mainnet", owner)
		if e != nil || !w.ValidContract || w.ScriptHash != JabLegacyHash || len(plan.InputAssets) != len(u.Assets) {
			t.Fatal("historical recovery source rejected", w.TxHash, e)
		}
		if _, e = PlanJabLegacyPurchase(u, "mainnet"); e != nil {
			t.Fatal("original ask subset rejected", e)
		}
		// Semantic short-tag substitution changes the committed datum preimage.
		v, e := Datum(u.Datum)
		if e != nil {
			t.Fatal(e)
		}
		_, fields, _ := Constr(v)
		u.Datum = hex.EncodeToString(encoded(t, marketC(0, fields...)))
		if _, e = PlanJabLegacyRecovery(u, "mainnet", owner); e == nil {
			t.Fatal("normalized preimage authenticated under original hash")
		}
	}
}
