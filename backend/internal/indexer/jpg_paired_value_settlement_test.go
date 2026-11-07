package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"math/big"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

type jpgPairedHistoryValues struct {
	jpgValueOfferHistoryValues
	ask cardano.UTxO
}

func jpgPairedHistoryFixture(t *testing.T, named, wild uint64) jpgPairedHistoryValues {
	t.Helper()
	f := jpgValueOfferHistoryFixture(t, named, wild)
	con := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	ask := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("99", 32)}, Address: f.source.Address, Lovelace: "4000000", Assets: []cardano.Asset{{Unit: strings.Repeat("aa", 28), Quantity: "7"}, {Unit: strings.Repeat("bb", 28) + "61", Quantity: "5"}, {Unit: strings.Repeat("dd", 28), Quantity: "17"}}, DatumType: "hash"}
	ask = legacySettlementRebind(t, ask, con(bytes.Repeat([]byte{0x77}, 28), []any{con(foreignEvidenceAddress(0x77), map[any]any{cbor.ByteString(string(bytes.Repeat([]byte{0xee}, 28))): con(uint64(0), map[any]any{cbor.ByteString(""): uint64(999)})})}))
	sourceUsed := new(big.Int).Add(new(big.Int).SetUint64(named), new(big.Int).SetUint64(wild))
	if sourceUsed.Cmp(big.NewInt(7)) > 0 {
		sourceUsed.SetInt64(7)
	}
	change := f.outputs[2]
	change.Assets = append(change.Assets, cardano.Asset{Unit: strings.Repeat("aa", 28), Quantity: sourceUsed.String()}, cardano.Asset{Unit: strings.Repeat("bb", 28) + "61", Quantity: "5"})
	f.outputs[2] = change
	refund := []cardano.Asset{{Unit: strings.Repeat("dd", 28), Quantity: "17"}}
	if sourceUsed.Cmp(big.NewInt(7)) < 0 {
		refund = append(refund, cardano.Asset{Unit: strings.Repeat("aa", 28), Quantity: new(big.Int).Sub(big.NewInt(7), sourceUsed).String()})
	}
	sort.Slice(refund, func(i, j int) bool { return refund[i].Unit < refund[j].Unit })
	actor, _ := cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
	f.outputs[uint32(len(f.outputs))] = cardano.UTxO{Address: actor, Lovelace: ask.Lovelace, Assets: refund}
	f.inputs = append(f.inputs, ask)
	return jpgPairedHistoryValues{f, ask}
}
func TestJPGPairedValueHistorySourceWalletNetAndRefund(t *testing.T) {
	for _, test := range []struct{ named, wild uint64 }{{5, 0}, {^uint64(0), 3}} {
		f := jpgPairedHistoryFixture(t, test.named, test.wild)
		e := legacyJPGEngine()
		proof := e.jpgPairedValueSaleEvidence(f.ask, f.source, strings.Repeat("77", 28), f.inputs, f.outputs, big.NewInt(200000))
		if proof.Action != "accept" || proof.PriceLovelace != "100000000" || proof.OrderID != f.order.Manifest.OrderID || !reflect.DeepEqual(proof.Members, f.members) {
			t.Fatal("paired net acquisition or gross escrow lost", proof)
		}
		for _, kind := range []string{"owner", "unknown-fee", "wrong-fee", "refund-native", "refund-ada", "requested-native"} {
			t.Run(kind, func(t *testing.T) {
				outputs := map[uint32]cardano.UTxO{}
				for i, o := range f.outputs {
					o.Assets = append([]cardano.Asset{}, o.Assets...)
					outputs[i] = o
				}
				fee := big.NewInt(200000)
				actor := strings.Repeat("77", 28)
				refund := uint32(len(outputs) - 1)
				switch kind {
				case "owner":
					actor = strings.Repeat("55", 28)
				case "unknown-fee":
					fee = nil
				case "wrong-fee":
					fee.Add(fee, big.NewInt(1))
				case "refund-native":
					out := outputs[refund]
					for i := range out.Assets {
						if out.Assets[i].Unit == strings.Repeat("dd", 28) {
							out.Assets[i].Quantity = "16"
						}
					}
					outputs[refund] = out
					c := outputs[2]
					c.Assets = append(c.Assets, cardano.Asset{Unit: strings.Repeat("dd", 28), Quantity: "1"})
					outputs[2] = c
				case "refund-ada":
					out := outputs[refund]
					out.Lovelace = "3999999"
					outputs[refund] = out
					c := outputs[2]
					c.Lovelace = new(big.Int).Add(c.Quantity("lovelace"), big.NewInt(1)).String()
					outputs[2] = c
				case "requested-native":
					out := outputs[1]
					out.Assets[0].Quantity = "16"
					outputs[1] = out
					c := outputs[2]
					for i := range c.Assets {
						if c.Assets[i].Unit == strings.Repeat("bb", 28)+"61" {
							c.Assets[i].Quantity = "6"
						}
					}
					outputs[2] = c
				}
				if p := e.jpgPairedValueSaleEvidence(f.ask, f.source, actor, f.inputs, outputs, fee); p.Action != "" {
					t.Fatal("unsafe paired evidence admitted", kind, p)
				}
			})
		}
	}
}
func persistJPGPairedHistory(t *testing.T, e *Engine, f jpgPairedHistoryValues) (provider.Match, provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	e.Venues = []Venue{{"jpg-v2", f.source.Address}}
	create := historyRawTx(f.source.TxHash, []any{}, []any{cnftHistoryRawOutput(f.inputs[1]), cnftHistoryRawOutput(f.inputs[2]), cnftHistoryRawOutput(f.source)}, store.Document{})
	create["datums"] = store.Document{f.source.DatumHash: f.source.Datum}
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	create = historyRawTx(f.ask.TxHash, []any{}, []any{cnftHistoryRawOutput(f.ask)}, store.Document{})
	create["datums"] = store.Document{f.ask.DatumHash: f.ask.Datum}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000110, Hash: strings.Repeat("c", 64), Transactions: []store.Document{create}})
	outputs := []any{}
	for i := range len(f.outputs) {
		outputs = append(outputs, cnftHistoryRawOutput(f.outputs[uint32(i)]))
	}
	spend := historyRawTx(strings.Repeat("ee", 32), []any{trHistoryRef(f.inputs[1].Ref), trHistoryRef(f.inputs[2].Ref), trHistoryRef(f.source.Ref), trHistoryRef(f.ask.Ref)}, outputs, store.Document{})
	spend["datums"] = store.Document{f.source.DatumHash: f.source.Datum, f.ask.DatumHash: f.ask.Datum}
	spend["requiredExtraSignatories"] = []any{strings.Repeat("77", 28)}
	spend["redeemers"] = []any{historyBatchRedeemer(2, "d87a80"), historyBatchRedeemer(3, "d87a80")}
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("200000")}}
	persistHistoryFixture(t, e, Block{Height: 3, Slot: 100000120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
	var source, ask provider.Match
	for _, p := range []struct {
		ref cardano.Ref
		out *provider.Match
	}{{f.source.Ref, &source}, {f.ask.Ref, &ask}} {
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, p.ref.String()).Scan(p.out); err != nil {
			t.Fatal(err)
		}
	}
	produced, err := e.historyMatches(ctx, "*@"+source.Spent.TxHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return source, ask, produced
}
func TestJPGPairedValueHistoryCanonicalProcessRollbackReplay(t *testing.T) {
	for _, test := range []struct{ named, wild uint64 }{{5, 0}, {^uint64(0), 3}} {
		t.Run(new(big.Int).SetUint64(test.named).String(), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := jpgPairedHistoryFixture(t, test.named, test.wild)
			source, ask, outputs := persistJPGPairedHistory(t, e, f)
			proof, err := e.spendEvidence(ctx, source, "jpg-v2", outputs)
			if err != nil || proof.Action != "accept" || proof.PriceLovelace != "100000000" || !reflect.DeepEqual(proof.Members, f.members) {
				t.Fatal("canonical paired offer proof lost", proof, err)
			}
			suppressed, err := e.spendEvidence(ctx, ask, "jpg-v2", outputs)
			id, _ := cardano.CanonicalMarketOrderID("jpg-v2-swap", f.ask.Ref)
			if err != nil || suppressed.Action != "offer-source" || suppressed.OrderID != id {
				t.Fatal("paired source suppression lost", suppressed, err)
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_pair_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced pair rollback'; END $$; CREATE TRIGGER jpg_pair_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_pair_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			work := Work{Kind: "spend-tx", Venue: "jpg-v2", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source}
			if err = e.Process(ctx, claimWork(t, e, work)); err == nil {
				t.Fatal("forced pair rollback failed")
			}
			var count, members int
			var volume string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial pair rollback survived", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_pair_fail_sale ON sales; DROP FUNCTION application.jpg_pair_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&count, &members, &volume); err != nil || count != 1 || members != len(f.members) || volume != "100000000" {
				t.Fatal("paired price duplicated across source/members", count, members, volume, err)
			}
			for _, member := range f.members {
				var quantity string
				if err = e.DB.Pool.QueryRow(ctx, `SELECT quantity FROM sale_members WHERE unit=$1`, member.Unit).Scan(&quantity); err != nil || quantity != member.Quantity {
					t.Fatal("paired raw quantity lost", member, quantity, err)
				}
			}
			if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_mint='{"00":"1"}'::jsonb WHERE transaction_id=$1`, source.Spent.TxHash); err != nil {
				t.Fatal(err)
			}
			if bad, er := e.spendEvidence(ctx, source, "jpg-v2", outputs); er != nil || bad.Action != "" {
				t.Fatal("unknown paired mint admitted", bad, er)
			}
		})
	}
}
