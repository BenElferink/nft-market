package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func TestAggroOfferAdmissionAcrossIngestionAndRepair(t *testing.T) {
	for _, path := range []string{"window", "detached-repair", "produced", "produced-external"} {
		t.Run(path, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			r := privateMarketRelease(t)
			e.Provider.Config.Public.Release = r
			e.Provider.Config.KupoURL = "https://kupo.fixture"
			p, hash := strings.Repeat("a", 56), strings.Repeat("b", 64)
			old := marketMatch(t, "41", 0, hash)
			old.Address = r.Scripts["ask"].Address
			inputVenue := "aggro"
			if path == "produced-external" {
				inputVenue, old.Address = "jpg-v3", "addr1w8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7eg0fcr8k"
				ownerAddress := cbor.Tag{Number: 121, Content: []any{cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28)}}, cbor.Tag{Number: 122, Content: []any{}}}}
				old.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{[]any{cbor.Tag{Number: 121, Content: []any{ownerAddress, uint64(10000000)}}}, bytes.Repeat([]byte{0x11}, 28)}})
				old.DatumType = "inline"
				old.DatumHash = ""
				e.Venues = []Venue{{Venue: inputVenue, Address: old.Address}}
			}
			valid := old
			valid.Address, valid.TxHash, valid.Spent = r.Scripts["bid"].Address, hash, nil
			valid.Value.Coins, valid.Value.Assets = "70000000", nil
			valid.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x22}, 28), uint64(70000000), cbor.Tag{Number: 122, Content: []any{bytes.Repeat([]byte{0xaa}, 28)}}, cbor.Tag{Number: 122, Content: []any{}}}})
			rows := []provider.Match{valid}
			for i, kind := range []string{"underfunded", "overfunded", "token", "wrong-script", "hash"} {
				bad := valid
				bad.Index = uint32(i + 1)
				switch kind {
				case "underfunded":
					bad.Value.Coins = "2000000"
				case "overfunded":
					bad.Value.Coins = "70000001"
				case "token":
					bad.Value.Assets = map[string]json.Number{p + ".41": "1"}
				case "wrong-script":
					bad.Address = r.Scripts["ask"].Address
				case "hash":
					bad.Datum, bad.DatumType, bad.DatumHash = nil, "hash", strings.Repeat("f", 64)
				}
				rows = append(rows, bad)
			}
			// Model a formerly admitted invalid row with a higher bid. A new
			// rejection must remove it and repair the collection quote atomically.
			seed := store.Document{"id": "aggro-offer:" + rows[1].UTxO().Ref.String(), "policyId": p, "kind": "collection", "amountLovelace": "90000000", "utxo": rows[1].UTxO().Ref}
			if err := store.UpsertOffer(ctx, e.DB.Pool, seed, ""); err != nil {
				t.Fatal(err)
			}
			if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
				t.Fatal(err)
			}
			datumRequests := 0
			e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(req *http.Request) (*http.Response, error) {
				if strings.HasPrefix(req.URL.Path, "/datums/") {
					datumRequests++
					return upstreamJSON(nil), nil
				}
				if strings.HasPrefix(path, "produced") {
					if strings.Contains(req.URL.Path, "*@"+hash) {
						return upstreamJSON(rows), nil
					}
					if strings.HasSuffix(req.URL.Path, old.Address) {
						return upstreamJSON([]provider.Match{old}), nil
					}
					return upstreamJSON([]provider.Match{}), nil
				}
				return upstreamJSON(rows), nil
			})}
			if strings.HasPrefix(path, "produced") {
				w := Work{Kind: "spend-tx", Venue: inputVenue, Address: old.Address, Match: &old, TxHash: hash}
				if err := e.Process(ctx, claimWork(t, e, w)); err != nil {
					t.Fatal(err)
				}
			} else {
				window := ""
				if path == "window" {
					window = "admission-window"
					parent := Work{Kind: "market-window", Venue: "aggro", Address: valid.Address, Stream: "created", Window: window, End: 200}
					if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body) VALUES($1,'market',$2,1,200,$3,$4::jsonb)`, window, valid.Address, len(rows), store.JSON(parent)); err != nil {
						t.Fatal(err)
					}
				}
				for i := range rows {
					w := Work{Kind: "scan-output", Venue: "aggro", Address: rows[i].Address, Match: &rows[i], Window: window}
					if window != "" {
						w.Item = rows[i].UTxO().Ref.String()
					}
					if err := e.Process(ctx, claimWork(t, e, w)); err != nil {
						t.Fatal(err)
					}
				}
				if window != "" {
					var pending, receipts int
					if err := e.DB.Pool.QueryRow(ctx, `SELECT pending,(SELECT count(*) FROM window_completions WHERE window_id=$1) FROM work_windows WHERE id=$1`, window).Scan(&pending, &receipts); err != nil || pending != 0 || receipts != len(rows) {
						t.Fatalf("rejected child blocked window: %d %d %v", pending, receipts, err)
					}
				}
			}
			var offers, rejected, sales int
			var best, amount string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM offers),(SELECT count(*) FROM index_sync_failures WHERE reason='unsupported_market_output'),(SELECT count(*) FROM sales),(SELECT best_bid_lovelace FROM collections WHERE policy_id=$1),(SELECT amount_lovelace FROM offers LIMIT 1)`, p).Scan(&offers, &rejected, &sales, &best, &amount); err != nil || offers != 1 || rejected != 5 || sales != 0 || best != "70000000" || amount != "70000000" {
				t.Fatalf("unbacked liquidity: offers=%d rejected=%d sales=%d best=%s amount=%s err=%v", offers, rejected, sales, best, amount, err)
			}
			if datumRequests != 0 {
				t.Fatal("permanently unsupported Bid hash was hydrated/retried")
			}
			if err := e.DB.RefreshHome(ctx); err != nil {
				t.Fatal(err)
			}
			home, err := e.DB.Home(ctx)
			if err != nil || store.String(home, "offerTvlLovelace") != "70000000" {
				t.Fatalf("invalid TVL: %v %v", home, err)
			}
		})
	}
}

