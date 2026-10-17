package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func privateMarketRelease(t *testing.T) *config.Release {
	t.Helper()
	b, err := os.ReadFile("../../../packages/tx/test-fixtures/releases.json")
	if err != nil {
		t.Fatal(err)
	}
	var releases map[string]config.Release
	if err = json.Unmarshal(b, &releases); err != nil {
		t.Fatal(err)
	}
	r := releases["mainnet"]
	if err = cardano.VerifyRelease(&r); err != nil {
		t.Fatal(err)
	}
	return &r
}

func cborHex(t *testing.T, v any) string {
	t.Helper()
	b, err := cardano.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func taggedMatch(t *testing.T, spent provider.Match, index uint32, role uint64, address, coins string, assets map[string]json.Number) provider.Match {
	t.Helper()
	hash, _ := hex.DecodeString(spent.TxHash)
	out := spent
	out.TxHash, out.Index, out.Address, out.Spent = spent.Spent.TxHash, index, address, nil
	out.Value.Coins, out.Value.Assets = json.Number(coins), assets
	out.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{cbor.Tag{Number: 121, Content: []any{hash, uint64(spent.Index)}}, cbor.Tag{Number: 121 + role, Content: []any{}}}})
	if role == 5 {
		out.Datum = cborHex(t, cbor.Tag{Number: 123, Content: []any{}})
	}
	out.DatumType = "inline"
	out.Created = &provider.Point{Slot: spent.Spent.Slot, Hash: spent.Spent.Hash}
	return out
}

