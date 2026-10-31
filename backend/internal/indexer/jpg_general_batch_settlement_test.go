package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

type jpgBatchHistoryFixture struct {
	history          jpgGeneralBatchHistory
	outputs          map[uint32]cardano.UTxO
	orders           []*cardano.JPGGeneralValue
	refund, delivery []uint32
	fee              *big.Int
}

func jpgBatchHistoryValues(t *testing.T, native, wild, cancel bool) jpgBatchHistoryFixture {
	t.Helper()
	con := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	actor := strings.Repeat("77", 28)
	buyer, _ := cardano.FromKeys(actor, "", "mainnet")
	f := jpgBatchHistoryFixture{history: jpgGeneralBatchHistory{Sources: map[cardano.Ref]provider.Match{}, Signers: map[string]bool{actor: true, strings.Repeat("99", 28): !cancel}}, outputs: map[uint32]cardano.UTxO{}, fee: big.NewInt(200000)}
	prices := map[string]*big.Int{}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32)}, Address: buyer, Lovelace: "200000000", Assets: []cardano.Asset{}}
	addOut := func(out cardano.UTxO) uint32 { i := uint32(len(f.outputs)); f.outputs[i] = out; return i }
	for i := range 2 {
		ownerByte := byte(0x22 + i)
		if cancel {
			ownerByte = 0x77
		}
		value := map[any]any{cbor.ByteString(""): con(uint64(0), map[any]any{cbor.ByteString(""): uint64(7000000 + i*1000000)})}
		if native {
			value = map[any]any{cbor.ByteString(string(bytes.Repeat([]byte{0xaa}, 28))): con(uint64(map[bool]int{true: i + 1, false: 0}[wild]), map[any]any{cbor.ByteString(""): uint64(i + 2)})}
		}
		u := cardano.UTxO{Ref: cardano.Ref{TxHash: funding.TxHash, Index: uint32(i + 1)}, Address: "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh", Lovelace: big.NewInt(int64(2000000 + i*1000000)).String(), Assets: []cardano.Asset{{Unit: strings.Repeat(string([]byte{'3' + byte(i), '3' + byte(i)}), 28) + "44", Quantity: "2"}, {Unit: strings.Repeat("ee", 28), Quantity: "18446744073709551615"}}, DatumType: "hash"}
		u = legacySettlementRebind(t, u, con(bytes.Repeat([]byte{ownerByte}, 28), []any{con(foreignEvidenceAddress(ownerByte), value)}))
		g, err := cardano.ParseJPGGeneralValue(u, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		f.orders = append(f.orders, g)
		f.history.Inputs = append(f.history.Inputs, u)
		f.history.Sources[u.Ref] = provider.Match{}
		if cancel {
			f.refund = append(f.refund, addOut(cardano.UTxO{Address: buyer, Lovelace: u.Lovelace, Assets: append([]cardano.Asset{}, u.Assets...)}))
			continue
		}
		selected := []cardano.MarketOrderPaymentSelection{}
		if wild {
			selected = []cardano.MarketOrderPaymentSelection{{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []cardano.Asset{{Unit: strings.Repeat("aa", 28), Quantity: big.NewInt(int64(i + 1)).String()}}}}
		}
		payments, err := cardano.ResolveMarketOrderPayments(g.Manifest, selected)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range payments {
			for _, a := range p.Value.Assets {
				jpgBatchAdd(prices, a.Unit, mustMarketQuantity(a.Quantity))
			}
			chunks, err := cardano.SplitMarketOrderPayment(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, chunk := range chunks {
				coins := mustMarketQuantity(chunk.Value.Lovelace)
				if coins.Cmp(big.NewInt(2000000)) < 0 {
					coins.SetInt64(2000000)
				}
				addOut(cardano.UTxO{Address: p.Address, Lovelace: coins.String(), Assets: append([]cardano.Asset{}, chunk.Value.Assets...)})
			}
		}
		f.refund = append(f.refund, addOut(cardano.UTxO{Address: g.Manifest.RefundAddress, Lovelace: u.Lovelace}))
		f.delivery = append(f.delivery, addOut(cardano.UTxO{Address: buyer, Lovelace: "2000000", Assets: append([]cardano.Asset{}, u.Assets...)}))
	}
	for u, q := range prices {
		funding.Assets = append(funding.Assets, cardano.Asset{Unit: u, Quantity: new(big.Int).Add(q, big.NewInt(9)).String()})
	}
	total := new(big.Int).Set(funding.Quantity("lovelace"))
	for _, in := range f.history.Inputs {
		total.Add(total, in.Quantity("lovelace"))
	}
	for _, out := range f.outputs {
		total.Sub(total, out.Quantity("lovelace"))
	}
	total.Sub(total, f.fee)
	change := cardano.UTxO{Address: buyer, Lovelace: total.String(), Assets: []cardano.Asset{}}
	for u := range prices {
		change.Assets = append(change.Assets, cardano.Asset{Unit: u, Quantity: "9"})
	}
	addOut(change)
	f.history.Inputs = append([]cardano.UTxO{funding}, f.history.Inputs...)
	return f
}

func TestJPGGeneralBatchHistoryWholeGroupNetAndPrice(t *testing.T) {
	e := legacyJPGEngine()
	for _, test := range []struct{ native, wild, cancel bool }{{}, {true, false, false}, {true, true, false}, {false, false, true}, {true, false, true}} {
		f := jpgBatchHistoryValues(t, test.native, test.wild, test.cancel)
		branch := uint64(1)
		if test.cancel {
			branch = 0
		}
		proofs, valid := e.jpgGeneralBatchSaleEvidence(f.history, branch, f.outputs, f.fee)
		if !valid || len(proofs) != 2 {
			t.Fatal("two complete source proofs missing", test, proofs)
		}
		for i, in := range f.history.Inputs[1:] {
			p := proofs[in.Ref]
			if len(p.Members) != 2 || p.OrderID != f.orders[i].Manifest.OrderID || p.Members[1].Quantity != "18446744073709551615" {
				t.Fatal("raw membership changed", p)
			}
			want := f.orders[i].Price.String()
			if test.cancel {
				want = "0"
			}
			if p.PriceLovelace != want {
				t.Fatal("source price duplicated or escrow counted", p, want)
			}
			if test.native && !test.cancel {
				quantity := int64(i + 2)
				if test.wild {
					quantity += int64(i + 1)
				}
				if !reflect.DeepEqual(p.PriceAssets, []cardano.Asset{{Unit: strings.Repeat("aa", 28), Quantity: big.NewInt(quantity).String()}}) {
					t.Fatal("native raw per-source price changed", p)
				}
			}
		}
	}
}

func TestJPGGeneralBatchHistoryRejectsSharedPriceRefundAndDeliveryReuse(t *testing.T) {
	e := legacyJPGEngine()
	for _, kind := range []string{"price", "refund", "delivery", "missing-funding", "duplicate-input", "mint", "maker-signer", "buyer-signer", "cancel-diversion", "cancel-fee"} {
		t.Run(kind, func(t *testing.T) {
			cancel := strings.HasPrefix(kind, "cancel-")
			f := jpgBatchHistoryValues(t, true, true, cancel)
			branch := uint64(1)
			if cancel {
				branch = 0
			}
			switch kind {
			case "price":
				o := f.outputs[0]
				o.Assets[0].Quantity = new(big.Int).Sub(o.Quantity(o.Assets[0].Unit), big.NewInt(1)).String()
				f.outputs[0] = o
				c := f.outputs[uint32(len(f.outputs)-1)]
				c.Assets[0].Quantity = "10"
				f.outputs[uint32(len(f.outputs)-1)] = c
			case "refund":
				payout := f.outputs[0]
				payout.Lovelace = "0"
				f.outputs[0] = payout
				o := f.outputs[f.refund[0]]
				o.Lovelace = new(big.Int).Sub(o.Quantity("lovelace"), big.NewInt(1)).String()
				f.outputs[f.refund[0]] = o
			case "delivery":
				o := f.outputs[f.delivery[0]]
				a := o.Assets[0]
				o.Assets[0].Quantity = "1"
				f.outputs[f.delivery[0]] = o
				r := f.outputs[f.refund[0]]
				r.Assets = append(r.Assets, cardano.Asset{Unit: a.Unit, Quantity: "1"})
				f.outputs[f.refund[0]] = r
			case "missing-funding":
				f.history.Inputs = f.history.Inputs[1:]
			case "duplicate-input":
				f.history.Inputs = append(f.history.Inputs, f.history.Inputs[0])
			case "mint":
				o := f.outputs[uint32(len(f.outputs)-1)]
				o.Assets = append(o.Assets, cardano.Asset{Unit: strings.Repeat("dd", 28), Quantity: "1"})
				f.outputs[uint32(len(f.outputs)-1)] = o
			case "maker-signer":
				f.history.Signers[f.orders[0].Manifest.MakerAuthority] = true
			case "buyer-signer":
				delete(f.history.Signers, strings.Repeat("77", 28))
			case "cancel-diversion":
				o := f.outputs[f.refund[0]]
				o.Address, _ = cardano.FromKeys(strings.Repeat("dd", 28), "", "mainnet")
				f.outputs[f.refund[0]] = o
			case "cancel-fee":
				f.fee = nil
			}
			if p, valid := e.jpgGeneralBatchSaleEvidence(f.history, branch, f.outputs, f.fee); valid {
				t.Fatal("unsafe group accepted", kind, p)
			}
		})
	}
}

func persistJPGGeneralBatchHistory(t *testing.T, e *Engine, f jpgBatchHistoryFixture, branch uint64) ([]provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	e.Venues = []Venue{{"jpg-v2", f.history.Inputs[1].Address}}
	outs := []any{}
	datums := store.Document{}
	for _, in := range f.history.Inputs {
		outs = append(outs, cnftHistoryRawOutput(in))
		if in.DatumHash != "" {
			datums[in.DatumHash] = in.Datum
		}
	}
	create := historyRawTx(f.history.Inputs[0].TxHash, []any{}, outs, store.Document{})
	create["datums"] = datums
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	produced := []any{}
	for i := range len(f.outputs) {
		produced = append(produced, cnftHistoryRawOutput(f.outputs[uint32(i)]))
	}
	spend := historyRawTx(strings.Repeat("fe", 32), []any{trHistoryRef(f.history.Inputs[0].Ref), trHistoryRef(f.history.Inputs[1].Ref), trHistoryRef(f.history.Inputs[2].Ref)}, produced, store.Document{})
	spend["datums"] = datums
	signers := []any{strings.Repeat("77", 28)}
	if branch == 1 {
		signers = append(signers, strings.Repeat("99", 28))
	}
	spend["requiredExtraSignatories"] = signers
	redeemer := "d87a80"
	if branch == 0 {
		redeemer = "d87980"
	}
	spend["redeemers"] = []any{historyBatchRedeemer(1, redeemer), historyBatchRedeemer(2, redeemer)}
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number(f.fee.String())}}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
	sources := []provider.Match{}
	for _, in := range f.history.Inputs[1:] {
		var row provider.Match
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, in.Ref.String()).Scan(&row); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, row)
	}
	results, err := e.historyMatches(ctx, "*@"+sources[0].Spent.TxHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return sources, results
}

