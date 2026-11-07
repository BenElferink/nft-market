package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

func venueValueHistoryFixture(t *testing.T, profile string) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, []cardano.UTxO, *cardano.VenueValuePlan) {
	t.Helper()
	con := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	none := cbor.Tag{Number: 122, Content: []any{}}
	owner := cardano.JabAddress{Payment: cardano.JabCredential{Kind: "key", Hash: strings.Repeat("11", 28)}}
	a, _ := cardano.JabAddressData(owner)
	w, _ := cardano.JabWithdrawalData(cardano.JabWithdrawal{Kind: "token", PolicyID: strings.Repeat("55", 28), Count: big.NewInt(5)})
	unit := strings.Repeat("ab", 28) + "41"
	datum := con(a, w, none, uint64(100000000), none)
	hash := cardano.JabInstantBuyHash
	if profile == "jab-offer" {
		hash = cardano.JabOfferHash
		datum = con(a, w, none, uint64(1000000000), con(con(bytes.Repeat([]byte{0xab}, 28), []byte{0x41})), none)
	}
	if profile == "wayup-ask" {
		hash = cardano.WayupScriptHash
		datum = con([]any{con(foreignEvidenceAddress(0x22), uint64(5000000)), con(foreignEvidenceAddress(0x11), uint64(93000000))}, bytes.Repeat([]byte{0x11}, 28))
	}
	b, _ := hex.DecodeString(hash)
	address, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: address.String(), Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "2"}, {Unit: strings.Repeat("cd", 28), Quantity: "18446744073709551615"}}, DatumType: "hash"}
	source = legacySettlementRebind(t, source, datum)
	actor, _ := cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("99", 32)}, Address: actor, Lovelace: "200000000"}
	action := "buy"
	if profile == "jab-offer" {
		action = "accept-offer"
		source.Lovelace = "1020000000"
		source.Assets = []cardano.Asset{{Unit: unit, Quantity: "18446744073709551615"}}
		funding.Assets = []cardano.Asset{{Unit: unit, Quantity: "1"}}
	}
	plan, err := cardano.PlanVenueValue(source, "mainnet", action, actor, unit)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[uint32]cardano.UTxO{}
	total := new(big.Int)
	for i, p := range plan.Outputs {
		coins := new(big.Int).Set(p.Lovelace)
		if coins.Cmp(big.NewInt(2000000)) < 0 {
			coins.SetInt64(2000000)
		}
		out := cardano.UTxO{Address: p.Address, Lovelace: coins.String(), Assets: append([]cardano.Asset{}, p.Assets...)}
		if p.Datum != nil {
			out.DatumType = "inline"
			out.Datum = cborHex(t, p.Datum)
		}
		outputs[uint32(i)] = out
		total.Add(total, coins)
	}
	change := new(big.Int).Sub(new(big.Int).Add(source.Quantity("lovelace"), funding.Quantity("lovelace")), total)
	change.Sub(change, big.NewInt(200000))
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: actor, Lovelace: change.String()}
	return legacyJPGEngine(), source, outputs, []cardano.UTxO{source, funding}, plan
}

