package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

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

type jpgPairFixtureOptions struct {
	NativeADAFromWallet bool
	AliasStake          bool
	SplitAlias          bool
}

func jpgOfferHistoryFixtureTerms(t *testing.T, e *Engine, collection, reverse, listed, retainWalletSource bool, offerAmount uint64, marked, alias bool, options ...jpgPairFixtureOptions) (provider.Match, provider.Match, []provider.Match) {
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
	option := jpgPairFixtureOptions{}
	if len(options) > 0 {
		option = options[0]
	}
	funded := !option.NativeADAFromWallet
	targetADA, fixedADA := uint64(0), uint64(5_000_000)
	if funded {
		// These priced fixtures explicitly fund the native output in the original
		// offer datum. No present-day minimum or wallet padding is economic price.
		targetADA = 2_000_000
		expected[""] = cbor.Tag{Number: 121, Content: []any{uint64(0), map[cbor.ByteString]any{"": targetADA}}}
		if marked {
			fixedADA -= targetADA
		} // Preserve the intended 0.5ADA raw residual.
	}
	if offerAmount <= fixedADA+targetADA {
		t.Fatal("fixture has no positive residual")
	}
	fixedKey := byte(0x33)
	if alias {
		fixedKey = 0x22
	}
	fixedAddress := foreignEvidenceAddress(fixedKey)
	if alias && option.AliasStake {
		fixedAddress = cnftHistoryConstr(0, cnftHistoryConstr(0, bytes.Repeat([]byte{fixedKey}, 28)), cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryConstr(0, bytes.Repeat([]byte{0x44}, 28)))))
	}
	primaryADA, extraADA := fixedADA, uint64(0)
	extraAddress := cnftHistoryConstr(0, cnftHistoryConstr(0, bytes.Repeat([]byte{0x22}, 28)), cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryConstr(0, bytes.Repeat([]byte{0x55}, 28)))))
	payouts := []any{jpgPairPayout(foreignEvidenceAddress(0x11), expected)}
	if alias && option.SplitAlias {
		extraADA = 1_000_000
		primaryADA -= extraADA
	}
	payouts = append(payouts, jpgPairPayout(fixedAddress, jpgPairExpectedADA(primaryADA)))
	if extraADA > 0 {
		payouts = append(payouts, jpgPairPayout(extraAddress, jpgPairExpectedADA(extraADA)))
	}
	offerDatum := jpgPairDatum(t, 0x11, payouts...)
	seller, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	sourceOutput := historyRawOutput(address, "2000000", unit, "1", askDatum)
	referenceUnit := strings.Repeat("bb", 28) + "000643b001"
	if !listed {
		// The original wallet source pays the real 0.2ADA fee; its 2ADA output
		// refund and any existing CIP68 reference remain distinct from proceeds.
		sourceOutput = historyRawOutput(seller, "2200000", unit, "1", "")
		if retainWalletSource {
			mapOf(sourceOutput["value"])[referenceUnit[:56]] = store.Document{referenceUnit[56:]: "1"}
		}
	}
	createAsk := historyRawTx(askHash, []any{}, []any{sourceOutput}, store.Document{policy: store.Document{"41": "1"}})
	createOffer := historyRawTx(offerHash, []any{}, []any{historyRawOutput(address, strconv.FormatUint(offerAmount, 10), "", "", offerDatum)}, nil)
	creates := []store.Document{createAsk, createOffer}
	// Retain a complete canonical ordinary funding source. The existing CIP68
	// reference qualifies selective retention and returns unchanged as change.
	fundingHash := strings.Repeat("f", 64)
	if listed {
		creates = append(creates, historyRawTx(fundingHash, []any{}, []any{historyRawOutput(seller, "20000000", referenceUnit, "1", "")}, store.Document{}))
	}
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: creates})
	offeror, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	royalty, err := cardano.DecodePlutusMarketAddress(fixedAddress, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	residual := offerAmount - fixedADA - targetADA
	outputs := []any{historyRawOutput(offeror, "2000000", unit, "1", ""), historyRawOutput(royalty, strconv.FormatUint(primaryADA, 10), "", "", ""), historyRawOutput(seller, strconv.FormatUint(residual, 10), "", "", ""), historyRawOutput(seller, "2000000", "", "", "")}
	if marked {
		tag, err := cardano.JPGV2PairProceedsTag(cardano.Ref{TxHash: askHash}, cardano.Ref{TxHash: offerHash})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := cardano.Encode(tag)
		if err != nil {
			t.Fatal(err)
		}
		outputs[2] = historyRawOutput(seller, "2000000", "", "", hex.EncodeToString(encoded))
	}
	if extraADA > 0 {
		recipient, e := cardano.DecodePlutusMarketAddress(extraAddress, "mainnet")
		if e != nil {
			t.Fatal(e)
		}
		outputs = append(outputs, historyRawOutput(recipient, strconv.FormatUint(extraADA, 10), "", "", ""))
	}
	if !listed && retainWalletSource {
		mapOf(mapOf(outputs[3])["value"])[referenceUnit[:56]] = store.Document{referenceUnit[56:]: "1"}
	}
	inputs := []any{historyBatchInput(askHash), historyBatchInput(offerHash)}
	redeemers := []any{historyBatchRedeemer(0, "d87a80"), historyBatchRedeemer(1, "d87a80")}
	if listed {
		inputs = append(inputs, historyBatchInput(fundingHash))
		total := new(big.Int)
		for _, out := range outputs {
			total.Add(total, mustMarketQuantity(JoinText(mapOf(mapOf(mapOf(out)["value"])["ada"])["lovelace"])))
		}
		change := new(big.Int).Sub(new(big.Int).Add(new(big.Int).SetUint64(offerAmount), big.NewInt(22_000_000)), new(big.Int).Add(total, big.NewInt(200000)))
		if change.Sign() <= 0 {
			t.Fatal("fixture funding cannot cover exact outputs and fee")
		}
		outputs = append(outputs, historyRawOutput(seller, change.String(), referenceUnit, "1", ""))
	} else {
		redeemers = redeemers[1:]
	}
	spend := historyRawTx(spendHash, inputs, outputs, nil)
	spend["requiredExtraSignatories"] = []any{strings.Repeat("22", 28)}
	spend["redeemers"] = redeemers
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("200000")}}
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
	produced, err := e.historyMatches(ctx, "*@"+spendHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ask, offer, produced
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
				// Removing an indexed row alone is recoverable from its
				// retained canonical creator. Remove that original body too
				// to exercise genuinely unavailable funding evidence.
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET outputs='[]'::jsonb WHERE transaction_id=$1`, source.TxHash); err != nil {
					t.Fatal(err)
				}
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
			want := ""
			switch scenario {
			case "valid":
				want = "accept"
			case "wrong-source-owner", "unrelated-change":
				want = "accept-unpriced"
			}
			if err != nil || proof.Action != want || (want == "accept-unpriced" && proof.PriceLovelace != "") {
				t.Fatal("wallet fill did not preserve complete evidence and financial attribution", scenario, proof, err)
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
			if baseline, er := e.spendEvidence(ctx, offer, "jpg-v2", outputs); er != nil || baseline.Action != "accept" || baseline.PriceLovelace != "100000000" {
				t.Fatal("negative pair fixture was not priced before mutation", baseline, er)
			}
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
				outputs[2].Value.Coins, outputs = "95000000", outputs[:3]
			case "missing-proceeds":
				outputs = append(outputs[:2], outputs[3])
			case "proceeds-underpaid":
				outputs[2].Value.Coins = "92999999"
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
	if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.nft173_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced pair rollback'; END $$; CREATE TRIGGER nft173_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.nft173_fail_sale()`); err != nil {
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
	if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER nft173_fail_sale ON sales; DROP FUNCTION application.nft173_fail_sale()`); err != nil {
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
			if baseline, er := e.spendEvidence(ctx, offer, "jpg-v2", outputs); er != nil || baseline.Action != "accept" || baseline.PriceLovelace != "5500000" {
				t.Fatal("minimum mutation fixture was not priced before mutation", baseline, er)
			}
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
				outputs = append(outputs[:3], outputs[4:]...)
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
				outputs[1].Value.Coins = "2999999"
			case "seller-address-substitution":
				outputs[2].Address, _ = cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("44", 28), "mainnet")
			case "refund-address-substitution":
				outputs[3].Address, _ = cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("44", 28), "mainnet")
			}
			proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "missing-tag":
				// The output is now ordinary self-owned ADA. Complete net
				// acquisition still independently proves the nominal residual;
				// the marker is not needed to invent any funding allowance.
				if proof.Action != "accept" || proof.PriceLovelace != "5500000" {
					t.Fatal("ordinary financially proved proceeds lost", proof)
				}
			case "wrong-source-tag", "wrong-hash", "seller-address-substitution", "refund-address-substitution", "merged-refund":
				// Original native obligations still fill, but these outputs
				// cannot establish the source-bound financial role. Preserve
				// acceptance without inferring a zero or gross escrow price.
				if proof.Action != "accept-unpriced" || proof.PriceLovelace != "" {
					t.Fatal("unbound marker/refund acquired financial price or lost raw fill", scenario, proof)
				}
				_, source, er := cardano.DecodeMarket("jpg-v2", offer.UTxO(), "mainnet", nil)
				if er != nil {
					t.Fatal(er)
				}
				event := aggregateSpendEvent(offer.Spent.TxHash, "fixture", source, proof, true)
				if event["kind"] != "accept" || event["amountLovelace"] != nil || saleFromEvent(offer.Spent.TxHash, time.Unix(1, 0), event) != nil {
					t.Fatal("uncertain financial role created sale/volume", scenario, event)
				}
			default:
				if proof.Action != "" {
					t.Fatal("incomplete native/canonical/fee evidence acquired action", scenario, proof)
				}
			}
		})
	}
}

func TestJPGV2PairMinimumProjectionRollbackAndRetry(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	ask, _, _ := jpgOfferHistoryFixtureTerms(t, e, false, false, true, true, 5_500_000, true, false)
	jpgPairHistoryOnly(t, e)
	if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_min_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced minimum pair rollback'; END $$; CREATE TRIGGER jpg_min_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_min_fail_sale()`); err != nil {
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
	if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_min_fail_sale ON sales; DROP FUNCTION application.jpg_min_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales WHERE price_lovelace='5500000'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("minimum retry changed price or duplicated sale", count, err)
	}
}

