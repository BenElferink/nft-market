package cardano

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/btcsuite/btcd/btcutil/bech32"
	"golang.org/x/crypto/blake2b"
)

const marketOrderTestMax = "18446744073709551615"

func marketOrderTestAddress(t *testing.T, key, network string) string {
	t.Helper()
	address, err := FromKeys(strings.Repeat(key, 28), "", network)
	if err != nil {
		t.Fatal(err)
	}
	return address
}

func marketOrderTestSource(t *testing.T) UTxO {
	t.Helper()
	hash, _ := hex.DecodeString(JPGV2ScriptHash)
	address, err := common.NewAddressFromParts(common.AddressTypeScriptNone, common.AddressNetworkMainnet, hash, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte{0xd8, 0x79, 0x80}
	datumHash := blake2b.Sum256(raw)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("ab", 32), Index: 65535}, Address: address.String(), Lovelace: "3000000", Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "9"}, {Unit: strings.Repeat("aa", 28) + "01", Quantity: "3"}, {Unit: strings.Repeat("bb", 28) + "00", Quantity: "7"}}, DatumType: "hash", DatumHash: hex.EncodeToString(datumHash[:]), Datum: hex.EncodeToString(raw)}
}

func marketOrderTestDraft(t *testing.T, source UTxO) MarketOrderManifest {
	t.Helper()
	return MarketOrderManifest{Network: "mainnet", Profile: "jpg-v2-swap", MakerAuthority: strings.Repeat("11", 28), RefundAddress: marketOrderTestAddress(t, "11", "mainnet"), Offered: append([]Asset(nil), source.Assets...), Obligations: []MarketOrderObligation{{PayoutIndex: 0, Address: marketOrderTestAddress(t, "22", "mainnet"), Exact: MarketOrderValue{Lovelace: "1000000", Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "2"}}}, Wildcards: []MarketOrderWildcard{{PolicyID: strings.Repeat("aa", 28), Quantity: "3"}}}}}
}

func marketOrderTestManifest(t *testing.T) MarketOrderManifest {
	t.Helper()
	source := marketOrderTestSource(t)
	m, err := NewMarketOrderManifest(source, marketOrderTestDraft(t, source))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func marketOrderTestClone(t *testing.T, m MarketOrderManifest) MarketOrderManifest {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var copy MarketOrderManifest
	if err = json.Unmarshal(raw, &copy); err != nil {
		t.Fatal(err)
	}
	return copy
}

func TestMarketOrderManifestOriginalDatumAndCanonicalIdentity(t *testing.T) {
	source := marketOrderTestSource(t)
	draft := marketOrderTestDraft(t, source)
	// Set-like lists are copied and sorted; payout positions remain unchanged.
	source.Assets[0], source.Assets[2] = source.Assets[2], source.Assets[0]
	draft.Offered[0], draft.Offered[2] = draft.Offered[2], draft.Offered[0]
	m, err := NewMarketOrderManifest(source, draft)
	if err != nil || m.Version != 1 || m.OrderID != "jpg-v2-swap:"+source.Ref.String() || m.Source.DatumHash != source.DatumHash || m.Source.Value.Assets[0].Unit != strings.Repeat("aa", 28) {
		t.Fatal("source identity or canonicalization changed", m, err)
	}
	// An equivalent inline constructor with an indefinite empty list has a
	// different original hash. Never hash a canonical semantic re-encoding.
	source.DatumType, source.DatumHash, source.Datum = "inline", "", "d8799fff"
	inline, err := NewMarketOrderManifest(source, draft)
	raw, _ := hex.DecodeString(source.Datum.(string))
	want := blake2b.Sum256(raw)
	if err != nil || inline.Source.DatumHash != hex.EncodeToString(want[:]) || inline.Source.DatumHash == m.Source.DatumHash {
		t.Fatal("inline original bytes were normalized before hashing", inline, err)
	}
	for _, mutate := range []func(*UTxO){
		func(u *UTxO) { u.Datum = map[string]any{"constructor": 0, "fields": []any{}} },
		func(u *UTxO) { u.DatumType = "none" },
		func(u *UTxO) { u.Datum = "zz" },
		func(u *UTxO) { u.DatumHash = strings.Repeat("00", 32) },
	} {
		changed := source
		mutate(&changed)
		if _, err := NewMarketOrderManifest(changed, draft); err == nil {
			t.Fatal("unauthenticated original datum accepted")
		}
	}
	for _, source := range []Ref{{TxHash: strings.Repeat("AB", 32)}, {TxHash: strings.Repeat("ab", 32), Index: 65536}, {TxHash: "bad"}} {
		if _, err := CanonicalMarketOrderID("jpg-v2-swap", source); err == nil {
			t.Fatal("noncanonical source identity accepted", source)
		}
	}
	if _, err := CanonicalMarketOrderID("JPG V2", m.Source.Ref); err == nil {
		t.Fatal("noncanonical profile accepted")
	}
}

func TestMarketOrderManifestDoesNotClassifyRawQuantitiesAsNFTs(t *testing.T) {
	source := marketOrderTestSource(t)
	source.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: marketOrderTestMax}, {Unit: strings.Repeat("aa", 28) + "000643b0", Quantity: "1"}}
	m, err := NewMarketOrderManifest(source, marketOrderTestDraft(t, source))
	if err != nil || !reflect.DeepEqual(m.Offered, source.Assets) || m.Source.Value.Assets[0].Quantity != marketOrderTestMax {
		t.Fatal("raw fungible/reference units or unsigned precision were lost", m, err)
	}
}

