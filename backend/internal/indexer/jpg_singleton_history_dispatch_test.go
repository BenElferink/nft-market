package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"math/big"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

type jpgStrictSingletonHistory struct {
	source  cardano.UTxO
	funding cardano.UTxO
	outputs map[uint32]cardano.UTxO
	doc     store.Document
	orderID string
	action  string
	members []cardano.Asset
}

// These are balanced, original C1 single-source ledger histories. In particular,
// the wallet offer taker supplies the requested native unit from an ordinary
// retained input; there is no second listing or inferred seller-change input.
func jpgStrictSingletonFixture(t *testing.T, kind string) jpgStrictSingletonHistory {
	t.Helper()
	owner, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	taker, _ := cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
	feeAddress, _ := cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
	unit := strings.Repeat("aa", 28) + "41"
	ada := func(quantity uint64) any {
		return map[any]any{cbor.ByteString(""): cnftHistoryConstr(0, uint64(0), map[any]any{cbor.ByteString(""): quantity})}
	}
	f := jpgStrictSingletonHistory{
		source:  cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: cnftScriptAddressForIndexer(cardano.JPGV2ScriptHash), Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}, DatumType: "hash"},
		funding: cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32)}, Address: taker, Lovelace: "120000000"},
		outputs: map[uint32]cardano.UTxO{
			0: {Address: owner, Lovelace: "97000000"},
			1: {Address: feeAddress, Lovelace: "5000000"},
			2: {Address: taker, Lovelace: "19800000", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}},
		},
		action: "buy", members: []cardano.Asset{{Unit: unit, Quantity: "1"}},
	}
	payout := jpgPairPayout(foreignEvidenceAddress(0x11), ada(95000000))
	if kind != "ask" {
		wild, names := uint64(0), map[any]any{cbor.ByteString("A"): uint64(1)}
		if kind == "collection-offer" {
			wild, names = 1, map[any]any{}
		}
		expected := map[any]any{
			cbor.ByteString(""):                             cnftHistoryConstr(0, uint64(0), map[any]any{cbor.ByteString(""): uint64(2000000)}),
			cbor.ByteString(bytes.Repeat([]byte{0xaa}, 28)): cbor.Tag{Number: 121, Content: []any{wild, names}},
		}
		payout = jpgPairPayout(foreignEvidenceAddress(0x11), expected)
		f.source.Lovelace, f.source.Assets = "100000000", []cardano.Asset{}
		f.funding.Lovelace, f.funding.Assets = "20000000", append([]cardano.Asset{}, f.members...)
		f.outputs[0] = cardano.UTxO{Address: owner, Lovelace: "2000000", Assets: append([]cardano.Asset{}, f.members...)}
		f.outputs[2] = cardano.UTxO{Address: taker, Lovelace: "112800000"}
		f.action = "accept"
	}
	datum := cnftHistoryConstr(0, bytes.Repeat([]byte{0x11}, 28), []any{payout, jpgPairPayout(foreignEvidenceAddress(0x33), ada(5000000))})
	f.source = legacySettlementRebind(t, f.source, datum)
	old, err := cardano.DecodeForeignOrder(f.source, "mainnet")
	if err != nil || old.JPGValueAsk != nil || old.JPGGeneralValue != nil || old.JPGValueOffer != nil || old.RecoveryOnly {
		t.Fatal("fixture no longer exercises the strict singleton runtime decoder", old, err)
	}
	listing, offer, err := cardano.DecodeMarket("jpg-v2", f.source, "mainnet", nil)
	if err != nil {
		t.Fatal(err)
	}
	f.doc = listing
	if f.action == "accept" {
		f.doc = offer
	}
	if f.doc == nil || store.MarketOrderDocument(f.doc) == nil {
		t.Fatal("strict source lost its advertised authenticated manifest", listing, offer)
	}
	f.orderID, err = cardano.CanonicalMarketOrderID("jpg-v2-swap", f.source.Ref)
	if err != nil || store.String(store.MarketOrderDocument(f.doc), "orderId") != f.orderID {
		t.Fatal("advertised source identity changed", f.doc, err)
	}
	return f
}

