package indexer

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func orderEventFixture(t *testing.T) (store.Document, SpendEvidence) {
	t.Helper()
	source, _, _ := jpgValueSettlementFixture(t, true, false)
	source.Assets = []cardano.Asset{{Unit: strings.Repeat("33", 28), Quantity: "3"}, {Unit: strings.Repeat("44", 28) + "01", Quantity: "9007199254740993"}}
	owner, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	m, err := cardano.NewMarketOrderManifest(source, cardano.MarketOrderManifest{Network: "mainnet", Profile: "jpg-v2-swap", MakerAuthority: strings.Repeat("11", 28), RefundAddress: owner, Offered: source.Assets, Obligations: []cardano.MarketOrderObligation{{PayoutIndex: 0, Address: owner, Exact: cardano.MarketOrderValue{Lovelace: "7000000"}}}})
	if err != nil {
		t.Fatal(err)
	}
	d := store.Document{"id": "jpg-v2:" + source.Ref.String(), "venue": "jpg-v2", "marketOrder": m, "seller": owner, "asset": store.Document{"unit": source.Assets[0].Unit, "quantity": "3"}, "collectionPolicyId": source.Assets[0].Unit[:56], "priceLovelace": "7000000", "utxo": source.Ref, "name": "Representative"}
	proof := SpendEvidence{OrderID: m.OrderID, Action: "buy", Unit: source.Assets[0].Unit, Members: source.Assets, PriceLovelace: "7000000"}
	return d, proof
}

func TestMarketOrderEventsUseOneAuthenticatedSettlementAndRawMembers(t *testing.T) {
	d, proof := orderEventFixture(t)
	hash, at := strings.Repeat("ee", 32), time.Unix(100, 0)
	events := EventsFromSpend(hash, at, []store.Document{d}, nil, nil, nil, nil, nil, map[string]SpendEvidence{store.String(d, "id"): proof})
	if len(events) != 1 || events[0]["kind"] != "sale" || events[0]["orderId"] != proof.OrderID || events[0]["priceScope"] != "order" || !reflect.DeepEqual(events[0]["members"], proof.Members) {
		t.Fatal("one complete order proof must produce one aggregate event", events)
	}
	sale := saleFromEvent(hash, at, events[0])
	if sale == nil || sale["id"] != "sale:"+hash+":"+proof.OrderID || sale["collectionPolicyId"] != "" || sale["priceLovelace"] != "7000000" || !reflect.DeepEqual(sale["members"], proof.Members) || store.String(mapOf(sale["asset"]), "quantity") != "3" {
		t.Fatal("cross-policy price was allocated or raw member quantities lost", sale)
	}
	proof.Members[1].Unit = proof.Members[0].Unit + "01"
	event := aggregateSpendEvent(hash, at.Format(time.RFC3339), d, proof, false)
	if sale := saleFromEvent(hash, at, event); sale["collectionPolicyId"] != proof.Members[0].Unit[:56] {
		t.Fatal("same-policy basket total must be attributed to that policy once", sale)
	}
	proof.Action = "accept"
	d["offeror"], d["kind"], d["amountLovelace"], d["policyId"] = d["seller"], "asset", "7000000", proof.Members[0].Unit[:56]
	events = EventsFromSpend(hash, at, nil, []store.Document{d}, nil, nil, nil, nil, map[string]SpendEvidence{store.String(d, "id"): proof})
	if len(events) != 1 || events[0]["kind"] != "accept" || events[0]["orderId"] != proof.OrderID {
		t.Fatal("multi-target offer acceptance fell back to one target heuristic", events)
	}
}