func TestMarketOrderManifestPreservesOriginalPointerAddresses(t *testing.T) {
	encodeAddress := func(header byte, hash, pointer []byte) string {
		raw := append([]byte{header}, hash...)
		raw = append(raw, pointer...)
		words, err := bech32.ConvertBits(raw, 8, 5, true)
		if err != nil {
			t.Fatal(err)
		}
		address, err := bech32.Encode("addr", words)
		if err != nil {
			t.Fatal(err)
		}
		return address
	}
	source := marketOrderTestSource(t)
	script, _ := hex.DecodeString(JPGV2ScriptHash)
	payment, _ := hex.DecodeString(strings.Repeat("11", 28))
	// Each zero component uses legal padding within its 32/16/16-bit width.
	pointer := []byte{0x80, 0x80, 0x80, 0x80, 0, 0x80, 0x80, 0, 0x80, 0x80, 0}
	source.Address = encodeAddress(0x51, script, pointer)
	draft := marketOrderTestDraft(t, source)
	draft.RefundAddress = encodeAddress(0x41, payment, pointer)
	draft.Obligations[0].Address = draft.RefundAddress
	m, err := NewMarketOrderManifest(source, draft)
	if err != nil || m.Source.Address != source.Address || m.RefundAddress != draft.RefundAddress || m.Obligations[0].Address != draft.RefundAddress {
		profile, profileErr := MarketProfileForAddress(source.Address, "mainnet")
		t.Fatal("original padded pointer identity was rejected or normalized", m, err, profile.ID, profileErr, marketOrderAddress(source.Address, "mainnet"))
	}
	parsed, err := Address(m.Source.Address, "mainnet", false)
	if err != nil || parsed.String() == m.Source.Address {
		t.Fatal("fixture does not exercise pointer normalization", err)
	}
	chunks, err := SplitMarketOrderPayment(MarketOrderPayment{Address: m.RefundAddress, Value: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "18446744073709551616"}}}})
	if err != nil || len(chunks) != 2 || chunks[0].Address != m.RefundAddress || chunks[1].Address != m.RefundAddress {
		t.Fatal("split payment normalized its original pointer identity", chunks, err)
	}
	for _, pointer := range [][]byte{{0, 1, 2, 3}, {0x90, 0x80, 0x80, 0x80, 0, 0, 0}} {
		changed := marketOrderTestClone(t, m)
		changed.RefundAddress = encodeAddress(0x41, payment, pointer)
		if err := ValidateMarketOrderManifest(changed); err == nil {
			t.Fatal("trailing or out-of-range pointer accepted")
		}
	}
	changed := marketOrderTestClone(t, m)
	changed.RefundAddress = strings.ToUpper(changed.RefundAddress)
	if err := ValidateMarketOrderManifest(changed); err == nil {
		t.Fatal("uppercase wire address accepted")
	}
}