func jpgStrictSingletonPureEvidence(e *Engine, f jpgStrictSingletonHistory) SpendEvidence {
	inputs := []cardano.UTxO{f.funding, f.source}
	if f.action == "buy" {
		return e.jpgGeneralSaleEvidence(f.source, 1, 0, f.outputs, inputs)
	}
	return e.jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, inputs, big.NewInt(200000))
}

func assertJPGStrictSingletonEvidence(t *testing.T, f jpgStrictSingletonHistory, proof SpendEvidence) {
	t.Helper()
	if proof.Action != f.action || proof.OrderID != f.orderID || !reflect.DeepEqual(proof.Members, f.members) || proof.PriceLovelace != "100000000" || len(proof.PriceAssets) != 0 {
		t.Fatal("strict singleton lost complete source/member/price evidence", proof)
	}
	wantKind := "sale"
	if f.action == "accept" {
		wantKind = "accept"
	}
	event := aggregateSpendEvent(strings.Repeat("ee", 32), time.Unix(1, 0).UTC().Format(time.RFC3339), f.doc, proof, f.action == "accept")
	if event == nil || event["kind"] != wantKind || event["orderId"] != f.orderID || event["amountLovelace"] != "100000000" {
		t.Fatal("advertised strict source was misclassified as unlist/cancel", event)
	}
	sale := saleFromEvent(strings.Repeat("ee", 32), time.Unix(1, 0), event)
	if sale == nil || sale["id"] != "sale:"+strings.Repeat("ee", 32)+":"+f.orderID || sale["orderId"] != f.orderID || !cnftHistoryAssetsEqual(sale["members"], f.members) {
		t.Fatal("canonical sale identity/membership differs", sale)
	}
}

func TestJPGStrictSingletonCompleteProofCarriesAdvertisedOrderIdentity(t *testing.T) {
	for _, kind := range []string{"ask", "asset-offer", "collection-offer"} {
		t.Run(kind, func(t *testing.T) {
			f := jpgStrictSingletonFixture(t, kind)
			assertJPGStrictSingletonEvidence(t, f, jpgStrictSingletonPureEvidence(legacyJPGEngine(), f))
			// Merely adding the advertised identity to a weaker proof must not
			// substitute for the complete delivered member set.
			weak := SpendEvidence{Action: f.action, OrderID: f.orderID, Unit: f.members[0].Unit, PriceLovelace: "100000000"}
			event := aggregateSpendEvent(strings.Repeat("ee", 32), "", f.doc, weak, f.action == "accept")
			if event["kind"] == "sale" || event["kind"] == "accept" || saleFromEvent(strings.Repeat("ee", 32), time.Unix(1, 0), event) != nil {
				t.Fatal("identity decoration converted incomplete evidence into a sale", event)
			}
		})
	}
}

func TestJPGStrictSingletonCompleteProofRejectsGrossHoldings(t *testing.T) {
	for _, kind := range []string{"ask", "asset-offer", "collection-offer"} {
		t.Run(kind, func(t *testing.T) {
			f := jpgStrictSingletonFixture(t, kind)
			if f.action == "buy" {
				// The buyer's previous unit returns to it while the actual source
				// unit returns to the maker. Gross buyer holdings still equal one.
				f.funding.Assets = append([]cardano.Asset{}, f.members...)
				out := f.outputs[0]
				out.Assets = append([]cardano.Asset{}, f.members...)
				f.outputs[0] = out
			} else {
				// Existing maker holdings cannot provide their own acquisition.
				f.funding.Address = f.outputs[0].Address
			}
			if got := jpgStrictSingletonPureEvidence(legacyJPGEngine(), f); got.Action != "" {
				t.Fatal("gross pre-existing balances became source delivery", got)
			}
		})
	}
}

