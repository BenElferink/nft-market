package indexer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestMalformedNativePolicyJSONIsUnknown(t *testing.T) {
	for _, raw := range []string{`{"type":"after"}`, `{"type":"after","slot":"1"}`, `{"type":"before","slot":-1}`, `{"type":"before","slot":1.5}`, `{"type":"after","slot":9223372036854775808}`, `{"type":"atLeast","scripts":[{"type":"sig"}]}`, `{"type":"atLeast","required":"1","scripts":[{"type":"sig"}]}`, `{"type":"atLeast","required":-1,"scripts":[{"type":"sig"}]}`, `{"type":"atLeast","required":0.5,"scripts":[{"type":"sig"}]}`, `{"type":"sig","keyHash":"bad"}`} {
		t.Run(raw, func(t *testing.T) {
			var value any
			d := json.NewDecoder(strings.NewReader(raw))
			d.UseNumber()
			if err := d.Decode(&value); err != nil {
				t.Fatal(err)
			}
			budget := 512
			if _, err := koiosPolicyCBOR(value, 0, &budget); err == nil {
				t.Fatal("accepted malformed script JSON")
			}
		})
	}
}

func TestStableTipFinalizationUpdatesOnlyKnownPolicyLock(t *testing.T) {
	for _, source := range []string{"kupo", "ogmios"} {
		t.Run(source, func(t *testing.T) {
			for _, tc := range []struct {
				name          string
				script        store.Document
				initial, want bool
				failure       bool
			}{
				{name: "expired", script: store.Document{"type": "before", "slot": 9999}, want: true},
				{name: "open", script: store.Document{"type": "sig", "keyHash": strings.Repeat("1", 56)}, initial: true, want: false},
				{name: "at-boundary", script: store.Document{"type": "before", "slot": 10000}, want: true},
				{name: "after-boundary", script: store.Document{"type": "after", "slot": 10000}, initial: true, want: false},
				{name: "missing-slot", script: store.Document{"type": "after"}, initial: true, want: true},
				{name: "string-slot", script: store.Document{"type": "after", "slot": "1"}, initial: true, want: true},
				{name: "unknown-plutus", script: store.Document{"type": "plutusV2"}, initial: true, want: true},
				{name: "koios-unavailable", initial: true, want: true, failure: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					e := integrationEngine(t)
					ctx := context.Background()
					p := strings.Repeat("a", 56)
					if tc.script != nil {
						budget := 512
						if value, err := koiosPolicyCBOR(tc.script, 0, &budget); err == nil {
							p, _ = policyFixture(t, value)
						}
					}
					seedCollection(t, e, p, 1, 10000-StabilitySlots)
					e.Provider.Config.HistorySource = source
					if source == "ogmios" {
						seedHistoryCursor(t, e, 10000-StabilitySlots)
					}

					if _, err := e.DB.Pool.Exec(ctx, "UPDATE collections SET policy_locked=$2,body=body||jsonb_build_object('policyLocked',$2::boolean) WHERE policy_id=$1", p, tc.initial); err != nil {
						t.Fatal(err)
					}
					e.Provider.Config.KupoURL = "https://kupo.fixture"
					e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
					e.Provider.Config.KoiosURL = "https://koios.fixture"
					indexed := int64(10000)
					if source == "ogmios" {
						indexed -= StabilitySlots
					}
					e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
						switch r.URL.Host {
						case "ogmios.fixture":
							return upstreamJSON(store.Document{"result": store.Document{"slot": 10000}}), nil
						case "kupo.fixture":
							if !r.URL.Query().Has("unspent") || r.URL.Query().Get("created_before") != "10000" {
								t.Errorf("unbounded live catalog query %s", r.URL)
							}
							return upstreamJSON([]provider.Match{}), nil
						case "koios.fixture":
							if !tc.failure {
								return upstreamJSON([]store.Document{{"script_hash": strings.ToUpper(p), "value": tc.script}}), nil
							}
						}
						return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
					}), indexed)}
					if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
						t.Fatal(err)
					}
					var locked, complete bool
					if err := e.DB.Pool.QueryRow(ctx, "SELECT policy_locked,assets_complete FROM collections WHERE policy_id=$1", p).Scan(&locked, &complete); err != nil {
						t.Fatal(err)
					}
					row, err := e.DB.Collection(ctx, p)
					if err != nil || locked != tc.want || row["policyLocked"] != tc.want || !complete || row["assetsComplete"] != true {
						t.Fatalf("lock/body/finalization mismatch: locked=%v complete=%v row=%v err=%v", locked, complete, row, err)
					}
				})
			}
		})
	}
}
