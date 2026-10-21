package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

// This synthetic exact legacy-JPG ABI fixture proves foreign history remains readable
// without an installed Aggro release. It is not evidence of live chain coverage.
func TestHistoryForeignColdMarketWithoutReleasePersistsConfirmedActivity(t *testing.T) {
	for _, scenario := range []string{"paid-buy", "paid-buy-hash-datum", "underpaid", "cancel", "missing-redeemer"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			if e.Provider.Config.Public.Release != nil || e.Provider.Config.Public.TradingAvailable {
				t.Fatal("fixture must exercise a disabled marketplace without an Aggro release")
			}
			if err := json.Unmarshal(registry.Venues, &e.Venues); err != nil {
				t.Fatal(err)
			}
			address := ""
			for _, venue := range e.Watch() {
				if venue.Venue == "jpg-v2" && venue.Address == cardano.LegacyJPGAddress {
					address = venue.Address
					break
				}
			}
			if address == "" {
				t.Fatal("reviewed foreign watch address missing")
			}
			policy := strings.Repeat("a", 56)
			unit := policy + "41"
			policyBytes, _ := hex.DecodeString(policy)
			createHash, spendHash := strings.Repeat("b", 64), strings.Repeat("c", 64)
			datum := cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), uint64(10000000), policyBytes, []byte{0x41}, bytes.Repeat([]byte{0x33}, 28), uint64(0)}})
			output := historyRawOutput(address, "2000000", unit, "1", datum)
			datumHash := ""
			if scenario == "paid-buy-hash-datum" {
				// Alonzo-era listings precede inline datums. The verified spending
				// witness must hydrate their hash from retained history as well.
				raw, err := hex.DecodeString(datum)
				if err != nil {
					t.Fatal(err)
				}
				hash := blake2b.Sum256(raw)
				datumHash = hex.EncodeToString(hash[:])
				delete(output, "datum")
				output["datumHash"] = datumHash
			}
			create := historyRawTx(createHash, []any{}, []any{output}, store.Document{policy: store.Document{"41": "1"}})
			persistHistoryFixture(t, e, Block{Height: 1, Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
			seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
			buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
			payment := "9000000"
			redeemer := cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
			switch scenario {
			case "underpaid":
				payment = "8999999"
			case "cancel":
				redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
			case "missing-redeemer":
				redeemer = ""
			}
			marketAddress, _ := cardano.FromKeys(cardano.LegacyJPGMarketplaceKey, "", "mainnet")
			spend := historyRawTx(spendHash, []any{store.Document{"transaction": store.Document{"id": createHash}, "index": 0}}, []any{historyRawOutput(seller, payment, "", "", ""), historyRawOutput(buyer, "2000000", unit, "1", ""), historyRawOutput(marketAddress, "1000000", "", "", "")}, nil)
			if datumHash != "" {
				spend["datums"] = store.Document{datumHash: datum}
			}
			if redeemer != "" {
				spend["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": redeemer}}
			}
			persistHistoryFixture(t, e, Block{Height: 2, Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{spend}})
			seedHistoryCursor(t, e, 5000)
			var retained, listingsBefore, salesBefore, eventsBefore int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_outputs WHERE transaction_id=$1 AND address=$2 AND spent_slot=200 AND spend_tx=$3),(SELECT count(*) FROM listings),(SELECT count(*) FROM sales),(SELECT count(*) FROM activity)`, createHash, address, spendHash).Scan(&retained, &listingsBefore, &salesBefore, &eventsBefore); err != nil || retained != 1 || listingsBefore != 0 || salesBefore != 0 || eventsBefore != 0 {
				t.Fatal("history must retain the watched spend before a cold market projection", retained, listingsBefore, salesBefore, eventsBefore, err)
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "ogmios.fixture" {
					t.Fatalf("foreign history queried another upstream: %s", req.URL.Host)
				}
				var rpc struct {
					Method string `json:"method"`
				}
				if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil || rpc.Method != "queryNetwork/tip" {
					t.Fatalf("foreign settlement queried a current datum, UTxO or other live evidence: method=%s err=%v", rpc.Method, err)
				}
				return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
			}), 5000)}
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,'{"createdSlot":1,"spentSlot":1}')`, address); err != nil {
				t.Fatal(err)
			}
			// No book is preseeded: the spent window must hydrate retained history
			// and enqueue an ordinary durable child before projecting its events.
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: address, Venue: "jpg-v2", Stream: "spent"})); err != nil {
				t.Fatal(err)
			}
			child, err := e.Queue.Claim(ctx, "market-indexer-item")
			if err != nil || child == nil {
				t.Fatal("missing durable foreign spend work", child, err)
			}
			var work Work
			if err = json.Unmarshal(child.Payload, &work); err != nil || work.Kind != "spend-tx" || work.Venue != "jpg-v2" || work.Window == "" {
				t.Fatal("incorrect foreign window child", work, err)
			}
			if err = e.Process(ctx, child); err != nil {
				t.Fatal(err)
			}
			wantSales, wantVolume := 0, "0"
			if strings.HasPrefix(scenario, "paid-buy") {
				wantSales, wantVolume = 1, "10000000"
			}
			check := func() {
				t.Helper()
				var listings, sales, saleEvents, listEvents, finishedWindows, tombstones, activeChildren int
				var volume, quantity, watch string
				var slot int64
				err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='sale'),(SELECT count(*) FROM activity WHERE kind='list'),(SELECT count(*) FROM work_windows WHERE completed_at IS NOT NULL),(SELECT count(*) FROM spent_market_outputs),(SELECT count(*) FROM indexer_jobs WHERE queue='market-indexer-item' AND finished_at IS NULL),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$1),'0'),(SELECT quantity::text FROM chain_history_assets WHERE unit=$2),slot,watch_hash FROM chain_history_cursor WHERE chain='cardano'`, policy, unit).Scan(&listings, &sales, &saleEvents, &listEvents, &finishedWindows, &tombstones, &activeChildren, &volume, &quantity, &slot, &watch)
				if err != nil || listings != 0 || sales != wantSales || saleEvents != wantSales || listEvents != 1 || finishedWindows != 1 || tombstones != 1 || activeChildren != 0 || volume != wantVolume || quantity != "1" || slot != 5000 || watch != e.historyWatchHash() {
					t.Fatalf("foreign historical projection: listings=%d sales=%d saleEvents=%d listEvents=%d windows=%d tombstones=%d activeChildren=%d volume=%s quantity=%s slot=%d watch=%s err=%v", listings, sales, saleEvents, listEvents, finishedWindows, tombstones, activeChildren, volume, quantity, slot, watch, err)
				}
				// These are the same read models consumed by the asset/activity API.
				// Historical events must not advertise a spent UTxO as a current ask.
				page, err := e.DB.AssetPage(ctx, unit)
				if err != nil {
					t.Fatal(err)
				}
				catalog := mapOf(page["catalog"])
				readSales, ok := catalog["sales"].([]store.Document)
				if !ok || len(readSales) != wantSales || mapOf(page["resolved"])["listed"] != false {
					t.Fatal("asset read model disagrees with historical book", page)
				}
				activity, err := e.DB.Activity(ctx, policy, unit)
				if err != nil {
					t.Fatal(err)
				}
				foundSale, foundList := 0, 0
				for _, event := range activity {
					if event["kind"] == "sale" {
						foundSale++
						if event["txHash"] != spendHash || event["venue"] != "jpg-v2" || event["amountLovelace"] != "10000000" {
							t.Fatal("sale read model lost settlement identity", event)
						}
					}
					if event["kind"] == "list" {
						foundList++
					}
				}
				if foundSale != wantSales || foundList != 1 {
					t.Fatal("activity read model lost confirmed events", activity)
				}
			}
			check()
			// At-least-once delivery preserves one sale, event and volume receipt.
			if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
				t.Fatal(err)
			}
			check()
		})
	}
}