func TestVenueValueSettlementUsesCompleteBasketAndRefund(t *testing.T) {
	for _, profile := range []string{"jab-instant-buy", "wayup-ask", "jab-offer"} {
		t.Run(profile, func(t *testing.T) {
			e, source, outputs, inputs, plan := venueValueHistoryFixture(t, profile)
			fields := []any{[]any{}}
			if profile == "wayup-ask" {
				fields = []any{uint64(0)}
			}
			proof := e.venueValueSaleEvidence(source, 0, fields, outputs, inputs, big.NewInt(200000))
			if profile == "jab-offer" {
				// The zero-ADA native refund requires extra minimum ADA here. It
				// cannot be credited as historical proceeds without bound evidence.
				if proof.Action != "" {
					t.Fatal("unbound minimum funding became economic proceeds", proof)
				}
				// The deployed form may split the original 20 ADA maker refund
				// across both native outputs, without new minimum funding.
				for i, out := range outputs {
					if out.Address == plan.Manifest.RefundAddress && out.Lovelace == "20000000" {
						out.Lovelace = "18000000"
						outputs[i] = out
					}
				}
				total := new(big.Int)
				last := uint32(len(outputs) - 1)
				for i, out := range outputs {
					if i != last {
						total.Add(total, out.Quantity("lovelace"))
					}
				}
				change := new(big.Int).Sub(new(big.Int).Add(source.Quantity("lovelace"), inputs[1].Quantity("lovelace")), total)
				change.Sub(change, big.NewInt(200000))
				out := outputs[last]
				out.Lovelace = change.String()
				outputs[last] = out
				proof = e.venueValueSaleEvidence(source, 0, fields, outputs, inputs, big.NewInt(200000))
				if proof.Action != "accept" || proof.Members[0].Quantity != "1" {
					t.Fatal("incidental escrow replaced new target delivery", proof)
				}
			} else if proof.Action != "buy" || len(proof.Members) != 2 || proof.PriceLovelace != plan.Order.Price.String() {
				t.Fatal("basket price/raw membership lost", proof)
			}
			if proof.OrderID != plan.Manifest.OrderID {
				t.Fatal("source identity changed", proof)
			}
			out := outputs[uint32(len(outputs)-1)]
			out.Assets = []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "1"}}
			outputs[uint32(len(outputs)-1)] = out
			if e.venueValueSaleEvidence(source, 0, fields, outputs, inputs, big.NewInt(200000)).Action != "" {
				t.Fatal("nonconserving value accepted")
			}
		})
	}
}

func TestHistoricalLedgerFeeIsActualAndBounded(t *testing.T) {
	for _, raw := range []string{"0", "200000", "18446744073709551615"} {
		if got, ok := historyLedgerFee(map[string]any{"ada": map[string]any{"lovelace": raw}}); !ok || got != raw {
			t.Fatal(raw, got, ok)
		}
	}
	for _, v := range []any{nil, map[string]any{}, map[string]any{"ada": map[string]any{"lovelace": "01"}}, map[string]any{"ada": map[string]any{"lovelace": "18446744073709551616"}}, map[string]any{"ada": map[string]any{"lovelace": float64(1)}}, map[string]any{"ada": map[string]any{"lovelace": "1", "other": "1"}}} {
		if _, ok := historyLedgerFee(v); ok {
			t.Fatal("invalid fee accepted", v)
		}
	}
}

func TestMarketOrderNetADACannotCountWalletChangeOrInferTheFee(t *testing.T) {
	actor, _ := cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32)}, Lovelace: "10000000"}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("99", 32)}, Address: actor, Lovelace: "100000000"}
	inputs := []cardano.UTxO{source, funding}
	outputs := map[uint32]cardano.UTxO{0: {Address: actor, Lovelace: "109800000"}}
	if !marketOrderNetADA(source, inputs, outputs, strings.Repeat("77", 28), big.NewInt(200000), big.NewInt(10000000)) {
		t.Fatal("actual net proceeds rejected")
	}
	outputs[0] = cardano.UTxO{Address: actor, Lovelace: "100000000"}
	outputs[1] = cardano.UTxO{Lovelace: "9800000"}
	if marketOrderNetADA(source, inputs, outputs, strings.Repeat("77", 28), big.NewInt(200000), big.NewInt(10000000)) {
		t.Fatal("ordinary wallet change replaced proceeds")
	}
	delete(outputs, 1)
	outputs[0] = cardano.UTxO{Address: actor, Lovelace: "109600000"}
	if marketOrderNetADA(source, inputs, outputs, strings.Repeat("77", 28), big.NewInt(200000), big.NewInt(10000000)) {
		t.Fatal("an inferred fee/deposit difference replaced actual fee")
	}
	if marketOrderNetADA(source, inputs, outputs, strings.Repeat("77", 28), nil, big.NewInt(10000000)) {
		t.Fatal("unknown fee became evidence")
	}
}