func TestJPGV2PairEqualRefundAndProceedsHaveEquivalentExactRoles(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	_, offer, outputs := jpgOfferHistoryFixtureTerms(t, e, false, false, true, true, 9_000_000, false, false)
	// 9M escrow - 5M fixed ADA - 2M original native deposit = 2M seller.
	// Two separate identical exact2M owner outputs are equivalent refund roles.
	proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
	if err != nil || proof.Action != "accept" || proof.PriceLovelace != "9000000" {
		t.Fatal("equal distinct exact refund/proceeds became ambiguous", proof, err)
	}
}

func TestJPGV2PairADAOnlyAliasKeepsOriginalStakeAddressAndAdditiveNet(t *testing.T) {
	for _, alternateStake := range []bool{false, true} {
		t.Run(strconv.FormatBool(alternateStake), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			_, offer, outputs := jpgOfferHistoryFixtureTerms(t, e, false, false, true, true, 5_500_000, true, true, jpgPairFixtureOptions{AliasStake: alternateStake})
			proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil || proof.Action != "accept" || proof.PriceLovelace != "5500000" {
				t.Fatal("complete ADA-only alias not attributed", proof, err)
			}
			// Conserve the whole body while removing the fixed3M alias payment from
			// the taker authority. A large old funding change cannot replace both that
			// obligation and the independent seller/source-ADA net acquisition.
			outputs[1].Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
			missing, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil {
				t.Fatal(err)
			}
			if alternateStake {
				if missing.Action != "" {
					t.Fatal("original full stake payout was substituted", missing)
				}
			} else if missing.Action != "accept-unpriced" || missing.PriceLovelace != "" {
				t.Fatal("same-address old change reused to cover additive ADA roles", missing)
			}
		})
	}
}