func TestMarketOrderEventRequiresCompleteIdentityAndValidMemberProof(t *testing.T) {
	d, base := orderEventFixture(t)
	for name, mutate := range map[string]func(*SpendEvidence){
		"missing-order":       func(p *SpendEvidence) { p.OrderID = "" },
		"other-order":         func(p *SpendEvidence) { p.OrderID += "0" },
		"no-members":          func(p *SpendEvidence) { p.Members = nil },
		"zero":                func(p *SpendEvidence) { p.Members[0].Quantity = "0" },
		"overflow":            func(p *SpendEvidence) { p.Members[0].Quantity = "4722366482869645213441" },
		"fraction":            func(p *SpendEvidence) { p.Members[0].Quantity = "1.0" },
		"duplicate":           func(p *SpendEvidence) { p.Members[1] = p.Members[0] },
		"missing-price":       func(p *SpendEvidence) { p.PriceLovelace = "" },
		"signed-price":        func(p *SpendEvidence) { p.PriceLovelace = "+7000000" },
		"empty-consideration": func(p *SpendEvidence) { p.PriceLovelace = "0" },
		"cancel":              func(p *SpendEvidence) { p.Action = "cancel" },
	} {
		t.Run(name, func(t *testing.T) {
			proof := base
			proof.Members = append([]cardano.Asset(nil), base.Members...)
			mutate(&proof)
			event := aggregateSpendEvent("tx", "stamp", d, proof, false)
			if event["kind"] != "unlist" || saleFromEvent("tx", time.Unix(1, 0), event) != nil {
				t.Fatal("representative unit/partial proof authorized an aggregate sale", event)
			}
		})
	}
	proof := base
	proof.Action = "offer-source"
	if event := aggregateSpendEvent("tx", "stamp", d, proof, false); event != nil {
		t.Fatal("paired source duplicated offer acceptance", event)
	}
	proof = base
	proof.PriceLovelace = "0"
	proof.PriceAssets = []cardano.Asset{{Unit: strings.Repeat("aa", 28), Quantity: "18446744073709551615"}}
	if event := aggregateSpendEvent("tx", "stamp", d, proof, false); event["kind"] != "sale" || event["amountLovelace"] != "0" {
		t.Fatal("native consideration must stay separate from ADA volume", event)
	}
}

func TestMarketOrderCanonicalAccountingRollbackRetryAndReplay(t *testing.T) {
	e := integrationEngine(t)
	ctx, hash, at := context.Background(), strings.Repeat("ee", 32), time.Now().UTC()
	d, proof := orderEventFixture(t)
	event := aggregateSpendEvent(hash, at.Format(time.RFC3339), d, proof, false)
	sale := saleFromEvent(hash, at, event)
	persist := func(tx pgx.Tx) error {
		if err := PersistEvent(ctx, tx, event); err != nil {
			return err
		}
		return store.UpsertSale(ctx, tx, sale)
	}
	forced := errors.New("forced rollback after membership and total")
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := persist(tx); err != nil {
			return err
		}
		return forced
	}); !errors.Is(err, forced) {
		t.Fatal(err)
	}
	var count, memberCount int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity)+(SELECT count(*) FROM sales)+(SELECT count(*) FROM activity_members)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM market_volume_totals)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial membership/price escaped rollback", count, err)
	}
	for range 2 {
		if err := e.DB.WithTx(ctx, persist); err != nil {
			t.Fatal(err)
		}
	}
	var volume string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT COALESCE(sum(volume_lovelace),0)::text FROM market_volume_totals),(SELECT count(*) FROM sale_members)`).Scan(&count, &volume, &memberCount); err != nil || count != 1 || volume != "7000000" || memberCount != 2 {
		t.Fatal("replay multiplied aggregate settlement", count, memberCount, volume, err)
	}
	for _, asset := range proof.Members {
		rows, err := e.DB.Activity(ctx, asset.Unit[:56], asset.Unit)
		if err != nil || len(rows) != 1 || rows[0]["orderId"] != proof.OrderID || rows[0]["unit"] != asset.Unit || rows[0]["name"] != asset.Unit[56:] {
			t.Fatal("member activity missing", rows, err)
		}
		page, err := e.DB.AssetPage(ctx, asset.Unit)
		if err != nil {
			t.Fatal(err)
		}
		sales := mapOf(page["catalog"])["sales"].([]store.Document)
		if len(sales) != 1 || sales[0]["id"] != sale["id"] || sales[0]["priceScope"] != "order" || store.String(mapOf(sales[0]["asset"]), "quantity") != asset.Quantity {
			t.Fatal("member projection allocated or lost price", page)
		}
	}
}