func TestJPGGeneralBatchCanonicalSQLRollbackReplay(t *testing.T) {
	for _, test := range []struct {
		name                 string
		native, wild, cancel bool
	}{{name: "ADA"}, {name: "native-wild", native: true, wild: true}, {name: "cancel", native: true, cancel: true}} {
		t.Run(test.name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := jpgBatchHistoryValues(t, test.native, test.wild, test.cancel)
			branch := uint64(1)
			if test.cancel {
				branch = 0
			}
			sources, outs := persistJPGGeneralBatchHistory(t, e, f, branch)
			for i, source := range sources {
				p, err := e.spendEvidence(ctx, source, "jpg-v2", outs)
				want := "buy"
				if test.cancel {
					want = "unlist"
				}
				if err != nil || p.Action != want || p.OrderID != f.orders[i].Manifest.OrderID {
					t.Fatal("canonical group source proof", i, p, err)
				}
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if !test.cancel {
				if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_batch_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced batch rollback'; END $$; CREATE TRIGGER jpg_batch_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_batch_fail_sale()`); err != nil {
					t.Fatal(err)
				}
				job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: sources[0].Address, TxHash: sources[0].Spent.TxHash, Match: &sources[0]})
				if err := e.Process(ctx, job); err == nil {
					t.Fatal("forced transaction failure missing")
				}
				var count int
				if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM activity)`).Scan(&count); err != nil || count != 0 {
					t.Fatal("partial accounting survived rollback", count, err)
				}
				if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_batch_fail_sale ON sales; DROP FUNCTION application.jpg_batch_fail_sale()`); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: sources[0].Address, TxHash: sources[0].Spent.TxHash, Match: &sources[0]})
				if err := e.Process(ctx, job); err != nil {
					t.Fatal(err)
				}
			}
			var count, members int
			var volume string
			wantCount := 2
			if test.cancel {
				wantCount = 0
			}
			wantVolume := new(big.Int)
			if !test.cancel {
				for _, o := range f.orders {
					wantVolume.Add(wantVolume, o.Price)
				}
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&count, &members, &volume); err != nil || count != wantCount || members != wantCount*2 || volume != wantVolume.String() {
				t.Fatal("source prices or raw memberships duplicated", count, members, volume, err)
			}
		})
	}
}

