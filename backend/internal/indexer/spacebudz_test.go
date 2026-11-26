package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

// Mainnet SpaceBudz.io V1 datums and hashes (#338); see cardano/spacebudz_test.go.
const (
	sbOfferDatum = "d866820281d866820083581cb6c14ff5d1a29b8388abc6925169c07c233ea710e1d7e053e6dc2d8d44313539391b000000010c388d00"
	sbOfferHash  = "83df9736b451c60098c9518a6beacd61459f29515247d2eb58a021fff0ccefa6"
	sbBidDatum   = "d866820181d866820083581c1d6ad7f623ffa418e91f7496c2eaaa88bdc533df0f43eedf886beef0443231393601"
	sbBidHash    = "37c94ee1e16de28d67ed6cd0521a8010b193fc4a81b44a32dbf30505e17d5032"
	sbStartDatum = "d866820080"
	sbStartHash  = "f7f2f57c58b5e4872201ab678928b0d63935e82d022d385e1bad5bfe347e89d8"
	sbSellerKey  = "b6c14ff5d1a29b8388abc6925169c07c233ea710e1d7e053e6dc2d8d" // Offer owner
	sbBidderKey  = "1d6ad7f623ffa418e91f7496c2eaaa88bdc533df0f43eedf886beef0" // Bid owner
	sbBidPolicy  = "800df05a0cc6b6f0d28aaa1812135bd9eebfbf5e8e80fd47da9989eb"
)