func TestJPGV2PairWalletFundedNativeMinimumIsAcceptedWithoutPrice(t *testing.T) {
	for _, collection := range []bool{false, true} {
		t.Run(strconv.FormatBool(collection), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			ask, offer, outputs := jpgOfferHistoryFixtureTerms(t, e, collection, false, true, true, 5_500_000, true, false, jpgPairFixtureOptions{NativeADAFromWallet: true})
			proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
			if err != nil || proof.Action != "accept-unpriced" || proof.PriceLovelace != "" {
				t.Fatal("wallet minimum became economic price or cancellation", proof, err)
			}
			source, err := e.spendEvidence(ctx, ask, "jpg-v2", outputs)
			if err != nil || source.Action != "offer-source" {
				t.Fatal("unpriced pair ask was not suppressed", source, err)
			}
			jpgPairHistoryOnly(t, e)
			work := Work{Kind: "spend-tx", Venue: "jpg-v2", Address: ask.Address, TxHash: ask.Spent.TxHash, Match: &ask}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
			}
			var accepts, wrongKinds, sales int
			var priced bool
			var volume string
			err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity WHERE kind='accept'),(SELECT count(*) FROM activity WHERE kind IN ('cancel','sale','unlist')),(SELECT count(*) FROM sales),(SELECT body?'amountLovelace' FROM activity WHERE kind='accept'),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&accepts, &wrongKinds, &sales, &priced, &volume)
			if err != nil || accepts != 1 || wrongKinds != 0 || sales != 0 || priced || volume != "0" {
				t.Fatal("unpriced legacy fill duplicated or acquired financial volume", accepts, wrongKinds, sales, priced, volume, err)
			}
		})
	}
}

func TestJPGV2PairAllADAOnlyAliasObligationsAreAdditive(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	_, offer, outputs := jpgOfferHistoryFixtureTerms(t, e, false, false, true, true, 5_500_000, true, true, jpgPairFixtureOptions{SplitAlias: true})
	proof, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
	if err != nil || proof.Action != "accept" || proof.PriceLovelace != "5500000" {
		t.Fatal("multiple original alias addresses lost", proof, err)
	}
	// All original full-address ADA obligations still pay. Redirect one ADA of
	// ordinary actor change while conserving every Value and the actual fee.
	// Seller+sourceADA+only the first alias would incorrectly cover this body;
	// adding every original alias obligation must leave its price unavailable.
	last := len(outputs) - 1
	change := outputs[last]
	change.Value.Coins = json.Number(new(big.Int).Sub(change.UTxO().Quantity("lovelace"), big.NewInt(1000000)).String())
	outputs[last] = change
	diverted := change
	diverted.Index = uint32(len(outputs))
	diverted.Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
	diverted.Value.Coins = "1000000"
	diverted.Value.Assets = map[string]json.Number{}
	outputs = append(outputs, diverted)
	missing, err := e.spendEvidence(ctx, offer, "jpg-v2", outputs)
	if err != nil || missing.Action != "accept-unpriced" || missing.PriceLovelace != "" {
		t.Fatal("old funding change paid additive alias roles twice", missing, err)
	}
}
