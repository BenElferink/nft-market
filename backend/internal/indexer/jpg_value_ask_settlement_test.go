package indexer

import (
	"context"
	"encoding/hex"
	"math/big"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jpgValueSettlementFixture(t *testing.T, mixed, alias bool, quantities ...uint64) (cardano.UTxO, map[uint32]cardano.UTxO, *cardano.JPGValueAskPlan) {
	t.Helper()
	owner := strings.Repeat("11", 28)
	recipient := strings.Repeat("22", 28)
	if alias {
		recipient = owner
	}
	address := func(key string) any {
		return cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryBytes(key)), cnftHistoryConstr(1))
	}
	value := func(q uint64, ada uint64) any {
		m := map[any]any{cbor.ByteString(cnftHistoryBytes(strings.Repeat("aa", 28))): cnftHistoryConstr(0, uint64(0), map[any]any{cbor.ByteString(""): q})}
		if ada > 0 {
			m[cbor.ByteString("")] = cnftHistoryConstr(0, uint64(0), map[any]any{cbor.ByteString(""): ada})
		}
		return m
	}
	ada := uint64(0)
	if mixed {
		ada = 7_000_000
	}
	quantity := uint64(9007199254740993)
	if len(quantities) > 0 {
		quantity = quantities[0]
	}
	rows := []any{cnftHistoryConstr(0, address(owner), value(quantity, ada))}
	if len(quantities) == 0 {
		rows = append(rows, cnftHistoryConstr(0, address(recipient), value(7, 0)))
	}
	datum := cnftHistoryConstr(0, cnftHistoryBytes(owner), rows)
	raw, err := cardano.PlutusDataCBOR(datum)
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	u := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: cnftScriptAddressForIndexer(cardano.JPGV2ScriptHash), Lovelace: "7000000", Assets: []cardano.Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}, DatumType: "hash", DatumHash: hex.EncodeToString(hash[:]), Datum: hex.EncodeToString(raw)}
	buyer, _ := cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
	pure, err := cardano.PlanJPGValueAsk(u, "mainnet", buyer)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := cardano.NormalizeJPGValueAsk(pure, "4310")
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[uint32]cardano.UTxO{}
	for i, p := range plan.Outputs {
		outputs[uint32(i)] = cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("ee", 32), Index: uint32(i)}, Address: p.Address, Lovelace: p.Lovelace.String(), Assets: append([]cardano.Asset(nil), p.Assets...)}
	}
	return u, outputs, plan
}

func TestJPGValueAskSettlementAttributesOnlyEconomicPrice(t *testing.T) {
	e := legacyJPGEngine()
	for _, mixed := range []bool{false, true} {
		for _, alias := range []bool{false, true} {
			u, outputs, plan := jpgValueSettlementFixture(t, mixed, alias)
			proof := e.jpgValueAskSaleEvidence(u, 1, 0, outputs)
			orderID, _ := cardano.CanonicalMarketOrderID("jpg-v2-swap", u.Ref)
			if proof.Action != "buy" || proof.OrderID != orderID || !reflect.DeepEqual(proof.Members, []cardano.Asset{{Unit: plan.Ask.Unit, Quantity: "1"}}) || proof.PriceLovelace != plan.Ask.Price.String() || !reflect.DeepEqual(proof.PriceAssets, plan.Ask.PriceAssets) {
				t.Fatal("native price/minimum confused", proof)
			}
			doc, _, err := cardano.DecodeMarket("jpg-v2", u, "mainnet", nil)
			if err != nil || doc["recoveryOnly"] != nil || !reflect.DeepEqual(doc["priceAssets"], plan.Ask.PriceAssets) {
				t.Fatal("native projection lost exact consideration", doc, err)
			}
			var produced []TxOutput
			for _, o := range outputs {
				units := []string{}
				for _, a := range o.Assets {
					units = append(units, a.Unit)
				}
				produced = append(produced, TxOutput{Address: o.Address, Units: units, Lovelace: o.Quantity("lovelace")})
			}
			events := EventsFromSpend(strings.Repeat("ee", 32), time.Unix(1, 0), []store.Document{doc}, nil, nil, nil, produced, nil, map[string]SpendEvidence{store.String(doc, "id"): proof})
			sales := 0
			for _, event := range events {
				if event["kind"] == "sale" {
					sales++
					if event["amountLovelace"] != plan.Ask.Price.String() {
						t.Fatal("minimum or refund became volume", event)
					}
				}
			}
			if sales != 1 {
				t.Fatal("native one-source sale duplicated/missing", events)
			}
			delete(outputs, 2)
			if e.jpgValueAskSaleEvidence(u, 1, 0, outputs).Action != "" {
				t.Fatal("economic owner ADA reused as complete source refund")
			}
		}
	}
}

func TestJPGValueAskCanonicalSQLProjectionReplayAndRollback(t *testing.T) {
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
			u, outputs, plan := jpgValueSettlementFixture(t, test.mixed, false, test.quantities...)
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
			spend["fee"] = store.Document{"ada": store.Document{"lovelace": "200000"}}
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
			orderID, _ := cardano.CanonicalMarketOrderID("jpg-v2-swap", u.Ref)
			if err != nil || proof.Action != "buy" || proof.OrderID != orderID || len(proof.Members) != 1 || proof.Members[0].Unit != plan.Ask.Unit || proof.Members[0].Quantity != "1" || proof.PriceLovelace != plan.Ask.Price.String() {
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