func sbWallet(t *testing.T, key string) string {
	t.Helper()
	address, err := cardano.FromKeys(key, strings.Repeat("5a", 28), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return address
}

func sbLabel405(t *testing.T, entries map[uint64]string) store.Document {
	t.Helper()
	value := map[uint64][]byte{}
	for index, datum := range entries {
		b, err := hex.DecodeString(datum)
		if err != nil {
			t.Fatal(err)
		}
		value[index] = b
	}
	return store.Document{"labels": store.Document{"405": store.Document{"cbor": cborHex(t, value)}}}
}

func sbOutput(address, coins string, units map[string]string, datumHash string) store.Document {
	value := store.Document{"ada": store.Document{"lovelace": json.Number(coins)}}
	for unit, quantity := range units {
		if mapOf(value[unit[:56]]) == nil {
			value[unit[:56]] = store.Document{}
		}
		mapOf(value[unit[:56]])[unit[56:]] = json.Number(quantity)
	}
	d := store.Document{"address": address, "value": value}
	if datumHash != "" {
		d["datumHash"] = datumHash
	}
	return d
}

func TestSpaceBudzLabel405AdmitsOnlyHashMatchedSpaceBudzDatums(t *testing.T) {
	bud := cardano.SpaceBudzUnit("1599")
	other := sbWallet(t, strings.Repeat("11", 28))
	raw := historyRawTx("4ccf8824c8b4286f7c7c2218cbfea65a933a97f212ba4cd36897e14c33d9f5e7", []any{historyBatchInput(strings.Repeat("22", 32))}, []any{
		sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{bud: "1"}, sbOfferHash), // admitted
		sbOutput(other, "1851850", nil, sbBidHash),                                                // not a SpaceBudz script
		sbOutput(cardano.SpaceBudzV1Address, "1851850", nil, sbStartHash),                         // preimage does not match
	}, nil)
	raw["metadata"] = sbLabel405(t, map[uint64]string{0: sbOfferDatum, 1: sbBidDatum, 2: sbBidDatum})
	tx, err := decodeHistoryTransaction(raw, Block{Slot: 100, Hash: strings.Repeat("dd", 32)}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if len(tx.Datums) != 1 || tx.Datums[sbOfferHash] != sbOfferDatum {
		t.Fatal("label 405 admission", tx.Datums)
	}
	for name, label := range map[string]store.Document{
		"not CBOR":       {"labels": store.Document{"405": store.Document{"cbor": "ff00"}}},
		"not a map":      {"labels": store.Document{"405": store.Document{"cbor": cborHex(t, []any{1, 2})}}},
		"text values":    {"labels": store.Document{"405": store.Document{"cbor": cborHex(t, map[uint64]string{0: sbOfferDatum})}}},
		"index too high": sbLabel405(t, map[uint64]string{7: sbOfferDatum}),
	} {
		raw["metadata"] = label
		tx, err = decodeHistoryTransaction(raw, Block{Slot: 100, Hash: strings.Repeat("dd", 32)}, "mainnet")
		if err != nil || len(tx.Datums) != 0 {
			t.Fatal("malformed label 405 must be ignored, never fatal:", name, tx.Datums, err)
		}
	}
}

func TestSpaceBudzSpendEventsRecordSaleAndAcceptedBid(t *testing.T) {
	bud1599, bud2196 := cardano.SpaceBudzUnit("1599"), cardano.SpaceBudzUnit("2196")
	listing, _, err := cardano.DecodeMarket("spacebudz", cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("4c", 32)}, Address: cardano.SpaceBudzV1Address, Lovelace: "1851850", Assets: []cardano.Asset{{Unit: bud1599, Quantity: "1"}}, Datum: sbOfferDatum, DatumHash: sbOfferHash, DatumType: "hash"}, "mainnet", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, offer, err := cardano.DecodeMarket("spacebudz", cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("6b", 32)}, Address: cardano.SpaceBudzV1Address, Lovelace: "15000000000", Assets: []cardano.Asset{{Unit: sbBidPolicy + hex.EncodeToString([]byte("SpaceBudBid2196")), Quantity: "1"}}, Datum: sbBidDatum, DatumHash: sbBidHash, DatumType: "hash"}, "mainnet", nil)
	if err != nil {
		t.Fatal(err)
	}
	listing["postedAt"], offer["postedAt"] = "2021-11-01T00:00:00Z", "2021-11-01T00:00:00Z"
	watch := []Venue{{"spacebudz", cardano.SpaceBudzV1Address}}
	at := time.Unix(1637226288, 0).UTC()
	buyer := sbWallet(t, strings.Repeat("aa", 28))
	sale := EventsFromSpend("e603", at, []store.Document{listing}, nil, nil, nil, []TxOutput{{Address: buyer, Lovelace: big.NewInt(1851850), Units: []string{bud1599}}}, watch, map[string]SpendEvidence{listing["id"].(string): {Action: "buy", Unit: bud1599, PriceLovelace: "4500000000"}})
	if !hasEvent(sale, "sale", "4500000000") {
		t.Fatal("buy did not become a sale", sale)
	}
	unproven := EventsFromSpend("e603", at, []store.Document{listing}, nil, nil, nil, []TxOutput{{Address: buyer, Lovelace: big.NewInt(1851850), Units: []string{bud1599}}}, watch)
	if hasEvent(unproven, "sale", "4500000000") || !hasEvent(unproven, "unlist", "4500000000") {
		t.Fatal("an unproven spend must stay an unlist", unproven)
	}
	accepted := EventsFromSpend("1ce6", at, nil, []store.Document{offer}, nil, nil, []TxOutput{{Address: sbWallet(t, sbBidderKey), Lovelace: big.NewInt(1481480), Units: []string{bud2196}}}, watch, map[string]SpendEvidence{offer["id"].(string): {Action: "accept", Unit: bud2196, PriceLovelace: "15000000000"}})
	if !hasEvent(accepted, "accept", "15000000000") {
		t.Fatal("sell did not accept the bid", accepted)
	}
	for _, e := range accepted {
		if e["kind"] == "accept" && saleFromEvent("1ce6", at, e) == nil {
			t.Fatal("accepted bid has no sale row", e)
		}
	}
}

func hasEvent(events []store.Document, kind, amount string) bool {
	for _, e := range events {
		if e["kind"] == kind && e["amountLovelace"] == amount {
			return true
		}
	}
	return false
}

