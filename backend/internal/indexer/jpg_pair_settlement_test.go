package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func jpgPairExpectedADA(amount uint64) any {
	return map[cbor.ByteString]any{"": cbor.Tag{Number: 121, Content: []any{uint64(0), map[cbor.ByteString]any{"": amount}}}}
}

func jpgPairDatum(t *testing.T, owner byte, payouts ...any) string {
	t.Helper()
	return cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{owner}, 28), payouts}})
}

func jpgPairPayout(address, expected any) any {
	return cbor.Tag{Number: 121, Content: []any{address, expected}}
}

func jpgPairFixture(t *testing.T, e *Engine, collection, reverse bool) (provider.Match, provider.Match, []provider.Match) {
	t.Helper()
	return jpgOfferHistoryFixture(t, e, collection, reverse, true, true)
}

func jpgOfferHistoryFixture(t *testing.T, e *Engine, collection, reverse, listed, retainWalletSource bool) (provider.Match, provider.Match, []provider.Match) {
	return jpgOfferHistoryFixtureTerms(t, e, collection, reverse, listed, retainWalletSource, 100_000_000, false, false)
}

func jpgOfferHistoryFixtureTerms(t *testing.T, e *Engine, collection, reverse, listed, retainWalletSource bool, offerAmount uint64, marked, alias bool) (provider.Match, provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	address := "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh"
	e.Venues = []Venue{{Venue: "jpg-v2", Address: address}}
	policy, unit := strings.Repeat("aa", 28), strings.Repeat("aa", 28)+"41"
	askHash, offerHash, spendHash := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	if reverse {
		askHash, offerHash = offerHash, askHash
	}
	askDatum := jpgPairDatum(t, 0x22, jpgPairPayout(foreignEvidenceAddress(0x22), jpgPairExpectedADA(195_000_000)), jpgPairPayout(foreignEvidenceAddress(0x33), jpgPairExpectedADA(5_000_000)))
	wildcard, names := uint64(0), map[cbor.ByteString]any{"A": uint64(1)}
	if collection {
		wildcard, names = 1, map[cbor.ByteString]any{}
	}
	expected := map[cbor.ByteString]any{cbor.ByteString(bytes.Repeat([]byte{0xaa}, 28)): cbor.Tag{Number: 121, Content: []any{wildcard, names}}}
	fixedKey := byte(0x33)
	if alias {
		fixedKey = 0x22
	}
	offerDatum := jpgPairDatum(t, 0x11, jpgPairPayout(foreignEvidenceAddress(0x11), expected), jpgPairPayout(foreignEvidenceAddress(fixedKey), jpgPairExpectedADA(5_000_000)))
	seller, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	sourceOutput := historyRawOutput(address, "2000000", unit, "1", askDatum)
	if !listed {
		sourceOutput = historyRawOutput(seller, "2000000", unit, "1", "")
		if retainWalletSource {
			// Ordinary wallet outputs are retained when they also hold a CIP68
			// reference. No broader wallet-output retention is installed here.
			mapOf(sourceOutput["value"])[strings.Repeat("bb", 28)] = store.Document{"000643b001": "1"}
		}
	}
	createAsk := historyRawTx(askHash, []any{}, []any{sourceOutput}, store.Document{policy: store.Document{"41": "1"}})
	createOffer := historyRawTx(offerHash, []any{}, []any{historyRawOutput(address, strconv.FormatUint(offerAmount, 10), "", "", offerDatum)}, nil)
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{createAsk, createOffer}})
	offeror, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	royalty, _ := cardano.FromKeys(strings.Repeat(strconv.FormatUint(uint64(fixedKey), 16), 28), "", "mainnet")
	spend := historyRawTx(spendHash, []any{historyBatchInput(askHash), historyBatchInput(offerHash)}, []any{historyRawOutput(offeror, "2000000", unit, "1", ""), historyRawOutput(royalty, "5000000", "", "", ""), historyRawOutput(seller, strconv.FormatUint(offerAmount-5_000_000, 10), "", "", ""), historyRawOutput(seller, "2000000", "", "", "")}, nil)
	if marked {
		tag, err := cardano.JPGV2PairProceedsTag(cardano.Ref{TxHash: askHash}, cardano.Ref{TxHash: offerHash})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := cardano.Encode(tag)
		if err != nil {
			t.Fatal(err)
		}
		spend["outputs"].([]any)[2] = historyRawOutput(seller, "2000000", "", "", hex.EncodeToString(encoded))
	}
	if !listed {
		spend["outputs"] = spend["outputs"].([]any)[:3]
		if retainWalletSource {
			spend["outputs"] = append(spend["outputs"].([]any), historyRawOutput(seller, "2000000", strings.Repeat("bb", 28)+"000643b001", "1", ""))
		}
	}
	spend["requiredExtraSignatories"] = []any{strings.Repeat("22", 28)}
	spend["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": "d87a80"}, store.Document{"validator": store.Document{"purpose": "spend", "index": 1}, "redeemer": "d87a80"}}
	if listed {
		// Real bodies also spend ordinary, unretained ADA funding. Its absence
		// from the complete redeemer map must not hide another order input.
		spend["inputs"] = append(spend["inputs"].([]any), historyBatchInput(strings.Repeat("f", 64)))
	} else {
		// A key-controlled NFT source has no spending redeemer.
		spend["redeemers"] = spend["redeemers"].([]any)[1:]
	}
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{spend}})
	var ask, offer provider.Match
	for ref, dest := range map[string]*provider.Match{askHash + "#0": &ask, offerHash + "#0": &offer} {
		if !listed && !retainWalletSource && ref == askHash+"#0" {
			continue
		}
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, ref).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	outputs, err := e.historyMatches(ctx, "*@"+spendHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ask, offer, outputs
}

