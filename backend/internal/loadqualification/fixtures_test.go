package loadqualification

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestFixedFixturesBoundDistributionWalletsAndLexicalIdentity(t *testing.T) {
	for _, name := range []Fixture{SmokeFixture, VolumeFixture, SkewedFixture} {
		t.Run(string(name), func(t *testing.T) {
			spec, err := specification(name)
			if err != nil {
				t.Fatal(err)
			}
			wallets, err := spec.walletsForFixture()
			if err != nil || len(wallets) != spec.wallets {
				t.Fatal("deterministic wallets unavailable")
			}
			policies, owners, venues, names := map[string]int{}, map[string]int{}, map[string]int{}, map[string]bool{}
			last := ""
			for i := 0; i < spec.rows; i++ {
				v := spec.identity(i, wallets)
				if v.ID <= last || names[v.Name] || len(v.Policy) != 56 || v.Unit != v.Policy+v.AssetName || v.Quantity != "1" || v.Price != "9007199254740993" || !knownVenue(v.Venue) {
					t.Fatal("fixture identity/sort/precision differs", i)
				}
				if _, err := cardano.Address(v.Seller, "mainnet", false); err != nil {
					t.Fatal("fixture owner is not a valid synthetic address")
				}
				last = v.ID
				names[v.Name] = true
				policies[v.Policy]++
				owners[v.Seller]++
				venues[v.Venue]++
			}
			if len(policies) != spec.policies || len(owners) != spec.wallets || len(venues) != 4 || len(names) != spec.rows {
				t.Fatal("fixed distribution dimensions differ")
			}
			for _, n := range owners {
				if n > 64 || n != spec.rows/spec.wallets {
					t.Fatal("wallet response grew beyond fixed row bound")
				}
			}
			if name == SkewedFixture {
				if venues["aggro"] != 3686 || policies[strings.Repeat("0", 54)+"64"] != 3686 {
					t.Fatal("dominant skew distribution differs")
				}
			} else {
				for _, count := range venues {
					if count != spec.rows/4 {
						t.Fatal("uniform venue distribution differs")
					}
				}
				for _, count := range policies {
					if count != spec.rows/spec.policies {
						t.Fatal("uniform policy distribution differs")
					}
				}
			}
			// Actual JSON for the largest owner response remains far below the
			// read cap; no increased response limit or wallet truncation is used.
			rows := []store.Document{}
			for i := 0; i < spec.rows; i += spec.wallets {
				rows = append(rows, spec.listing(i, wallets))
			}
			body, err := json.Marshal(rows)
			if err != nil || len(body) >= ResponseBytes/2 {
				t.Fatal("wallet response has insufficient body-size headroom")
			}
		})
	}
}

func TestSmokeKeepsOriginalIdentityAndBoundedPlan(t *testing.T) {
	spec, _ := specification(SmokeFixture)
	wallets, _ := spec.walletsForFixture()
	first, _ := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	second, _ := cardano.FromKeys(strings.Repeat("33", 28), strings.Repeat("44", 28), "mainnet")
	if wallets[0] != first || wallets[1] != second || spec.identity(1, wallets).ID != "load-001" || spec.identity(63, wallets).Name != "LoadAsset063" {
		t.Fatal("original smoke fixture identity changed")
	}
	limits, _ := LimitsForFixture(SmokeFixture)
	if limits != HardLimits() {
		t.Fatal("default limits changed")
	}
}

