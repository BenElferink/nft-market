package indexer

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestCNFTDirectConfiguredCloseHistoryHasNoSaleOrVolume(t *testing.T) {
	for _, scenario := range []string{"direct", "offer"} {
		for _, action := range []string{"close", "emergency-close"} {
			t.Run(scenario+"/"+action, func(t *testing.T) {
				e := integrationEngine(t)
				ctx := context.Background()
				deadline := uint64(100000105)
				close := cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryConstr(0, cnftSlotMilliseconds(&deadline)), cnftHistoryConstr(0, cnftHistoryBytes(strings.Repeat("22", 28))), cardano.CNFTValueData(cnftHistoryValue(1000000, cardano.Asset{Unit: cnftHistoryOther, Quantity: "2"}))))
				source, outputs, order, _ := cnftHistoryFixture(t, e, scenario, nil, cnftValueHistoryOptions{CloseAction: action, CloseInfo: close})
				proof, err := e.spendEvidence(ctx, source, "cnftio", outputs)
				want := "unlist"
				if scenario == "offer" {
					want = "cancel"
				}
				if err != nil || proof.Action != want || proof.OrderID == "" || len(proof.Members) != 0 || proof.PriceLovelace != "0" {
					t.Fatal("configured exit became sale or lost original authority", proof, err)
				}
				original := source.UTxO()
				original.Datum, err = e.historyDatum(ctx, original.DatumHash)
				if err != nil {
					t.Fatal(err)
				}
				foreign, err := cardano.ParseForeignCNFT(original, order.Profile, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				var doc store.Document
				if scenario == "offer" {
					_, doc, err = cardano.DecodeMarket("cnftio", original, "mainnet", nil)
				} else {
					doc = cardano.CNFTListingDocument(original, foreign)
				}
				if err != nil {
					t.Fatal(err)
				}
				event := aggregateSpendEvent(source.Spent.TxHash, time.Unix(1, 0).Format(time.RFC3339), doc, proof, scenario == "offer")
				if event["kind"] != want || saleFromEvent(source.Spent.TxHash, time.Unix(1, 0), event) != nil {
					t.Fatal("recovery accounting admitted sale", event)
				}
				for range 2 {
					if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error { return PersistEvent(ctx, tx, event) }); err != nil {
						t.Fatal(err)
					}
				}
				var sales, activity int
				var volume string
				if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&sales, &activity, &volume); err != nil || sales != 0 || activity != 1 || volume != "0" {
					t.Fatal("configured recovery duplicated volume", sales, activity, volume, err)
				}
			})
		}
	}
}