func TestMarketOrderManifestRejectsMalformedAndChangedContract(t *testing.T) {
	base := marketOrderTestManifest(t)
	cases := map[string]func(*MarketOrderManifest){
		"version":         func(m *MarketOrderManifest) { m.Version = 2 },
		"unknown-network": func(m *MarketOrderManifest) { m.Network = "testnet" },
		"wrong-network":   func(m *MarketOrderManifest) { m.Network = "preprod" },
		"wrong-profile": func(m *MarketOrderManifest) {
			m.Profile = "jpg-v3-ask"
			m.OrderID = m.Profile + ":" + m.Source.Ref.String()
		},
		"wrong-order":     func(m *MarketOrderManifest) { m.OrderID += "0" },
		"source-index":    func(m *MarketOrderManifest) { m.Source.Ref.Index = 65536 },
		"source-wallet":   func(m *MarketOrderManifest) { m.Source.Address = m.RefundAddress },
		"datum-hash":      func(m *MarketOrderManifest) { m.Source.DatumHash = "bad" },
		"uppercase-datum": func(m *MarketOrderManifest) { m.Source.DatumHash = strings.ToUpper(m.Source.DatumHash) },
		"uppercase-maker": func(m *MarketOrderManifest) { m.MakerAuthority = strings.Repeat("AB", 28) },
		"missing-maker":   func(m *MarketOrderManifest) { m.MakerAuthority = "" },
		"refund-network":  func(m *MarketOrderManifest) { m.RefundAddress = marketOrderTestAddress(t, "11", "preview") },
		"zero-source-ada": func(m *MarketOrderManifest) { m.Source.Value.Lovelace = "0" },
		"source-overflow": func(m *MarketOrderManifest) { m.Source.Value.Assets[0].Quantity = "18446744073709551616" },
		"source-zero":     func(m *MarketOrderManifest) { m.Source.Value.Assets[0].Quantity = "0" },
		"leading-zero":    func(m *MarketOrderManifest) { m.Source.Value.Assets[0].Quantity = "09" },
		"signed":          func(m *MarketOrderManifest) { m.Source.Value.Assets[0].Quantity = "+9" },
		"fraction":        func(m *MarketOrderManifest) { m.Source.Value.Assets[0].Quantity = "9.0" },
		"whitespace":      func(m *MarketOrderManifest) { m.Source.Value.Assets[0].Quantity = " 9" },
		"uppercase-unit": func(m *MarketOrderManifest) {
			m.Source.Value.Assets[0].Unit = strings.ToUpper(m.Source.Value.Assets[0].Unit)
		},
		"duplicate-unit": func(m *MarketOrderManifest) {
			m.Source.Value.Assets = append(m.Source.Value.Assets, m.Source.Value.Assets[0])
		},
		"unsorted-unit": func(m *MarketOrderManifest) {
			m.Source.Value.Assets[0], m.Source.Value.Assets[1] = m.Source.Value.Assets[1], m.Source.Value.Assets[0]
		},
		"missing-offered":  func(m *MarketOrderManifest) { m.Offered = nil },
		"unbacked-offered": func(m *MarketOrderManifest) { m.Offered[0].Quantity = "10" },
		"missing-payouts":  func(m *MarketOrderManifest) { m.Obligations = nil },
		"row-index":        func(m *MarketOrderManifest) { m.Obligations[0].PayoutIndex = 1 },
		"row-network":      func(m *MarketOrderManifest) { m.Obligations[0].Address = marketOrderTestAddress(t, "22", "preview") },
		"exact-overflow":   func(m *MarketOrderManifest) { m.Obligations[0].Exact.Lovelace = "18446744073709551616" },
		"zero-exact-asset": func(m *MarketOrderManifest) { m.Obligations[0].Exact.Assets[0].Quantity = "0" },
		"empty-row": func(m *MarketOrderManifest) {
			m.Obligations[0].Exact = MarketOrderValue{Lovelace: "0"}
			m.Obligations[0].Wildcards = nil
		},
		"zero-wildcard": func(m *MarketOrderManifest) { m.Obligations[0].Wildcards[0].Quantity = "0" },
		"duplicate-policy": func(m *MarketOrderManifest) {
			m.Obligations[0].Wildcards = append(m.Obligations[0].Wildcards, m.Obligations[0].Wildcards[0])
		},
		"ada-wildcard":      func(m *MarketOrderManifest) { m.Obligations[0].Wildcards[0].PolicyID = "" },
		"empty-allocations": func(m *MarketOrderManifest) { m.SourceAllocations = []MarketOrderSourceAllocation{} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := marketOrderTestClone(t, base)
			mutate(&m)
			if err := ValidateMarketOrderManifest(m); err == nil {
				t.Fatal("malformed or changed manifest accepted")
			}
		})
	}
}

