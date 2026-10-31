package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

type jpgValueOfferHistoryValues struct {
	source  cardano.UTxO
	inputs  []cardano.UTxO
	outputs map[uint32]cardano.UTxO
	order   *cardano.JPGValueOffer
	members []cardano.Asset
}

func jpgValueOfferHistoryFixture(t *testing.T, named, wildcard uint64) jpgValueOfferHistoryValues {
	t.Helper()
	con := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	expected := func(policy byte, name string, q, wild, ada uint64) any {
		return map[any]any{
			cbor.ByteString(string(bytes.Repeat([]byte{policy}, 28))): con(wild, map[any]any{cbor.ByteString(name): q}),
			cbor.ByteString(""): con(uint64(0), map[any]any{cbor.ByteString(""): ada}),
		}
	}
	hash, _ := hex.DecodeString(cardano.JPGV2ScriptHash)
	address, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, hash, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 2}, Address: address.String(), Lovelace: "100000000", Assets: []cardano.Asset{}, DatumType: "hash"}
	source = legacySettlementRebind(t, source, con(bytes.Repeat([]byte{0x11}, 28), []any{
		con(foreignEvidenceAddress(0x11), expected(0xaa, "", named, wildcard, 7000000)),
		con(foreignEvidenceAddress(0x22), expected(0xbb, "a", 17, 0, 3000000)),
	}))
	order, err := cardano.ParseJPGValueOffer(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	taker, _ := cardano.FromKeys(strings.Repeat("77", 28), strings.Repeat("66", 28), "mainnet")
	unit, second, incidental := strings.Repeat("aa", 28), strings.Repeat("bb", 28)+"61", strings.Repeat("cc", 28)+"01"
	firstFunding := cardano.UTxO{Ref: cardano.Ref{TxHash: source.TxHash, Index: 0}, Address: taker, Lovelace: "20000000", Assets: []cardano.Asset{{Unit: unit, Quantity: new(big.Int).SetUint64(named).String()}, {Unit: second, Quantity: "17"}, {Unit: incidental, Quantity: "9"}}}
	secondFunding := cardano.UTxO{Ref: cardano.Ref{TxHash: source.TxHash, Index: 1}, Address: taker, Lovelace: "20000000"}
	if wildcard > 0 {
		secondFunding.Assets = []cardano.Asset{{Unit: unit, Quantity: new(big.Int).SetUint64(wildcard).String()}}
	}
	owner := order.Manifest.Obligations[0].Address
	outputs := map[uint32]cardano.UTxO{
		0: {Address: owner, Lovelace: "7000000", Assets: []cardano.Asset{{Unit: unit, Quantity: new(big.Int).SetUint64(named).String()}}, DatumType: "none"},
		1: {Address: order.Manifest.Obligations[1].Address, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: second, Quantity: "17"}}},
		2: {Address: taker, Lovelace: "129800000", Assets: []cardano.Asset{{Unit: incidental, Quantity: "9"}}},
	}
	if wildcard > 0 {
		out := outputs[0]
		out.Lovelace = "4000000"
		outputs[0] = out
		outputs[3] = cardano.UTxO{Address: owner, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: unit, Quantity: new(big.Int).SetUint64(wildcard).String()}}}
	}
	q := new(big.Int).Add(new(big.Int).SetUint64(named), new(big.Int).SetUint64(wildcard))
	return jpgValueOfferHistoryValues{source: source, inputs: []cardano.UTxO{source, firstFunding, secondFunding}, outputs: outputs, order: order, members: []cardano.Asset{{Unit: unit, Quantity: q.String()}, {Unit: second, Quantity: "17"}}}
}

