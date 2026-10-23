package cardano

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

type tokenRiotFixtureInput struct {
	Ref
	Address, Lovelace, DatumType, DatumCBOR, DatumHash string
	Assets                                             []Asset
}

func (u tokenRiotFixtureInput) utxo() UTxO {
	return UTxO{Ref: u.Ref, Address: u.Address, Lovelace: u.Lovelace, Assets: u.Assets, DatumType: u.DatumType, Datum: u.DatumCBOR, DatumHash: u.DatumHash}
}

type tokenRiotFixture struct {
	Provenance    struct{ Revision string }
	Programs      map[string]struct{ Hash, Language, CBOR string }
	Configuration tokenRiotFixtureInput
	Witnesses     []struct {
		TxHash, Kind, DatumCBOR, DatumHash, RedeemerCBOR, BodyCBOR string
		ValidContract                                              bool
		Input                                                      tokenRiotFixtureInput
		Outputs                                                    []tokenRiotFixtureInput
	}
}

func tokenRiotTestFixture(t *testing.T) tokenRiotFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/tokenriot-mainnet.json")
	if err != nil {
		t.Fatal(err)
	}
	var f tokenRiotFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}
func tokenRiotTestBytes(t *testing.T, raw string) []byte {
	t.Helper()
	b, err := hex.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func tokenRiotTestEncode(t *testing.T, value any) string {
	t.Helper()
	raw, err := Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}
func tokenRiotTestRewrite(t *testing.T, input UTxO, index int, value any) UTxO {
	t.Helper()
	v, err := Datum(input.Datum)
	if err != nil {
		t.Fatal(err)
	}
	tag, fields, ok := Constr(v)
	if !ok {
		t.Fatal("expected fixture constructor")
	}
	fields[index] = value
	input.Datum = tokenRiotTestEncode(t, tokenRiotConstr(tag, fields...))
	input.DatumHash = ""
	return input
}
func tokenRiotTestValidity() TokenRiotValidity {
	return TokenRiotValidity{From: big.NewInt(1800000000000), Until: big.NewInt(1800000120000)}
}
func tokenRiotTestBuyer() TokenRiotPayTo {
	return TokenRiotPayTo{Payment: strings.Repeat("11", 28), Stake: strings.Repeat("22", 28)}
}
func tokenRiotTestAddress(t *testing.T, value TokenRiotPayTo) string {
	t.Helper()
	address, err := TokenRiotPayToAddress(value, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return address
}
func tokenRiotTestOffer(t *testing.T, ask UTxO, flag int64, owner TokenRiotPayTo) UTxO {
	t.Helper()
	p, err := TokenRiotPayToData(owner)
	if err != nil {
		t.Fatal(err)
	}
	raw := tokenRiotConstr(2, p, tokenRiotConstr(0, tokenRiotTestBytes(t, ask.TxHash), uint64(ask.Index)), tokenRiotConstr(0, big.NewInt(flag)), tokenRiotConstr(0, []byte{}, []byte{}, uint64(0), uint64(0)))
	return UTxO{Ref: Ref{TxHash: strings.Repeat("ab", 32), Index: 1}, Address: ask.Address, Lovelace: "100000000", Assets: []Asset{}, DatumType: "inline", Datum: tokenRiotTestEncode(t, raw)}
}

func TestTokenRiotMainnetWireIdentityAndHistoricalSettlement(t *testing.T) {
	f := tokenRiotTestFixture(t)
	if f.Provenance.Revision != "9b10c035bd9f672d8a171c3a15b66aecdb6cea84" || len(f.Witnesses) != 4 {
		t.Fatal("unexpected Token Riot evidence")
	}
	for _, program := range f.Programs {
		if err := VerifyScript(&Script{CBOR: program.CBOR, Language: program.Language}, program.Hash); err != nil {
			t.Fatal(err)
		}
	}
	configuration := f.Configuration.utxo()
	auth, err := AuthenticateTokenRiotConfig(configuration, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if auth.Config.ServiceDivisor.Int64() != 52 || auth.Config.ServiceFee.Int64() != 1000000 || auth.Config.CancellationFee.Int64() != 5000000 || auth.DatumCBOR != f.Configuration.DatumCBOR {
		t.Fatal("current config differs from authenticated fixture")
	}
	for _, w := range f.Witnesses {
		t.Run(w.TxHash, func(t *testing.T) {
			body := blake2b.Sum256(tokenRiotTestBytes(t, w.BodyCBOR))
			if hex.EncodeToString(body[:]) != w.TxHash || !w.ValidContract {
				t.Fatal("invalid historical body identity")
			}
			datumHash := blake2b.Sum256(tokenRiotTestBytes(t, w.DatumCBOR))
			if hex.EncodeToString(datumHash[:]) != w.DatumHash {
				t.Fatal("invalid historical datum preimage")
			}
			order, err := AuthenticateTokenRiotOrder(w.Input.utxo(), "mainnet")
			if err != nil || order.DatumCBOR != w.DatumCBOR || order.DatumHash != w.DatumHash {
				t.Fatal("order authentication failed", err)
			}
			r, err := ParseTokenRiotRedeemer(w.RedeemerCBOR)
			if err != nil {
				t.Fatal(err)
			}
			var plan *TokenRiotPlan
			if w.Kind == "buy" {
				if r.Kind != "buy" || r.Buyer == nil {
					t.Fatal("historical buy ABI mismatch")
				}
				plan, err = TokenRiotPlanBuy(w.Input.utxo(), configuration, tokenRiotTestAddress(t, *r.Buyer), tokenRiotTestValidity(), "mainnet")
			} else {
				if r.Kind != "remove" {
					t.Fatal("historical remove ABI mismatch")
				}
				plan, err = TokenRiotPlanRemove(w.Input.utxo(), tokenRiotTestAddress(t, order.Datum.Owner), tokenRiotTestValidity(), "mainnet")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, wanted := range plan.Outputs {
				paid := false
				for _, actual := range w.Outputs {
					amount, _ := new(big.Int).SetString(actual.Lovelace, 10)
					if actual.Address != wanted.Address || amount.Cmp(wanted.Lovelace) < 0 || (wanted.ExactLovelace && amount.Cmp(wanted.Lovelace) != 0) {
						continue
					}
					covers := true
					for _, asset := range wanted.Assets {
						found := false
						for _, got := range actual.Assets {
							if asset == got {
								found = true
							}
						}
						covers = covers && found
					}
					if covers {
						paid = true
					}
				}
				if !paid {
					t.Fatalf("historical %s obligation is missing", wanted.Label)
				}
			}
		})
	}
}

func TestTokenRiotStrictAuthenticationAndDatumShapes(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask := f.Witnesses[0].Input.utxo()
	cfg := f.Configuration.utxo()
	bad := []UTxO{ask, ask, ask, ask, ask, ask}
	bad[0].DatumType = "hash"
	bad[1].DatumHash = strings.Repeat("00", 32)
	bad[2].Address = cfg.Address
	bad[3].TxHash = "aa"
	bad[4].Assets = append(append([]Asset(nil), ask.Assets...), ask.Assets...)
	bad[5].Datum = ask.Datum.(string) + "00"
	bad[5].DatumHash = ""
	for i, u := range bad {
		if _, err := AuthenticateTokenRiotOrder(u, "mainnet"); err == nil {
			t.Fatalf("accepted invalid input %d", i)
		}
	}
	if _, err := AuthenticateTokenRiotOrder(ask, "preview"); err == nil {
		t.Fatal("accepted preview deployment")
	}
	for _, assets := range [][]Asset{nil, {{Unit: TokenRiotConfigUnit, Quantity: "2"}}, {{Unit: strings.Repeat("aa", 28), Quantity: "1"}}, append(append([]Asset(nil), cfg.Assets...), cfg.Assets...)} {
		u := cfg
		u.Assets = assets
		if _, err := AuthenticateTokenRiotConfig(u, "mainnet"); err == nil {
			t.Fatal("accepted unauthenticated configuration NFT")
		}
	}
	for _, fee := range []any{tokenRiotConstr(0, uint64(0), uint64(1), uint64(1)), tokenRiotConstr(0, uint64(52), int64(-1), uint64(1)), tokenRiotConstr(1, uint64(52), uint64(1), uint64(1))} {
		if _, err := AuthenticateTokenRiotConfig(tokenRiotTestRewrite(t, cfg, 1, fee), "mainnet"); err == nil {
			t.Fatal("accepted invalid fee config")
		}
	}
	v, _ := Datum(ask.Datum)
	_, fields, _ := Constr(v)
	for _, tag := range []uint64{1, 3, 4} {
		if _, err := ParseTokenRiotDatum(tokenRiotConstr(tag, fields...), "mainnet"); err == nil {
			t.Fatal("accepted unsupported order state")
		}
	}
	if _, err := ParseTokenRiotDatum(tokenRiotTestRewrite(t, ask, 3, tokenRiotConstr(0, []any{tokenRiotConstr(0, tokenRiotTestBytes(t, strings.Repeat("11", 28)), []byte{})}, []any{})).Datum, "mainnet"); err == nil {
		t.Fatal("accepted mismatched royalty arrays")
	}
	for _, raw := range []any{tokenRiotConstr(1), tokenRiotConstr(8)} {
		if _, err := ParseTokenRiotRedeemer(raw); err == nil {
			t.Fatal("accepted unsupported redeemer")
		}
	}
	buyer := tokenRiotTestBuyer()
	address := tokenRiotTestAddress(t, buyer)
	roundtrip, err := TokenRiotPayToFromAddress(address)
	if err != nil || roundtrip != buyer {
		t.Fatal("full key address changed", err)
	}
	if _, err := TokenRiotPayToFromAddress(ask.Address); err == nil {
		t.Fatal("script owner accepted")
	}
	buyer.Stake = ""
	if _, err := TokenRiotPayToFromAddress(tokenRiotTestAddress(t, buyer)); err != nil {
		t.Fatal("enterprise owner failed", err)
	}
}

func TestTokenRiotBuyExactAmountAndTimeBoundaries(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask := f.Witnesses[0].Input.utxo()
	cfg := f.Configuration.utxo()
	buyerAddress := tokenRiotTestAddress(t, tokenRiotTestBuyer())
	priced := tokenRiotTestRewrite(t, ask, 1, tokenRiotConstr(0, []byte{}, []byte{}, uint64(104000053), uint64(0)))
	plan, err := TokenRiotPlanBuy(priced, cfg, buyerAddress, tokenRiotTestValidity(), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Price.Int64() != 104000053 || plan.VenueFeeLovelace.Int64() != 2000001 || !plan.Outputs[0].ExactLovelace || plan.Outputs[1].Lovelace.String() != ask.Lovelace {
		t.Fatal("buy price, fee or full escrow is wrong")
	}
	royaltyPlan, err := TokenRiotPlanBuy(f.Witnesses[1].Input.utxo(), cfg, buyerAddress, tokenRiotTestValidity(), "mainnet")
	if err != nil || royaltyPlan.RoyaltyLovelace.Int64() != 132000 || royaltyPlan.Price.Int64() != 3868000 {
		t.Fatal("fixed royalty math mismatch", err)
	}
	for _, payment := range []any{tokenRiotConstr(0, tokenRiotTestBytes(t, strings.Repeat("aa", 28)), []byte{}, uint64(1), uint64(0)), tokenRiotConstr(0, []byte{}, []byte{}, uint64(1), uint64(1)), tokenRiotConstr(0, []byte{}, []byte{}, uint64(0), uint64(0))} {
		if _, err := TokenRiotPlanBuy(tokenRiotTestRewrite(t, ask, 1, payment), cfg, buyerAddress, tokenRiotTestValidity(), "mainnet"); err == nil {
			t.Fatal("accepted unsupported price")
		}
	}
	for _, assets := range [][]Asset{nil, {{Unit: ask.Assets[0].Unit, Quantity: "2"}}, {{Unit: ask.Assets[0].Unit, Quantity: "01"}}, append(append([]Asset(nil), ask.Assets...), Asset{Unit: strings.Repeat("bb", 28), Quantity: "1"})} {
		u := ask
		u.Assets = assets
		if _, err := TokenRiotPlanBuy(u, cfg, buyerAddress, tokenRiotTestValidity(), "mainnet"); err == nil {
			t.Fatal("accepted invalid NFT input")
		}
	}
	lock := TokenRiotTime{Start: big.NewInt(100), End: big.NewInt(200)}
	for _, scenario := range []struct {
		from, until int64
		outside     bool
	}{{1, 100, true}, {1, 101, false}, {200, 201, false}, {201, 202, true}} {
		outside, err := TokenRiotOutsideTimeLock(lock, TokenRiotValidity{From: big.NewInt(scenario.from), Until: big.NewInt(scenario.until)})
		if err != nil || outside != scenario.outside {
			t.Fatal("interval boundary mismatch", scenario, err)
		}
	}
	if _, err := TokenRiotOutsideTimeLock(lock, TokenRiotValidity{From: big.NewInt(201), Until: big.NewInt(201)}); err == nil {
		t.Fatal("accepted empty validity range")
	}
	owner, _ := AuthenticateTokenRiotOrder(ask, "mainnet")
	wallet := owner.Datum.Owner
	wallet.Stake = ""
	remove, err := TokenRiotPlanRemove(ask, tokenRiotTestAddress(t, wallet), tokenRiotTestValidity(), "mainnet")
	if err != nil || remove.Outputs[0].Address != tokenRiotTestAddress(t, owner.Datum.Owner) || remove.Outputs[0].Lovelace.String() != ask.Lovelace || remove.ConfigurationRef != nil || remove.VenueFeeLovelace.Sign() != 0 {
		t.Fatal("removal must refund original full address/value", err)
	}
	if _, err := TokenRiotPlanRemove(ask, buyerAddress, tokenRiotTestValidity(), "mainnet"); err == nil {
		t.Fatal("wrong owner removed order")
	}
	walletInline := UTxO{Address: buyerAddress, DatumType: "inline"}
	if err := CheckTokenRiotInputComposition([]UTxO{ask, walletInline}, ask.Address, 1); err == nil {
		t.Fatal("accepted extra inline wallet input")
	}
	if err := CheckTokenRiotInputComposition([]UTxO{ask, {Address: buyerAddress, DatumType: "none"}}, ask.Address, 1); err != nil {
		t.Fatal(err)
	}
}

func TestTokenRiotExistingOfferPairAndCancellation(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask, cfg := f.Witnesses[0].Input.utxo(), f.Configuration.utxo()
	owner, _ := AuthenticateTokenRiotOrder(ask, "mainnet")
	seller := tokenRiotTestAddress(t, owner.Datum.Owner)
	offer := tokenRiotTestOffer(t, ask, 1, tokenRiotTestBuyer())
	plan, err := TokenRiotPlanAcceptOffer(ask, offer, cfg, seller, tokenRiotTestValidity(), "mainnet")
	if err != nil || plan.Price.Int64() != 100000000 || plan.VenueFeeLovelace.Int64() != 1000000 || plan.RoyaltyLovelace.Sign() != 0 || plan.Outputs[1].Lovelace.String() != ask.Lovelace || len(plan.Spends) != 2 {
		t.Fatal("coupled offer settlement failed", err)
	}
	for i, kind := range []string{"acceptOffer", "completeOffer"} {
		r, err := ParseTokenRiotRedeemer(plan.Spends[i].Redeemer)
		if err != nil || r.Kind != kind {
			t.Fatal("coupled offer redeemer mismatch", err)
		}
	}
	for _, invalid := range []UTxO{tokenRiotTestOffer(t, ask, 0, tokenRiotTestBuyer()), tokenRiotTestOffer(t, ask, 1, owner.Datum.Owner), tokenRiotTestOffer(t, UTxO{Ref: Ref{TxHash: ask.TxHash, Index: ask.Index + 1}, Address: ask.Address}, 1, tokenRiotTestBuyer())} {
		if _, err := TokenRiotPlanAcceptOffer(ask, invalid, cfg, seller, tokenRiotTestValidity(), "mainnet"); err == nil {
			t.Fatal("accepted invalid coupled pair")
		}
	}
	if _, err := TokenRiotPlanAcceptOffer(ask, offer, cfg, tokenRiotTestAddress(t, tokenRiotTestBuyer()), tokenRiotTestValidity(), "mainnet"); err == nil {
		t.Fatal("wrong signer accepted offer")
	}
	remove, err := TokenRiotPlanRemove(offer, tokenRiotTestAddress(t, tokenRiotTestBuyer()), tokenRiotTestValidity(), "mainnet")
	if err != nil || remove.Kind != "cancelOffer" || remove.Outputs[0].Lovelace.String() != offer.Lovelace || remove.ConfigurationRef != nil {
		t.Fatal("offer cancel failed", err)
	}
}

// The following is a pure protocol execution test. It executes the deployed
// mainnet program against resolved-input contexts, without signing/submitting,
// constructing a complete wallet transaction or claiming current fee budgets.
func tokenRiotTestLedgerInput(t *testing.T, u UTxO) common.Utxo {
	t.Helper()
	address, err := Address(u.Address, "mainnet", false)
	if err != nil {
		t.Fatal(err)
	}
	addressBytes, err := address.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	coins, err := tokenRiotCoin(u.Lovelace)
	if err != nil {
		t.Fatal(err)
	}
	assets := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
	for _, a := range u.Assets {
		p := cbor.ByteString(string(tokenRiotTestBytes(t, a.Unit[:56])))
		n := cbor.ByteString(string(tokenRiotTestBytes(t, a.Unit[56:])))
		if assets[p] == nil {
			assets[p] = map[cbor.ByteString]*big.Int{}
		}
		q, _ := new(big.Int).SetString(a.Quantity, 10)
		assets[p][n] = q
	}
	out := map[uint64]any{0: addressBytes, 1: []any{coins.Uint64(), assets}}
	if u.DatumType == "inline" {
		out[2] = []any{uint64(1), cbor.Tag{Number: 24, Content: tokenRiotTestBytes(t, u.Datum.(string))}}
	}
	raw, err := Encode(out)
	if err != nil {
		t.Fatal(err)
	}
	output, err := babbage.NewBabbageTransactionOutputFromCbor(raw)
	if err != nil {
		t.Fatal(err)
	}
	return common.Utxo{Id: shelley.NewShelleyTransactionInput(u.TxHash, int(u.Index)), Output: output}
}
func tokenRiotTestEvaluate(t *testing.T, program string, plan *TokenRiotPlan, inputs []UTxO, configuration *UTxO) []error {
	t.Helper()
	info := script.TxInfoV2{Fee: big.NewInt(200000)}
	byRef := map[Ref]common.Utxo{}
	for _, u := range inputs {
		resolved := tokenRiotTestLedgerInput(t, u)
		byRef[u.Ref] = resolved
		info.Inputs = append(info.Inputs, script.ResolvedInput(resolved))
	}
	if configuration != nil {
		info.ReferenceInputs = append(info.ReferenceInputs, script.ResolvedInput(tokenRiotTestLedgerInput(t, *configuration)))
	}
	for i, o := range plan.Outputs {
		u := UTxO{Ref: Ref{TxHash: strings.Repeat("cc", 32), Index: uint32(i)}, Address: o.Address, Lovelace: o.Lovelace.String(), Assets: o.Assets}
		info.Outputs = append(info.Outputs, tokenRiotTestLedgerInput(t, u).Output)
	}
	var signer common.Blake2b224
	copy(signer[:], tokenRiotTestBytes(t, plan.RequiredSigner))
	info.Signatories = []common.Blake2b224{signer}
	for _, spend := range plan.Spends {
		raw, err := Encode(spend.Redeemer)
		if err != nil {
			t.Fatal(err)
		}
		redeemer, err := data.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		u := byRef[spend.Ref]
		info.Redeemers = append(info.Redeemers, script.KeyValuePair[script.ScriptPurpose, script.Redeemer]{Key: script.ScriptPurposeSpending{Input: u}, Value: script.Redeemer{Data: redeemer}})
	}
	// Set explicit two-sided current-era bounds; TimeRange keeps its fields private.
	infoData := info.ToPlutusData().(*data.Constr)
	bound := func(value int64, closed uint64) data.PlutusData {
		return data.NewConstr(0, data.NewConstr(1, data.NewInteger(big.NewInt(value))), data.NewConstr(closed))
	}
	infoData.Fields[7] = data.NewConstr(0, bound(1800000000000, 1), bound(1800000120000, 0))
	var results []error
	for _, spend := range plan.Spends {
		u := byRef[spend.Ref]
		purpose := script.ScriptPurposeSpending{Input: u, Datum: u.Output.Datum().Data}
		ctx := data.NewConstr(0, infoData, script.WithWrappedTransactionId{Value: purpose}.ToPlutusData())
		raw, err := Encode(spend.Redeemer)
		if err != nil {
			t.Fatal(err)
		}
		redeemer, err := data.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		_, err = common.PlutusV2Script(tokenRiotTestBytes(t, program)).Evaluate(purpose.Datum, redeemer, ctx, common.ExUnits{Memory: 100000000, Steps: 100000000000}, cek.NewDefaultEvalContext(lang.LanguageVersionV2, cek.ProtoVersion{Major: 11}))
		results = append(results, err)
	}
	return results
}
func TestTokenRiotDeployedProgramBuyRemoveAndCoupledOffer(t *testing.T) {
	f := tokenRiotTestFixture(t)
	ask, cfg := f.Witnesses[1].Input.utxo(), f.Configuration.utxo()
	program := f.Programs["market"].CBOR
	buy, err := TokenRiotPlanBuy(ask, cfg, tokenRiotTestAddress(t, tokenRiotTestBuyer()), tokenRiotTestValidity(), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	assertResult := func(name string, plan *TokenRiotPlan, inputs []UTxO, config *UTxO, success bool) {
		t.Helper()
		results := tokenRiotTestEvaluate(t, program, plan, inputs, config)
		allPass := true
		for _, err := range results {
			allPass = allPass && err == nil
		}
		if allPass != success {
			t.Fatalf("%s expected success=%v, got %v", name, success, results)
		}
	}
	assertResult("buy", buy, []UTxO{ask}, &cfg, true)
	for _, index := range []int{0, 1, 2, 3} {
		bad := *buy
		bad.Outputs = append([]TokenRiotOutput(nil), buy.Outputs...)
		bad.Outputs[index].Lovelace = new(big.Int).Sub(bad.Outputs[index].Lovelace, big.NewInt(1))
		assertResult("underpaid buy leg", &bad, []UTxO{ask}, &cfg, false)
	}
	overpaid := *buy
	overpaid.Outputs = append([]TokenRiotOutput(nil), buy.Outputs...)
	overpaid.Outputs[0].Lovelace = new(big.Int).Add(overpaid.Outputs[0].Lovelace, big.NewInt(1))
	assertResult("ADA seller exact equality", &overpaid, []UTxO{ask}, &cfg, false)
	wrongSigner := *buy
	wrongSigner.RequiredSigner = strings.Repeat("ee", 28)
	assertResult("wrong signer", &wrongSigner, []UTxO{ask}, &cfg, false)
	badConfig := cfg
	badConfig.Assets = []Asset{{Unit: TokenRiotConfigUnit, Quantity: "2"}}
	assertResult("wrong config NFT", buy, []UTxO{ask}, &badConfig, false)
	assertResult("missing config", buy, []UTxO{ask}, nil, false)
	owner, _ := AuthenticateTokenRiotOrder(ask, "mainnet")
	seller := tokenRiotTestAddress(t, owner.Datum.Owner)
	remove, err := TokenRiotPlanRemove(ask, seller, tokenRiotTestValidity(), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	assertResult("remove", remove, []UTxO{ask}, nil, true)
	badRemove := *remove
	badRemove.Outputs = append([]TokenRiotOutput(nil), remove.Outputs...)
	badRemove.Outputs[0].Lovelace = new(big.Int).Sub(badRemove.Outputs[0].Lovelace, big.NewInt(1))
	assertResult("full remove value", &badRemove, []UTxO{ask}, nil, false)
	listed := f.Witnesses[0].Input.utxo()
	listedOwner, _ := AuthenticateTokenRiotOrder(listed, "mainnet")
	offer := tokenRiotTestOffer(t, listed, 1, tokenRiotTestBuyer())
	accept, err := TokenRiotPlanAcceptOffer(listed, offer, cfg, tokenRiotTestAddress(t, listedOwner.Datum.Owner), tokenRiotTestValidity(), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	assertResult("coupled offer", accept, []UTxO{listed, offer}, &cfg, true)
	wrongTarget := offer
	wrongTarget.Datum = tokenRiotTestEncode(t, tokenRiotConstr(2, mustTokenRiotPayToData(t, tokenRiotTestBuyer()), tokenRiotConstr(0, tokenRiotTestBytes(t, listed.TxHash), uint64(listed.Index+1)), tokenRiotConstr(0, uint64(1)), tokenRiotConstr(0, []byte{}, []byte{}, uint64(0), uint64(0))))
	assertResult("stale offer target", accept, []UTxO{listed, wrongTarget}, &cfg, false)
	feeShort := *accept
	feeShort.Outputs = append([]TokenRiotOutput(nil), accept.Outputs...)
	feeShort.Outputs[2].Lovelace = big.NewInt(999999)
	assertResult("offer fee", &feeShort, []UTxO{listed, offer}, &cfg, false)
	cancel, err := TokenRiotPlanRemove(offer, tokenRiotTestAddress(t, tokenRiotTestBuyer()), tokenRiotTestValidity(), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	assertResult("offer cancellation", cancel, []UTxO{offer}, nil, true)
}
func mustTokenRiotPayToData(t *testing.T, value TokenRiotPayTo) any {
	t.Helper()
	raw, err := TokenRiotPayToData(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
