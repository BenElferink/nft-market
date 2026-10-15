package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/coder/websocket"
	"github.com/fxamacker/cbor/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func historyAddress(t *testing.T, key string) string {
	t.Helper()
	a, err := cardano.FromKeys(strings.Repeat(key, 56), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func historyRawOutput(address, coins, unit, quantity, datum string) store.Document {
	value := store.Document{"ada": store.Document{"lovelace": json.Number(coins)}}
	if unit != "" {
		value[unit[:56]] = store.Document{unit[56:]: json.Number(quantity)}
	}
	d := store.Document{"address": address, "value": value}
	if datum != "" {
		d["datum"] = datum
	}
	return d
}
func historyRawTx(hash string, inputs []any, outputs []any, mint store.Document) store.Document {
	return store.Document{"id": hash, "spends": "inputs", "inputs": inputs, "outputs": outputs, "mint": mint}
}
func persistHistoryFixture(t *testing.T, e *Engine, b Block) {
	t.Helper()
	if err := e.DB.WithTx(context.Background(), func(tx pgx.Tx) error { return e.persistHistoryBlock(context.Background(), tx, b) }); err != nil {
		t.Fatal(err)
	}
}
func seedHistoryCursor(t *testing.T, e *Engine, slot int64) {
	t.Helper()
	_, err := e.DB.Pool.Exec(context.Background(), `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,$1,$2,$3,$1,0)`, slot, strings.Repeat("e", 64), e.historyWatchHash())
	if err != nil {
		t.Fatal(err)
	}
}
func TestHistoryAtomicSupplyOutputsAndSpendEvidence(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	address := historyAddress(t, "1")
	buyer := historyAddress(t, "2")
	e.Venues = []Venue{{"jpg-v3", address}}
	p := strings.Repeat("a", 56)
	unit := p + "01"
	created := strings.Repeat("b", 64)
	spent := strings.Repeat("c", 64)
	create := historyRawTx(created, []any{}, []any{historyRawOutput(address, "2000000", unit, "9007199254740993", "")}, store.Document{p: store.Document{"01": json.Number("9007199254740993")}})
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	consume := historyRawTx(spent, []any{store.Document{"transaction": store.Document{"id": created}, "index": 0}}, []any{historyRawOutput(buyer, "2000000", unit, "9007199254740991", "")}, store.Document{p: store.Document{"01": json.Number("-2")}})
	consume["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": "d87a80"}}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{consume}})
	rows, err := e.historyMatches(ctx, address, url.Values{"spent": {""}, "spent_after": {"200"}, "spent_before": {"200"}})
	if err != nil || len(rows) != 1 || rows[0].Spent.Redeemer != "d87a80" || rows[0].Spent.TxHash != spent || string(rows[0].Value.Assets[unit]) != "9007199254740993" {
		t.Fatalf("lost exact spend: %v %v", rows, err)
	}
	produced, err := e.historyMatches(ctx, "*@"+spent, url.Values{})
	if err != nil || len(produced) != 1 || produced[0].Address != buyer {
		t.Fatal(produced, err)
	}
	asset, err := e.DB.Asset(ctx, unit)
	if err != nil || store.String(asset, "quantity") != "9007199254740991" {
		t.Fatal(asset, err)
	}
	var tombstones int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM spent_market_outputs`).Scan(&tombstones); err != nil || tombstones != 1 {
		t.Fatal(tombstones, err)
	}
	// Failure after all writes rolls back mint, outputs and projected quantities.
	err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		burn := historyRawTx(strings.Repeat("f", 64), []any{}, []any{}, store.Document{p: store.Document{"01": "-1"}})
		if err := e.persistHistoryBlock(ctx, tx, Block{Slot: 300, Hash: strings.Repeat("f", 64), Transactions: []store.Document{burn}}); err != nil {
			return err
		}
		return errors.New("injected crash")
	})
	if err == nil {
		t.Fatal("crash accepted")
	}
	asset, err = e.DB.Asset(ctx, unit)
	if err != nil || store.String(asset, "quantity") != "9007199254740991" {
		t.Fatal(asset, err)
	}
}
func TestHistorySameBlockSpentContinuationAndFailedMint(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{"jpg-v3", address}}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	p := strings.Repeat("c", 56)
	first := historyRawTx(a, []any{}, []any{historyRawOutput(address, "2000000", "", "", "")}, nil)
	second := historyRawTx(b, []any{store.Document{"transaction": store.Document{"id": a}, "index": 0}}, []any{}, nil)
	failed := historyRawTx(strings.Repeat("d", 64), []any{}, []any{}, store.Document{p: store.Document{"01": "999"}})
	failed["spends"] = "collaterals"
	failed["collaterals"] = []any{}
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("e", 64), Transactions: []store.Document{first, second, failed}})
	produced, err := e.historyMatches(ctx, "*@"+a, url.Values{})
	if err != nil || len(produced) != 1 || produced[0].Spent == nil || produced[0].Spent.TxHash != b {
		t.Fatal(produced, err)
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets`).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
func TestHistoryRejectsBurnWithoutPriorSupply(t *testing.T) {
	e := integrationEngine(t)
	p := strings.Repeat("a", 56)
	err := e.DB.WithTx(context.Background(), func(tx pgx.Tx) error {
		return e.persistHistoryBlock(context.Background(), tx, Block{Slot: 1, Transactions: []store.Document{historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: store.Document{"01": "-1"}})}})
	})
	if err == nil {
		t.Fatal("uncovered burn accepted")
	}
}
func TestHistoryCollateralReturnIndex(t *testing.T) {
	raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", "", "", "")}, nil)
	raw["spends"] = "collaterals"
	raw["collaterals"] = []any{}
	raw["collateralReturn"] = historyRawOutput(historyAddress(t, "2"), "3000000", "", "", "")
	decoded, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
	if err != nil || len(decoded.Outputs) != 1 || decoded.Outputs[0].Index != 1 || string(decoded.Outputs[0].Value.Coins) != "3000000" {
		t.Fatal(decoded, err)
	}
}
func TestHistoryCIP68ReferenceUpdates(t *testing.T) {
	e := integrationEngine(t)
	p := strings.Repeat("a", 56)
	ref, user := p+"000643b001", p+"000de14001"
	address := historyAddress(t, "1")
	hash := strings.Repeat("b", 64)
	data, _ := cardano.Encode(map[string]any{"name": "first", "image": "https://example.com/first.png"})
	raw := historyRawTx(hash, []any{}, []any{historyRawOutput(address, "2000000", ref, "1", hex.EncodeToString(data))}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{raw}})
	asset, err := e.DB.Asset(context.Background(), user)
	if err != nil || store.String(asset, "name") != "first" {
		t.Fatal(asset, err)
	}
	data, _ = cardano.Encode(map[string]any{"name": "updated", "image": "https://example.com/new.png"})
	raw = historyRawTx(strings.Repeat("c", 64), []any{store.Document{"transaction": store.Document{"id": hash}, "index": 0}}, []any{historyRawOutput(address, "2000000", ref, "1", hex.EncodeToString(data))}, nil)
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{raw}})
	asset, err = e.DB.Asset(context.Background(), user)
	if err != nil || store.String(asset, "name") != "updated" {
		t.Fatal(asset, err)
	}
}