func TestJPGValueOfferHistoryProvesCompleteTargetsAndGrossEscrow(t *testing.T) {
	for _, test := range []struct {
		name            string
		named, wildcard uint64
	}{
		{"one-is-raw-quantity", 1, 0}, {"fungibles", 5, 0}, {"exact-plus-same-unit-wildcard", 5, 3}, {"uint64-max-plus-wildcard", ^uint64(0), 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := jpgValueOfferHistoryFixture(t, test.named, test.wildcard)
			e := legacyJPGEngine()
			proof := e.jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, big.NewInt(200000))
			if proof.Action != "accept" || proof.Unit != f.members[0].Unit || proof.OrderID != f.order.Manifest.OrderID || proof.PriceLovelace != "100000000" || len(proof.PriceAssets) != 0 || !reflect.DeepEqual(proof.Members, f.members) {
				t.Fatal("raw requested members, source identity or gross escrow changed", proof)
			}
			if f.order.Seller.String() != "90000000" {
				t.Fatal("test residual changed", f.order.Seller)
			}
		})
	}
}

func TestJPGValueOfferHistoryIdentifiesActualWildcardUnits(t *testing.T) {
	f := jpgValueOfferHistoryFixture(t, 5, 3)
	selected := strings.Repeat("aa", 28) + "01"
	f.inputs[2].Assets[0].Unit = selected
	out := f.outputs[3]
	out.Assets[0].Unit = selected
	f.outputs[3] = out
	proof := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, big.NewInt(200000))
	want := []cardano.Asset{{Unit: f.members[0].Unit, Quantity: "5"}, {Unit: selected, Quantity: "3"}, f.members[1]}
	if proof.Action != "accept" || !reflect.DeepEqual(proof.Members, want) {
		t.Fatal("wildcard raw unit choice was lost or treated as consideration", proof)
	}
}

func TestJPGValueOfferHistorySubtractsExistingBalancesAcrossStakeAddresses(t *testing.T) {
	f := jpgValueOfferHistoryFixture(t, 5, 0)
	unit := f.members[0].Unit
	ownerHD, _ := cardano.FromKeys(f.order.Manifest.MakerAuthority, strings.Repeat("99", 28), "mainnet")
	f.inputs = append(f.inputs, cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("98", 32)}, Address: ownerHD, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "10"}}})
	out := f.outputs[0]
	out.Assets[0].Quantity, out.Lovelace = "15", "9000000"
	f.outputs[0] = out
	// A maker's ten old units return alongside five newly supplied raw units.
	proof := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, big.NewInt(200000))
	if proof.Action != "accept" || proof.Members[0].Quantity != "5" {
		t.Fatal("ordinary maker change was attributed as traded quantity", proof)
	}
	// Returning those old units at another stake address with the same key
	// preserves the same five-unit net acquisition and full datum payout.
	out = f.outputs[0]
	out.Assets[0].Quantity, out.Lovelace = "5", "7000000"
	f.outputs[0] = out
	f.outputs[3] = cardano.UTxO{Address: ownerHD, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "10"}}}
	if got := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, big.NewInt(200000)); got.Action != "accept" || got.Members[0].Quantity != "5" {
		t.Fatal("same-key ordinary change incorrectly hid fresh delivery", got)
	}
	// Retain the same exact gross payout but replace the taker's contribution
	// with a maker input under another stake address. This is no acquisition.
	f = jpgValueOfferHistoryFixture(t, 5, 0)
	f.inputs[1].Assets = f.inputs[1].Assets[1:]
	f.inputs = append(f.inputs, cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("98", 32)}, Address: ownerHD, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "5"}}})
	out = f.outputs[0]
	out.Lovelace = "9000000"
	f.outputs[0] = out
	if got := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, big.NewInt(200000)); got.Action != "" {
		t.Fatal("same authority's pre-existing balance became acquisition", got)
	}
	// A taker's own old units may return as change but cannot replace debit.
	f = jpgValueOfferHistoryFixture(t, 5, 0)
	f.inputs[1].Assets[0].Quantity = "105"
	out = f.outputs[2]
	out.Assets = append(out.Assets, cardano.Asset{Unit: unit, Quantity: "100"})
	f.outputs[2] = out
	if got := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, big.NewInt(200000)); got.Action != "accept" || got.Members[0].Quantity != "5" {
		t.Fatal("retained taker change altered economic debit", got)
	}
}