func persistJPGStrictSingletonHistory(t *testing.T, e *Engine, f jpgStrictSingletonHistory) (provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	e.Venues = []Venue{{"jpg-v2", f.source.Address}}
	create := historyRawTx(f.source.TxHash, []any{}, []any{cnftHistoryRawOutput(f.funding), cnftHistoryRawOutput(f.source)}, store.Document{})
	create["datums"] = store.Document{f.source.DatumHash: f.source.Datum}
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("dd", 32), Transactions: []store.Document{create}})
	outputs := []any{}
	for index := range len(f.outputs) {
		outputs = append(outputs, cnftHistoryRawOutput(f.outputs[uint32(index)]))
	}
	spend := historyRawTx(strings.Repeat("ee", 32), []any{trHistoryRef(f.funding.Ref), trHistoryRef(f.source.Ref)}, outputs, store.Document{})
	spend["datums"] = store.Document{f.source.DatumHash: f.source.Datum}
	spend["requiredExtraSignatories"] = []any{strings.Repeat("77", 28)}
	spend["redeemers"] = []any{historyBatchRedeemer(1, "d87a80")}
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("200000")}}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000120, Hash: strings.Repeat("ff", 32), Transactions: []store.Document{spend}})
	sources, err := e.historyMatches(ctx, f.source.Address, url.Values{"spent": {""}})
	if err != nil || len(sources) != 1 {
		t.Fatal("exact retained source missing", sources, err)
	}
	produced, err := e.historyMatches(ctx, "*@"+sources[0].Spent.TxHash, nil)
	if err != nil || len(produced) != len(outputs) {
		t.Fatal("complete canonical outputs missing", produced, err)
	}
	return sources[0], produced
}

func TestJPGStrictSingletonDispatchCanonicalSQLRollbackReplay(t *testing.T) {
	for _, kind := range []string{"ask", "asset-offer", "collection-offer"} {
		t.Run(kind, func(t *testing.T) {
			e, ctx := integrationEngine(t), context.Background()
			f := jpgStrictSingletonFixture(t, kind)
			source, outputs := persistJPGStrictSingletonHistory(t, e, f)
			proof, err := e.spendEvidence(ctx, source, "jpg-v2", outputs)
			if err != nil {
				t.Fatal(err)
			}
			assertJPGStrictSingletonEvidence(t, f, proof)
			checkJPGStrictSingletonMissingEvidence(t, e, f, source, outputs)
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_strict_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced singleton rollback'; END $$; CREATE TRIGGER jpg_strict_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_strict_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			work := Work{Kind: "spend-tx", Venue: "jpg-v2", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source}
			if err = e.Process(ctx, claimWork(t, e, work)); err == nil {
				t.Fatal("forced singleton failure did not roll back")
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial singleton accounting escaped rollback", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_strict_fail_sale ON sales; DROP FUNCTION application.jpg_strict_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal("canonical singleton replay failed", err)
				}
			}
			var volume, orderID, saleID, quantity, scope string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&count, &volume); err != nil || count != 1 || volume != "100000000" {
				t.Fatal("singleton price was missing or duplicated", count, volume, err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT s.id,s.body->>'orderId',s.body->>'priceScope',m.quantity FROM sales s JOIN sale_members m ON m.sale_id=s.id WHERE m.unit=$1`, f.members[0].Unit).Scan(&saleID, &orderID, &scope, &quantity); err != nil || saleID != "sale:"+source.Spent.TxHash+":"+f.orderID || orderID != f.orderID || scope != "order" || quantity != "1" {
				t.Fatal("singleton canonical source/member identity differs", saleID, orderID, scope, quantity, err)
			}
			var eventKind string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT kind FROM activity WHERE body->>'txHash'=$1`, source.Spent.TxHash).Scan(&eventKind); err != nil || f.action == "buy" && eventKind != "sale" || f.action == "accept" && eventKind != "accept" {
				t.Fatal("history recorded an unlist/cancel instead of settlement", eventKind, err)
			}
		})
	}
}