func TestJPGGeneralBatchHistoryAmbiguousSharedWildcardNames(t *testing.T) {
	f := jpgBatchHistoryValues(t, true, true, false)
	con := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	recipient, _ := cardano.FromKeys(strings.Repeat("44", 28), "", "mainnet")
	for i := range 2 {
		in := f.history.Inputs[i+1]
		in = legacySettlementRebind(t, in, con(bytes.Repeat([]byte{byte(0x22 + i)}, 28), []any{con(foreignEvidenceAddress(0x44), map[any]any{cbor.ByteString(string(bytes.Repeat([]byte{0xaa}, 28))): con(uint64(i+1), map[any]any{cbor.ByteString(""): uint64(i + 2)})})}))
		f.history.Inputs[i+1] = in
		payout := f.outputs[f.refund[i]-1]
		payout.Address = recipient
		f.outputs[f.refund[i]-1] = payout
	}
	e := legacyJPGEngine()
	if _, ok := e.jpgGeneralBatchSaleEvidence(f.history, 1, f.outputs, nil); !ok {
		t.Fatal("unique shared policy residual should identify both independent quantities")
	}
	unit := strings.Repeat("aa", 28)
	alternate := unit + "01"
	payout := f.outputs[0]
	payout.Assets[0].Quantity = "2"
	payout.Assets = append(payout.Assets, cardano.Asset{Unit: alternate, Quantity: "1"})
	f.outputs[0] = payout
	f.history.Inputs[0].Assets[0].Quantity = "16"
	f.history.Inputs[0].Assets = append(f.history.Inputs[0].Assets, cardano.Asset{Unit: alternate, Quantity: "1"})
	if _, ok := e.jpgGeneralBatchSaleEvidence(f.history, 1, f.outputs, nil); ok {
		t.Fatal("two sources' shared multi-name wildcard selection is not canonically observable")
	}
}