func TestJPGValueOfferHistoryRejectsUnboundOrIncompleteSettlement(t *testing.T) {
	mutations := []string{"unknown-fee", "different-fee", "minimum-topup", "one-lovelace-residual-short", "native-diversion", "native-mint", "duplicate-input", "missing-source", "source-value-mismatch", "script-funding", "datum-target", "reference-script-target", "wrong-full-recipient", "multi-taker", "owner-cancel", "redeemer-fields", "native-source", "wildcard-overpayment"}
	for _, name := range mutations {
		t.Run(name, func(t *testing.T) {
			f := jpgValueOfferHistoryFixture(t, 5, 0)
			fee, branch, fields := big.NewInt(200000), uint64(1), 0
			switch name {
			case "unknown-fee":
				fee = nil
			case "different-fee":
				fee.SetInt64(200001)
			case "minimum-topup", "one-lovelace-residual-short":
				padding := int64(1)
				if name == "minimum-topup" {
					padding = 2000000
				}
				out := f.outputs[0]
				out.Lovelace = new(big.Int).Add(out.Quantity("lovelace"), big.NewInt(padding)).String()
				f.outputs[0] = out
				out = f.outputs[2]
				out.Lovelace = new(big.Int).Sub(out.Quantity("lovelace"), big.NewInt(padding)).String()
				f.outputs[2] = out
			case "native-diversion":
				out := f.outputs[0]
				out.Assets[0].Quantity = "4"
				f.outputs[0] = out
				out = f.outputs[2]
				out.Assets = append(out.Assets, cardano.Asset{Unit: f.members[0].Unit, Quantity: "1"})
				f.outputs[2] = out
			case "native-mint":
				out := f.outputs[2]
				out.Assets = append(out.Assets, cardano.Asset{Unit: f.members[0].Unit, Quantity: "1"})
				f.outputs[2] = out
			case "duplicate-input":
				f.inputs = append(f.inputs, f.inputs[1])
			case "missing-source":
				f.inputs = f.inputs[1:]
			case "source-value-mismatch":
				f.inputs[0].Lovelace = "100000001"
				out := f.outputs[2]
				out.Lovelace = "129800001"
				f.outputs[2] = out
			case "script-funding":
				f.inputs[1].Address = f.source.Address
			case "datum-target":
				out := f.outputs[0]
				out.DatumHash = strings.Repeat("00", 32)
				f.outputs[0] = out
			case "reference-script-target":
				out := f.outputs[0]
				out.ReferenceScript = &cardano.Script{Language: "PlutusV2", CBOR: "00"}
				f.outputs[0] = out
			case "wrong-full-recipient":
				out := f.outputs[0]
				out.Address, _ = cardano.FromKeys(f.order.Manifest.MakerAuthority, strings.Repeat("99", 28), "mainnet")
				f.outputs[0] = out
			case "multi-taker":
				other, _ := cardano.FromKeys(strings.Repeat("55", 28), "", "mainnet")
				f.inputs[2].Address = other
				f.inputs[2].Assets = []cardano.Asset{f.inputs[1].Assets[1]}
				f.inputs[1].Assets = append(f.inputs[1].Assets[:1], f.inputs[1].Assets[2:]...)
				out := f.outputs[2]
				out.Lovelace = "109800000"
				f.outputs[2] = out
				f.outputs[3] = cardano.UTxO{Address: other, Lovelace: "20000000"}
			case "owner-cancel":
				branch = 0
			case "redeemer-fields":
				fields = 1
			case "native-source":
				f.source.Assets = []cardano.Asset{{Unit: f.members[0].Unit, Quantity: "1"}}
				f.inputs[0] = f.source
			case "wildcard-overpayment":
				f = jpgValueOfferHistoryFixture(t, 5, 3)
				f.inputs[2].Assets[0].Quantity = "4"
				out := f.outputs[3]
				out.Assets[0].Quantity = "4"
				f.outputs[3] = out
			}
			if name == "minimum-topup" || name == "one-lovelace-residual-short" {
				proof := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, branch, fields, f.outputs, f.inputs, fee)
				if proof.Action != "accept-unpriced" || proof.PriceLovelace != "" || !reflect.DeepEqual(proof.Members, f.members) {
					t.Fatal("raw fill lost or unproven overpayment acquired a price", name, proof)
				}
				return
			}
			if got := legacyJPGEngine().jpgValueOfferSaleEvidence(f.source, branch, fields, f.outputs, f.inputs, fee); got.Action != "" {
				t.Fatal("incomplete proof acquired sale attribution", name, got)
			}
		})
	}
}