func TestJPGV2WalletFillRequiresExactRetainedCanonicalSource(t *testing.T) {
	for _, scenario := range []string{"valid", "unknown-funding", "hidden-script-peer", "missing-source", "missing-inputs", "empty-inputs", "duplicate-inputs", "wrong-input", "unlisted-source-not-retained", "wrong-source-owner", "unrelated-change"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			source, offer, outputs := jpgOfferHistoryFixture(t, e, false, false, false, scenario != "unlisted-source-not-retained")
			var refs []cardano.Ref
			if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_inputs FROM chain_history_transactions WHERE transaction_id=$1`, offer.Spent.TxHash).Scan(&refs); err != nil || len(refs) != 2 || refs[0].TxHash >= refs[1].TxHash {
				t.Fatal("canonical spending inputs were not retained in ledger order", refs, err)
			}
			query, args := "", []any{offer.Spent.TxHash}
			switch scenario {
			case "unknown-funding", "hidden-script-peer":
				refs = append(refs, cardano.Ref{TxHash: strings.Repeat("f", 64)})
				query, args = `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb WHERE transaction_id=$1`, append(args, store.JSON(refs))
				if scenario == "hidden-script-peer" {
					query = `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb,spending_redeemers='{"1":"d87a80","2":"d87a80"}'::jsonb WHERE transaction_id=$1`
				}
			case "missing-source":
				query, args = `DELETE FROM chain_history_outputs WHERE outref=$1`, []any{source.UTxO().Ref.String()}
			case "missing-inputs":
				query = `UPDATE chain_history_transactions SET spending_inputs=NULL WHERE transaction_id=$1`
			case "empty-inputs":
				query = `UPDATE chain_history_transactions SET spending_inputs='[]' WHERE transaction_id=$1`
			case "duplicate-inputs":
				query, args = `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb WHERE transaction_id=$1`, append(args, store.JSON([]cardano.Ref{refs[0], refs[0], refs[1]}))
			case "wrong-input":
				refs[0].TxHash = strings.Repeat("9", 64)
				query, args = `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb WHERE transaction_id=$1`, append(args, store.JSON(refs))
			case "wrong-source-owner":
				source.Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
				query, args = `UPDATE chain_history_outputs SET address=$2,body=$3::jsonb WHERE outref=$1`, []any{source.UTxO().Ref.String(), source.Address, store.JSON(source)}
			case "unrelated-change":
				outputs[2].Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
			}
			if query != "" {
				if _, err := e.DB.Pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil || (proof.Action == "accept") != (scenario == "valid" || scenario == "unknown-funding") {
				t.Fatal("wallet fill did not require exact retained source and actor", proof, err)
			}
		})
	}
}

func jpgPairHistoryOnly(t *testing.T, e *Engine) {
	t.Helper()
	seedHistoryCursor(t, e, 5000)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("paired settlement queried live evidence: %s", req.URL)
		return nil, nil
	}), 5000)}
}

func TestJPGV2PairCanonicalSellerDepositAndOfferPrice(t *testing.T) {
	for _, collection := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			t.Run(strings.Join([]string{map[bool]string{true: "collection", false: "asset"}[collection], map[bool]string{true: "offer-first", false: "ask-first"}[reverse]}, "/"), func(t *testing.T) {
				e := integrationEngine(t)
				ctx := context.Background()
				ask, offer, outputs := jpgPairFixture(t, e, collection, reverse)
				proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
				if err != nil || proof.Action != "accept" || proof.PriceLovelace != "100000000" || proof.Unit != strings.Repeat("aa", 28)+"41" {
					t.Fatal("lost offer gross price or canonical seller settlement", proof, err)
				}
				proof, err = e.spendEvidence(ctx, ask, "jpg-v2", outputs)
				if err != nil || proof.Action != "offer-source" {
					t.Fatal("source ask acquired an advertised-price sale", proof, err)
				}
				jpgPairHistoryOnly(t, e)
				work := Work{Kind: "spend-tx", Venue: "jpg-v2", Address: ask.Address, TxHash: ask.Spent.TxHash, Match: &ask}
				for range 2 {
					if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
						t.Fatal(err)
					}
					var sales, acceptEvents, sourceSaleEvents, books int
					var price, volume string
					err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='accept'),(SELECT count(*) FROM activity WHERE kind IN ('sale','unlist')),(SELECT count(*) FROM listings)+(SELECT count(*) FROM offers),(SELECT price_lovelace FROM sales LIMIT 1),(SELECT volume_lovelace::text FROM market_volume_totals LIMIT 1)`).Scan(&sales, &acceptEvents, &sourceSaleEvents, &books, &price, &volume)
					if err != nil || sales != 1 || acceptEvents != 1 || sourceSaleEvents != 0 || books != 0 || price != "100000000" || volume != price {
						t.Fatal("pair duplicated or repriced sale/event/volume", sales, acceptEvents, sourceSaleEvents, books, price, volume, err)
					}
				}
			})
		}
	}
}

