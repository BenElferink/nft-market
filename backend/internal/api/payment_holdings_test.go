package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/coder/websocket"
)

// Private read-only upstream fixture. No keys, signatures or database needed.
func paymentHoldingsServer(t *testing.T, mode string) (*Server, func() [][]string) {
	t.Helper()
	queries := [][]string{}
	var mu sync.Mutex
	point := provider.Point{Slot: 1000, Hash: strings.Repeat("d", 64)}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkpoints" {
			respond(w, 200, []provider.Point{point})
			return
		}
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer socket.CloseNow()
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				t.Error(err)
				return
			}
			var request store.Document
			if err = json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
				return
			}
			if request["method"] != "findIntersection" {
				t.Error("unexpected identity method", request["method"])
				return
			}
			err = socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": store.Document{"intersection": store.Document{"slot": point.Slot, "id": point.Hash}}}))
			if err != nil {
				t.Error(err)
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, "/matches/") {
			respond(w, 200, []store.Document{})
			return
		}
		var request struct {
			Method string `json:"method"`
			Params struct {
				Addresses []string `json:"addresses"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "invalid fixture request", 400)
			return
		}
		switch request.Method {
		case "queryNetwork/genesisConfiguration":
			respond(w, 200, store.Document{"jsonrpc": "2.0", "result": store.Document{"networkMagic": 764824073}})
		case "queryLedgerState/utxo":
			mu.Lock()
			queries = append(queries, append([]string{}, request.Params.Addresses...))
			mu.Unlock()
			if mode == "outage" {
				http.Error(w, "fixture unavailable", 503)
				return
			}
			rows := []store.Document{}
			if mode != "empty" {
				address := request.Params.Addresses[0]
				if mode == "unrequested" {
					address, _ = cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
				}
				rows = append(rows, store.Document{"transaction": store.Document{"id": strings.Repeat("a", 64)}, "index": 0, "address": address, "value": store.Document{"ada": store.Document{"lovelace": "2000000"}, strings.Repeat("b", 56): store.Document{"01": "1"}}})
			}
			respond(w, 200, store.Document{"jsonrpc": "2.0", "result": rows})
		default:
			t.Error("unexpected fixture request", request.Method)
			http.Error(w, "unsupported", 400)
		}
	}))
	t.Cleanup(upstream.Close)
	c := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: upstream.URL, OgmiosURL: upstream.URL}
	return &Server{Config: c, Provider: provider.New(c)}, func() [][]string { mu.Lock(); defer mu.Unlock(); return append([][]string{}, queries...) }
}
func paymentHoldingsRequest(address string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://api.example/wallet/cardano/holdings?address="+url.QueryEscape(address), nil)
	r.SetPathValue("chain", "cardano")
	return r
}

func TestPaymentWalletHoldingsUsesExactAddressAndEnterpriseProjection(t *testing.T) {
	payment := strings.Repeat("11", 28)
	enterprise, _ := cardano.FromKeys(payment, "", "mainnet")
	pointerBytes := append([]byte{0x41}, make([]byte, 28)...)
	for i := 1; i < 29; i++ {
		pointerBytes[i] = 0x11
	}
	pointerBytes = append(pointerBytes, 1, 2, 3)
	pointer, err := common.NewAddressFromBytes(pointerBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{enterprise, pointer.String()} {
		t.Run(address, func(t *testing.T) {
			server, queries := paymentHoldingsServer(t, "asset")
			raw, err := server.holdings(paymentHoldingsRequest(address))
			if err != nil {
				t.Fatal(err)
			}
			got := raw.(store.Document)
			if got["stakeAddress"] != nil {
				t.Fatal("invented stake identity", got)
			}
			assets := got["assets"].([]store.Document)
			if len(assets) != 1 || store.String(assets[0], "unit") != strings.Repeat("b", 56)+"01" {
				t.Fatal("payment holdings missing", got)
			}
			expected := []string{address}
			if address != enterprise {
				expected = append(expected, enterprise)
			}
			observed := queries()
			if len(observed) != 1 || strings.Join(observed[0], ",") != strings.Join(expected, ",") {
				t.Fatal("lookup escaped exact payment/projection", observed)
			}
		})
	}
}

func TestPaymentWalletHoldingsEmptyAndFailureStates(t *testing.T) {
	address, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	for _, mode := range []string{"empty", "outage", "unrequested"} {
		t.Run(mode, func(t *testing.T) {
			server, _ := paymentHoldingsServer(t, mode)
			raw, err := server.holdings(paymentHoldingsRequest(address))
			if mode != "empty" {
				if err == nil || raw != nil {
					t.Fatal("provider failure became successful empty wallet", raw, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := raw.(store.Document)
			if len(got["assets"].([]store.Document)) != 0 || len(got["addresses"].([]string)) != 0 || got["stakeAddress"] != nil {
				t.Fatal("wrong genuine empty wallet", got)
			}
		})
	}
}

func TestPaymentWalletHoldingsRetainsStakePathAndRejectsNonWalletInputs(t *testing.T) {
	base, _ := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	stake := cardano.Stake(base)
	server, queries := paymentHoldingsServer(t, "empty")
	raw, err := server.holdings(paymentHoldingsRequest(stake))
	if err != nil {
		t.Fatal(err)
	}
	if raw.(store.Document)["stakeAddress"] != stake || len(queries()) != 0 {
		t.Fatal("existing stake lookup changed", raw, queries())
	}
	testnet, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "preprod")
	script, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, make([]byte, 28), nil)
	rewardScript, _ := common.NewAddressFromParts(common.AddressTypeNoneScript, 1, nil, make([]byte, 28))
	for _, address := range []string{"bad", testnet, script.String(), rewardScript.String()} {
		_, err := server.holdings(paymentHoldingsRequest(address))
		publicStatus(t, err, 400)
	}
}
