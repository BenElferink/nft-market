package cardano

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func jabTestKey(value string) JabAddress {
	return JabAddress{Payment: JabCredential{Kind: "key", Hash: strings.Repeat(value, 28)}}
}
func jabTestToken(value string) JabWithdrawal {
	return JabWithdrawal{Kind: "token", PolicyID: strings.Repeat(value, 28), Count: big.NewInt(5)}
}
func jabTestDatum(price int64) *JabInstantBuyDatum {
	owner := jabTestKey("11")
	owner.Stake = &JabCredential{Kind: "key", Hash: strings.Repeat("22", 28)}
	return &JabInstantBuyDatum{Seller: owner, ListingMarket: jabTestToken("33"), Price: big.NewInt(price)}
}
func jabTestDatumData(t *testing.T, d *JabInstantBuyDatum) any {
	t.Helper()
	owner, err := JabAddressData(d.Seller)
	if err != nil {
		t.Fatal(err)
	}
	market, err := JabWithdrawalData(d.ListingMarket)
	if err != nil {
		t.Fatal(err)
	}
	affiliate, royalty := any(jabConstr(1)), any(jabConstr(1))
	if d.ListingAffiliate != nil {
		withdrawal, err := JabWithdrawalData(*d.ListingAffiliate)
		if err != nil {
			t.Fatal(err)
		}
		affiliate = jabConstr(0, withdrawal)
	}
	if d.Royalty != nil {
		withdrawal, err := JabWithdrawalData(d.Royalty.Withdrawal)
		if err != nil {
			t.Fatal(err)
		}
		royalty = jabConstr(0, jabConstr(0, d.Royalty.BPS, withdrawal))
	}
	return jabConstr(0, owner, market, affiliate, d.Price, royalty)
}
func jabTestBuy(t *testing.T, d *JabInstantBuyDatum) *JabSettlementPlan {
	t.Helper()
	plan, err := JabPlanBuy(d, big.NewInt(2000000), []Asset{{Unit: strings.Repeat("aa", 28) + "01", Quantity: "1"}}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
func jabTestOffer(d *JabInstantBuyDatum) *JabOfferDatum {
	return &JabOfferDatum{Offeror: d.Seller, ListingMarket: d.ListingMarket, ListingAffiliate: d.ListingAffiliate, Price: d.Price, Royalty: d.Royalty, Wanted: JabWantedAsset{Kind: "collection", PolicyID: strings.Repeat("aa", 28)}}
}

func TestJabMainnetWitnessDatums(t *testing.T) {
	var fixture struct {
		Provenance struct{ ContractCommit, SDKCommit string }
		Witnesses  []struct {
			TxHash, Kind, ScriptHash, DatumHash, NormalizedDatumHash, DatumCBOR, RedeemerCBOR string
			ValidContract                                                                     bool
			Input                                                                             struct {
				Address, Lovelace string
				Assets            []Asset
			}
			Outputs []struct{ Address, Lovelace string }
		}
	}
	raw, err := os.ReadFile("testdata/jab-mainnet-witnesses.json")
	if err != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("JOB witnesses unavailable", err)
	}
	if len(fixture.Witnesses) != 7 || fixture.Provenance.ContractCommit != "9b67ca4b103bfded5417a89bd0f148fb1efc7f3d" || fixture.Provenance.SDKCommit != "a1ad5cb1e9174e7bc68a4d1e939229e9f8290a47" {
		t.Fatal("JOB witness provenance changed")
	}
	for _, w := range fixture.Witnesses {
		t.Run(w.TxHash, func(t *testing.T) {
			b, err := hex.DecodeString(w.DatumCBOR)
			if err != nil {
				t.Fatal(err)
			}
			hash := blake2b.Sum256(b)
			if !w.ValidContract || hex.EncodeToString(hash[:]) != w.DatumHash || w.NormalizedDatumHash != w.DatumHash || !JabOrderAddressMatches(w.Input.Address, w.Kind) {
				t.Fatal("JOB datum is not authenticated by its historical witness")
			}
			if w.Kind == "buy" {
				d, err := ParseJabInstantBuy(w.DatumCBOR, "mainnet")
				if err != nil || w.ScriptHash != JabInstantBuyHash {
					t.Fatal("IB datum failed", err)
				}
				if w.RedeemerCBOR != "d87a80" {
					locked, _ := new(big.Int).SetString(w.Input.Lovelace, 10)
					plan, err := JabPlanBuy(d, locked, w.Input.Assets, "mainnet")
					if err != nil {
						t.Fatal(err)
					}
					paid := false
					for _, output := range w.Outputs {
						n, _ := new(big.Int).SetString(output.Lovelace, 10)
						if output.Address == plan.SellerAddress && n.Cmp(plan.SellerLovelace) >= 0 {
							paid = true
						}
					}
					if !paid {
						t.Fatal("historical seller received less than decoded requirement")
					}
				}
			} else {
				if _, err := ParseJabOffer(w.DatumCBOR, "mainnet"); err != nil || w.ScriptHash != JabOfferHash {
					t.Fatal("Offer datum failed", err)
				}
			}
		})
	}
}

func TestJabStrictDatumAndAddressShapes(t *testing.T) {
	d := jabTestDatum(10000000)
	good := jabTestDatumData(t, d)
	_, f, _ := Constr(good)
	owner, _ := JabAddressData(jabTestKey("11"))
	scriptOwner, _ := JabAddressData(JabAddress{Payment: JabCredential{Kind: "script", Hash: strings.Repeat("11", 28)}})
	bad := []any{
		jabConstr(1, f...), jabConstr(0, f[:4]...), jabConstr(0, append(append([]any{}, f...), uint64(0))...),
		jabConstr(0, scriptOwner, f[1], f[2], f[3], f[4]),
		jabConstr(0, jabConstr(0, jabConstr(0, []byte{1}), jabConstr(1)), f[1], f[2], f[3], f[4]),
		jabConstr(0, jabConstr(0, jabConstr(0, make([]byte, 28)), jabConstr(0, jabConstr(1, 0, 0, 0))), f[1], f[2], f[3], f[4]),
		jabConstr(0, owner, jabConstr(1, jabConstr(0, make([]byte, 28), int64(0))), f[2], f[3], f[4]),
		jabConstr(0, owner, jabConstr(1, jabConstr(0, make([]byte, 28), int64(-1))), f[2], f[3], f[4]),
		jabConstr(0, owner, jabConstr(0, scriptOwner), f[2], f[3], f[4]),
		jabConstr(0, owner, f[1], jabConstr(1, int64(0)), f[3], f[4]),
		jabConstr(0, owner, f[1], f[2], int64(0), f[4]),
		jabConstr(0, owner, f[1], f[2], new(big.Int).Lsh(big.NewInt(1), 64), f[4]),
		jabConstr(0, owner, f[1], f[2], f[3], jabConstr(0, jabConstr(0, int64(0), f[1]))),
		jabConstr(0, owner, f[1], f[2], f[3], jabConstr(0, jabConstr(0, int64(10001), f[1]))),
	}
	for i, value := range bad {
		if _, err := ParseJabInstantBuy(value, "mainnet"); err == nil {
			t.Errorf("accepted malformed datum %d", i)
		}
	}
	for _, stake := range []*JabCredential{nil, {Kind: "key", Hash: strings.Repeat("22", 28)}, {Kind: "script", Hash: strings.Repeat("33", 28)}} {
		a := jabTestKey("11")
		a.Stake = stake
		d.Seller = a
		parsed, err := ParseJabInstantBuy(jabTestDatumData(t, d), "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		address, err := JabAddressBech32(parsed.Seller, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		roundtrip, err := JabAddressFromBech32(address)
		if err != nil || roundtrip.Payment != a.Payment || ((stake == nil) != (roundtrip.Stake == nil)) || (stake != nil && *roundtrip.Stake != *stake) {
			t.Fatal("full address changed", err)
		}
	}
	if _, err := ParseJabInstantBuy(good, "preview"); err == nil {
		t.Fatal("accepted unsupported deployment")
	}
	b, _ := Encode(good)
	if _, err := ParseJabInstantBuy(hex.EncodeToString(append(b, 0)), "mainnet"); err == nil {
		t.Fatal("accepted trailing CBOR")
	}
}

func TestJabSpecificAndCollectionOfferDatums(t *testing.T) {
	_, source, _ := Constr(jabTestDatumData(t, jabTestDatum(10000000)))
	policy, _ := hex.DecodeString(strings.Repeat("aa", 28))
	for _, wanted := range []any{jabConstr(1, policy), jabConstr(0, jabConstr(0, policy, []byte{}))} {
		d, err := ParseJabOffer(jabConstr(0, source[0], source[1], source[2], source[3], wanted, source[4]), "mainnet")
		if err != nil || d.Wanted.PolicyID != strings.Repeat("aa", 28) {
			t.Fatal("wanted asset failed", err)
		}
	}
	for _, wanted := range []any{jabConstr(2, policy), jabConstr(0, policy, []byte{}), jabConstr(0, jabConstr(0, policy, make([]byte, 33)))} {
		if _, err := ParseJabOffer(jabConstr(0, source[0], source[1], source[2], source[3], wanted, source[4]), "mainnet"); err == nil {
			t.Fatal("accepted malformed wanted asset")
		}
	}
}

func TestJabExactBuySettlementAndAggregation(t *testing.T) {
	plan := jabTestBuy(t, jabTestDatum(10000000))
	if plan.ProvisionBase.String() != "250000" || plan.SellerLovelace.String() != "11750000" || plan.TreasuryLovelace.String() != "150000" || plan.BuyerPaymentLovelace.String() != "9900000" || len(plan.Provisions) != 2 {
		t.Fatalf("incorrect settlement: %+v", plan)
	}
	for _, payment := range plan.Provisions {
		if !JabTreasuryAddressIsValid(payment.Address) {
			t.Fatal("unauthenticated treasury")
		}
	}
	d := jabTestDatum(10000000)
	job := JabWithdrawal{Kind: "token", PolicyID: JabTreasuryPolicy, Count: big.NewInt(5)}
	d.ListingMarket, d.ListingAffiliate = job, &job
	d.Royalty = &JabRoyalty{BPS: big.NewInt(100), Withdrawal: job}
	plan = jabTestBuy(t, d)
	if len(plan.Provisions) != 1 || plan.Provisions[0].Lovelace.String() != "300000" || plan.Provisions[0].RoyaltyLovelace.String() != "100000" || plan.Provisions[0].VenueFeeLovelace.String() != "200000" || plan.SellerLovelace.String() != "11650000" {
		t.Fatal("same-method obligations were not aggregated")
	}
	first := JabWithdrawal{Kind: "address", Address: &JabAddress{Payment: JabCredential{Kind: "key", Hash: strings.Repeat("44", 28)}}}
	secondAddress := *first.Address
	secondAddress.Stake = &JabCredential{Kind: "key", Hash: strings.Repeat("55", 28)}
	second := JabWithdrawal{Kind: "address", Address: &secondAddress}
	d = jabTestDatum(10000000)
	d.ListingMarket, d.ListingAffiliate = first, &second
	if len(jabTestBuy(t, d).Provisions) != 3 {
		t.Fatal("different full addresses were conflated")
	}
}

func TestJabRoyaltiesRoundingAndBounds(t *testing.T) {
	d := jabTestDatum(10000000)
	owner := jabTestKey("11")
	d.Royalty = &JabRoyalty{BPS: big.NewInt(600), Withdrawal: JabWithdrawal{Kind: "address", Address: &owner}}
	self := jabTestBuy(t, d)
	if self.RoyaltyLovelace.Sign() != 0 || self.SellerLovelace.String() != "11750000" {
		t.Fatal("payment-key self royalty failed")
	}
	external := jabTestKey("44")
	d.Royalty.Withdrawal.Address = &external
	if jabTestBuy(t, d).SellerLovelace.String() != "11150000" {
		t.Fatal("external royalty missing")
	}
	d.Royalty.BPS.SetInt64(9751)
	if _, err := JabPlanBuy(d, big.NewInt(2000000), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}}, "mainnet"); err == nil {
		t.Fatal("accepted excessive royalty")
	}
	for _, test := range []struct {
		price                       int64
		provision, treasury, seller string
	}{
		{1000001, "25000", "105000", "2975001"},
		{9007199254740993, "225179981368524", "67553994410556", "8782019275372469"},
	} {
		plan := jabTestBuy(t, jabTestDatum(test.price))
		if plan.ProvisionBase.String() != test.provision || plan.TreasuryLovelace.String() != test.treasury || plan.SellerLovelace.String() != test.seller {
			t.Fatalf("integer truncation drift at %d", test.price)
		}
	}
	if _, err := JabPlanBuy(jabTestDatum(1000000), big.NewInt(2000000), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}}, "mainnet"); err == nil {
		t.Fatal("accepted 1 ADA price")
	}
	if _, err := JabPlanBuy(jabTestDatum(10000000), new(big.Int).SetUint64(^uint64(0)), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}}, "mainnet"); err == nil {
		t.Fatal("accepted an output coin overflow")
	}
}