func TestVenueValueCanonicalHistorySQLRollbackAndReplay(t *testing.T) {
	for _, profile := range []string{"jab-instant-buy", "wayup-ask", "jab-offer"} {
		t.Run(profile, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			_, source, outputs, inputs, plan := venueValueHistoryFixture(t, profile)
			venue := "jamonbread"
			if profile == "wayup-ask" {
				venue = "wayup"
			}
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			e.Venues = []Venue{{venue, source.Address}}
			funding := inputs[1]
			funding.Ref = cardano.Ref{TxHash: source.TxHash, Index: 0}
			if profile == "jab-offer" {
				for i, out := range outputs {
					if out.Address == plan.Manifest.RefundAddress && out.Lovelace == "20000000" {
						out.Lovelace = "18000000"
						outputs[i] = out
					}
				}
				total := new(big.Int)
				last := uint32(len(outputs) - 1)
				for i, out := range outputs {
					if i != last {
						total.Add(total, out.Quantity("lovelace"))
					}
				}
				change := new(big.Int).Sub(new(big.Int).Add(source.Quantity("lovelace"), funding.Quantity("lovelace")), total)
				change.Sub(change, big.NewInt(200000))
				out := outputs[last]
				out.Lovelace = change.String()
				outputs[last] = out
			}
			create := historyRawTx(source.TxHash, []any{}, []any{cnftHistoryRawOutput(funding), cnftHistoryRawOutput(source)}, store.Document{})
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
			produced := []any{}
			for i := range len(outputs) {
				output := outputs[uint32(i)]
				row := cnftHistoryRawOutput(output)
				if output.DatumType == "inline" {
					row["datum"] = output.Datum
				}
				produced = append(produced, row)
			}
			redeemer := "d8798180"
			if profile == "wayup-ask" {
				redeemer = "d8798100"
			}
			spend := historyRawTx(strings.Repeat("ee", 32), []any{trHistoryRef(funding.Ref), trHistoryRef(source.Ref)}, produced, store.Document{})
			spend["datums"] = store.Document{source.DatumHash: source.Datum}
			spend["redeemers"] = []any{historyBatchRedeemer(1, redeemer)}
			spend["requiredExtraSignatories"] = []any{strings.Repeat("77", 28)}
			spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("200000")}}
			persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
			rows, err := e.historyMatches(ctx, source.Address, url.Values{"spent": {""}})
			if err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
			match := rows[0]
			outs, err := e.historyMatches(ctx, "*@"+match.Spent.TxHash, nil)
			if err != nil {
				t.Fatal(err)
			}
			retained, complete, readErr := e.singleValueHistoricalInputs(ctx, match, profile)
			if readErr != nil || !complete {
				t.Fatalf("incomplete canonical input proof: count=%d complete=%v error=%v", len(retained), complete, readErr)
			}
			live, decodeErr := cardano.DecodeForeignOrder(retained[0], "mainnet")
			if decodeErr != nil || live.VenueValue == nil {
				t.Fatalf("retained source decode: %+v %v", live, decodeErr)
			}
			proof, err := e.spendEvidence(ctx, match, venue, outs)
			want := "buy"
			if profile == "jab-offer" {
				want = "accept"
			}
			if err != nil || proof.Action != want || proof.PriceLovelace != plan.Order.Price.String() || proof.OrderID != plan.Manifest.OrderID {
				t.Fatal("canonical Value settlement failed", proof, err)
			}
			if profile == "jab-offer" {
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee=NULL WHERE transaction_id=$1`, match.Spent.TxHash); err != nil {
					t.Fatal(err)
				}
				if p, err := e.spendEvidence(ctx, match, venue, outs); err != nil || p.Action != "" {
					t.Fatal("unknown fee became volume", p, err)
				}
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee='200000' WHERE transaction_id=$1`, match.Spent.TxHash); err != nil {
					t.Fatal(err)
				}
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.value_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced rollback'; END $$; CREATE TRIGGER value_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.value_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			work := Work{Kind: "spend-tx", Venue: venue, Address: match.Address, TxHash: match.Spent.TxHash, Match: &match}
			job := claimWork(t, e, work)
			if err = e.Process(ctx, job); err == nil {
				t.Fatal("forced failure did not roll back")
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM activity)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial accounting survived rollback", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER value_fail_sale ON sales; DROP FUNCTION application.value_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			for replay := range 2 {
				if replay > 0 {
					job = claimWork(t, e, work)
				}
				if err = e.Process(ctx, job); err != nil {
					t.Fatal(err)
				}
			}
			var total string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&count, &total); err != nil || count != 1 || total != plan.Order.Price.String() {
				t.Fatal("replay allocated or duplicated order price", count, total, err)
			}
		})
	}
}
