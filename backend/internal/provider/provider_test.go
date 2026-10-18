package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/coder/websocket"
)

func TestRequestLimitsHeadersAndCredentialRedaction(t *testing.T) {
	secret := "private-upstream-key"
	var gotKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("dmtr-api-key")
		switch r.URL.Path {
		case "/ok":
			fmt.Fprint(w, `{"amount":9007199254740993}`)
		case "/oversize":
			fmt.Fprint(w, strings.Repeat(" ", 200))
		case "/trailing":
			fmt.Fprint(w, `{} {}`)
		case "/denied":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, secret)
		}
	}))
	defer server.Close()
	client := New(config.Config{})
	var data map[string]any
	if e := client.Request(context.Background(), "GET", server.URL+"/ok", secret, nil, &data, 100); e != nil {
		t.Fatal(e)
	}
	if gotKey != secret {
		t.Fatal("managed provider authentication header absent")
	}
	if data["amount"] != json.Number("9007199254740993") {
		t.Fatal("precision lost in protocol integer")
	}
	for _, path := range []string{"oversize", "trailing", "denied"} {
		e := client.Request(context.Background(), "GET", server.URL+"/"+path, secret, nil, &data, 100)
		if e == nil {
			t.Fatalf("accepted %s upstream response", path)
		}
		if strings.Contains(e.Error(), secret) || strings.Contains(e.Error(), server.URL) {
			t.Fatalf("upstream credentials or URL disclosed: %v", e)
		}
	}
}
func TestRequestRefusesCredentialRedirects(t *testing.T) {
	var reached atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true); fmt.Fprint(w, `{}`) }))
	defer destination.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	c := New(config.Config{})
	var data any
	if e := c.Request(context.Background(), "GET", upstream.URL, "private-key", nil, &data, 100); e == nil {
		t.Fatal("redirect unexpectedly accepted")
	}
	if reached.Load() {
		t.Fatal("credential-bearing request followed redirect")
	}
}
func TestRequestReplaysPOSTBodyAfterRateLimit(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"result":1}`)
	}))
	defer server.Close()
	c := New(config.Config{})
	var data any
	if e := c.Request(context.Background(), "POST", server.URL, "", map[string]string{"method": "queryNetwork/tip"}, &data, 100); e != nil {
		t.Fatal(e)
	}
	if len(bodies) != 2 || bodies[0] == "" || bodies[0] != bodies[1] {
		t.Fatalf("rate-limit retry changed JSON body: %q", bodies)
	}
}
func TestNetworkIdentityRequiresMagicAndIntersection(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	for _, scenario := range []string{"verified", "wrong magic", "wrong intersection", "empty checkpoints"} {
		t.Run(scenario, func(t *testing.T) {
			var intersectionCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checkpoints" {
					if scenario == "empty checkpoints" {
						fmt.Fprint(w, `[]`)
					} else {
						fmt.Fprintf(w, `[{"slot_no":100,"header_hash":%q}]`, hash)
					}
					return
				}
				if websocketUpgrade := r.Header.Get("Upgrade"); websocketUpgrade == "websocket" {
					socket, e := websocket.Accept(w, r, nil)
					if e != nil {
						return
					}
					defer socket.CloseNow()
					if r.Header.Get("dmtr-api-key") != "fixture-key" {
						t.Error("Ogmios websocket authentication header mismatch")
					}
					_, raw, e := socket.Read(r.Context())
					if e != nil {
						return
					}
					var envelope map[string]any
					json.Unmarshal(raw, &envelope)
					intersectionCalls.Add(1)
					pointHash := hash
					if scenario == "wrong intersection" {
						pointHash = strings.Repeat("cd", 32)
					}
					response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": envelope["id"], "result": map[string]any{"intersection": map[string]any{"slot": 100, "id": pointHash}}})
					socket.Write(r.Context(), websocket.MessageText, response)
					return
				}
				magic := uint32(764824073)
				if scenario == "wrong magic" {
					magic = 1
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"backend","result":{"networkMagic":%d}}`, magic)
			}))
			defer server.Close()
			c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL, OgmiosKey: "fixture-key"})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			e := c.Verify(ctx, nil)
			if scenario == "verified" {
				if e != nil {
					t.Fatal(e)
				}
				if e = c.Verify(ctx, nil); e != nil {
					t.Fatal(e)
				}
				if intersectionCalls.Load() != 1 {
					t.Fatal("successful identity not cached")
				}
			} else {
				if e == nil {
					t.Fatal("accepted mismatched or missing identity proof")
				}
				if !c.verifiedAt.IsZero() {
					t.Fatal("failed identity proof cached as verified")
				}
			}
		})
	}
}
func TestMatchesRejectMalformedWireValues(t *testing.T) {
	txHash := strings.Repeat("aa", 32)
	unit := strings.Repeat("bb", 28) + "416c706861"
	cases := map[string]string{"valid": fmt.Sprintf(`[{"transaction_id":%q,"output_index":1,"value":{"coins":9007199254740993,"assets":{%q:1}}}]`, txHash, unit), "bad hash": `[{"transaction_id":"oops","output_index":1,"value":{"coins":1}}]`, "negative value": fmt.Sprintf(`[{"transaction_id":%q,"output_index":1,"value":{"coins":-1}}]`, txHash), "bad asset": fmt.Sprintf(`[{"transaction_id":%q,"output_index":1,"value":{"coins":1,"assets":{"70kh":1}}}]`, txHash), "bad index": fmt.Sprintf(`[{"transaction_id":%q,"output_index":65536,"value":{"coins":1}}]`, txHash)}
	for name, response := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, response) }))
			defer server.Close()
			c := New(config.Config{KupoURL: server.URL})
			rows, e := c.Matches(context.Background(), "*", url.Values{})
			if name == "valid" {
				if e != nil {
					t.Fatal(e)
				}
				if rows[0].UTxO().Lovelace != "9007199254740993" {
					t.Fatal("lovelace precision lost")
				}
			} else if e == nil {
				t.Fatal("malformed Kupo output accepted")
			}
		})
	}
}
func TestEvaluationRejectsMalformedExecutionBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":[{"validator":{"purpose":"spend","index":0},"budget":{"memory":-1,"cpu":1}}]}`)
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	if _, e := c.Evaluate(context.Background(), "00"); e == nil {
		t.Fatal("negative execution budget accepted")
	}
}
func TestCanceledRequestDoesNotLeakProviderConfiguration(t *testing.T) {
	c := New(config.Config{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out any
	e := c.Request(ctx, "GET", "https://private-provider.invalid/api", "secret", nil, &out, 100)
	if e == nil {
		t.Fatal("canceled request succeeded")
	}
	if strings.Contains(e.Error(), "private-provider") || strings.Contains(e.Error(), "secret") {
		t.Fatal("connection error leaks configuration")
	}
	var status HTTPError
	if errors.As(e, &status) {
		t.Fatal("connection failure represented as HTTP status")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixtureHTTP(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func ogmiosProtocolFixture() string {
	return `{"minFeeCoefficient":44,"minFeeConstant":{"ada":{"lovelace":155381}},"maxTransactionSize":{"bytes":16384},"maxValueSize":{"bytes":5000},"stakeCredentialDeposit":{"ada":{"lovelace":2000000}},"stakePoolDeposit":{"ada":{"lovelace":500000000}},"delegateRepresentativeDeposit":{"ada":{"lovelace":500000000}},"governanceActionDeposit":{"ada":{"lovelace":100000000000}},"scriptExecutionPrices":{"memory":"577/10000","cpu":"721/10000000"},"maxExecutionUnitsPerTransaction":{"memory":14000000,"cpu":10000000000},"minUtxoDepositCoefficient":4310,"collateralPercentage":150,"maxCollateralInputs":3,"minFeeReferenceScripts":{"base":15},"plutusCostModels":{"plutus:v1":[100,-20],"plutus:v2":[200,-30],"plutus:v3":[300,-40]}}`
}
func blockfrostProtocolFixture() string {
	return `{"min_fee_a":44,"min_fee_b":155381,"max_tx_size":16384,"max_val_size":5000,"key_deposit":"2000000","pool_deposit":"500000000","drep_deposit":"500000000","gov_action_deposit":"100000000000","price_mem":0.0577,"price_step":0.0000721,"max_tx_ex_mem":"14000000","max_tx_ex_steps":"10000000000","coins_per_utxo_size":"4310","collateral_percent":150,"max_collateral_inputs":3,"min_fee_ref_script_cost_per_byte":15,"cost_models_raw":{"PlutusV1":[100,-20],"PlutusV2":[200,-30],"PlutusV3":[300,-40]}}`
}
func TestProtocolOgmiosPrimaryAndMatchingOptionalFallback(t *testing.T) {
	for _, scenario := range []string{"primary", "unavailable", "unsupported schema", "no fallback"} {
		t.Run(scenario, func(t *testing.T) {
			var calls []string
			cfg := config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: "https://ogmios.fixture.invalid", BlockfrostKey: "mainnet-fixture-secret"}
			if scenario == "no fallback" {
				cfg.BlockfrostKey = ""
			}
			cfg.BlockfrostFallbackUntil = time.Now().Add(time.Minute)
			c := New(cfg)
			c.BlockfrostBudget = func(context.Context) (bool, error) { return true, nil }
			c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.URL.Host)
				if r.URL.Host == "ogmios.fixture.invalid" {
					b, _ := io.ReadAll(r.Body)
					var envelope map[string]any
					if e := json.Unmarshal(b, &envelope); e != nil {
						t.Fatal(e)
					}
					if envelope["method"] != "queryLedgerState/protocolParameters" {
						t.Fatal("wrong protocol RPC")
					}
					if scenario == "unavailable" || scenario == "no fallback" {
						return fixtureHTTP(503, `{}`), nil
					}
					if scenario == "unsupported schema" {
						return fixtureHTTP(200, `{"result":{}}`), nil
					}
					return fixtureHTTP(200, `{"result":`+ogmiosProtocolFixture()+`}`), nil
				}
				if r.URL.Host != "cardano-mainnet.blockfrost.io" || r.URL.Path != "/api/v0/epochs/latest/parameters" || r.Header.Get("project_id") != "mainnet-fixture-secret" {
					t.Fatalf("fallback misrouted: %s", r.URL.Redacted())
				}
				return fixtureHTTP(200, blockfrostProtocolFixture()), nil
			})
			p, e := c.Protocol(context.Background())
			if scenario == "no fallback" {
				if e == nil {
					t.Fatal("accepted missing primary and fallback")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if p.MinFeeA != 44 || p.CoinsPerUtxoByte != "4310" || p.MaxTxExSteps != "10000000000" || p.CostModels["PlutusV3"]["1"] != -40 {
				t.Fatalf("protocol mapping lost required values: %#v", p)
			}
			wantCalls := 1
			if scenario != "primary" {
				wantCalls = 2
			}
			if len(calls) != wantCalls {
				t.Fatalf("provider calls=%v", calls)
			}
		})
	}
}
func TestProtocolRejectsMalformedOgmiosParameters(t *testing.T) {
	for name, replacement := range map[string][2]string{"missing price": {"\"577/10000\"", "null"}, "invalid deposit": {"2000000", "-2000000"}, "invalid model": {"300,-40", "300,\"oops\""}, "nan price": {"577/10000", "NaN/1"}, "zero UTxO cost": {"\"minUtxoDepositCoefficient\":4310", "\"minUtxoDepositCoefficient\":0"}} {
		t.Run(name, func(t *testing.T) {
			raw := strings.Replace(ogmiosProtocolFixture(), replacement[0], replacement[1], 1)
			var data map[string]any
			decoder := json.NewDecoder(strings.NewReader(raw))
			decoder.UseNumber()
			if e := decoder.Decode(&data); e != nil {
				t.Fatal(e)
			}
			if _, e := ProtocolFromOgmios(data); e == nil {
				t.Fatal("accepted invalid ledger protocol parameters")
			}
		})
	}
}
func TestEvaluationRejectsMalformedRedeemerIndex(t *testing.T) {
	for _, index := range []string{"-1", "0.5", "null", "\"oops\""} {
		t.Run(index, func(t *testing.T) {
			c := New(config.Config{OgmiosURL: "https://fixture.invalid"})
			c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return fixtureHTTP(200, `{"result":[{"validator":{"purpose":"spend","index":`+index+`},"budget":{"memory":1,"cpu":1}}]}`), nil
			})
			if _, e := c.Evaluate(context.Background(), "00"); e == nil {
				t.Fatal("accepted invalid redeemer index")
			}
		})
	}
}

func TestNetworkProofUsesBoundedVenueWindowWhenCheckpointsUnsupported(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	var matched atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkpoints" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/matches/") {
			matched.Store(true)
			q := r.URL.Query()
			if q.Get("created_after") != "7840" || q.Get("created_before") != "17840" || strings.Contains(r.URL.Path, "*") {
				t.Errorf("identity proof queried unbounded venue history: %s", r.URL.String())
			}
			fmt.Fprintf(w, `[{"transaction_id":%q,"output_index":0,"value":{"coins":2000000,"assets":{}},"created_at":{"slot_no":12000,"header_hash":%q}}]`, strings.Repeat("cc", 32), hash)
			return
		}
		if r.Header.Get("Upgrade") == "websocket" {
			socket, e := websocket.Accept(w, r, nil)
			if e != nil {
				return
			}
			defer socket.CloseNow()
			_, raw, e := socket.Read(r.Context())
			if e != nil {
				return
			}
			var envelope map[string]any
			json.Unmarshal(raw, &envelope)
			response, _ := json.Marshal(map[string]any{"id": envelope["id"], "result": map[string]any{"intersection": map[string]any{"slot": 12000, "id": hash}}})
			socket.Write(r.Context(), websocket.MessageText, response)
			return
		}
		var envelope map[string]any
		if e := json.NewDecoder(r.Body).Decode(&envelope); e != nil {
			t.Error(e)
			return
		}
		if envelope["method"] == "queryNetwork/tip" {
			fmt.Fprint(w, `{"result":{"slot":20000}}`)
		} else {
			fmt.Fprint(w, `{"result":{"networkMagic":764824073}}`)
		}
	}))
	defer server.Close()
	c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if e := c.Verify(ctx, []string{"addr1-known-venue"}); e != nil {
		t.Fatal(e)
	}
	if !matched.Load() {
		t.Fatal("known venue proof not queried")
	}
}

