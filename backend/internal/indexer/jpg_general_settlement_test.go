package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func jpgGeneralSettlementFixture(t *testing.T, mixed bool, quantities ...uint64) (cardano.UTxO, map[uint32]cardano.UTxO, *cardano.JPGValueAskPlan) {
	t.Helper()
	source, outputs, plan := jpgValueSettlementFixture(t, mixed, false, quantities...)
	source.Assets[0].Quantity = "2"
	source.Assets = append(source.Assets, cardano.Asset{Unit: source.Assets[0].Unit[:56] + "45", Quantity: "3"})
	for index, out := range outputs {
		if out.Address == plan.BuyerAddress {
			out.Assets = append([]cardano.Asset{}, source.Assets...)
			outputs[index] = out
		}
	}
	return source, outputs, plan
}

func TestJPGGeneralSettlementRequiresCompleteNetAcquisition(t *testing.T) {
	e := legacyJPGEngine()
	source, outputs, plan := jpgGeneralSettlementFixture(t, true)
	quantity := new(big.Int)
	for _, a := range plan.Ask.PriceAssets {
		if a.Unit == plan.Ask.PriceAssets[0].Unit {
			quantity.Add(quantity, mustMarketQuantity(a.Quantity))
		}
	}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("a1", 32)}, Address: plan.BuyerAddress, Lovelace: "50000000", Assets: append([]cardano.Asset{}, plan.Ask.PriceAssets...)}
	inputs := []cardano.UTxO{source, funding}
	proof := e.jpgGeneralSaleEvidence(source, 1, 0, outputs, inputs)
	if proof.Action != "buy" || len(proof.Members) != 2 || proof.OrderID == "" || proof.PriceLovelace != plan.Ask.Price.String() || !reflect.DeepEqual(proof.PriceAssets, plan.Ask.PriceAssets) {
		t.Fatal("complete basket accounting differs", proof)
	}
	// An ordinary pre-existing source-unit balance must return as change in
	// addition to newly acquired source units; it cannot replace their delivery.
	funding.Assets = append(funding.Assets, cardano.Asset{Unit: source.Assets[0].Unit, Quantity: "100"})
	inputs[1] = funding
	for index, out := range outputs {
		if out.Address == plan.BuyerAddress {
			out.Assets[0].Quantity = "102"
			outputs[index] = out
		}
	}
	if e.jpgGeneralSaleEvidence(source, 1, 0, outputs, inputs).Action != "buy" {
		t.Fatal("valid retained fungible change rejected")
	}
	for index, out := range outputs {
		if out.Address == plan.BuyerAddress {
			out.Assets[0].Quantity = "100"
			outputs[index] = out
		}
	}
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: plan.Ask.RefundAddress, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "2"}}}
	if e.jpgGeneralSaleEvidence(source, 1, 0, outputs, inputs).Action != "" {
		t.Fatal("pre-existing balance substituted for net source acquisition")
	}
	if e.jpgGeneralSaleEvidence(source, 1, 0, outputs, inputs[:1]).Action != "" {
		t.Fatal("missing funding evidence accepted")
	}
}

func TestJPGGeneralCanonicalSQLProjectionReplayAndRollback(t *testing.T) {
	tests := []struct {
		name       string
		mixed      bool
		quantities []uint64
	}{
		{name: "native"}, {name: "mixed", mixed: true}, {name: "native-one", quantities: []uint64{1}}, {name: "native-uint64-max", quantities: []uint64{^uint64(0)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			u, outputs, plan := jpgGeneralSettlementFixture(t, test.mixed, test.quantities...)
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			e.Venues = []Venue{{"jpg-v2", u.Address}}
			required, _ := new(big.Int).SetString(plan.Ask.PriceAssets[0].Quantity, 10)
			fundingQuantity := new(big.Int).Add(required, big.NewInt(9))
			remainder := int64(9)
			if !fundingQuantity.IsUint64() {
				fundingQuantity.Set(required)
				remainder = 0
			}
			funding := cardano.UTxO{Address: plan.BuyerAddress, Lovelace: "50000000", Assets: []cardano.Asset{{Unit: plan.Ask.PriceAssets[0].Unit, Quantity: fundingQuantity.String()}}}
			create := historyRawTx(u.TxHash, []any{}, []any{cnftHistoryRawOutput(funding), cnftHistoryRawOutput(u)}, store.Document{})
			create["datums"] = store.Document{u.DatumHash: u.Datum}
			persistHistoryFixture(t, e, Block{Height: 1, Slot: 100_000_100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
			produced := []any{}
			total := new(big.Int)
			for i := range len(outputs) {
				out := outputs[uint32(i)]
				produced = append(produced, cnftHistoryRawOutput(out))
				total.Add(total, out.Quantity("lovelace"))
			}
			change := new(big.Int).Sub(new(big.Int).Add(big.NewInt(50_000_000), u.Quantity("lovelace")), new(big.Int).Add(total, big.NewInt(200000)))
			changeOutput := cardano.UTxO{Address: plan.BuyerAddress, Lovelace: change.String(), Assets: []cardano.Asset{}}
			if remainder > 0 {
				changeOutput.Assets = append(changeOutput.Assets, cardano.Asset{Unit: plan.Ask.PriceAssets[0].Unit, Quantity: big.NewInt(remainder).String()})
			}
			produced = append(produced, cnftHistoryRawOutput(changeOutput))
			spend := historyRawTx(strings.Repeat("ee", 32), []any{trHistoryRef(cardano.Ref{TxHash: u.TxHash, Index: 0}), trHistoryRef(u.Ref)}, produced, store.Document{})
			spend["datums"] = store.Document{u.DatumHash: u.Datum}
			spend["requiredExtraSignatories"] = []any{strings.Repeat("77", 28), strings.Repeat("99", 28)}
			spend["redeemers"] = []any{historyBatchRedeemer(1, "d87a80")}
			persistHistoryFixture(t, e, Block{Height: 2, Slot: 100_000_120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
			rows, err := e.historyMatches(ctx, u.Address, url.Values{"spent": {""}})
			if err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
			source := rows[0]
			outs, err := e.historyMatches(ctx, "*@"+source.Spent.TxHash, nil)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, source, "jpg-v2", outs)
			if err != nil || proof.Action != "buy" || proof.PriceLovelace != plan.Ask.Price.String() {
				t.Fatal("canonical two-signer JPG evidence", proof, err)
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100_000_200)
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_value_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced exact-value rollback'; END $$; CREATE TRIGGER jpg_value_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_value_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source})
			if err = e.Process(ctx, job); err == nil {
				t.Fatal("forced SQL failure did not roll back")
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial accounting escaped rollback", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_value_fail_sale ON sales; DROP FUNCTION application.jpg_value_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			for replay := range 2 {
				if replay > 0 {
					job = claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source})
				}
				if err = e.Process(ctx, job); err != nil {
					t.Fatal("durable replay", err)
				}
			}
			var volume string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$1),'0')`, plan.Ask.Unit[:56]).Scan(&count, &volume); err != nil || count != 1 || volume != plan.Ask.Price.String() {
				t.Fatal("raw native sale doubled or converted", count, volume, err)
			}
			page, err := e.DB.AssetPage(ctx, plan.Ask.Unit)
			if err != nil {
				t.Fatal(err)
			}
			sales, _ := mapOf(page["catalog"])["sales"].([]store.Document)
			if len(sales) != 1 || !cnftHistoryAssetsEqual(sales[0]["priceAssets"], plan.Ask.PriceAssets) {
				t.Fatal("raw price assets lost in SQL read model", page)
			}
		})
	}
}