func TestMarketOrderSourceAllocationsPartitionCompleteValue(t *testing.T) {
	source := marketOrderTestSource(t)
	source.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "5"}, {Unit: strings.Repeat("bb", 28), Quantity: "7"}}
	draft := marketOrderTestDraft(t, source)
	draft.Offered = []Asset{{Unit: source.Assets[0].Unit, Quantity: "2"}}
	draft.SourceAllocations = []MarketOrderSourceAllocation{
		{Role: MarketOrderTaker, Address: marketOrderTestAddress(t, "22", "mainnet"), Value: MarketOrderValue{Lovelace: "1000000", Assets: []Asset{{Unit: source.Assets[0].Unit, Quantity: "2"}}}},
		{Role: MarketOrderMaker, Address: draft.RefundAddress, Value: MarketOrderValue{Lovelace: "2000000", Assets: []Asset{{Unit: source.Assets[0].Unit, Quantity: "3"}}}},
		{Role: MarketOrderProtocol, Address: marketOrderTestAddress(t, "33", "mainnet"), Value: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: source.Assets[1].Unit, Quantity: "3"}}}},
		{Role: MarketOrderContinuation, Address: source.Address, Value: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: source.Assets[1].Unit, Quantity: "3"}}}},
		{Role: MarketOrderBurn, Value: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: source.Assets[1].Unit, Quantity: "1"}}}},
	}
	m, err := NewMarketOrderManifest(source, draft)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*MarketOrderManifest){
		"missing-source-unit": func(m *MarketOrderManifest) { m.SourceAllocations = m.SourceAllocations[:4] },
		"double-use":          func(m *MarketOrderManifest) { m.SourceAllocations[1].Value.Assets[0].Quantity = "4" },
		"lost-ada":            func(m *MarketOrderManifest) { m.SourceAllocations[1].Value.Lovelace = "1999999" },
		"changed-offered":     func(m *MarketOrderManifest) { m.Offered[0].Quantity = "1" },
		"wrong-maker":         func(m *MarketOrderManifest) { m.SourceAllocations[1].Address = m.SourceAllocations[0].Address },
		"burn-ada":            func(m *MarketOrderManifest) { m.SourceAllocations[4].Value.Lovelace = "1" },
		"burn-recipient":      func(m *MarketOrderManifest) { m.SourceAllocations[4].Address = m.RefundAddress },
		"unknown-role":        func(m *MarketOrderManifest) { m.SourceAllocations[4].Role = "price" },
		"empty-allocation":    func(m *MarketOrderManifest) { m.SourceAllocations[4].Value = MarketOrderValue{Lovelace: "0"} },
	} {
		t.Run(name, func(t *testing.T) {
			changed := marketOrderTestClone(t, m)
			mutate(&changed)
			if err := ValidateMarketOrderManifest(changed); err == nil {
				t.Fatal("source Value lost, reused or diverted")
			}
		})
	}
	// Constructor ownership extends through every nested slice in both directions.
	draft.Offered[0].Quantity, draft.SourceAllocations[0].Value.Assets[0].Quantity, source.Assets[0].Quantity = "99", "99", "99"
	draft.Obligations[0].Exact.Assets[0].Quantity, draft.Obligations[0].Wildcards[0].Quantity = "99", "99"
	if m.Offered[0].Quantity != "2" || m.SourceAllocations[0].Value.Assets[0].Quantity != "2" || m.Source.Value.Assets[0].Quantity != "5" || m.Obligations[0].Exact.Assets[0].Quantity != "2" || m.Obligations[0].Wildcards[0].Quantity != "3" {
		t.Fatal("constructor retained mutable aliases")
	}
	m.SourceAllocations[1].Value.Assets[0].Quantity = "55"
	if draft.SourceAllocations[1].Value.Assets[0].Quantity != "3" {
		t.Fatal("returned manifest mutates its draft")
	}
}