func TestLargerWorkloadsCoverDeepSparsePolicyAndAliasSelectors(t *testing.T) {
	for _, name := range []Fixture{VolumeFixture, SkewedFixture} {
		t.Run(string(name), func(t *testing.T) {
			spec, _ := specification(name)
			wallets, _ := spec.walletsForFixture()
			all, err := fixturePhases(spec, wallets)
			if err != nil || len(all) != 10 {
				t.Fatal("fixed larger workload unavailable")
			}
			count, empty, deep := 0, 0, 0
			for _, phase := range all {
				count += len(phase.requests)
				if (phase.name == "deep-cursor" || phase.name == "sparse-tail" || phase.name == "policy-selectors") && len(phase.requests) != 32 {
					t.Fatal("larger phase request count differs")
				}
				for _, request := range phase.requests {
					if len(request.path) > RequestBytes || request.expected == nil {
						t.Fatal("request exceeds fixed selector contract")
					}
					if len(request.expected) == 0 {
						empty++
					}
					if phase.name == "deep-cursor" {
						deep++
						u, _ := url.Parse(request.path)
						cursor := u.Query().Get("cursor")
						from, asOf := int64(1000), int64(2000)
						if store.ValidateFeedPage("listings", store.FeedPageOptions{Cursor: cursor, From: &from, AsOf: &asOf, Limit: 4}) != nil {
							t.Fatal("deep cursor violates actual parser")
						}
						if deep == 1 && request.expected[0].ID != "load-2049" || deep == 32 && request.expected[3].ID != "load-4095" {
							t.Fatal("deep selector does not reach expected exact IDs")
						}
					}
				}
			}
			if count != 237 || count != spec.plannedRequests || empty != 16 || deep != 32 {
				t.Fatal("larger request coverage differs", count, empty, deep)
			}
			alias := all[6].requests
			for _, i := range []int{1, 2} {
				if alias[i].expected[0].ID != alias[1].expected[0].ID || alias[i].expected[1].ID != alias[1].expected[1].ID || alias[i].expected[0].Venue != "jpg-v2" || alias[i].expected[1].Venue != "jpg-v3" {
					t.Fatal("JPG alias selector lost exact cross-version identity")
				}
			}
		})
	}
}

func TestFixedFixtureEnumsAndNativeBoundaries(t *testing.T) {
	for _, input := range []string{"", "Volume", "volume;select", "4096", "provider-secret-sentinel"} {
		if _, err := ParseFixture(input); err == nil || strings.Contains(err.Error(), input) && input != "" {
			t.Fatal("unknown enum accepted or echoed")
		}
		if _, err := ProfileMapForFixture(nil, false, Fixture(input)); err == nil {
			t.Fatal("invalid profile fixture accepted")
		}
		r := RunFixture(context.Background(), "secret-never-log", Fixture(input))
		body, _ := json.Marshal(r)
		if r.LocalExecutionPassed || r.FailureCode != "unknown_fixture" || r.FixtureName != "" || strings.Contains(string(body), "secret-never-log") || strings.Contains(string(body), "provider-secret-sentinel") {
			t.Fatal("invalid enum reached a database or leaked input")
		}
	}
	for _, name := range []Fixture{SmokeFixture, VolumeFixture, SkewedFixture} {
		m, err := ProfileMapForFixture(nil, false, name)
		limits, _ := LimitsForFixture(name)
		if err != nil || m.LocalFixtureName != name || m.Plan.Limits != limits || m.ControllerPublication != nil {
			t.Fatal("selected fixture limits not bound to profile map")
		}
		for _, profile := range m.Profiles {
			if profile.AutomaticSelectionAllowed || profile.Status != "unqualified" || profile.QualifiedAt != nil || profile.TargetFingerprint != nil {
				t.Fatal("larger dataset armed native profile")
			}
		}
		if name != SmokeFixture && (limits.Requests != 320 || limits.TotalSeconds != 175 || limits.HTTPSeconds != 60 || limits.Concurrency != 2 || limits.QueueJobs != 8 || limits.ResponseBytes != 256*1024) {
			t.Fatal("larger fixture limits changed")
		}
	}
}

func TestDeepCursorBoundaryDoesNotAlterOriginalScope(t *testing.T) {
	spec, _ := specification(VolumeFixture)
	cursor, err := spec.deepCursor(999)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(cursor)
	var c struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &c) != nil || c.ID != "load-0999" || spec.number(1000) != "1000" {
		t.Fatal("four-digit keyset ordering is wrong")
	}
	wrongFrom, asOf := int64(0), int64(2000)
	if store.ValidateFeedPage("listings", store.FeedPageOptions{Cursor: cursor, From: &wrongFrom, AsOf: &asOf, Limit: 4}) == nil {
		t.Fatal("deep cursor accepted a different scope")
	}
}