// End to end over retained history: label-405 datums from order transactions,
// then Buy and Sell spends proven from body signers, redeemers and outputs.
func TestSpaceBudzRetainedBuyAndSellProveSales(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Venues = []Venue{{"spacebudz", cardano.SpaceBudzLaunchAddress}, {"spacebudz", cardano.SpaceBudzV1Address}}
	ctx := context.Background()
	bud1599, bud2196, budA, budB := cardano.SpaceBudzUnit("1599"), cardano.SpaceBudzUnit("2196"), cardano.SpaceBudzUnit("1"), cardano.SpaceBudzUnit("2")
	bidToken := sbBidPolicy + hex.EncodeToString([]byte("SpaceBudBid2196"))
	buyerKey, owner1, owner2 := strings.Repeat("aa", 28), sbWallet(t, cardano.SpaceBudzOwner1Key), sbWallet(t, cardano.SpaceBudzOwner2Key)
	seller, bidder, buyer := sbWallet(t, sbSellerKey), sbWallet(t, sbBidderKey), sbWallet(t, buyerKey)
	listTx, bidTx, pairTx := "4ccf8824c8b4286f7c7c2218cbfea65a933a97f212ba4cd36897e14c33d9f5e7", "6bcc5eeeee6f463a716949fee05dc0d4cef2d6d6eb03575063d89819a2ba4fef", strings.Repeat("7a", 32)
	// Two 100 ADA offers by one owner in one transaction (the launch-instance double-buy shape).
	pairDatum := func(id string) string {
		return cborHex(t, cbor.Tag{Number: 123, Content: []any{cbor.Tag{Number: 121, Content: []any{mustHex(t, sbSellerKey), []byte(id), uint64(100000000)}}}})
	}
	pairHash := func(datum string) string {
		sum := blake2b.Sum256(mustHex(t, datum))
		return hex.EncodeToString(sum[:])
	}
	list := historyRawTx(listTx, []any{historyBatchInput(strings.Repeat("21", 32))}, []any{sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{bud1599: "1"}, sbOfferHash)}, nil)
	list["metadata"] = sbLabel405(t, map[uint64]string{0: sbOfferDatum})
	bid := historyRawTx(bidTx, []any{historyBatchInput(strings.Repeat("23", 32))}, []any{sbOutput(cardano.SpaceBudzV1Address, "15000000000", map[string]string{bidToken: "1"}, sbBidHash)}, nil)
	bid["metadata"] = sbLabel405(t, map[uint64]string{0: sbBidDatum})
	a, b := pairDatum("1"), pairDatum("2")
	// Sibling scenarios on V1: offers for Buds 8 and 9, bids on Buds 7 and 10.
	offer := func(id string) string {
		return cborHex(t, cbor.Tag{Number: 123, Content: []any{cbor.Tag{Number: 121, Content: []any{mustHex(t, sbSellerKey), []byte(id), uint64(500000000)}}}})
	}
	bidOn := func(id string) string {
		return cborHex(t, cbor.Tag{Number: 122, Content: []any{cbor.Tag{Number: 121, Content: []any{mustHex(t, sbSellerKey), []byte(id), uint64(1)}}}})
	}
	token := func(id string) string { return sbBidPolicy + hex.EncodeToString([]byte("SpaceBudBid"+id)) }
	o8, o9, b7, b10 := offer("8"), offer("9"), bidOn("7"), bidOn("10")
	siblingsTx := strings.Repeat("5b", 32)
	siblings := historyRawTx(siblingsTx, []any{historyBatchInput(strings.Repeat("26", 32))}, []any{
		sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{cardano.SpaceBudzUnit("8"): "1"}, pairHash(o8)),
		sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{cardano.SpaceBudzUnit("9"): "1"}, pairHash(o9)),
		sbOutput(cardano.SpaceBudzV1Address, "490000000", map[string]string{token("7"): "1"}, pairHash(b7)),
		sbOutput(cardano.SpaceBudzV1Address, "490000000", map[string]string{token("10"): "1"}, pairHash(b10)),
	}, nil)
	siblings["metadata"] = sbLabel405(t, map[uint64]string{0: o8, 1: o9, 2: b7, 3: b10})
	pair := historyRawTx(pairTx, []any{historyBatchInput(strings.Repeat("25", 32))}, []any{sbOutput(cardano.SpaceBudzLaunchAddress, "1851850", map[string]string{budA: "1"}, pairHash(a)), sbOutput(cardano.SpaceBudzLaunchAddress, "1851850", map[string]string{budB: "1"}, pairHash(b))}, nil)
	pair["metadata"] = sbLabel405(t, map[uint64]string{0: a, 1: b})
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: []store.Document{list, bid, pair, siblings}})
	var stored int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_datums WHERE hash=ANY($1::text[])`, []string{sbOfferHash, sbBidHash, pairHash(a), pairHash(b)}).Scan(&stored); err != nil || stored != 4 {
		t.Fatal("label-405 datums were not retained", stored, err)
	}
	redeemer := func(branch uint64) string { return cborHex(t, cbor.Tag{Number: 102, Content: []any{branch, []any{}}}) }
	// Inputs sort canonically: the 1x/2x funding inputs precede the order inputs.
	buyTx, sellTx, doubleTx := "e603f5ba48d389aba21c92e102f6004331f24cb6ad64fc5020e29e4e2f03d201", "1ce6c5eef1d51022d0bb7f15c99dcc7ab4ef89c3e9d8f95cde4299922f681767", strings.Repeat("9d", 32)
	buy := historyRawTx(buyTx, []any{historyBatchInput(strings.Repeat("11", 32)), store.Document{"transaction": store.Document{"id": listTx}, "index": 0}}, []any{
		sbOutput(seller, "4392000000", nil, ""), sbOutput(owner1, "90000000", nil, ""), sbOutput(buyer, "1851850", map[string]string{bud1599: "1"}, ""), sbOutput(buyer, "99550468", nil, ""), sbOutput(owner2, "18000000", nil, ""),
	}, nil)
	buy["requiredExtraSignatories"] = []any{buyerKey}
	buy["redeemers"] = []any{historyBatchRedeemer(1, redeemer(cardano.SpaceBudzBuy))}
	start := historyRawTx(sellTx, []any{historyBatchInput(strings.Repeat("12", 32)), store.Document{"transaction": store.Document{"id": bidTx}, "index": 0}}, []any{
		sbOutput(sbWallet(t, strings.Repeat("bb", 28)), "14640000000", nil, ""), sbOutput(owner1, "300000000", nil, ""), sbOutput(owner2, "60000000", nil, ""), sbOutput(bidder, "1481480", map[string]string{bud2196: "1"}, ""), sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{bidToken: "1"}, sbStartHash),
	}, nil)
	start["requiredExtraSignatories"] = []any{strings.Repeat("bb", 28)}
	start["redeemers"] = []any{historyBatchRedeemer(1, redeemer(cardano.SpaceBudzSell))}
	start["metadata"] = sbLabel405(t, map[uint64]string{4: sbStartDatum})
	double := historyRawTx(doubleTx, []any{historyBatchInput(strings.Repeat("13", 32)), store.Document{"transaction": store.Document{"id": pairTx}, "index": 0}, store.Document{"transaction": store.Document{"id": pairTx}, "index": 1}}, []any{
		sbOutput(seller, "97596154", nil, ""), sbOutput(owner1, "2403846", nil, ""), sbOutput(buyer, "3000000", map[string]string{budA: "1", budB: "1"}, ""),
	}, nil)
	double["requiredExtraSignatories"] = []any{buyerKey}
	double["redeemers"] = []any{historyBatchRedeemer(1, redeemer(cardano.SpaceBudzBuy)), historyBatchRedeemer(2, redeemer(cardano.SpaceBudzBuy))}
	// Buy 8 beside an outbid (BidHigher) of bid 7: S's one output could be both
	// the 7 refund and the 8 proceeds. Buy 9 beside S cancelling bid 10 is the
	// dapp's cancel-bid-and-buy form.
	split500 := []any{sbOutput(seller, "488000000", nil, ""), sbOutput(owner1, "10000000", nil, ""), sbOutput(owner2, "2000000", nil, "")}
	outbidTx, cancelTx := strings.Repeat("8a", 32), strings.Repeat("8b", 32)
	outbid := historyRawTx(outbidTx, []any{historyBatchInput(strings.Repeat("14", 32)), store.Document{"transaction": store.Document{"id": siblingsTx}, "index": 0}, store.Document{"transaction": store.Document{"id": siblingsTx}, "index": 2}}, append(append([]any{}, split500...),
		sbOutput(buyer, "1851850", map[string]string{cardano.SpaceBudzUnit("8"): "1"}, ""), sbOutput(cardano.SpaceBudzV1Address, "490010000", map[string]string{token("7"): "1"}, pairHash(bidOn("7")))), nil)
	outbid["requiredExtraSignatories"] = []any{buyerKey}
	outbid["redeemers"] = []any{historyBatchRedeemer(1, redeemer(cardano.SpaceBudzBuy)), historyBatchRedeemer(2, redeemer(cardano.SpaceBudzBidHigher))}
	cancel := historyRawTx(cancelTx, []any{historyBatchInput(strings.Repeat("15", 32)), store.Document{"transaction": store.Document{"id": siblingsTx}, "index": 1}, store.Document{"transaction": store.Document{"id": siblingsTx}, "index": 3}}, append(append([]any{}, split500...),
		sbOutput(buyer, "1851850", map[string]string{cardano.SpaceBudzUnit("9"): "1"}, ""), sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{token("10"): "1"}, sbStartHash)), nil)
	cancel["requiredExtraSignatories"] = []any{buyerKey}
	cancel["redeemers"] = []any{historyBatchRedeemer(1, redeemer(cardano.SpaceBudzBuy)), historyBatchRedeemer(2, redeemer(cardano.SpaceBudzCancel))}
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("ee", 32), Transactions: []store.Document{buy, start, double, outbid, cancel}})

	evidence := func(outref, tx string, produced func([]provider.Match) []provider.Match) SpendEvidence {
		t.Helper()
		var m provider.Match
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, outref).Scan(&m); err != nil {
			t.Fatal(err)
		}
		retained, err := e.historyMatches(ctx, "*@"+tx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if produced != nil {
			retained = produced(retained)
		}
		proof, err := e.spendEvidence(ctx, m, "spacebudz", retained)
		if err != nil {
			t.Fatal(err)
		}
		return proof
	}
	if p := evidence(listTx+"#0", buyTx, nil); p.Action != "buy" || p.Unit != bud1599 || p.PriceLovelace != "4500000000" {
		t.Fatal("observed Buy", p)
	}
	if p := evidence(bidTx+"#0", sellTx, nil); p.Action != "accept" || p.Unit != bud2196 || p.PriceLovelace != "15000000000" {
		t.Fatal("observed Sell", p)
	}
	for _, ref := range []string{pairTx + "#0", pairTx + "#1"} {
		if p := evidence(ref, doubleTx, nil); p.Action != "" {
			t.Fatal("two Buy spends sharing one payment must not both be sales", ref, p)
		}
	}
	if p := evidence(siblingsTx+"#0", outbidTx, nil); p.Action != "" {
		t.Fatal("a Buy beside a BidHigher must not be a sale", p)
	}
	if p := evidence(siblingsTx+"#1", cancelTx, nil); p.Action != "buy" || p.PriceLovelace != "500000000" {
		t.Fatal("cancel-bid-and-buy", p)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_redeemers=spending_redeemers||'{"0":"d87980"}'::jsonb WHERE transaction_id=$1`, cancelTx); err != nil {
		t.Fatal(err)
	}
	if p := evidence(siblingsTx+"#1", cancelTx, nil); p.Action != "" {
		t.Fatal("an unretained redeemed input must leave the sale unproven", p)
	}
	for name, change := range map[string]func([]provider.Match) []provider.Match{
		"underpaid seller": func(rows []provider.Match) []provider.Match { rows[0].Value.Coins = "4391999999"; return rows },
		"missing owner2":   func(rows []provider.Match) []provider.Match { rows[4].Value.Coins = "0"; return rows },
		"Bud not delivered to signer": func(rows []provider.Match) []provider.Match {
			rows[2].Address = sbWallet(t, strings.Repeat("cc", 28))
			return rows
		},
	} {
		if p := evidence(listTx+"#0", buyTx, change); p.Action != "" {
			t.Fatal("accepted", name, p)
		}
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET required_extra_signatories=$2::jsonb WHERE transaction_id=$1`, buyTx, store.JSON([]string{buyerKey, strings.Repeat("cc", 28)})); err != nil {
		t.Fatal(err)
	}
	if p := evidence(listTx+"#0", buyTx, nil); p.Action != "" {
		t.Fatal("Buy without a sole body signer", p)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