func TestJabOfferSettlementAndValidation(t *testing.T) {
	d := jabTestOffer(jabTestDatum(10000000))
	seller, _ := JabAddressBech32(jabTestKey("44"), "mainnet")
	unit := strings.Repeat("aa", 28) + "01"
	plan, err := JabPlanAcceptOffer(d, big.NewInt(12000000), nil, unit, seller, "mainnet")
	if err != nil || plan.OfferorLovelace.String() != "2000000" || plan.SellerLovelace.String() != "9850000" || plan.TreasuryLovelace.String() != "150000" {
		t.Fatal("incorrect deposit, fees or seller net", err)
	}
	owner := jabTestKey("11")
	d.Royalty = &JabRoyalty{BPS: big.NewInt(600), Withdrawal: JabWithdrawal{Kind: "address", Address: &owner}}
	self, err := JabPlanAcceptOffer(d, big.NewInt(12000000), nil, unit, seller, "mainnet")
	if err != nil || self.RoyaltyLovelace.Sign() != 0 {
		t.Fatal("offeror self-royalty comparison failed", err)
	}
	acceptingSeller := jabTestKey("44")
	d.Royalty.Withdrawal.Address = &acceptingSeller
	paid, err := JabPlanAcceptOffer(d, big.NewInt(12000000), nil, unit, seller, "mainnet")
	if err != nil || paid.SellerLovelace.String() != "9250000" {
		t.Fatal("offer royalties missing", err)
	}
	for _, test := range []struct {
		locked        *big.Int
		assets        []Asset
		unit, address string
	}{
		{big.NewInt(1), nil, unit, seller},
		{big.NewInt(12000000), []Asset{{Unit: unit, Quantity: "1"}}, unit, seller},
		{big.NewInt(12000000), nil, strings.Repeat("bb", 28), seller},
		{big.NewInt(12000000), nil, unit, "not an address"},
	} {
		if _, err := JabPlanAcceptOffer(d, test.locked, test.assets, test.unit, test.address, "mainnet"); err == nil {
			t.Fatal("accepted unsupported offer fill")
		}
	}
	d.Wanted.Kind, d.Wanted.AssetName = "asset", "02"
	if _, err := JabPlanAcceptOffer(d, big.NewInt(12000000), nil, unit, seller, "mainnet"); err == nil {
		t.Fatal("accepted wrong specific NFT")
	}
}

