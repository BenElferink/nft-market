package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

type mockUpstreams func(*http.Request) (*http.Response, error)

func (f mockUpstreams) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func upstreamJSON(v any) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(store.JSON(v)))}
}
func marketMatch(t *testing.T, name string, index int, spentHash string) provider.Match {
	t.Helper()
	p := strings.Repeat("a", 56)
	policy, _ := hex.DecodeString(p)
	seller := bytes.Repeat([]byte{0x11}, 28)
	asset, _ := hex.DecodeString(name)
	datum, err := cardano.Encode(cbor.Tag{Number: 121, Content: []any{seller, policy, asset, uint64(10000000), cbor.Tag{Number: 122, Content: []any{}}, cbor.Tag{Number: 122, Content: []any{}}, uint64(2500)}})
	if err != nil {
		t.Fatal(err)
	}
	raw := store.Document{"transaction_id": strings.Repeat("c", 64), "output_index": index, "address": "market-fixture", "value": store.Document{"coins": "2000000", "assets": store.Document{p + "." + name: "1"}}, "datum": hex.EncodeToString(datum), "datum_type": "inline", "created_at": store.Document{"slot_no": 100, "header_hash": strings.Repeat("d", 64)}, "spent_at": store.Document{"slot_no": 200, "header_hash": strings.Repeat("e", 64), "transaction_id": spentHash}}
	var m provider.Match
	if err = json.Unmarshal(store.JSON(raw), &m); err != nil {
		t.Fatal(err)
	}
	return m
}
func TestOptionalBlockfrostReconcilesEverySpendFromColdCatalog(t *testing.T) {
	e := integrationEngine(t)
	installFixtureMarketRelease(e)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	hash := strings.Repeat("b", 64)
	e.Venues = []Venue{{Venue: "aggro", Address: "market-fixture"}}
	e.Provider.Config.KupoURL = "https://kupo.fixture"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	spent := []provider.Match{marketMatch(t, "41", 0, hash), marketMatch(t, "42", 1, hash)}
	buyer, err := cardano.FromKeys(strings.Repeat("2", 56), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	outputs := []store.Document{{"transaction_id": hash, "output_index": 0, "address": buyer, "value": store.Document{"coins": "2000000", "assets": store.Document{p + ".41": "1", p + ".42": "1"}}, "created_at": store.Document{"slot_no": 200, "header_hash": strings.Repeat("e", 64)}}}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 30000}}), nil
		}
		if r.URL.Host != "kupo.fixture" {
			t.Errorf("optional provider used unexpectedly %s", r.URL.Host)
			return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if strings.Contains(r.URL.Path, hash) {
			return upstreamJSON(outputs), nil
		}
		return upstreamJSON(spent), nil
	}))}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','market-fixture','{"createdSlot":1,"spentSlot":1}')`); err != nil {
		t.Fatal(err)
	}
	parent := Work{Kind: "market-window", Address: "market-fixture", Venue: "aggro", Stream: "spent"}
	if err = e.Process(ctx, claimWork(t, e, parent)); err != nil {
		t.Fatal(err)
	}
	item, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || item == nil {
		t.Fatalf("market child %v %v", item, err)
	}
	if err = e.Process(ctx, item); err != nil {
		t.Fatalf("Kupo-only spend reconciliation: %v", err)
	}
	var sales, listings, completed int
	var cursor int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM listings),(SELECT count(*) FROM work_windows WHERE pipeline='market' AND completed_at IS NOT NULL), (body->>'spentSlot')::bigint FROM discover_addresses WHERE address='market-fixture'`).Scan(&sales, &listings, &completed, &cursor); err != nil {
		t.Fatal(err)
	}
	if sales != 0 || listings != 0 || completed != 1 || cursor != 30000-StabilitySlots {
		t.Fatalf("cold multi-spend state: sales=%d listings=%d windows=%d cursor=%d", sales, listings, completed, cursor)
	}
	events, err := e.DB.Activity(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	saleUnits := map[string]bool{}
	for _, event := range events {
		if event["kind"] == "unlist" {
			saleUnits[store.String(event, "unit")] = true
		}
	}
	if !saleUnits[p+"41"] || !saleUnits[p+"42"] {
		t.Errorf("unverified spend lost a spent NFT: %s", store.JSON(events))
	}
}

func TestStableTipCompletionPrunesVanishedAssetsAndWaitsForPendingItems(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "pending"}[pending], func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			stable := int64(10000) - StabilitySlots
			seedCollection(t, e, p, 1, stable)
			for _, name := range []string{"41", "42"} {
				if err := store.UpsertAsset(ctx, e.DB.Pool, store.Document{"unit": p + name, "policyId": p, "assetName": name, "quantity": "1", "name": name, "image": "https://example.com/" + name, "complete": true, "createdAtSlot": 100, "fetchedAt": int64(100)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, p) }); err != nil {
				t.Fatal(err)
			}
			if pending {
				if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body) VALUES('unfinished','chain',$1,1,1,100,1,'{}')`, p); err != nil {
					t.Fatal(err)
				}
			}
			live := marketMatch(t, "41", 0, strings.Repeat("b", 64))
			live.Spent = nil
			e.Provider.Config.KupoURL = "https://kupo.fixture"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			e.Provider.Config.KoiosURL = "https://koios.fixture"
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "ogmios.fixture":
					return upstreamJSON(store.Document{"result": store.Document{"slot": 10000}}), nil
				case "kupo.fixture":
					if !r.URL.Query().Has("unspent") {
						t.Error("live catalog reconciliation omitted unspent Kupo predicate")
					}
					return upstreamJSON([]provider.Match{live}), nil
				case "koios.fixture":
					return upstreamJSON([]store.Document{{"script_hash": p, "value": store.Document{"type": "before", "slot": 5000}}}), nil
				}
				t.Errorf("unexpected upstream %s", r.URL)
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
			}))}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
				t.Fatal(err)
			}
			row, err := e.DB.Collection(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if pending {
				if row["assetsComplete"] == true {
					t.Fatalf("pending current-epoch item marked collection complete %s", store.JSON(row))
				}
				return
			}
			if row["assetsComplete"] != true {
				t.Errorf("stable-tip policy not complete %s", store.JSON(row))
			}
			vanished, err := e.DB.Asset(ctx, p+"42")
			if err != nil || vanished != nil {
				t.Errorf("vanished asset not pruned %s error=%v", store.JSON(vanished), err)
			}
			if store.Number(row, "nftCount") != 1 {
				t.Errorf("pruning did not refresh collection NFT count %s", store.JSON(row))
			}
		})
	}
}