func TestPolicyResyncRebuildsAndRejectsADAOnlyBids(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	r := privateMarketRelease(t)
	e.Provider.Config.Public.Release = r
	e.Provider.Config.KupoURL, e.Provider.Config.OgmiosURL = "https://kupo.fixture", "https://ogmios.fixture"
	p := strings.Repeat("a", 56)
	seedResyncGeneration(t, e, p, 1)
	valid := marketMatch(t, "41", 0, "")
	valid.Address, valid.Spent = r.Scripts["bid"].Address, nil
	valid.Value.Coins, valid.Value.Assets = "70000000", nil
	makeDatum := func(policy byte) string {
		return cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x22}, 28), uint64(70000000), cbor.Tag{Number: 122, Content: []any{bytes.Repeat([]byte{policy}, 28)}}, cbor.Tag{Number: 122, Content: []any{}}}})
	}
	valid.Datum = makeDatum(0xaa)
	bad := valid
	bad.Index, bad.Value.Coins = 1, "2000000"
	other := valid
	other.Index, other.Datum = 2, makeDatum(0xbb)
	unknown := other
	unknown.Index, unknown.Datum, unknown.DatumHash = 3, nil, testDatumHash(t, other.Datum)
	if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertOffer(ctx, e.DB.Pool, store.Document{"id": "aggro-offer:" + bad.UTxO().Ref.String(), "policyId": p, "kind": "collection", "amountLovelace": "90000000", "utxo": bad.UTxO().Ref}, ""); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 5000}}), nil
		}
		if strings.HasPrefix(req.URL.Path, "/datums/") {
			return upstreamJSON(store.Document{"datum": other.Datum}), nil
		}
		if req.URL.Query().Has("unspent") {
			return upstreamJSON([]provider.Match{valid}), nil
		}
		if strings.HasSuffix(req.URL.Path, valid.Address) && !req.URL.Query().Has("spent") {
			return upstreamJSON([]provider.Match{valid, bad, other, unknown}), nil
		}
		return upstreamJSON([]provider.Match{}), nil
	}), 5000)}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "sync-market-policy", Policy: p, Epoch: 1})); err != nil {
		t.Fatal(err)
	}
	steps := 0
	for ; steps < 64; steps++ {
		progress := false
		for _, name := range []string{"market-indexer", "market-indexer-item"} {
			j, err := e.Queue.Claim(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			if j == nil {
				continue
			}
			progress = true
			if err = e.Process(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		if !progress {
			break
		}
	}
	var count, rejects, foreign int
	var best, status string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM offers),(SELECT count(*) FROM index_sync_failures WHERE reason='unsupported_market_output'),(SELECT count(*) FROM offers WHERE policy_id<>$1),best_bid_lovelace,body->>'marketSyncStatus' FROM collections WHERE policy_id=$1`, p).Scan(&count, &rejects, &foreign, &best, &status); err != nil || count != 1 || rejects != 1 || foreign != 0 || best != "70000000" || status != "complete" || steps >= 64 {
		t.Fatalf("policy resync omitted ADA bids: count=%d rejects=%d foreign=%d best=%s status=%s steps=%d err=%v", count, rejects, foreign, best, status, steps, err)
	}
}