type jpgOfferCanonicalMatch struct {
	source  provider.Match
	outputs []provider.Match
}

func persistJPGOfferHistory(t *testing.T, e *Engine, f jpgValueOfferHistoryValues) jpgOfferCanonicalMatch {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	e.Venues = []Venue{{"jpg-v2", f.source.Address}}
	create := historyRawTx(f.source.TxHash, []any{}, []any{cnftHistoryRawOutput(f.inputs[1]), cnftHistoryRawOutput(f.inputs[2]), cnftHistoryRawOutput(f.source)}, store.Document{})
	create["datums"] = store.Document{f.source.DatumHash: f.source.Datum}
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	produced := []any{}
	for index := range len(f.outputs) {
		produced = append(produced, cnftHistoryRawOutput(f.outputs[uint32(index)]))
	}
	spend := historyRawTx(strings.Repeat("ee", 32), []any{trHistoryRef(f.inputs[1].Ref), trHistoryRef(f.inputs[2].Ref), trHistoryRef(f.source.Ref)}, produced, store.Document{})
	spend["datums"] = store.Document{f.source.DatumHash: f.source.Datum}
	spend["requiredExtraSignatories"] = []any{strings.Repeat("77", 28)}
	spend["redeemers"] = []any{historyBatchRedeemer(2, "d87a80")}
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("200000")}}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
	rows, err := e.historyMatches(ctx, f.source.Address, url.Values{"spent": {""}})
	if err != nil || len(rows) != 1 {
		t.Fatal("canonical source missing", rows, err)
	}
	outs, err := e.historyMatches(ctx, "*@"+rows[0].Spent.TxHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return jpgOfferCanonicalMatch{rows[0], outs}
}