func TestJPGV2PairMissingOrChangedCanonicalEvidenceIsUnproven(t *testing.T) {
	for _, scenario := range []string{"missing-actor", "wrong-actor", "offeror-actor", "multiple-actors", "failed", "missing-ordinal", "changed-spent-ordinal", "missing-source", "missing-peer-with-wallet-nft", "unknown-extra-script", "missing-script-map", "changed-source", "wrong-offer-redeemer", "wrong-source-redeemer", "wrong-spend-point", "unrelated-change", "missing-refund", "short-refund", "merged-proceeds-refund", "missing-proceeds", "proceeds-underpaid", "fixed-payout-underpaid", "wrong-nft", "duplicate-output"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			ask, offer, outputs := jpgPairFixture(t, e, false, false)
			query, args := "", []any{offer.Spent.TxHash}
			switch scenario {
			case "missing-actor":
				query = `UPDATE chain_history_transactions SET required_extra_signatories=NULL WHERE transaction_id=$1`
			case "wrong-actor", "offeror-actor", "multiple-actors":
				actors := []string{strings.Repeat("66", 28)}
				if scenario == "offeror-actor" {
					actors[0] = strings.Repeat("11", 28)
				} else if scenario == "multiple-actors" {
					actors = []string{strings.Repeat("22", 28), strings.Repeat("66", 28)}
				}
				query, args = `UPDATE chain_history_transactions SET required_extra_signatories=$2::jsonb WHERE transaction_id=$1`, append(args, store.JSON(actors))
			case "failed":
				query = `UPDATE chain_history_transactions SET spends_inputs=false WHERE transaction_id=$1`
			case "missing-ordinal":
				query = `UPDATE chain_history_transactions SET transaction_index=NULL WHERE transaction_id=$1`
			case "changed-spent-ordinal":
				query = `UPDATE chain_history_outputs SET spent_tx_index=1 WHERE spend_tx=$1`
			case "missing-source":
				query, args = `DELETE FROM chain_history_outputs WHERE outref=$1`, []any{ask.UTxO().Ref.String()}
			case "missing-peer-with-wallet-nft":
				wallet := ask
				wallet.TxHash, wallet.Datum, wallet.DatumHash, wallet.DatumType = strings.Repeat("9", 64), nil, "", "none"
				wallet.Address, _ = cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
				index := uint32(0)
				spend := *wallet.Spent
				wallet.Spent = &spend
				wallet.Spent.Redeemer, wallet.Spent.InputIndex = "", &index
				if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body,created_tx_index,spent_slot,spend_tx,spent_tx_index) SELECT $1,$2,0,$3,created_slot,units,$4::jsonb,created_tx_index,spent_slot,spend_tx,spent_tx_index FROM chain_history_outputs WHERE outref=$5`, wallet.UTxO().Ref.String(), wallet.TxHash, wallet.Address, store.JSON(wallet), ask.UTxO().Ref.String()); err != nil {
					t.Fatal(err)
				}
				refs := []cardano.Ref{wallet.UTxO().Ref, ask.UTxO().Ref, offer.UTxO().Ref}
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb,spending_redeemers='{"1":"d87a80","2":"d87a80"}'::jsonb WHERE transaction_id=$1`, offer.Spent.TxHash, store.JSON(refs)); err != nil {
					t.Fatal(err)
				}
				index = 2
				offer.Spent.InputIndex = &index
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_outputs SET body=$2::jsonb WHERE outref=$1`, offer.UTxO().Ref.String(), store.JSON(offer)); err != nil {
					t.Fatal(err)
				}
				query, args = `DELETE FROM chain_history_outputs WHERE outref=$1`, []any{ask.UTxO().Ref.String()}
			case "unknown-extra-script":
				query = `UPDATE chain_history_transactions SET spending_redeemers='{"0":"d87a80","1":"d87a80","2":"d87a80"}'::jsonb WHERE transaction_id=$1`
			case "missing-script-map":
				query = `UPDATE chain_history_transactions SET spending_redeemers=NULL WHERE transaction_id=$1`
			case "changed-source":
				offer.Value.Coins = "100000001"
			case "wrong-source-redeemer", "wrong-offer-redeemer":
				source := &ask
				if scenario == "wrong-offer-redeemer" {
					source = &offer
				}
				source.Spent.Redeemer = "d87980"
				query, args = `UPDATE chain_history_outputs SET body=$2::jsonb WHERE outref=$1`, []any{source.UTxO().Ref.String(), store.JSON(source)}
			case "wrong-spend-point":
				offer.Spent.Hash = strings.Repeat("f", 64)
			case "unrelated-change":
				outputs[2].Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
				change := outputs[2]
				change.Index, change.Address, change.Value.Coins = 4, outputs[3].Address, "100000000"
				outputs = append(outputs, change)
			case "missing-refund":
				outputs = outputs[:3]
			case "short-refund":
				outputs[3].Value.Coins = "1999999"
			case "merged-proceeds-refund":
				outputs[2].Value.Coins, outputs = "97000000", outputs[:3]
			case "missing-proceeds":
				outputs = append(outputs[:2], outputs[3])
			case "proceeds-underpaid":
				outputs[2].Value.Coins = "94999999"
			case "fixed-payout-underpaid":
				outputs[1].Value.Coins = "4999999"
			case "wrong-nft":
				outputs[0].Value.Assets = map[string]json.Number{strings.Repeat("aa", 28) + "42": "1"}
			case "duplicate-output":
				outputs = append(outputs, outputs[0])
			}
			if query != "" {
				if _, err := e.DB.Pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil || proof.Action != "" {
				t.Fatal("unproven pair acquired sale/volume evidence", proof, err)
			}
		})
	}
}

func TestJPGV2MissingOfferCannotRepriceSourceAsk(t *testing.T) {
	for _, scenario := range []string{"missing-offer", "provider-only"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			ask, offer, outputs := jpgPairFixture(t, e, false, false)
			// Offer proceeds cover this cheaper advertised ask. Payouts alone
			// would misclassify the signed source consumption as another sale.
			ask.Datum = jpgPairDatum(t, 0x22, jpgPairPayout(foreignEvidenceAddress(0x22), jpgPairExpectedADA(85_000_000)), jpgPairPayout(foreignEvidenceAddress(0x33), jpgPairExpectedADA(5_000_000)))
			ask.DatumHash = ""
			if proof := e.externalSaleEvidence(ask, "jpg-v2", ask.UTxO(), 1, nil, outputs, ""); proof.Action != "buy" {
				t.Fatal("regression fixture no longer covers misleading advertised payouts", proof)
			}
			if scenario == "provider-only" {
				e.Provider.Config.HistorySource = ""
			} else {
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_outputs SET body=$2::jsonb WHERE outref=$1`, ask.UTxO().Ref.String(), store.JSON(ask)); err != nil {
					t.Fatal(err)
				}
				if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM chain_history_outputs WHERE outref=$1`, offer.UTxO().Ref.String()); err != nil {
					t.Fatal(err)
				}
			}
			proof, err := e.spendEvidence(ctx, ask, "jpg-v2", outputs)
			if err != nil || proof.Action != "" {
				t.Fatal("incomplete pair fell through to advertised-price ask sale", proof, err)
			}
			if scenario == "provider-only" {
				return
			}
			jpgPairHistoryOnly(t, e)
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: ask.Address, TxHash: ask.Spent.TxHash, Match: &ask})); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity WHERE kind IN ('sale','accept'))+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("incomplete source ask fabricated sales or volume", count, err)
			}
		})
	}
}

func TestJPGV2PairProjectionRollbackAndRetry(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	ask, _, _ := jpgPairFixture(t, e, false, false)
	jpgPairHistoryOnly(t, e)
	if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION nft173_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced pair rollback'; END $$; CREATE TRIGGER nft173_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION nft173_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: ask.Address, TxHash: ask.Spent.TxHash, Match: &ask})
	if err := e.Process(ctx, job); err == nil {
		t.Fatal("forced projection rollback succeeded")
	}
	var count int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed pair projection leaked records", count, err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER nft173_fail_sale ON sales; DROP FUNCTION nft173_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales WHERE price_lovelace='100000000'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("pair retry did not persist one original-price sale", count, err)
	}
}

func TestJPGV2PairMinimumCanonicalPriceAndReplay(t *testing.T) {
	for _, collection := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			for _, alias := range []bool{false, true} {
				t.Run(strconv.FormatBool(collection)+"/"+strconv.FormatBool(reverse)+"/"+strconv.FormatBool(alias), func(t *testing.T) {
					e := integrationEngine(t)
					ctx := context.Background()
					ask, offer, outputs := jpgOfferHistoryFixtureTerms(t, e, collection, reverse, true, true, 5_500_000, true, alias)
					proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
					if err != nil || proof.Action != "accept" || proof.PriceLovelace != "5500000" {
						t.Fatal("tagged floor lost original economic price", proof, err)
					}
					source, err := e.spendEvidence(ctx, ask, "jpg-v2", outputs)
					if err != nil || source.Action != "offer-source" {
						t.Fatal("source ask became another sale", source, err)
					}
					jpgPairHistoryOnly(t, e)
					for range 2 {
						if err = e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: ask.Address, TxHash: ask.Spent.TxHash, Match: &ask})); err != nil {
							t.Fatal(err)
						}
						var sales, events, duplicate int
						var price, volume string
						err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='accept'),(SELECT count(*) FROM activity WHERE kind IN ('sale','unlist')),(SELECT price_lovelace FROM sales LIMIT 1),(SELECT volume_lovelace::text FROM market_volume_totals LIMIT 1)`).Scan(&sales, &events, &duplicate, &price, &volume)
						if err != nil || sales != 1 || events != 1 || duplicate != 0 || price != "5500000" || volume != price {
							t.Fatal("floor funded new volume or duplicated source sale", sales, events, duplicate, price, volume, err)
						}
					}
				})
			}
		}
	}
}