func checkJPGStrictSingletonMissingEvidence(t *testing.T, e *Engine, f jpgStrictSingletonHistory, source provider.Match, outputs []provider.Match) {
	t.Helper()
	ctx := context.Background()
	var refs, redeemers, creators []byte
	if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_inputs,spending_redeemers FROM chain_history_transactions WHERE transaction_id=$1`, source.Spent.TxHash).Scan(&refs, &redeemers); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT outputs FROM chain_history_transactions WHERE transaction_id=$1`, source.TxHash).Scan(&creators); err != nil {
		t.Fatal(err)
	}
	type mutation struct {
		name, update, restore string
		args, restored        []any
	}
	cases := []mutation{
		{"missing-funding-creator", `UPDATE chain_history_transactions SET outputs='[]'::jsonb WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET outputs=$2::jsonb WHERE transaction_id=$1`, []any{source.TxHash}, []any{source.TxHash, creators}},
		{"missing-mint-context", `UPDATE chain_history_transactions SET transaction_mint=NULL WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET transaction_mint='{}'::jsonb WHERE transaction_id=$1`, []any{source.Spent.TxHash}, []any{source.Spent.TxHash}},
		{"nonempty-mint", `UPDATE chain_history_transactions SET transaction_mint=$2::jsonb WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET transaction_mint='{}'::jsonb WHERE transaction_id=$1`, []any{source.Spent.TxHash, `{"` + f.members[0].Unit + `":"1"}`}, []any{source.Spent.TxHash}},
		{"missing-source-binding", `UPDATE chain_history_transactions SET spending_inputs='[]'::jsonb WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb WHERE transaction_id=$1`, []any{source.Spent.TxHash}, []any{source.Spent.TxHash, refs}},
		{"missing-source-redeemer", `UPDATE chain_history_transactions SET spending_redeemers='{}'::jsonb WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET spending_redeemers=$2::jsonb WHERE transaction_id=$1`, []any{source.Spent.TxHash}, []any{source.Spent.TxHash, redeemers}},
	}
	if f.action == "accept" {
		cases = append(cases,
			mutation{"missing-actual-fee", `UPDATE chain_history_transactions SET transaction_fee=NULL WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET transaction_fee='200000' WHERE transaction_id=$1`, []any{source.Spent.TxHash}, []any{source.Spent.TxHash}},
			mutation{"wrong-actual-fee", `UPDATE chain_history_transactions SET transaction_fee='200001' WHERE transaction_id=$1`, `UPDATE chain_history_transactions SET transaction_fee='200000' WHERE transaction_id=$1`, []any{source.Spent.TxHash}, []any{source.Spent.TxHash}},
		)
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := e.DB.Pool.Exec(ctx, test.update, test.args...); err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, source, "jpg-v2", outputs)
			// An ordinary ask buy needs no buyer funding (#412): history
			// does not retain it. Every other gap still proves nothing.
			if test.name == "missing-funding-creator" && f.action == "buy" {
				if err != nil || proof.Action != "buy" || proof.OrderID == "" {
					t.Fatal("ordinary buy without retained funding", proof, err)
				}
			} else if err != nil || proof.Action != "" || proof.OrderID != "" || len(proof.Members) != 0 {
				t.Fatal("missing evidence borrowed a weaker singleton proof", proof, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, test.restore, test.restored...); err != nil {
				t.Fatal(err)
			}
			proof, err = e.spendEvidence(ctx, source, "jpg-v2", outputs)
			if err != nil {
				t.Fatal(err)
			}
			assertJPGStrictSingletonEvidence(t, f, proof)
		})
	}
	// An altered source row cannot reuse the creator's original authenticated
	// datum/Value. C0 cannot borrow C1 outputs for economic attribution either.
	for _, alter := range []func(*provider.Match){
		func(m *provider.Match) { m.Value.Coins = json.Number("2000001") },
		func(m *provider.Match) { m.Spent.Redeemer = "d87980" },
	} {
		copy := source
		spent := *source.Spent
		copy.Spent = &spent
		alter(&copy)
		proof, err := e.spendEvidence(ctx, copy, "jpg-v2", outputs)
		if err != nil || proof.Action != "" || proof.OrderID != "" {
			t.Fatal("altered source/C0 acquired a singleton settlement", proof, err)
		}
	}
}