func TestJPGValueOfferHistoryCanonicalSQLRollbackReplayAndRawMembers(t *testing.T) {
	for _, test := range []struct {
		name            string
		named, wildcard uint64
	}{{"two-targets", 5, 0}, {"same-unit-wildcard-over-uint64", ^uint64(0), 3}} {
		t.Run(test.name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := jpgValueOfferHistoryFixture(t, test.named, test.wildcard)
			m := persistJPGOfferHistory(t, e, f)
			proof, err := e.spendEvidence(ctx, m.source, "jpg-v2", m.outputs)
			if err != nil || proof.Action != "accept" || proof.OrderID != f.order.Manifest.OrderID || proof.PriceLovelace != "100000000" || !reflect.DeepEqual(proof.Members, f.members) {
				t.Fatal("canonical Value offer proof differs", proof, err)
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_offer_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced offer rollback'; END $$; CREATE TRIGGER jpg_offer_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_offer_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			work := Work{Kind: "spend-tx", Venue: "jpg-v2", Address: m.source.Address, TxHash: m.source.Spent.TxHash, Match: &m.source}
			if err = e.Process(ctx, claimWork(t, e, work)); err == nil {
				t.Fatal("forced rollback failed")
			}
			var count, memberCount int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial offer accounting survived rollback", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_offer_fail_sale ON sales; DROP FUNCTION application.jpg_offer_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal("durable replay failed", err)
				}
			}
			var volume string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&count, &memberCount, &volume); err != nil || count != 1 || memberCount != len(f.members) || volume != "100000000" {
				t.Fatal("offer price was duplicated or allocated across members", count, memberCount, volume, err)
			}
			var scope, gross, priceAssets string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT body->>'priceScope',price_lovelace,COALESCE(body->'priceAssets','null'::jsonb)::text FROM sales`).Scan(&scope, &gross, &priceAssets); err != nil || scope != "order" || gross != "100000000" || priceAssets != "null" {
				t.Fatal("requested assets became native economic price", scope, gross, priceAssets, err)
			}
			for _, member := range f.members {
				var quantity string
				if err = e.DB.Pool.QueryRow(ctx, `SELECT quantity FROM sale_members WHERE unit=$1`, member.Unit).Scan(&quantity); err != nil || quantity != member.Quantity {
					t.Fatal("raw traded member quantity lost", member, quantity, err)
				}
				var eventQuantity string
				if err = e.DB.Pool.QueryRow(ctx, `SELECT quantity FROM activity_members WHERE unit=$1 AND role='traded'`, member.Unit).Scan(&eventQuantity); err != nil || eventQuantity != member.Quantity {
					t.Fatal("raw activity membership differs", eventQuantity, err)
				}
			}
		})
	}
}

func TestJPGValueOfferHistorySQLRequiresCanonicalFundingFeeMintAndRedeemer(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	f := jpgValueOfferHistoryFixture(t, 5, 3)
	m := persistJPGOfferHistory(t, e, f)
	check := func(want string) {
		t.Helper()
		proof, err := e.spendEvidence(ctx, m.source, "jpg-v2", m.outputs)
		if err != nil || proof.Action != want {
			t.Fatal("canonical evidence state differs", want, proof, err)
		}
	}
	check("accept")
	var originalInputs, originalOutputs, originalRedeemers []byte
	if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_inputs,spending_redeemers FROM chain_history_transactions WHERE transaction_id=$1`, m.source.Spent.TxHash).Scan(&originalInputs, &originalRedeemers); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT outputs FROM chain_history_transactions WHERE transaction_id=$1`, f.source.TxHash).Scan(&originalOutputs); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, sql string
		args      []any
		restore   string
		restored  []any
	}{
		{"missing-actual-fee", `UPDATE chain_history_transactions SET transaction_fee=NULL WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}, `UPDATE chain_history_transactions SET transaction_fee='200000' WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}},
		{"wrong-actual-fee", `UPDATE chain_history_transactions SET transaction_fee='200001' WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}, `UPDATE chain_history_transactions SET transaction_fee='200000' WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}},
		{"native-mint-evidence", `UPDATE chain_history_transactions SET transaction_mint=$2::jsonb WHERE transaction_id=$1`, []any{m.source.Spent.TxHash, `{"` + f.members[0].Unit + `":"1"}`}, `UPDATE chain_history_transactions SET transaction_mint='{}'::jsonb WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}},
		{"missing-ordinary-input-creators", `UPDATE chain_history_transactions SET outputs='[]'::jsonb WHERE transaction_id=$1`, []any{f.source.TxHash}, `UPDATE chain_history_transactions SET outputs=$2::jsonb WHERE transaction_id=$1`, []any{f.source.TxHash, originalOutputs}},
		{"source-not-bound-as-spending-input", `UPDATE chain_history_transactions SET spending_inputs='[]'::jsonb WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}, `UPDATE chain_history_transactions SET spending_inputs=$2::jsonb WHERE transaction_id=$1`, []any{m.source.Spent.TxHash, originalInputs}},
		{"source-redeemer-not-bound", `UPDATE chain_history_transactions SET spending_redeemers='{}'::jsonb WHERE transaction_id=$1`, []any{m.source.Spent.TxHash}, `UPDATE chain_history_transactions SET spending_redeemers=$2::jsonb WHERE transaction_id=$1`, []any{m.source.Spent.TxHash, originalRedeemers}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := e.DB.Pool.Exec(ctx, test.sql, test.args...); err != nil {
				t.Fatal(err)
			}
			check("")
			if _, err := e.DB.Pool.Exec(ctx, test.restore, test.restored...); err != nil {
				t.Fatal(err)
			}
			check("accept")
		})
	}
	// Successful owner cancellation must reconcile the order without sale volume.
	m.source.Spent.Redeemer = "d87980"
	proof, err := e.spendEvidence(ctx, m.source, "jpg-v2", m.outputs)
	if err != nil || proof.Action != "" {
		t.Fatal("owner cancellation became a sale", proof, err)
	}
}