func TestMarketOrderWildcardPaymentsAreAdditiveAndPreserveRows(t *testing.T) {
	m := marketOrderTestManifest(t)
	p, q := strings.Repeat("aa", 28), strings.Repeat("bb", 28)
	m.Obligations[0].Wildcards = append(m.Obligations[0].Wildcards, MarketOrderWildcard{PolicyID: q, Quantity: "4"})
	m.Obligations = append(m.Obligations,
		MarketOrderObligation{PayoutIndex: 1, Address: m.Obligations[0].Address, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: p, Quantity: "2"}}}, Wildcards: []MarketOrderWildcard{{PolicyID: p, Quantity: "1"}}},
		MarketOrderObligation{PayoutIndex: 2, Address: m.RefundAddress, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: q + "00", Quantity: marketOrderTestMax}}}},
	)
	selections := []MarketOrderPaymentSelection{
		{PayoutIndex: 1, PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "1"}}},
		{PayoutIndex: 0, PolicyID: q, Assets: []Asset{{Unit: q + "00", Quantity: "1"}, {Unit: q + "01", Quantity: "3"}}},
		{PayoutIndex: 0, PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "3"}}},
	}
	payments, err := ResolveMarketOrderPayments(m, selections)
	if err != nil || len(payments) != 3 || payments[0].PayoutIndex != 0 || payments[1].PayoutIndex != 1 || payments[0].Value.Assets[0].Quantity != "5" || payments[1].Value.Assets[0].Quantity != "3" || payments[2].Value.Assets[0].Quantity != marketOrderTestMax {
		t.Fatal("exact/wildcard units were reused, netted from source or payout rows merged", payments, err)
	}
	// Source contains the selected payment units, but still must be allocated
	// independently. Resolution must not reduce the required external payment.
	if m.Source.Value.Assets[0].Quantity != "9" || payments[0].Value.Lovelace != "1000000" {
		t.Fatal("source Value was used to net down payment obligations")
	}
	selections[2].Assets[0].Quantity, m.Obligations[0].Exact.Assets[0].Quantity = "99", "99"
	if payments[0].Value.Assets[0].Quantity != "5" {
		t.Fatal("resolved payment retained caller aliases")
	}
	payments[0].Value.Assets[1].Quantity = "55"
	if selections[1].Assets[0].Quantity != "1" {
		t.Fatal("resolved payment mutates its selections")
	}
}

func TestMarketOrderWildcardRejectsMissingExtraOrReusedSelections(t *testing.T) {
	m := marketOrderTestManifest(t)
	p, q := strings.Repeat("aa", 28), strings.Repeat("bb", 28)
	for name, selections := range map[string][]MarketOrderPaymentSelection{
		"missing":          nil,
		"wrong-row":        {{PayoutIndex: 1, PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "3"}}}},
		"wrong-policy":     {{PolicyID: q, Assets: []Asset{{Unit: q, Quantity: "3"}}}},
		"mixed-policy":     {{PolicyID: p, Assets: []Asset{{Unit: q, Quantity: "3"}}}},
		"empty":            {{PolicyID: p}},
		"short":            {{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "2"}}}},
		"excess":           {{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "4"}}}},
		"noncanonical":     {{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "03"}}}},
		"zero":             {{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "0"}}}},
		"duplicate-unit":   {{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "1"}, {Unit: p, Quantity: "2"}}}},
		"unsorted-unit":    {{PolicyID: p, Assets: []Asset{{Unit: p + "01", Quantity: "1"}, {Unit: p, Quantity: "2"}}}},
		"duplicate-choice": {{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "3"}}}, {PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "3"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ResolveMarketOrderPayments(m, selections); err == nil {
				t.Fatal("invalid explicit wildcard selection accepted")
			}
		})
	}
}

