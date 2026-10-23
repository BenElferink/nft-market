package indexer

import (
	"context"
	"encoding/hex"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

// New synthetic retained-body fixtures; no live state, signing or submission.
func auctionHistoryFixture(t *testing.T, e *Engine, action string, high bool, alter func(store.Document)) (provider.Match, []provider.Match, *cardano.CNFTAuctionPlan) {
	t.Helper()
	owner, actor, previous, fee := strings.Repeat("11", 28), strings.Repeat("22", 28), strings.Repeat("33", 28), strings.Repeat("44", 28)
	if action == "emergency-close" {
		actor = owner
	}
	address, _ := cardano.FromKeys(actor, "", "mainnet")
	lower, upper := uint64(100000110), uint64(100000125)
	from, to := cnftSlotMilliseconds(&lower), cnftSlotMilliseconds(&upper)
	deadline := new(big.Int).Sub(new(big.Int).Set(from), big.NewInt(10000))
	batcher := new(big.Int).Sub(new(big.Int).Set(from), big.NewInt(1000))
	advertised := cnftHistoryValue(0, cardano.Asset{Unit: cnftHistoryNFT, Quantity: "1"}, cardano.Asset{Unit: strings.Repeat("ab", 28), Quantity: "7"})
	highest := cnftHistoryConstr(1)
	sourceCoins := int64(3000000)
	if high {
		highest = cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryBytes(previous), big.NewInt(100000000), new(big.Int).Sub(deadline, big.NewInt(20000))))
		sourceCoins += 100000000
	}
	percents := &data.Map{Pairs: [][2]data.PlutusData{{data.NewByteString(cnftHistoryBytes(fee)), data.NewInteger(big.NewInt(50))}, {data.NewByteString(cnftHistoryBytes(owner)), data.NewInteger(big.NewInt(950))}}}
	datum := cnftHistoryConstr(0, cnftHistoryBytes(owner), deadline, batcher, big.NewInt(50000000), percents, highest, cnftHistoryBytes(cardano.CNFTEscrowHash), cardano.CNFTValueData(advertised), cnftHistoryBytes(cardano.CNFTBidPolicy), cnftHistoryBytes(cardano.CNFTActivityName), cnftHistoryBytes(cardano.CNFTActivityPolicy), cnftHistoryConstr(0, cnftHistoryBytes(owner)), cnftHistoryBytes("434e4654"), cnftHistoryBytes(strings.Repeat("55", 28)), cnftHistoryBytes(fee))
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("c", 64), Index: 12}, Address: cnftScriptAddressForIndexer(cardano.CNFTAuctionHash), Lovelace: big.NewInt(sourceCoins).String(), Assets: []cardano.Asset{{Unit: cnftHistoryNFT, Quantity: "1"}, {Unit: strings.Repeat("ab", 28), Quantity: "7"}, {Unit: strings.Repeat("55", 28) + "434e4654", Quantity: "2"}, {Unit: cnftHistoryOther, Quantity: "3"}}, DatumType: "hash"}
	setDatum := func(u *cardano.UTxO, d any) {
		u.Datum = cnftHistoryRaw(t, d)
		h := blake2b.Sum256(cnftHistoryBytes(u.Datum.(string)))
		u.DatumHash = hex.EncodeToString(h[:])
	}
	setDatum(&source, datum)
	bids := []cardano.UTxO{}
	if action == "collect-bids" {
		bid := cardano.UTxO{Ref: cardano.Ref{TxHash: source.TxHash, Index: 13}, Address: cnftScriptAddressForIndexer(cardano.CNFTEscrowHash), Lovelace: "123000000", Assets: []cardano.Asset{{Unit: cardano.CNFTBidPolicy + cardano.CNFTEscrowHash, Quantity: "1"}, {Unit: cnftHistoryOther, Quantity: "4"}}, DatumType: "hash"}
		setDatum(&bid, cnftHistoryConstr(0, cnftHistoryBytes(actor), cnftHistoryConstr(0, big.NewInt(120000000), cardano.CNFTValueData(advertised), big.NewInt(1), new(big.Int).Sub(deadline, big.NewInt(1000))), cnftHistoryBytes(cardano.CNFTAuctionHash), cnftHistoryBytes(cardano.CNFTBidPolicy)))
		bids = append(bids, bid)
	}
	p, err := cardano.PlanCNFTAuction(source, bids, "mainnet", address, action, from, to)
	if err != nil {
		t.Fatal(err)
	}
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Venues = []Venue{{"cnftio", source.Address}, {"cnftio", cnftScriptAddressForIndexer(cardano.CNFTEscrowHash)}}
	outputs := []any{}
	datums := store.Document{}
	funding := cardano.CNFTValue{"": big.NewInt(30000000)}
	cnftAddValue(funding, p.ExternalFunding)
	coins, assets := cardano.CNFTValueAssets(funding)
	for i := range 12 {
		u := cardano.UTxO{Address: address, Lovelace: "2000000"}
		if i == 2 {
			u.Lovelace = coins.String()
			u.Assets = assets
		}
		outputs = append(outputs, cnftHistoryRawOutput(u))
	}
	outputs = append(outputs, cnftHistoryRawOutput(source))
	datums[source.DatumHash] = source.Datum
	for _, bid := range bids {
		outputs = append(outputs, cnftHistoryRawOutput(bid))
		datums[bid.DatumHash] = bid.Datum
	}
	createdMint := cardano.CNFTValue{}
	for _, out := range append([]cardano.UTxO{source}, bids...) {
		v, _ := cardano.CNFTSourceValue(out)
		cnftAddValue(createdMint, v)
	}
	cnftAddValue(createdMint, funding)
	create := historyRawTx(source.TxHash, []any{}, outputs, cnftHistoryMint(createdMint))
	create["datums"] = datums
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	outputs = []any{}
	datums = store.Document{}
	for _, out := range p.Outputs {
		coins, assets := cardano.CNFTValueAssets(out.Value)
		if coins.Cmp(big.NewInt(2000000)) < 0 {
			coins.SetInt64(2000000)
		}
		outputs = append(outputs, cnftHistoryRawOutput(cardano.UTxO{Address: out.Address, Lovelace: coins.String(), Assets: assets, DatumHash: out.DatumHash}))
		if out.DatumCBOR != "" {
			datums[out.DatumHash] = out.DatumCBOR
		}
	}
	outputs = append(outputs, historyRawOutput(address, "10000000", "", "", ""))
	refs := []any{trHistoryRef(source.Ref), trHistoryRef(cardano.Ref{TxHash: source.TxHash, Index: 2})}
	for _, bid := range bids {
		refs = append(refs, trHistoryRef(bid.Ref))
	}
	consumed := historyRawTx(strings.Repeat("e", 64), refs, outputs, store.Document{})
	consumed["datums"] = datums
	consumed["requiredExtraSignatories"] = []any{actor}
	consumed["validityInterval"] = store.Document{"invalidBefore": lower, "invalidAfter": upper}
	redeemers := []any{}
	for i, s := range p.Spends {
		redeemers = append(redeemers, historyBatchRedeemer(i+1, cnftHistoryRaw(t, s.Redeemer)))
	}
	minted := cardano.CNFTValue{}
	for _, m := range p.Mint {
		minted[m.Policy+m.Name] = m.Quantity
		redeemers = append(redeemers, store.Document{"validator": store.Document{"purpose": "mint", "index": 0}, "redeemer": cnftHistoryRaw(t, m.Redeemer)})
	}
	consumed["redeemers"] = redeemers
	consumed["mint"] = cnftHistoryMint(minted)
	if alter != nil {
		alter(consumed)
	}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{consumed}})
	rows, err := e.historyMatches(context.Background(), source.Address, url.Values{"spent": {""}})
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	produced, err := e.historyMatches(context.Background(), "*@"+rows[0].Spent.TxHash, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	return rows[0], produced, p
}
func TestCNFTAuctionHistoricalProgressionAndSingleTotal(t *testing.T) {
	for _, test := range []struct {
		action string
		high   bool
	}{{"collect-bids", true}, {"close", true}, {"close", false}, {"emergency-close", true}} {
		t.Run(test.action+map[bool]string{true: "high", false: "empty"}[test.high], func(t *testing.T) {
			e := integrationEngine(t)
			source, outputs, p := auctionHistoryFixture(t, e, test.action, test.high, nil)
			proof, err := e.spendEvidence(context.Background(), source, "cnftio", outputs)
			want := "unlist"
			if test.action == "collect-bids" {
				want = "update-auction"
			}
			if test.action == "close" && test.high {
				want = "buy"
			}
			if err != nil || proof.Action != want {
				t.Fatal("exact retained auction proof", proof, err)
			}
			listing, _, _, err := cardano.CNFTAuctionDocuments(p.Spends[0].Source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			event := aggregateSpendEvent(source.Spent.TxHash, time.Unix(1, 0).Format(time.RFC3339), listing, proof, false)
			sale := saleFromEvent(source.Spent.TxHash, time.Unix(1, 0), event)
			if want == "buy" {
				if sale == nil || len(proof.Members) != 2 || sale["priceLovelace"] != "100000000" || sale["collectionPolicyId"] != "" {
					t.Fatal("winning bid duplicated, split or representative only", sale, proof)
				}
			} else if sale != nil {
				t.Fatal("auction progress/recovery became sale", sale)
			}
			for range 2 {
				if err = e.DB.WithTx(context.Background(), func(tx pgx.Tx) error {
					if err := PersistEvent(context.Background(), tx, event); err != nil {
						return err
					}
					if sale != nil {
						return store.UpsertSale(context.Background(), tx, sale)
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			var sales, members int
			var volume string
			if err = e.DB.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=''),'0')`).Scan(&sales, &members, &volume); err != nil {
				t.Fatal(err)
			}
			if want == "buy" {
				if sales != 1 || members != 2 || volume != "100000000" {
					t.Fatal("winning close replay duplicated accounting", sales, members, volume)
				}
			} else if sales != 0 || members != 0 || volume != "0" {
				t.Fatal("progress/recovery produced volume", sales, members, volume)
			}
			if want == "update-auction" && event["amountLovelace"] != "0" {
				t.Fatal("collection emitted trade volume", event)
			}
			if test.action == "collect-bids" {
				bids, err := e.historyMatches(context.Background(), cnftScriptAddressForIndexer(cardano.CNFTEscrowHash), url.Values{"spent": {""}})
				if err != nil || len(bids) != 1 {
					t.Fatal(bids, err)
				}
				bidProof, err := e.spendEvidence(context.Background(), bids[0], "cnftio", outputs)
				if err != nil || bidProof.Action != "offer-source" {
					t.Fatal("collected bid incorrectly emitted cancellation", bidProof, err)
				}
			}
		})
	}
}
func TestCNFTAuctionHistoricalWrongDeliveryAndMintStayOutOfSales(t *testing.T) {
	for name, alter := range map[string]func(store.Document){"winner": func(raw store.Document) { mapOf(raw["outputs"].([]any)[0])["address"] = historyAddress(t, "9") }, "missing-activity": func(raw store.Document) {
		raw["mint"] = store.Document{}
		raw["redeemers"] = raw["redeemers"].([]any)[:1]
	}, "missing-source-value": func(raw store.Document) {
		value := mapOf(mapOf(raw["outputs"].([]any)[0])["value"])
		delete(value, strings.Repeat("ab", 28))
	}} {
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			source, outputs, _ := auctionHistoryFixture(t, e, "close", true, alter)
			proof, err := e.spendEvidence(context.Background(), source, "cnftio", outputs)
			if err != nil || proof.Action != "" {
				t.Fatal("malformed settlement became sale", proof, err)
			}
		})
	}
}