func checkSpendRepost(t *testing.T, successorSpent bool) {
	t.Helper()
	e := integrationEngine(t)
	installFixtureMarketRelease(e)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	hash := strings.Repeat("b", 64)
	seedCollection(t, e, p, 1, 100)
	e.Venues = []Venue{{Venue: "aggro", Address: "market-fixture"}}
	e.Provider.Config.KupoURL = "https://kupo.fixture"
	old := marketMatch(t, "41", 0, hash)
	next := marketMatch(t, "41", 0, hash)
	next.TxHash = hash
	next.Spent = nil
	if successorSpent {
		later := marketMatch(t, "41", 0, strings.Repeat("f", 64))
		next.Spent = later.Spent
		next.Spent.Slot = 300
	}
	next.Created.Slot = 200
	datum, err := cardano.Datum(next.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, ok := cardano.Constr(datum)
	if !ok {
		t.Fatal("invalid fixture datum")
	}
	fields[3] = uint64(11000000)
	encoded, err := cardano.Encode(datum)
	if err != nil {
		t.Fatal(err)
	}
	next.Datum = hex.EncodeToString(encoded)
	listing, _, err := e.decoded(ctx, old, "aggro")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.UpsertListing(ctx, e.DB.Pool, listing, "fixture"); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, hash) {
			return upstreamJSON([]provider.Match{next}), nil
		}
		return upstreamJSON([]provider.Match{old}), nil
	}))}
	if err = e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", TxHash: hash, Match: &old, Venue: "aggro", Address: "market-fixture"})); err != nil {
		t.Fatal(err)
	}
	rows, err := e.DB.Documents(ctx, "SELECT body FROM listings WHERE chain='cardano' AND unit=$1", p+"41")
	if err != nil {
		t.Fatal(err)
	}
	if successorSpent {
		if len(rows) != 0 {
			t.Fatalf("historic spent successor resurrected: %s", store.JSON(rows))
		}
	} else if len(rows) != 1 || store.String(rows[0], "priceLovelace") != "11000000" || store.String(mapOf(rows[0]["utxo"]), "txHash") != hash {
		t.Fatalf("repost book disappeared or stayed stale: %s", store.JSON(rows))
	}
	var sales int
	if err = e.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM sales").Scan(&sales); err != nil || sales != 0 {
		t.Fatalf("price update became sale count=%d error=%v", sales, err)
	}
}

func TestSpendRepostUpdatesTheBookInTheSameCommit(t *testing.T)   { checkSpendRepost(t, false) }
func TestHistoricallySpentSuccessorIsNotResurrected(t *testing.T) { checkSpendRepost(t, true) }
