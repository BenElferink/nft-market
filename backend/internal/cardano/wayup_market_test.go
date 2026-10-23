package cardano

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"golang.org/x/crypto/blake2b"
)

func wayupTestDatum(t *testing.T, amount int64) *WayupDatum {
	t.Helper()
	address, err := FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return &WayupDatum{Owner: strings.Repeat("22", 28), Payouts: []ForeignPayout{{Address: address, Lovelace: big.NewInt(amount)}}}
}

func wayupTestData(t *testing.T, d *WayupDatum) any {
	t.Helper()
	rows := []any{}
	for _, payout := range d.Payouts {
		address, err := JabAddressFromBech32(payout.Address)
		if err != nil {
			t.Fatal(err)
		}
		data, err := JabAddressData(address)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, wayupConstr(0, data, payout.Lovelace))
	}
	owner, _ := hex.DecodeString(d.Owner)
	return wayupConstr(0, rows, owner)
}

type wayupWitness struct {
	SpendingTxHash, Action, ScriptHash, DatumHash, DatumCBOR, RedeemerCBOR string
	ValidContract                                                          bool
	SpentOutput                                                            struct {
		TxHash string
		Index  uint32
	}
	Input struct {
		Address, Lovelace string
		Assets            []Asset
	}
	Outputs []struct {
		Index             uint32
		Address, Lovelace string
		Assets            []Asset
		DatumHash         *string
		InlineDatum       *struct{ Bytes string }
	}
}

func wayupWitnesses(t *testing.T) []wayupWitness {
	t.Helper()
	var f struct{ Witnesses []wayupWitness }
	raw, err := os.ReadFile("testdata/wayup-mainnet-witnesses.json")
	if err != nil || json.Unmarshal(raw, &f) != nil || len(f.Witnesses) != 2 {
		t.Fatal("Wayup mainnet witnesses unavailable", err)
	}
	return f.Witnesses
}

func TestWayupHistoricalWitnessesAndOrderedOutputs(t *testing.T) {
	for _, w := range wayupWitnesses(t) {
		t.Run(w.Action, func(t *testing.T) {
			raw, _ := hex.DecodeString(w.DatumCBOR)
			hash := blake2b.Sum256(raw)
			if !w.ValidContract || hex.EncodeToString(hash[:]) != w.DatumHash || w.ScriptHash != WayupScriptHash || !WayupOrderAddressMatches(w.Input.Address, "mainnet") {
				t.Fatal("Wayup historical datum identity changed")
			}
			d, err := ParseWayupDatum(w.DatumCBOR, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			owner, err := WayupCancellationAuthority(d, d.Payouts[0].Address)
			if err != nil || owner.Kind != "stake" || owner.KeyHash != d.Owner {
				t.Fatal("lost the recorded stake-key owner", err)
			}
			locked, _ := new(big.Int).SetString(w.Input.Lovelace, 10)
			plan, err := WayupPlanBuy(d, locked, w.Input.Assets, "mainnet")
			if err != nil || plan.SellerAddress != d.Payouts[0].Address || len(plan.Payouts) != 3 {
				t.Fatal("historical ask could not be decoded", err)
			}
			if w.Action != "buy" {
				return
			}
			marker, err := WayupPayoutTag(w.SpentOutput.TxHash, w.SpentOutput.Index)
			if err != nil || hex.EncodeToString(marker) != "b0dd061fadfdc7e5e2c4bf9f37ca138369683538bac96d71931832b9ce2fafe7" || plan.Price.String() != "10000000" {
				t.Fatal("outref tag or normal fee diverged", err)
			}
			outputs := []WayupOutput{}
			for _, row := range w.Outputs {
				amount, _ := new(big.Int).SetString(row.Lovelace, 10)
				out := WayupOutput{Address: row.Address, Lovelace: amount, Assets: row.Assets}
				if row.InlineDatum != nil {
					out.DatumType, out.Datum = "inline", mustWayupHex(t, row.InlineDatum.Bytes)
				}
				outputs = append(outputs, out)
			}
			valid := func(rows []WayupOutput, offset int) bool {
				return WayupBuyOutputsSatisfied(d, w.SpentOutput.TxHash, w.SpentOutput.Index, offset, rows)
			}
			if !valid(outputs, 0) || valid(outputs, 1) {
				t.Fatal("output index was not bound")
			}
			mutate := func(index int, change func(*WayupOutput)) []WayupOutput {
				copy := append([]WayupOutput{}, outputs...)
				change(&copy[index])
				return copy
			}
			bad := [][]WayupOutput{
				mutate(0, func(o *WayupOutput) { o.Datum = make([]byte, 32) }),
				mutate(0, func(o *WayupOutput) { o.DatumType = "hash" }),
				mutate(0, func(o *WayupOutput) {
					o.Address, _ = FromKeys("5f08a64f580e581735070e1b1d2ce29ae6942ab45ccff5a1747d2283", "", "mainnet")
				}),
				mutate(0, func(o *WayupOutput) { o.Lovelace = big.NewInt(999999) }),
				mutate(1, func(o *WayupOutput) { o.Lovelace = big.NewInt(7999999) }),
				mutate(1, func(o *WayupOutput) { o.DatumType, o.Datum = "inline", []byte{} }),
				mutate(0, func(o *WayupOutput) { o.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}} }),
				mutate(1, func(o *WayupOutput) { o.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}} }),
			}
			for i, outputs := range bad {
				if valid(outputs, 0) {
					t.Errorf("accepted invalid ordered payout %d", i)
				}
			}
			if WayupBuyOutputsSatisfied(d, w.SpentOutput.TxHash, 1, 0, outputs) || valid(outputs[:2], 0) {
				t.Fatal("accepted wrong outref or missing payout")
			}
		})
	}
}

func mustWayupHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWayupFeeThresholdsAndRounding(t *testing.T) {
	for _, row := range [][2]int64{{1, 1000000}, {49000000, 1000000}, {49000048, 1000000}, {49000049, 1000001}, {489999999, 9999999}, {490000000, 10000000}, {1000000000, 10000000}} {
		fee, err := WayupMarketplaceFee(wayupTestDatum(t, row[0]))
		if err != nil || fee.Int64() != row[1] {
			t.Errorf("payout %d: %v %v", row[0], fee, err)
		}
	}
}

func TestWayupStrictShapesAndOwnerAuthority(t *testing.T) {
	d := wayupTestDatum(t, 49000000)
	good := wayupTestData(t, d)
	_, f, _ := Constr(good)
	_, payout, _ := Constr(f[0].([]any)[0])
	bad := []any{
		wayupConstr(1, f...), wayupConstr(0, f[:1]...), wayupConstr(0, f[0], f[1], uint64(0)),
		wayupConstr(0, f[0], make([]byte, 27)), wayupConstr(0, []any{}, f[1]),
		wayupConstr(0, []any{wayupConstr(1, payout...)}, f[1]),
		wayupConstr(0, []any{wayupConstr(0, payout[0], int64(0))}, f[1]),
		wayupConstr(0, []any{wayupConstr(0, payout[0], int64(-1))}, f[1]),
		wayupConstr(0, []any{wayupConstr(0, payout[0], new(big.Int).Lsh(big.NewInt(1), 64))}, f[1]),
		wayupConstr(0, []any{wayupConstr(0, wayupConstr(0, wayupConstr(0, make([]byte, 28)), wayupConstr(0, wayupConstr(1, uint64(0), uint64(0), uint64(0)))), int64(1))}, f[1]),
	}
	for i, value := range bad {
		if _, err := ParseWayupDatum(value, "mainnet"); err == nil {
			t.Errorf("accepted malformed datum %d", i)
		}
	}
	if _, err := ParseWayupDatum(good, "preview"); err == nil {
		t.Fatal("accepted an unverified network")
	}
	raw, _ := Encode(good)
	if _, err := ParseWayupDatum(hex.EncodeToString(append(raw, 0)), "mainnet"); err == nil {
		t.Fatal("accepted trailing CBOR")
	}
	authority, err := WayupCancellationAuthority(d, d.Payouts[0].Address)
	if err != nil || authority.Kind != "stake" {
		t.Fatal("stake owner was not recognized")
	}
	d.Owner = strings.Repeat("11", 28)
	authority, err = WayupCancellationAuthority(d, d.Payouts[0].Address)
	if err != nil || authority.Kind != "payment" {
		t.Fatal("payment owner was not recognized")
	}
	d.Owner = strings.Repeat("22", 28)
	paymentOnly, _ := FromKeys(strings.Repeat("11", 28), "", "mainnet")
	wrongStake, _ := FromKeys(strings.Repeat("11", 28), strings.Repeat("33", 28), "mainnet")
	scriptStake, _ := common.NewAddressFromParts(common.AddressTypeKeyScript, 1, mustWayupHex(t, strings.Repeat("11", 28)), mustWayupHex(t, d.Owner))
	for _, address := range []string{paymentOnly, wrongStake, scriptStake.String()} {
		if _, err := WayupCancellationAuthority(d, address); err == nil {
			t.Fatal("accepted a wallet without the actual owner key")
		}
	}
}

func TestWayupSingleNFTAndRedeemerBounds(t *testing.T) {
	d := wayupTestDatum(t, 49000000)
	asset := Asset{Unit: strings.Repeat("ab", 28), Quantity: "1"}
	plan, err := WayupPlanBuy(d, big.NewInt(2000000), []Asset{asset}, "mainnet")
	if err != nil || plan.AssetName != "" || plan.Price.Int64() != 50000000 {
		t.Fatal("empty-name NFT or fee failed", err)
	}
	for _, assets := range [][]Asset{nil, {asset, asset}, {{Unit: asset.Unit, Quantity: "2"}}, {{Unit: asset.Unit + "0", Quantity: "1"}}} {
		if _, err := WayupPlanBuy(d, big.NewInt(2000000), assets, "mainnet"); err == nil {
			t.Fatal("accepted an unsupported NFT order")
		}
	}
	d.Owner = strings.Repeat("44", 28)
	if _, err := WayupPlanBuy(d, big.NewInt(2000000), []Asset{asset}, "mainnet"); err == nil {
		t.Fatal("invented an owner payout")
	}
	buy, err := WayupBuyRedeemer(4)
	index, fields, ok := Constr(buy)
	if err != nil || !ok || index != 0 || len(fields) != 1 || integer(fields[0]).Int64() != 4 {
		t.Fatal("wrong buy redeemer")
	}
	index, fields, ok = Constr(WayupCancelRedeemer())
	if !ok || index != 1 || len(fields) != 0 || WayupMaxOrders != 10 {
		t.Fatal("wrong cancel redeemer or unreviewed batch size")
	}
	for _, offset := range []int{-1, 65536} {
		if _, err := WayupBuyRedeemer(offset); err == nil {
			t.Fatal("accepted invalid offset")
		}
	}
	if _, err := WayupPayoutTag(strings.Repeat("00", 32), 65536); err == nil {
		t.Fatal("accepted invalid outref index")
	}
	tag0, _ := WayupPayoutTag(strings.Repeat("00", 32), 0)
	tag1, _ := WayupPayoutTag(strings.Repeat("00", 32), 1)
	if bytes.Equal(tag0, tag1) {
		t.Fatal("outref index did not affect marker")
	}
}