func TestHistoryCatalogCompletionRequiresCaughtUpCoverage(t *testing.T) {
	for _, caughtUp := range []bool{false, true} {
		t.Run(fmt.Sprint(caughtUp), func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			seedCollection(t, e, p, 1, 0)
			seedHistoryCursor(t, e, 5000)
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata) VALUES($1,$2,1,100,100,'{"name":"from-chain"}')`, p+"01", p); err != nil {
				t.Fatal(err)
			}
			if err := store.UpsertAsset(ctx, e.DB.Pool, store.Document{"unit": p + "02", "quantity": "1", "name": "old-provider", "image": "", "complete": true}); err != nil {
				t.Fatal(err)
			}
			tip := int64(10000)
			if caughtUp {
				tip = 5000 + StabilitySlots
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "ogmios.fixture" {
					t.Errorf("unexpected provider: %s", r.URL.Host)
				}
				return upstreamJSON(store.Document{"result": store.Document{"slot": tip}}), nil
			}), 5000)}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
				t.Fatal(err)
			}
			collection, err := e.DB.Collection(ctx, p)
			if err != nil || collection["assetsComplete"] != caughtUp || store.Number(collection, "catalogCursorSlot") != 5000 {
				t.Fatal(collection, err)
			}
			old, err := e.DB.Asset(ctx, p+"02")
			if err != nil || (old == nil) != caughtUp {
				t.Fatal(old, err)
			}
			asset, err := e.DB.Asset(ctx, p+"01")
			if err != nil || store.String(asset, "name") != "from-chain" {
				t.Fatal(asset, err)
			}
		})
	}
}

func historyFromMatch(m provider.Match) store.Document {
	value := store.Document{"ada": store.Document{"lovelace": m.Value.Coins}}
	for key, n := range m.Value.Assets {
		unit := strings.ReplaceAll(key, ".", "")
		p := unit[:56]
		if value[p] == nil {
			value[p] = store.Document{}
		}
		mapOf(value[p])[unit[56:]] = n
	}
	d := store.Document{"address": m.Address, "value": value}
	if m.Datum != nil {
		d["datum"] = m.Datum
	}
	if m.DatumHash != "" {
		d["datumHash"] = m.DatumHash
	}
	return d
}
func TestHistoryColdMarketPipelineUsesOgmiosSettlementWithoutKupoHistory(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	r := privateMarketRelease(t)
	e.Provider.Config.Public.Release = r
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	hash := strings.Repeat("b", 64)
	old := marketMatch(t, "41", 0, hash)
	old.Address = r.Scripts["ask"].Address
	buyer := historyAddress(t, "2")
	seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	redeemer := cborHex(t, cbor.Tag{Number: 123, Content: []any{bytes.Repeat([]byte{0x22}, 28), cbor.Tag{Number: 122, Content: []any{}}}})
	// The fixture buyer uses 0x22 payment bytes, matching the spending branch.
	buyer, _ = cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	outputs := []provider.Match{taggedMatch(t, old, 0, 0, seller, "12000000", nil), taggedMatch(t, old, 1, 3, buyer, "2000000", map[string]json.Number{strings.Repeat("a", 56) + "41": "1"}), taggedMatch(t, old, 2, 5, r.ServiceAddress, "2000000", nil)}
	create := historyRawTx(old.TxHash, []any{}, []any{historyFromMatch(old)}, store.Document{strings.Repeat("a", 56): store.Document{"41": "1"}})
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	produced := []any{}
	for _, m := range outputs {
		produced = append(produced, historyFromMatch(m))
	}
	spend := historyRawTx(hash, []any{store.Document{"transaction": store.Document{"id": old.TxHash}, "index": 0}}, produced, nil)
	spend["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": redeemer}}
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{spend}})
	seedHistoryCursor(t, e, 5000)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "ogmios.fixture" {
			t.Fatalf("historical pipeline called %s", req.URL.Host)
		}
		return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
	}), 5000)}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,'{"createdSlot":1,"spentSlot":1}')`, old.Address); err != nil {
		t.Fatal(err)
	}
	work := Work{Kind: "market-window", Address: old.Address, Venue: "aggro", Stream: "spent"}
	if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
		t.Fatal(err)
	}
	child, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || child == nil {
		t.Fatal(child, err)
	}
	if err = e.Process(ctx, child); err != nil {
		t.Fatal(err)
	}
	var sales, events int
	var total string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='sale'),(SELECT volume_lovelace::text FROM market_volume_totals LIMIT 1)`).Scan(&sales, &events, &total); err != nil || sales != 1 || events != 1 || total != "10000000" {
		t.Fatal(sales, events, total, err)
	}
	// Duplicate delivery cannot duplicate sales or policy volume.
	replay := Work{}
	if err = json.Unmarshal(child.Payload, &replay); err != nil {
		t.Fatal(err)
	}
	if err = e.Process(ctx, claimWork(t, e, replay)); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales`).Scan(&sales); err != nil || sales != 1 {
		t.Fatal(sales, err)
	}
}