func TestKupoReferenceScriptIsAvailableWithoutBlockfrost(t *testing.T) {
	hash := common.PlutusV3Script([]byte{0x41, 0x00}).Hash().String()
	txHash := strings.Repeat("aa", 32)
	c := New(config.Config{KupoURL: "https://kupo.fixture.invalid"})
	c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/matches/") {
			return fixtureHTTP(200, fmt.Sprintf(`[{"transaction_id":%q,"output_index":0,"address":"addr1v9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpgd7ragk","value":{"coins":2000000,"assets":{}},"script_hash":%q}]`, txHash, hash)), nil
		}
		if r.URL.Path == "/scripts/"+hash {
			return fixtureHTTP(200, `{"language":"plutus:v3","script":"4100"}`), nil
		}
		t.Errorf("unexpected provider request %s", r.URL.Redacted())
		return fixtureHTTP(404, `{}`), nil
	})
	script, e := c.Script(context.Background(), hash)
	if e != nil {
		t.Fatal(e)
	}
	if script.CBOR != "4100" || script.Language != "PlutusV3" {
		t.Fatalf("reference script not mapped: %#v", script)
	}
	rows, e := c.UTxOs(context.Background(), "0@"+txHash, "")
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) != 1 || rows[0].ReferenceScript == nil || rows[0].ReferenceScript.CBOR != "4100" {
		t.Fatal("Kupo reference script was dropped from UTxO")
	}
}