func TestMarketOrderPaymentWord64BoundsApplyPerOutput(t *testing.T) {
	m := marketOrderTestManifest(t)
	p := strings.Repeat("aa", 28)
	m.Obligations[0].Exact.Assets[0].Quantity = marketOrderTestMax
	m.Obligations[0].Wildcards[0].Quantity = "1"
	choice := []MarketOrderPaymentSelection{{PolicyID: p, Assets: []Asset{{Unit: p, Quantity: "1"}}}}
	if err := ValidateMarketOrderManifest(m); err != nil {
		t.Fatal("individual exact and wildcard quantities should fit before materialization", err)
	}
	payments, err := ResolveMarketOrderPayments(m, choice)
	if err != nil || len(payments) != 1 || payments[0].Value.Assets[0].Quantity != "18446744073709551616" {
		t.Fatal("recipient aggregate acquired a physical output cap", payments, err)
	}
	chunks, err := SplitMarketOrderPayment(payments[0])
	if err != nil || len(chunks) != 2 || chunks[0].Value.Assets[0].Quantity != marketOrderTestMax || chunks[1].Value.Assets[0].Quantity != "1" || chunks[0].Value.Lovelace != "1000000" || chunks[1].Value.Lovelace != "0" || chunks[1].PayoutIndex != 0 || chunks[1].Address != m.Obligations[0].Address {
		t.Fatal("max+wildcard was not preserved across physical chunks", chunks, err)
	}
	chunks[0].Value.Assets[0].Quantity = "99"
	if payments[0].Value.Assets[0].Quantity != "18446744073709551616" || m.Obligations[0].Exact.Assets[0].Quantity != marketOrderTestMax {
		t.Fatal("payment splitter retained mutable aliases")
	}
	m.Obligations[0].Exact.Assets[0].Quantity = marketOrderMaxAggregate.String()
	if _, err := ResolveMarketOrderPayments(m, choice); err == nil {
		t.Fatal("exact plus wildcard exceeded its bounded recipient aggregate")
	}
	m.Obligations[0].Exact.Assets[0].Quantity = marketOrderTestMax
	m.Obligations[0].Wildcards = nil
	m.Obligations = append(m.Obligations, MarketOrderObligation{PayoutIndex: 1, Address: m.Obligations[0].Address, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: p, Quantity: marketOrderTestMax}}}})
	if payments, err := ResolveMarketOrderPayments(m, nil); err != nil || len(payments) != 2 || payments[0].Value.Assets[0].Quantity != marketOrderTestMax || payments[1].Value.Assets[0].Quantity != marketOrderTestMax {
		t.Fatal("separate ledger outputs acquired an aggregate Word64 cap", payments, err)
	}
}

func TestMarketOrderPaymentSplitRetainsBoundedAggregateAndUnitSums(t *testing.T) {
	m := marketOrderTestManifest(t)
	p, q := strings.Repeat("aa", 28), strings.Repeat("bb", 28)
	m.Obligations[0].Exact = MarketOrderValue{Lovelace: "1000000", Assets: []Asset{{Unit: p, Quantity: "2"}}}
	m.Obligations[0].Wildcards = []MarketOrderWildcard{{PolicyID: q, Quantity: marketOrderMaxAggregate.String()}}
	payments, err := ResolveMarketOrderPayments(m, []MarketOrderPaymentSelection{{PolicyID: q, Assets: []Asset{{Unit: q, Quantity: marketOrderMaxAggregate.String()}}}})
	if err != nil {
		t.Fatal(err)
	}
	chunks, err := SplitMarketOrderPayment(payments[0])
	if err != nil || len(chunks) != 256 {
		t.Fatal("maximum bounded aggregate did not split", len(chunks), err)
	}
	totals := map[string]*big.Int{}
	for i, chunk := range chunks {
		if chunk.Value.Lovelace != "0" && i != 0 || chunk.Address != payments[0].Address || chunk.PayoutIndex != payments[0].PayoutIndex {
			t.Fatal("split recipient/ADA identity changed", chunk)
		}
		for _, asset := range chunk.Value.Assets {
			amount, ok := new(big.Int).SetString(asset.Quantity, 10)
			if !ok || !amount.IsUint64() || amount.Sign() <= 0 {
				t.Fatal("split output quantity overflow", asset)
			}
			if totals[asset.Unit] == nil {
				totals[asset.Unit] = new(big.Int)
			}
			totals[asset.Unit].Add(totals[asset.Unit], amount)
		}
	}
	if totals[p].String() != "2" || totals[q].Cmp(marketOrderMaxAggregate) != 0 {
		t.Fatal("split lost or reused exact/wildcard quantities", totals)
	}
	chunks[0].Value.Assets[0].Quantity = "55"
	if payments[0].Value.Assets[0].Quantity != "2" {
		t.Fatal("returned chunks alias their input")
	}
}