func TestHistoryDiscoveryStartsIndependentlyAndAuthenticatesEmptyCoverage(t *testing.T) {
	for _, badAncestor := range []bool{false, true} {
		t.Run(fmt.Sprint(badAncestor), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			e.mintStart = nativeAssetStart("mainnet")
			start := *e.mintStart
			oldHeight := start.Height + 100
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at) VALUES('cardano',$1,$2,$3,0)`, oldHeight, start.Slot+9000, strings.Repeat("9", 64)); err != nil {
				t.Fatal(err)
			}
			p := strings.Repeat("a", 56)
			raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: store.Document{"01": "1"}})
			pull := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				for {
					_, bytes, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(bytes, &q) != nil {
						return
					}
					var result store.Document
					if q["method"] == "findIntersection" {
						point := mapOf(mapOf(q["params"])["points"].([]any)[0])
						if store.Number(point, "slot") != start.Slot || store.String(point, "id") != start.Hash {
							t.Error("old discovery cursor used as output coverage")
						}
						result = store.Document{"intersection": point}
					} else {
						pull++
						tip := store.Document{"slot": start.Slot + 5000}
						if pull == 1 {
							result = store.Document{"direction": "backward", "point": store.Document{"slot": start.Slot, "id": start.Hash}, "tip": tip}
						} else if pull == 2 {
							result = store.Document{"direction": "forward", "tip": tip, "block": store.Document{"height": start.Height + 1, "slot": start.Slot + 7, "id": strings.Repeat("d", 64), "ancestor": start.Hash, "transactions": []any{raw}}}
						} else {
							ancestor := strings.Repeat("d", 64)
							if badAncestor {
								ancestor = strings.Repeat("f", 64)
							}
							result = store.Document{"direction": "forward", "tip": tip, "block": store.Document{"height": start.Height + 2, "slot": start.Slot + 5000, "id": strings.Repeat("e", 64), "ancestor": ancestor, "transactions": []any{}}}
						}
					}
					if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
			if (err != nil) != badAncestor {
				t.Fatal(err)
			}
			var height, slot, covered int64
			err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,covered_slot FROM chain_history_cursor`).Scan(&height, &slot, &covered)
			if badAncestor {
				if !errors.Is(err, pgx.ErrNoRows) {
					t.Fatal("failed batch committed history", err)
				}
				return
			}
			if err != nil || height != start.Height+1 || slot != start.Slot+7 || covered != start.Slot+5000-StabilitySlots {
				t.Fatal(height, slot, covered, err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT height FROM block_cursors`).Scan(&height); err != nil || height != oldHeight {
				t.Fatal("old discovery cursor rewound", height, err)
			}
		})
	}
}

func TestHistoryRetriesOldProviderFailuresOnceAfterDurableSourceHandoff(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 0)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(id,queue,payload,created_at,finished_at,last_error,recovery_attempt) VALUES('11111111-1111-4111-8111-111111111111','chain-indexer-policy',$1::jsonb,now()-interval '1 hour',now(),'fresh Kupo checkpoint unavailable',3)`, store.JSON(Work{Kind: "policy-window", Policy: p})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs`); err != nil {
		t.Fatal(err)
	}
	seedHistoryCursor(t, e, 5000)
	for i := 0; i < 2; i++ {
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryHistoryFailures(ctx, tx, "chain") }); err != nil {
			t.Fatal(err)
		}
	}
	var jobs, unresolved int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE payload->>'source'='ogmios'),(SELECT count(*) FROM queue_failures WHERE resolved_at IS NULL)`).Scan(&jobs, &unresolved); err != nil || jobs != 1 || unresolved != 0 {
		t.Fatal(jobs, unresolved, err)
	}
	// Once the new source's bounded retries exhaust, this helper cannot reset
	// them merely because a payload repeats the old provider error text.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET finished_at=now(),last_error='fresh Kupo checkpoint unavailable' WHERE payload->>'source'='ogmios'; INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs WHERE payload->>'source'='ogmios'`); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryHistoryFailures(ctx, tx, "chain") }); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM queue_failures WHERE resolved_at IS NULL`).Scan(&unresolved); err != nil || unresolved != 1 {
		t.Fatal(unresolved, err)
	}
}

