package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func foreignResyncOffer(t *testing.T, profile string) (provider.Match, string) {
	t.Helper()
	m := marketMatch(t, "41", 0, "")
	m.Spent, m.Value.Assets, m.Value.Coins = nil, nil, "100000000"
	venue := "jpg-v2"
	if profile == "jpg-v2-swap-inline" || profile == "jpg-v2-swap-hash" {
		m.Address = "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh"
		expected := map[cbor.ByteString]any{cbor.ByteString(bytes.Repeat([]byte{0xaa}, 28)): cbor.Tag{Number: 121, Content: []any{uint64(1), map[cbor.ByteString]any{}}}}
		m.Datum = jpgPairDatum(t, 0x11, jpgPairPayout(foreignEvidenceAddress(0x11), expected), jpgPairPayout(foreignEvidenceAddress(0x33), jpgPairExpectedADA(5_000_000)))
		m.DatumType = "inline"
		if profile == "jpg-v2-swap-hash" {
			m.DatumType, m.DatumHash = "hash", testDatumHash(t, m.Datum)
		}
	} else if profile == "jpg-legacy-offers" {
		_, m, _, _ = legacySettlementContext(t, profile, "collection", false)
		m.Spent = nil
		m.Created = &provider.Point{Slot: 100, Hash: strings.Repeat("d", 64)}
	} else {
		var fixture struct {
			Witnesses []struct {
				Kind, DatumHash, DatumCBOR string
				Input                      cardano.UTxO
			}
		}
		raw, err := os.ReadFile("../cardano/testdata/jab-mainnet-witnesses.json")
		if err != nil || json.Unmarshal(raw, &fixture) != nil {
			t.Fatal("JOB original offer fixture missing", err)
		}
		found := false
		for _, witness := range fixture.Witnesses {
			if witness.Kind == "offer" {
				witness.Input.Datum, witness.Input.DatumHash, witness.Input.DatumType = witness.DatumCBOR, witness.DatumHash, "hash"
				m = legacySettlementMatch(witness.Input)
				m.Created = &provider.Point{Slot: 100, Hash: strings.Repeat("d", 64)}
				found = true
				break
			}
		}
		if !found {
			t.Fatal("JOB offer fixture absent")
		}
		venue = "jamonbread"
	}
	return m, venue
}

func TestPolicyResyncHydratesADAOnlyForeignOffersWithinItsWindow(t *testing.T) {
	for _, profile := range []string{"jpg-v2-swap-inline", "jpg-v2-swap-hash", "jpg-legacy-offers", "jab-offer"} {
		t.Run(profile, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			valid, venue := foreignResyncOffer(t, profile)
			order, err := cardano.DecodeForeignOrder(valid.UTxO(), "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			policy := order.Policy
			e.Venues = []Venue{{Venue: venue, Address: valid.Address}}
			e.Provider.Config.KupoURL, e.Provider.Config.OgmiosURL = "https://kupo.fixture", "https://ogmios.fixture"
			seedResyncGeneration(t, e, policy, 1)
			original := valid.Datum.(string)
			other, bad := valid, valid
			other.Index, other.Datum = valid.Index+1, strings.ReplaceAll(original, policy, strings.Repeat("ff", 28))
			bad.Index, bad.Datum = valid.Index+2, "d87980"
			rawDatums := map[string]string{}
			rows := []provider.Match{valid, other, bad}
			for index := range rows {
				if rows[index].DatumType == "hash" {
					rows[index].DatumHash = testDatumHash(t, rows[index].Datum)
					rawDatums[rows[index].DatumHash] = rows[index].Datum.(string)
					rows[index].Datum = nil
				}
			}
			queries, datumQueries := 0, 0
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "ogmios.fixture" {
					return upstreamJSON(store.Document{"result": store.Document{"slot": 5000}}), nil
				}
				if strings.HasPrefix(req.URL.Path, "/datums/") {
					datumQueries++
					return upstreamJSON(store.Document{"datum": rawDatums[strings.TrimPrefix(req.URL.Path, "/datums/")]}), nil
				}
				if req.URL.Query().Has("unspent") {
					return upstreamJSON([]provider.Match{rows[0]}), nil
				}
				if strings.HasSuffix(req.URL.Path, valid.Address) && !req.URL.Query().Has("spent") {
					queries++
					if req.URL.Query().Get("created_after") == "" || req.URL.Query().Get("created_before") == "" {
						t.Fatal("foreign offer recovery widened beyond its bounded window")
					}
					return upstreamJSON(rows), nil
				}
				return upstreamJSON([]provider.Match{}), nil
			}), 5000)}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "sync-market-policy", Policy: policy, Epoch: 1})); err != nil {
				t.Fatal(err)
			}
			steps := 0
			for ; steps < 64; steps++ {
				progress := false
				for _, name := range []string{"market-indexer", "market-indexer-item"} {
					job, err := e.Queue.Claim(ctx, name)
					if err != nil {
						t.Fatal(err)
					}
					if job != nil {
						progress = true
						if err = e.Process(ctx, job); err != nil {
							t.Fatal(err)
						}
					}
				}
				if !progress {
					break
				}
			}
			var offers, rejected, otherPolicy int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM offers),(SELECT count(*) FROM index_sync_failures WHERE reason='unsupported_market_output'),(SELECT count(*) FROM offers WHERE policy_id<>$1)`, policy).Scan(&offers, &rejected, &otherPolicy); err != nil || offers != 1 || rejected != 1 || otherPolicy != 0 || queries == 0 || steps >= 64 || (valid.DatumType == "hash" && datumQueries != 3) {
				t.Fatal("bounded resync omitted or cross-admitted ADA foreign offers", offers, rejected, otherPolicy, queries, datumQueries, steps, err)
			}
		})
	}
}

func TestForeignOfferWindowCandidateRejectsOpaqueAndOtherRoles(t *testing.T) {
	for _, address := range []string{"unknown", cardano.JPGMarketplaceAddress, "addr1w8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7eg0fcr8k", "addr1wyu8w45g3uqpdk7d7ksaw7qk4j58uenqqgr4eu3zrfsje0cu7alse"} {
		if foreignOfferWindowCandidate(provider.Match{Address: address}, "jpg-v2", "mainnet") {
			t.Fatal("opaque, dependency or ask-only profile acquired offer hydration", address)
		}
	}
}