func TestJabRedeemersAndPinnedTreasury(t *testing.T) {
	accept, cancel := JabAcceptRedeemer(), JabCancelRedeemer()
	_, fields, ok := Constr(accept)
	if !ok || len(fields) != 1 {
		t.Fatal("wrong Accept constructor")
	}
	if list, ok := fields[0].([]any); !ok || len(list) != 0 {
		t.Fatal("Accept requires the selling marketplace list")
	}
	index, fields, ok := Constr(cancel)
	if !ok || index != 1 || len(fields) != 0 {
		t.Fatal("wrong Cancel constructor")
	}
	encoded, _ := Encode(cancel)
	if hex.EncodeToString(encoded) != "d87a80" {
		t.Fatal("empty Cancel must encode an empty list")
	}
	for _, hash := range jabStakeHashes {
		address, err := JabAddressBech32(JabAddress{Payment: JabCredential{Kind: "script", Hash: JabTreasuryHash}, Stake: &JabCredential{Kind: "script", Hash: hash}}, "mainnet")
		if err != nil || !JabTreasuryAddressIsValid(address) {
			t.Fatal("lost accepted stake", err)
		}
	}
	for _, stake := range []*JabCredential{nil, {Kind: "key", Hash: jabStakeHashes[0]}, {Kind: "script", Hash: strings.Repeat("55", 28)}} {
		address, _ := JabAddressBech32(JabAddress{Payment: JabCredential{Kind: "script", Hash: JabTreasuryHash}, Stake: stake}, "mainnet")
		if JabTreasuryAddressIsValid(address) {
			t.Fatal("accepted unsupported treasury stake")
		}
	}
}