func TestJPGV2PairMinimumRejectsUnboundOrAmbiguousRoles(t *testing.T) {
	for _, scenario := range []string{"missing-tag", "wrong-source-tag", "wrong-hash", "overpaid", "underpaid", "missing-refund", "merged-refund", "short-refund", "missing-proceeds-with-change", "duplicate-marker", "fixed-alias-underpaid", "seller-address-substitution", "refund-address-substitution"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			_, offer, outputs := jpgOfferHistoryFixtureTerms(t, e, false, false, true, true, 5_500_000, true, true)
			switch scenario {
			case "missing-tag":
				outputs[2].Datum, outputs[2].DatumHash, outputs[2].DatumType = nil, "", "none"
			case "wrong-source-tag":
				tag, _ := cardano.JPGV2PairProceedsTag(cardano.Ref{TxHash: strings.Repeat("9", 64)}, offer.UTxO().Ref)
				raw, _ := cardano.Encode(tag)
				outputs[2].Datum = hex.EncodeToString(raw)
				outputs[2].DatumHash = ""
			case "wrong-hash":
				outputs[2].DatumHash = strings.Repeat("0", 64)
			case "overpaid":
				outputs[2].Value.Coins = "2000001"
			case "underpaid":
				outputs[2].Value.Coins = "1999999"
			case "missing-refund":
				outputs = outputs[:3]
			case "merged-refund":
				outputs[2].Value.Coins = "4000000"
				outputs = outputs[:3]
			case "short-refund":
				outputs[3].Value.Coins = "1999999"
			case "missing-proceeds-with-change":
				change := outputs[2]
				change.Index = 4
				change.Datum, change.DatumHash, change.DatumType = nil, "", "none"
				change.Value.Coins = "100000000"
				outputs = append(append(outputs[:2], outputs[3]), change)
			case "duplicate-marker":
				duplicate := outputs[2]
				duplicate.Index = 4
				outputs = append(outputs, duplicate)
			case "fixed-alias-underpaid":
				outputs[1].Value.Coins = "4999999"
			case "seller-address-substitution":
				outputs[2].Address, _ = cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("44", 28), "mainnet")
			case "refund-address-substitution":
				outputs[3].Address, _ = cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("44", 28), "mainnet")
			}
			proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil || proof.Action != "" {
				t.Fatal("unproven floor/role acquired sale evidence", scenario, proof, err)
			}
		})
	}
}

func TestJPGV2PairMinimumProjectionRollbackAndRetry(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	ask, _, _ := jpgOfferHistoryFixtureTerms(t, e, false, false, true, true, 5_500_000, true, false)
	jpgPairHistoryOnly(t, e)
	if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION jpg_min_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced minimum pair rollback'; END $$; CREATE TRIGGER jpg_min_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION jpg_min_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: ask.Address, TxHash: ask.Spent.TxHash, Match: &ask})
	if err := e.Process(ctx, job); err == nil {
		t.Fatal("forced minimum projection rollback succeeded")
	}
	var count int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial minimum accounting escaped rollback", count, err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_min_fail_sale ON sales; DROP FUNCTION jpg_min_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales WHERE price_lovelace='5500000'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("minimum retry changed price or duplicated sale", count, err)
	}
}
