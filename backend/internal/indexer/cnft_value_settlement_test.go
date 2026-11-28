package indexer

import (
	"context"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

type cnftValueHistoryOptions struct {
	Selected    []cardano.Asset
	Payouts     []any
	CloseAction string
	CloseInfo   any
	Single      bool // one NFT in the source, as on mainnet
}

func TestCNFTValueHistoricalSelectiveBasketAndMultiTargetTotal(t *testing.T) {
	for _, scenario := range []string{"v1-true", "v2-true", "direct", "offer"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			selected := []cardano.Asset{{Unit: cnftHistoryNFT, Quantity: "1"}, {Unit: cnftHistoryOther, Quantity: "2"}}
			options := cnftValueHistoryOptions{Selected: selected}
			if scenario == "offer" {
				options.Selected = []cardano.Asset{{Unit: cnftHistoryOther, Quantity: "2"}}
				options.Payouts = []any{cnftHistoryConstr(0, cnftHistoryBytes(strings.Repeat("11", 28)), cardano.CNFTValueData(cnftHistoryValue(0, cardano.Asset{Unit: cnftHistoryNFT, Quantity: "2"}, cardano.Asset{Unit: cnftHistoryPayment, Quantity: "4"}))), cnftHistoryConstr(0, cnftHistoryBytes(strings.Repeat("44", 28)), cardano.CNFTValueData(cnftHistoryValue(2000000, cardano.Asset{Unit: cnftHistoryPayment, Quantity: "3"})))}
			}
			source, outputs, order, _ := cnftHistoryFixture(t, e, scenario, nil, options)
			proof, err := e.spendEvidence(context.Background(), source, "cnftio", outputs)
			want := "buy"
			members := selected
			if scenario == "offer" {
				want = "accept"
				members = []cardano.Asset{{Unit: cnftHistoryPayment, Quantity: "4"}, {Unit: cnftHistoryNFT, Quantity: "2"}}
			}
			if err != nil || proof.Action != want || len(proof.Members) != 2 || proof.OrderID == "" {
				t.Fatal("raw source selection lost from canonical history", proof, err)
			}
			for _, member := range members {
				found := false
				for _, actual := range proof.Members {
					found = found || actual == member
				}
				if !found {
					t.Fatal("wrong exact traded membership", proof, members)
				}
			}
			original := source.UTxO()
			original.Datum, err = e.historyDatum(context.Background(), original.DatumHash)
			if err != nil {
				t.Fatal(err)
			}
			var doc store.Document
			if scenario == "offer" {
				doc = store.Document{"id": proof.OrderID, "venue": "cnftio", "kind": "asset", "policyId": order.Policy, "amountLovelace": order.Price.String()}
				manifest, err := cardano.CNFTValueManifest(original, order, nil, "")
				if err != nil {
					t.Fatal(err)
				}
				doc["marketOrder"] = manifest
			} else {
				foreign, err := cardano.ParseForeignCNFT(original, order.Profile, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				doc = cardano.CNFTListingDocument(original, foreign)
			}
			event := aggregateSpendEvent(source.Spent.TxHash, time.Unix(1, 0).Format(time.RFC3339), doc, proof, scenario == "offer")
			sale := saleFromEvent(source.Spent.TxHash, time.Unix(1, 0), event)
			if sale == nil || sale["priceLovelace"] != order.Price.String() {
				t.Fatal("one source price was split or lost", sale, proof)
			}
			for range 2 {
				if err = e.DB.WithTx(context.Background(), func(tx pgx.Tx) error {
					if err := PersistEvent(context.Background(), tx, event); err != nil {
						return err
					}
					return store.UpsertSale(context.Background(), tx, sale)
				}); err != nil {
					t.Fatal(err)
				}
			}
			var count, membership int
			var volume string
			if err = e.DB.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=''),'0')`).Scan(&count, &membership, &volume); err != nil || count != 1 || membership != 2 || volume != order.Price.String() {
				t.Fatal("raw basket replay duplicated totals", count, membership, volume, err)
			}
		})
	}
}
func TestCNFTValueNetDeliveryDebitsRecipientWalletInputs(t *testing.T) {
	owner, actor := strings.Repeat("11", 28), strings.Repeat("22", 28)
	maker, _ := cardano.FromKeys(owner, "", "mainnet")
	taker, _ := cardano.FromKeys(actor, "", "mainnet")
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("c", 64)}, Lovelace: "100000000", Assets: []cardano.Asset{{Unit: cnftHistoryOther, Quantity: "7"}}}
	h := &cnftHistoryEvidence{Source: source, Actor: actor, Inputs: []cardano.UTxO{source, {Ref: cardano.Ref{TxHash: strings.Repeat("d", 64)}, Address: maker, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: cnftHistoryNFT, Quantity: "2"}}}}, Outputs: []cardano.UTxO{{Address: maker, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: cnftHistoryNFT, Quantity: "2"}, {Unit: cnftHistoryOther, Quantity: "5"}}}, {Address: taker, Lovelace: "90000000", Assets: []cardano.Asset{{Unit: cnftHistoryOther, Quantity: "2"}}}}}
	adjust := cardano.CNFTValue{cnftHistoryOther: big.NewInt(2)}
	if cnftCoversNative(cnftNetValue(h, owner, true, adjust), []cardano.Asset{{Unit: cnftHistoryNFT, Quantity: "2"}}) {
		t.Fatal("maker's returning pre-owned fungibles manufactured requested delivery")
	}
	h.Inputs = h.Inputs[:1]
	if !cnftCoversNative(cnftNetValue(h, owner, true, adjust), []cardano.Asset{{Unit: cnftHistoryNFT, Quantity: "2"}}) {
		t.Fatal("complete new requested assets lost")
	}
}
