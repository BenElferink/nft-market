package cardano

import (
	"bytes"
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

func fliprPurchaseFixture(t *testing.T, profile string, price uint64, royalty, extra uint64) (cbor.Tag, UTxO) {
	t.Helper()
	f := []any{bytes.Repeat([]byte{0x11}, 28), price, bytes.Repeat([]byte{0x33}, 28), []byte{0x44}, bytes.Repeat([]byte{0x22}, 28), royalty}
	address := "addr1wxkqxmfkt6jas8mul0luqea8c5vsg8reu3ak3v9cswmm6yg2u9mrh"
	if profile == "flipr-v2" {
		f = append(f, []byte{}, []byte{}, bytes.Repeat([]byte{0x55}, 28), extra)
		address = "addr1w8cklyxvkfu4k9k9tevcnqsrk5fxc5rvw2fqwxfvjaswrrgzlu9dt"
	}
	datum := cbor.Tag{Number: 121, Content: f}
	raw, err := cbor.Marshal(datum)
	if err != nil {
		t.Fatal(err)
	}
	sum := blake2b.Sum256(raw)
	return datum, UTxO{Address: address, Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}, DatumType: "hash", Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(sum[:])}
}
func TestFliprPurchaseVersionedMathAndEscrow(t *testing.T) {
	for _, row := range []struct {
		profile                                               string
		price, royalty, extra                                 uint64
		fixed, extraPaid, royaltyPaid, seller, minimum, total string
	}{
		{"flipr-v1", 100_000_001, 100, 0, "2000001", "0", "10000001", "88000001", "88000001", "100000003"},
		{"flipr-v1", 2_000_000, 0, 0, "40000", "0", "0", "1960000", "1960000", "2000000"},
		{"flipr-v2", 100_000_001, 100, 5, "1500000", "500000", "10000000", "88000001", "88000000", "100000001"},
		{"flipr-v2", 100_000_001, 100, 20, "0", "2000000", "10000000", "88000001", "88000000", "100000001"},
	} {
		t.Run(row.profile+"-"+row.extraPaid, func(t *testing.T) {
			_, u := fliprPurchaseFixture(t, row.profile, row.price, row.royalty, row.extra)
			p, err := PlanFliprPurchase(u, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if p.FixedVenueFeeLovelace.String() != row.fixed || p.ExtraFeeLovelace.String() != row.extraPaid || p.RoyaltyLovelace.String() != row.royaltyPaid || p.SellerLovelace.String() != row.seller || p.ValidatorSellerMinimum.String() != row.minimum || p.Price.String() != row.total || p.DepositLovelace.String() != "2000000" {
				t.Fatal("purchase math differs", p)
			}
			if !p.RequiresSourceNFT || !p.RequiresBuyerDelivery || !p.RequiresSingleSigner || p.AggroFeeSignerCompatible || !p.RequiresSingleScriptInput || !p.ForbidsInlineDatums || !p.ForbidsReferenceInputs {
				t.Fatal("missing independent V1/buyer safeguards")
			}
			i, fields, ok := Constr(p.Redeemer)
			if !ok || i != 0 || len(fields) != 0 {
				t.Fatal("wrong purchase redeemer")
			}
			last := p.Payouts[len(p.Payouts)-1]
			if last.Label != "Source escrow returned to owner" || last.Lovelace.String() != "2000000" {
				t.Fatal("source escrow mixed with seller price")
			}
		})
	}
}
func TestFliprPurchaseAliasesAndIndependentSourceAuthentication(t *testing.T) {
	raw, u := fliprPurchaseFixture(t, "flipr-v2", 100_000_001, 100, 5)
	d, err := ParseFliprPurchaseDatum(raw, "flipr-v2", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	aliased := *d
	aliased.Owner = FliprMarketplaceKey
	aliased.RoyaltyKey = FliprMarketplaceKey
	aliased.ExtraFeeKey = FliprMarketplaceKey
	p, err := PlanFliprBuy(&aliased, u)
	if err != nil || p.Price.Cmp(d.Price) != 0 || p.SellerLovelace.Cmp(d.Price) != 0 || p.VenueFeeLovelace.Sign() != 0 || p.RoyaltyLovelace.Sign() != 0 {
		t.Fatal("seller aliases charged twice", err)
	}
	for _, assets := range [][]Asset{nil, {{Unit: strings.Repeat("33", 28) + "45", Quantity: "1"}}, {{Unit: u.Assets[0].Unit, Quantity: "2"}}, {{Unit: u.Assets[0].Unit, Quantity: "01"}}, {u.Assets[0], {Unit: strings.Repeat("33", 28) + "45", Quantity: "1"}}} {
		changed := u
		changed.Assets = assets
		if _, err := PlanFliprPurchase(changed, "mainnet"); err == nil {
			t.Fatal("wrong source NFT accepted", assets)
		}
	}
	for _, alter := range []func(*UTxO){func(x *UTxO) { x.DatumHash = strings.Repeat("00", 32) }, func(x *UTxO) { x.DatumType = "inline" }, func(x *UTxO) { x.Address = "addr1wxkqxmfkt6jas8mul0luqea8c5vsg8reu3ak3v9cswmm6yg2u9mrh" }, func(x *UTxO) { x.Lovelace = "0" }} {
		changed := u
		alter(&changed)
		if _, err := PlanFliprPurchase(changed, "mainnet"); err == nil {
			t.Fatal("unauthenticated source accepted")
		}
	}
	if _, err := PlanFliprPurchase(u, "preprod"); err == nil {
		t.Fatal("wrong network accepted")
	}
	for _, w := range legacyWitnesses(t) {
		if strings.HasPrefix(w.Profile, "flipr-") {
			if _, err := PlanFliprPurchase(w.Source, "mainnet"); err != nil {
				t.Fatal("original authenticated datum rejected", err)
			}
		}
	}
}
func TestFliprPurchaseRejectsUnsupportedTerms(t *testing.T) {
	_, source := fliprPurchaseFixture(t, "flipr-v1", 100_000_001, 100, 0)
	original, err := PlanFliprPurchase(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	changed := *original.Datum
	changed.Profile = "flipr-v2"
	if _, err := PlanLegacyBuy(&changed, source); err == nil {
		t.Fatal("cross-version rounding terms accepted")
	}
	for _, profile := range []string{"flipr-v1", "flipr-v2"} {
		original, u := fliprPurchaseFixture(t, profile, 100_000_001, 100, 0)
		base := original.Content.([]any)
		for _, change := range []struct {
			i int
			v any
		}{{0, bytes.Repeat([]byte{0x11}, 27)}, {1, uint64(0)}, {3, bytes.Repeat([]byte{0x44}, 33)}, {5, int64(-1)}, {5, uint64(981)}} {
			f := append([]any{}, base...)
			f[change.i] = change.v
			if _, err := ParseFliprPurchaseDatum(cbor.Tag{Number: 121, Content: f}, profile, "mainnet"); err == nil {
				t.Fatal("unsupported terms accepted", profile, change.i)
			}
		}
		for _, raw := range []any{cbor.Tag{Number: 122, Content: base}, cbor.Tag{Number: 121, Content: append(append([]any{}, base...), uint64(0))}} {
			if _, err := ParseFliprPurchaseDatum(raw, profile, "mainnet"); err == nil {
				t.Fatal("wrong ABI accepted")
			}
		}
		d, err := ParseFliprPurchaseDatum(original, profile, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		for _, prefix := range []string{"000643b0", "0014df10", "001bc280"} {
			changed := *d
			changed.Name = prefix
			x := u
			x.Assets = []Asset{{Unit: changed.Policy + prefix, Quantity: "1"}}
			if _, err := PlanFliprBuy(&changed, x); err == nil {
				t.Fatal("non-NFT token accepted")
			}
		}
		if profile == "flipr-v1" {
			changed := *d
			changed.Price = new(big.Int).SetUint64(^uint64(0))
			if _, err := PlanFliprBuy(&changed, u); err == nil {
				t.Fatal("overflow accepted")
			}
		}
		if profile == "flipr-v2" {
			for _, change := range []struct {
				i int
				v any
			}{{6, bytes.Repeat([]byte{0xaa}, 28)}, {7, []byte{1}}, {8, bytes.Repeat([]byte{0x55}, 27)}, {9, int64(-1)}, {9, uint64(21)}} {
				f := append([]any{}, base...)
				f[change.i] = change.v
				if _, err := ParseFliprPurchaseDatum(cbor.Tag{Number: 121, Content: f}, profile, "mainnet"); err == nil {
					t.Fatal("token or unsafe fee terms accepted")
				}
			}
		}
	}
}
func TestFliprPinnedPurchaseProgramVectors(t *testing.T) {
	var catalog struct {
		Profiles []struct{ ID, PaymentHash, CBOR string }
	}
	legacyFixture(t, "legacy-deployments.json", &catalog)
	programs := map[string]common.PlutusV1Script{}
	for _, p := range catalog.Profiles {
		if !strings.HasPrefix(p.ID, "flipr-") {
			continue
		}
		raw, err := hex.DecodeString(p.CBOR)
		if err != nil {
			t.Fatal(err)
		}
		program := common.PlutusV1Script(raw)
		if program.Hash().String() != p.PaymentHash || legacyMarketHashes[p.ID] != p.PaymentHash {
			t.Fatal("Flipr byte identity differs")
		}
		programs[p.PaymentHash] = program
	}
	var fixture struct {
		ProtocolMajor uint
		FixedFeeKey   string
		Vectors       []struct {
			Name, Profile, Hash, DatumCBOR, RedeemerCBOR, ContextCBOR string
			Expected                                                  bool
		}
	}
	legacyFixture(t, "flipr-program-vectors.json", &fixture)
	if len(fixture.Vectors) != 112 || fixture.FixedFeeKey != FliprMarketplaceKey {
		t.Fatal("purchase proof vectors missing")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for i := range params {
		var ok bool
		params[i], ok = model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V1 model parameter")
		}
	}
	ctx, err := common.PooledEvalContext(lang.LanguageVersionV1, fixture.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw string) data.PlutusData {
		b, err := hex.DecodeString(raw)
		if err != nil {
			t.Fatal(err)
		}
		v, err := data.Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, v := range fixture.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			program, ok := programs[v.Hash]
			if !ok || legacyMarketHashes[v.Profile] != v.Hash {
				t.Fatal("unproven vector deployment")
			}
			_, err := program.Evaluate(decode(v.DatumCBOR), decode(v.RedeemerCBOR), decode(v.ContextCBOR), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ctx)
			if (err == nil) != v.Expected {
				t.Fatalf("deployed outcome differs: %v", err)
			}
		})
	}
}

func TestFliprObservedMainnetBuyOriginalPreimagesExecute(t *testing.T) {
	var fixture struct {
		Transactions []struct {
			Profile, DatumHash, DatumCBOR, RedeemerCBOR string
			ValidContract                               bool
			Source                                      UTxO
			Outputs                                     []UTxO
		}
	}
	legacyFixture(t, "flipr-mainnet-witnesses.json", &fixture)
	for _, w := range fixture.Transactions {
		if !w.ValidContract {
			t.Fatal("missing original confirmed execution")
		}
		w.Source.Datum, w.Source.DatumHash, w.Source.DatumType = w.DatumCBOR, w.DatumHash, "hash"
		if _, err := PlanFliprPurchase(w.Source, "mainnet"); err != nil {
			t.Fatal(err)
		}
		buyer := ""
		for _, output := range w.Outputs {
			if output.Quantity(w.Source.Assets[0].Unit).Cmp(big.NewInt(1)) == 0 {
				address, err := Address(output.Address, "mainnet", true)
				if err != nil {
					t.Fatal(err)
				}
				key, ok := address.PayloadPayload().(common.AddressPayloadKeyHash)
				if !ok {
					t.Fatal("confirmed NFT output is not a key address")
				}
				buyer = key.Hash.String()
			}
		}
		if buyer == "" {
			t.Fatal("confirmed NFT recipient missing")
		}
		redeemer, err := Datum(w.RedeemerCBOR)
		if err != nil {
			t.Fatal(err)
		}
		if err := legacyPurchaseEvaluator(t, w.Profile)(w.Source, redeemer, w.Outputs, []string{buyer}, false, false); err != nil {
			t.Fatal("original observed buy preimages fail pinned program", err)
		}
	}
}