func TestMarketOrderPaymentSplitRejectsMalformedOrOversizedTotals(t *testing.T) {
	m := marketOrderTestManifest(t)
	p := strings.Repeat("aa", 28)
	base := MarketOrderPayment{Address: m.RefundAddress, PayoutIndex: 0, Value: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: p, Quantity: "1"}}}}
	for name, mutate := range map[string]func(*MarketOrderPayment){
		"address":      func(p *MarketOrderPayment) { p.Address = "invalid" },
		"index":        func(p *MarketOrderPayment) { p.PayoutIndex = marketOrderMaxRows },
		"zero":         func(p *MarketOrderPayment) { p.Value.Assets[0].Quantity = "0" },
		"negative":     func(p *MarketOrderPayment) { p.Value.Assets[0].Quantity = "-1" },
		"leading-zero": func(p *MarketOrderPayment) { p.Value.Assets[0].Quantity = "01" },
		"duplicate":    func(p *MarketOrderPayment) { p.Value.Assets = append(p.Value.Assets, p.Value.Assets[0]) },
		"unsorted": func(p *MarketOrderPayment) {
			p.Value.Assets = []Asset{{Unit: p.Value.Assets[0].Unit + "01", Quantity: "1"}, p.Value.Assets[0]}
		},
		"uppercase-unit": func(p *MarketOrderPayment) { p.Value.Assets[0].Unit = strings.ToUpper(p.Value.Assets[0].Unit) },
		"too-many-chunks": func(p *MarketOrderPayment) {
			p.Value.Assets[0].Quantity = new(big.Int).Add(new(big.Int).Set(marketOrderMaxAggregate), big.NewInt(1)).String()
		},
		"huge":         func(p *MarketOrderPayment) { p.Value.Assets[0].Quantity = strings.Repeat("9", 100000) },
		"ada-overflow": func(p *MarketOrderPayment) { p.Value.Lovelace = "18446744073709551616" },
		"empty":        func(p *MarketOrderPayment) { p.Value.Assets = nil },
	} {
		t.Run(name, func(t *testing.T) {
			changed := base
			changed.Value.Assets = append([]Asset(nil), base.Value.Assets...)
			mutate(&changed)
			if _, err := SplitMarketOrderPayment(changed); err == nil {
				t.Fatal("invalid aggregate reached physical outputs")
			}
		})
	}
}

func TestMarketOrderMaterializedAssetsKeepBound(t *testing.T) {
	m := marketOrderTestManifest(t)
	p, q := strings.Repeat("aa", 28), strings.Repeat("bb", 28)
	m.Obligations[0].Exact.Assets = nil
	for i := 0; i < marketOrderMaxAssets; i++ {
		m.Obligations[0].Exact.Assets = append(m.Obligations[0].Exact.Assets, Asset{Unit: p + hex.EncodeToString([]byte{byte(i)}), Quantity: "1"})
	}
	m.Obligations[0].Wildcards = []MarketOrderWildcard{{PolicyID: q, Quantity: "1"}}
	if _, err := ResolveMarketOrderPayments(m, []MarketOrderPaymentSelection{{PolicyID: q, Assets: []Asset{{Unit: q, Quantity: "1"}}}}); err == nil {
		t.Fatal("combined exact and wildcard asset list exceeded its bound")
	}
}