func TestConfirmedMarketSettlementGatesSalesAndRollups(t *testing.T) {
	for _, scenario := range []string{"buy", "overpaid-buy", "unused-duplicate-tags", "cancel-forged-tags", "missing-redeemer", "wrong-script", "underpaid", "wrong-buyer", "duplicate-tag", "provider-datum-failure", "bid-accept", "bid-cancel-unrelated-nft", "royalty-buy", "changed-registry-buy"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			r := privateMarketRelease(t)
			e.Provider.Config.Public.Release = r
			e.Provider.Config.KupoURL = "https://kupo.fixture"
			p, hash := strings.Repeat("a", 56), strings.Repeat("b", 64)
			old := marketMatch(t, "41", 0, hash)
			old.Address = r.Scripts["ask"].Address
			buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
			seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
			old.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 123, Content: []any{bytes.Repeat([]byte{0x22}, 28), cbor.Tag{Number: 122, Content: []any{}}}})
			outputs := []provider.Match{
				taggedMatch(t, old, 0, 0, seller, "12000000", nil),
				taggedMatch(t, old, 1, 3, buyer, "2000000", map[string]json.Number{p + ".41": "1"}),
				taggedMatch(t, old, 2, 5, r.ServiceAddress, "2000000", nil),
			}
			want := 0
			switch scenario {
			case "unused-duplicate-tags":
				for i, role := range []uint64{2, 2, 4, 4, 1, 1} {
					outputs = append(outputs, taggedMatch(t, old, uint32(i+3), role, seller, "2000000", nil))
				}
				want = 1
			case "royalty-buy", "changed-registry-buy":
				outputs[0].Value.Coins = "11500000"
				royalty, _ := cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
				outputs = append(outputs, taggedMatch(t, old, 3, 1, royalty, "500000", nil))
				if scenario == "changed-registry-buy" {
					if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
						t.Fatal(err)
					}
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET royalty_bps=9999,owner_address=$2 WHERE policy_id=$1`, p, seller); err != nil {
						t.Fatal(err)
					}
				}
				want = 1
			case "buy":
				want = 1
			case "overpaid-buy":
				outputs[0].Value.Coins = "13000000"
				want = 1
			case "cancel-forged-tags":
				old.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
			case "missing-redeemer":
				old.Spent.Redeemer = ""
			case "wrong-script":
				e.Venues = []Venue{{Venue: "aggro", Address: "unapproved-fixture"}}
				old.Address = "unapproved-fixture"
			case "underpaid":
				outputs[0].Value.Coins = "11999999"
			case "wrong-buyer":
				outputs[1].Address = seller
			case "duplicate-tag":
				duplicate := outputs[0]
				duplicate.Index = 3
				outputs = append(outputs, duplicate)
			case "provider-datum-failure":
				outputs[0].Datum = nil
				outputs[0].DatumHash = strings.Repeat("f", 64)
			case "bid-accept", "bid-cancel-unrelated-nft":
				old.Address = r.Scripts["bid"].Address
				policy, _ := hex.DecodeString(p)
				old.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x22}, 28), uint64(10000000), cbor.Tag{Number: 121, Content: []any{policy, []byte{0x41}}}, cbor.Tag{Number: 122, Content: []any{}}}})
				old.Value.Assets = nil
				old.Value.Coins = "10000000"
				old.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 123, Content: []any{}})
				outputs[0] = taggedMatch(t, old, 0, 4, seller, "10000000", nil)
				if scenario == "bid-accept" {
					want = 1
				} else {
					old.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
				}
			}
			poison := old
			poison.Index = 7
			poison.Datum = "ff"
			spent := []provider.Match{old, poison}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
				if strings.HasPrefix(req.URL.Path, "/datums/") {
					return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
				}
				if strings.Contains(req.URL.Path, hash) {
					return upstreamJSON(outputs), nil
				}
				if strings.HasSuffix(req.URL.Path, old.Address) {
					return upstreamJSON(spent), nil
				}
				return upstreamJSON([]provider.Match{}), nil
			}))}
			j := claimWork(t, e, Work{Kind: "spend-tx", TxHash: hash, Match: &old, Venue: "aggro", Address: old.Address})
			if err := e.Process(ctx, j); err != nil {
				if scenario == "provider-datum-failure" {
					var sales int
					e.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM sales").Scan(&sales)
					if sales != 0 {
						t.Fatal("provider failure created sale")
					}
					return
				}
				t.Fatal(err)
			} else if scenario == "provider-datum-failure" {
				t.Fatal("provider failure did not retry")
			}
			var sales int
			if err := e.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM sales").Scan(&sales); err != nil || sales != want {
				t.Fatalf("sales=%d want=%d error=%v", sales, want, err)
			}
			row, err := e.DB.Collection(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if want == 1 {
				if store.String(row, "volumeLovelace") != "10000000" {
					t.Fatalf("verified price lost %s", store.JSON(row))
				}
			} else if row != nil && store.String(row, "volumeLovelace") != "0" {
				t.Fatalf("cancellation fabricated volume %s", store.JSON(row))
			}
			var tombstones, rejects int
			wantRejects := 1
			if scenario == "wrong-script" {
				wantRejects = 2 // Both the otherwise valid Ask and poison are unsupported here.
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM spent_market_outputs),(SELECT count(*) FROM index_sync_failures WHERE reason='unsupported_market_output')`).Scan(&tombstones, &rejects); err != nil || tombstones != 2 || rejects != wantRejects {
				t.Fatalf("bad sibling stalled reconciliation: %d %d %v", tombstones, rejects, err)
			}
		})
	}
}