func TestHistoryEmptyOutputSpendReconcilesWithoutSale(t *testing.T) {
	for _, variant := range []string{"omitted", "empty", "missing-proof", "kupo-empty"} {
		t.Run(variant, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			r := privateMarketRelease(t)
			e.Provider.Config.Public.Release = r
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			hash := strings.Repeat("b", 64)
			old := marketMatch(t, "41", 0, hash)
			old.Address = r.Scripts["ask"].Address
			create := historyRawTx(old.TxHash, []any{}, []any{historyFromMatch(old)}, store.Document{strings.Repeat("a", 56): store.Document{"41": "1"}})
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
			// Materialize the old book to establish observable removal, not merely a cold no-op.
			unspent := old
			unspent.Spent = nil
			listing, _, decodeErr := e.decoded(ctx, unspent, "aggro")
			if decodeErr != nil || listing == nil {
				t.Fatal(listing, decodeErr)
			}
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return store.UpsertListing(ctx, tx, listing, "") }); err != nil {
				t.Fatal(err)
			}
			var listings int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM listings`).Scan(&listings); err != nil || listings != 1 {
				t.Fatal(listings, err)
			}
			spend := historyRawTx(hash, []any{store.Document{"transaction": store.Document{"id": old.TxHash}, "index": 0}}, []any{}, store.Document{strings.Repeat("a", 56): store.Document{"41": "-1"}})
			if variant == "omitted" {
				delete(spend, "outputs")
			}
			seedHistoryCursor(t, e, 100)
			commit := func(crash bool) error {
				return e.DB.WithTx(ctx, func(tx pgx.Tx) error {
					if err := e.persistHistoryBlock(ctx, tx, Block{Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{spend}}); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, `UPDATE chain_history_cursor SET slot=5000,covered_slot=5000`); err != nil {
						return err
					}
					if crash {
						return errors.New("injected crash")
					}
					return nil
				})
			}
			if err := commit(true); err == nil {
				t.Fatal("crash accepted")
			}
			var quantity string
			var spentCount int
			var slot int64
			if err := e.DB.Pool.QueryRow(ctx, `SELECT quantity::text,(SELECT count(*) FROM spent_market_outputs),(SELECT slot FROM chain_history_cursor) FROM chain_history_assets`).Scan(&quantity, &spentCount, &slot); err != nil || quantity != "1" || spentCount != 0 || slot != 100 {
				t.Fatal(quantity, spentCount, slot, err)
			}
			if err := commit(false); err != nil {
				t.Fatal(err)
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "ogmios.fixture" {
					t.Fatalf("unexpected provider %s", req.URL.Host)
				}
				return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
			}), 5000)}

			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,'{"createdSlot":1,"spentSlot":1}')`, old.Address); err != nil {
				t.Fatal(err)
			}
			if variant == "missing-proof" {
				if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM chain_history_transactions WHERE transaction_id=$1`, hash); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: old.Address, Venue: "aggro", Stream: "spent"})); err != nil {
				t.Fatal(err)
			}
			child, err := e.Queue.Claim(ctx, "market-indexer-item")
			if err != nil || child == nil {
				t.Fatal(child, err)
			}
			if variant == "kupo-empty" {
				e.Provider.Config.HistorySource = "kupo"
				e.Provider.Config.KupoURL = "https://kupo.fixture"
				e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(req *http.Request) (*http.Response, error) { return upstreamJSON([]any{}), nil })}
			}
			err = e.Process(ctx, child)
			if variant == "missing-proof" {
				if !errors.Is(err, pgx.ErrNoRows) {
					t.Fatal("missing transaction accepted", err)
				}
			} else if variant == "kupo-empty" {
				if err == nil || err.Error() != "transaction outputs unavailable from history source" {
					t.Fatal("empty Kupo accepted", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			var sales, produced, windows, tombstones int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM sales),(SELECT count(*) FROM chain_history_outputs WHERE transaction_id=$1),(SELECT count(*) FROM work_windows WHERE completed_at IS NOT NULL),(SELECT count(*) FROM spent_market_outputs),(SELECT quantity::text FROM chain_history_assets),(SELECT slot FROM chain_history_cursor)`, hash).Scan(&listings, &sales, &produced, &windows, &tombstones, &quantity, &slot); err != nil {
				t.Fatal(err)
			}
			wantListings, wantWindows := 0, 1
			if variant == "missing-proof" || variant == "kupo-empty" {
				wantListings, wantWindows = 1, 0
			}
			if listings != wantListings || sales != 0 || produced != 0 || windows != wantWindows || tombstones != 1 || quantity != "0" || slot != 5000 {
				t.Fatal(listings, sales, produced, windows, tombstones, quantity, slot)
			}
		})
	}
}