func TestJPGGeneralBatchCanonicalRejectsIncompleteGroup(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	f := jpgBatchHistoryValues(t, true, true, false)
	sources, outputs := persistJPGGeneralBatchHistory(t, e, f, 1)
	var scripts, mint, signers, creatorOutputs []byte
	if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_redeemers,transaction_mint,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, sources[0].Spent.TxHash).Scan(&scripts, &mint, &signers); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT outputs FROM chain_history_transactions WHERE transaction_id=$1`, f.history.Inputs[0].TxHash).Scan(&creatorOutputs); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"missing-mint", "mint", "redeemer", "actor", "funding-creator"} {
		t.Run(kind, func(t *testing.T) {
			var err error
			switch kind {
			case "missing-mint":
				_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_mint=NULL WHERE transaction_id=$1`, sources[0].Spent.TxHash)
			case "mint":
				_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_mint=$2::jsonb WHERE transaction_id=$1`, sources[0].Spent.TxHash, store.JSON(map[string]string{strings.Repeat("dd", 28): "1"}))
			case "redeemer":
				_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_redeemers=jsonb_set(spending_redeemers,'{1}','"d87980"') WHERE transaction_id=$1`, sources[0].Spent.TxHash)
			case "actor":
				_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET required_extra_signatories='[]'::jsonb WHERE transaction_id=$1`, sources[0].Spent.TxHash)
			case "funding-creator":
				_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET outputs='[]'::jsonb WHERE transaction_id=$1`, f.history.Inputs[0].TxHash)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, source := range sources {
				proof, err := e.spendEvidence(ctx, source, "jpg-v2", outputs)
				if err != nil || proof.Action != "" {
					t.Fatal("incomplete canonical group attributed", kind, proof, err)
				}
			}
			if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_redeemers=$2::jsonb,transaction_mint=$3::jsonb,required_extra_signatories=$4::jsonb WHERE transaction_id=$1`, sources[0].Spent.TxHash, scripts, mint, signers); err != nil {
				t.Fatal(err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET outputs=$2::jsonb WHERE transaction_id=$1`, f.history.Inputs[0].TxHash, creatorOutputs); err != nil {
				t.Fatal(err)
			}
		})
	}
	proof, err := e.spendEvidence(ctx, sources[0], "jpg-v2", outputs)
	if err != nil || proof.Action != "buy" {
		t.Fatal("restored complete evidence missing", proof, err)
	}
}