func TestRegistryOutputRejectsUnauthenticatedOriginalAndLivePolicy(t *testing.T) {
	for _, scenario := range []string{"no-token", "no-token-unresolved-hash", "wrong-live-policy", "provider-outage"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			r := privateMarketRelease(t)
			e.Provider.Config.Public.Release = r
			e.Provider.Config.KupoURL = "https://kupo.fixture"
			p := strings.Repeat("a", 56)
			policy, _ := hex.DecodeString(p)
			datum := func(policy []byte) string {
				return cborHex(t, cbor.Tag{Number: 121, Content: []any{policy, bytes.Repeat([]byte{0x11}, 28), uint64(500), bytes.Repeat([]byte{0x22}, 32), cbor.Tag{Number: 122, Content: []any{}}, cbor.Tag{Number: 122, Content: []any{}}}})
			}
			original := marketMatch(t, "41", 0, "")
			original.Spent = nil
			original.Address = r.Scripts["registry"].Address
			original.Datum = datum(policy)
			unit := r.Scripts["registry"].Hash + p
			original.Value.Assets = map[string]json.Number{unit: "1"}
			if scenario == "no-token" || scenario == "no-token-unresolved-hash" {
				original.Value.Assets = nil
			}
			if scenario == "no-token-unresolved-hash" {
				original.Datum = nil
				original.DatumHash = strings.Repeat("d", 64)
			}
			live := original
			if scenario == "wrong-live-policy" {
				live.Datum = datum(bytes.Repeat([]byte{0xbb}, 28))
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(*http.Request) (*http.Response, error) {
				if scenario == "no-token-unresolved-hash" {
					t.Fatal("unauthenticated output fetched unknown datum")
				}
				if scenario == "provider-outage" {
					return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
				}
				return upstreamJSON([]provider.Match{live}), nil
			}))}
			j := claimWork(t, e, Work{Kind: "scan-output", Venue: "aggro", Address: original.Address, Match: &original})
			err := e.Process(ctx, j)
			if scenario == "provider-outage" {
				if err == nil {
					t.Fatal("provider error terminally skipped")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var collections, rejections int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM collections),(SELECT count(*) FROM index_sync_failures WHERE reason='unauthenticated_registry_output')`).Scan(&collections, &rejections); err != nil || collections != 0 || rejections != 1 {
				t.Fatalf("registry mismatch mutated collection: %d %d %v", collections, rejections, err)
			}
		})
	}
}

func TestExternalSaleRequiresPinnedBuyAndActualPayment(t *testing.T) {
	for _, scenario := range []string{"paid-buy", "cancel", "underpaid", "unknown-redeemer", "unapproved-address"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			m := marketMatch(t, "41", 0, strings.Repeat("b", 64))
			p := strings.Repeat("a", 56)
			policy, _ := hex.DecodeString(p)
			m.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), uint64(10000000), policy, []byte{0x41}}})
			m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
			e.Venues = []Venue{{Venue: "flipr", Address: m.Address}}
			seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
			buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
			outputs := []provider.Match{taggedMatch(t, m, 0, 0, seller, "10000000", nil), taggedMatch(t, m, 1, 3, buyer, "2000000", map[string]json.Number{p + ".41": "1"})}
			switch scenario {
			case "cancel":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
			case "underpaid":
				outputs[0].Value.Coins = "9999999"
			case "unknown-redeemer":
				m.Spent.Redeemer = ""
			case "unapproved-address":
				m.Address = "other-market"
			}
			proof, err := e.spendEvidence(ctx, m, "flipr", outputs)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "paid-buy" {
				if proof.Action != "buy" || proof.Unit != p+"41" {
					t.Fatalf("valid external sale lost %+v", proof)
				}
			} else if proof.Action != "" {
				t.Fatalf("unproven external sale accepted %+v", proof)
			}
		})
	}
}

// This evidence-only regression does not need PostgreSQL: the same unique fee
// marker must authenticate both fills, while each fill retains its own roles.
func TestSharedTransactionServiceMarkerPreservesIndependentSaleRoles(t *testing.T) {
	release := privateMarketRelease(t)
	engine := &Engine{Provider: &provider.Client{Config: config.Config{Public: config.Public{Network: "mainnet", Release: release}}}}
	buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	first := marketMatch(t, "41", 0, strings.Repeat("b", 64))
	second := marketMatch(t, "42", 1, strings.Repeat("b", 64))
	for _, input := range []*provider.Match{&first, &second} {
		input.Address = release.Scripts["ask"].Address
		input.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 123, Content: []any{bytes.Repeat([]byte{0x22}, 28), cbor.Tag{Number: 122, Content: []any{}}}})
	}
	service := taggedMatch(t, first, 4, 5, release.ServiceAddress, "2000000", nil)
	outputs := []provider.Match{
		taggedMatch(t, first, 0, 0, seller, "12000000", nil),
		taggedMatch(t, first, 1, 3, buyer, "2000000", map[string]json.Number{strings.Repeat("a", 56) + ".41": "1"}),
		taggedMatch(t, second, 2, 0, seller, "12000000", nil),
		taggedMatch(t, second, 3, 3, buyer, "2000000", map[string]json.Number{strings.Repeat("a", 56) + ".42": "1"}),
		service,
	}
	for _, scenario := range []string{"shared", "missing", "duplicate", "wrong-key", "underpaid", "legacy", "seller-marker", "nft-marker", "seller-role-reuse"} {
		t.Run(scenario, func(t *testing.T) {
			changed := append([]provider.Match(nil), outputs...)
			wantFirst, wantSecond := true, true
			switch scenario {
			case "missing":
				changed = changed[:4]
				wantFirst, wantSecond = false, false
			case "duplicate":
				duplicate := service
				duplicate.Index = 5
				changed = append(changed, duplicate)
				wantFirst, wantSecond = false, false
			case "wrong-key":
				changed[4].Address = buyer
				wantFirst, wantSecond = false, false
			case "underpaid":
				changed[4].Value.Coins = "1999999"
				wantFirst, wantSecond = false, false
			case "legacy":
				hash, _ := hex.DecodeString(first.TxHash)
				changed[4].Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{cbor.Tag{Number: 121, Content: []any{hash, uint64(first.Index)}}, cbor.Tag{Number: 126, Content: []any{}}}})
				wantFirst, wantSecond = false, false
			case "seller-marker":
				changed[0].Datum = service.Datum
				changed = changed[:4]
				changed[0].Address = release.ServiceAddress
				wantFirst, wantSecond = false, true
			case "nft-marker":
				changed[1].Datum = service.Datum
				changed = changed[:4]
				changed[1].Address = release.ServiceAddress
				wantFirst, wantSecond = false, true
			case "seller-role-reuse":
				changed[2].Datum = changed[0].Datum
				wantFirst, wantSecond = false, false
			}
			for i, input := range []provider.Match{first, second} {
				proof, err := engine.spendEvidence(context.Background(), input, "aggro", changed)
				want := wantFirst
				if i == 1 {
					want = wantSecond
				}
				if err != nil || (proof.Action == "buy") != want {
					t.Fatalf("sale%d=%+v error=%v want=%v", i, proof, err, want)
				}
			}
		})
	}
}

// Accounting consumes successful canonical spending evidence. The pinned new
// script enforces authorization; accounting must retain zero/one-fee sales while
// still requiring independent seller/NFT roles. Legacy behavior is tested above.
func TestHolderReleaseZeroOneFeesPreserveSaleAccounting(t *testing.T) {
	raw, err := os.ReadFile("../../../packages/tx/test-fixtures/holder-releases.json")
	if err != nil {
		t.Fatal(err)
	}
	var releases map[string]config.Release
	if err = json.Unmarshal(raw, &releases); err != nil {
		t.Fatal(err)
	}
	release := releases["mainnet"]
	if err = cardano.VerifyRelease(&release); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{Provider: &provider.Client{Config: config.Config{Public: config.Public{Network: "mainnet", Release: &release}}}}
	buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	input := marketMatch(t, "41", 0, strings.Repeat("b", 64))
	input.Address = release.Scripts["ask"].Address
	input.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 123, Content: []any{bytes.Repeat([]byte{0x22}, 28), cbor.Tag{Number: 122, Content: []any{}}}})
	for _, mode := range []string{"zero", "one", "duplicate-service", "wrong-service", "under-one", "missing-seller", "missing-nft"} {
		t.Run(mode, func(t *testing.T) {
			outputs := []provider.Match{taggedMatch(t, input, 0, 0, seller, "12000000", nil), taggedMatch(t, input, 1, 3, buyer, "2000000", map[string]json.Number{strings.Repeat("a", 56) + ".41": "1"})}
			if mode != "zero" && mode != "missing-seller" && mode != "missing-nft" {
				outputs = append(outputs, taggedMatch(t, input, 2, 5, release.ServiceAddress, "1000000", nil))
			}
			switch mode {
			case "duplicate-service":
				extra := outputs[2]
				extra.Index = 3
				outputs = append(outputs, extra)
			case "wrong-service":
				outputs[2].Address = buyer
			case "under-one":
				outputs[2].Value.Coins = "999999"
			case "missing-seller":
				outputs = outputs[1:]
			case "missing-nft":
				outputs = outputs[:1]
			}
			got, e := engine.spendEvidence(context.Background(), input, "aggro", outputs)
			want := mode == "zero" || mode == "one"
			if e != nil || (got.Action == "buy") != want {
				t.Fatalf("mode=%s evidence=%+v err=%v", mode, got, e)
			}
		})
	}
}
