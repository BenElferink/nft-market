package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/coder/websocket"
	"github.com/fxamacker/cbor/v2"
)

func TestOwnerReadSkipsUnneededDatumAndReferenceScriptRequests(t *testing.T) {
	unit, hash := strings.Repeat("a", 56)+"01", strings.Repeat("b", 64)
	wallet, err := cardano.FromKeys(strings.Repeat("c", 56), strings.Repeat("d", 56), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	constr := func(fields ...any) cbor.Tag { return cbor.Tag{Number: 121, Content: fields} }
	key, _ := hex.DecodeString(strings.Repeat("c", 56))
	stake, _ := hex.DecodeString(strings.Repeat("d", 56))
	payoutAddress := constr(constr(key), constr(constr(constr(stake))))
	encoded, err := cbor.Marshal(constr([]any{constr(payoutAddress, uint64(42000000))}, key))
	if err != nil {
		t.Fatal(err)
	}
	var richRequests atomic.Int32
	var venueOutput, opaqueVenueDatum atomic.Bool
	var returnedAddress atomic.Value
	returnedAddress.Store(wallet)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/checkpoints":
			t.Error("owner lookup queried unrelated venue identity")
			w.WriteHeader(500)
		case strings.HasPrefix(r.URL.Path, "/matches/"):
			if venueOutput.Load() {
				w.Write(store.JSON([]store.Document{{
					"transaction_id": hash, "output_index": 0,
					"address": wallet,
					"value":   store.Document{"coins": 2000000, "assets": store.Document{unit[:56] + "." + unit[56:]: 1}},
					"datum":   hex.EncodeToString(encoded), "datum_type": "inline",
				}}))
				return
			}
			// An unrelated inline datum and reference script must not be fetched
			// to display the wallet owner. Those upstreams are deliberately down.
			fmt.Fprintf(w, `[{"transaction_id":%q,"output_index":0,"address":%q,"value":{"coins":2000000,"assets":{%q:1}},"datum_hash":%q,"datum_type":"inline","script_hash":%q}]`, hash, wallet, unit[:56]+"."+unit[56:], hash, strings.Repeat("e", 56))
		case strings.HasPrefix(r.URL.Path, "/datums/") || strings.HasPrefix(r.URL.Path, "/scripts/"):
			richRequests.Add(1)
			w.WriteHeader(503)
		case r.Header.Get("Upgrade") == "websocket":
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			for {
				_, raw, err := socket.Read(r.Context())
				if err != nil {
					return
				}
				var request store.Document
				if err := json.Unmarshal(raw, &request); err != nil {
					t.Error(err)
					return
				}
				slot, _ := provider.CurrentSlot("mainnet", time.Now())
				var result any
				switch request["method"] {
				case "queryNetwork/genesisConfiguration":
					result = store.Document{"networkMagic": 764824073}
				case "queryLedgerState/tip":
					result = store.Document{"slot": slot - 1, "id": hash}
				case "acquireLedgerState":
					params, _ := request["params"].(map[string]any)
					result = store.Document{"acquired": "ledgerState", "point": params["point"]}
				case "queryLedgerState/utxo":
					address := returnedAddress.Load().(string)
					row := store.Document{"transaction": store.Document{"id": hash}, "index": 0, "address": address, "value": store.Document{"ada": store.Document{"lovelace": 2000000}, unit[:56]: store.Document{unit[56:]: 1}}}
					row["datum"] = strings.Repeat("81", 33) + "00"
					row["script"] = store.Document{"language": "future-ledger-language", "cbor": "00"}
					if venueOutput.Load() {
						row["address"] = "addr1x8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7efvjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8ekstg4qrx"
						if !opaqueVenueDatum.Load() {
							row["datum"] = hex.EncodeToString(encoded)
						}
					}
					result = []store.Document{row}
				default:
					t.Errorf("owner used unexpected method %v", request["method"])
					return
				}
				if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": result})) != nil {
					return
				}
			}

		default:
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"backend","result":{"networkMagic":764824073}}`)
		}
	}))
	defer upstream.Close()
	cfg := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: upstream.URL, OgmiosURL: upstream.URL}
	s := Server{Config: cfg, Provider: provider.New(cfg)}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "/assets/cardano/"+unit+"/owner", nil).WithContext(ctx)
	r.SetPathValue("chain", "cardano")
	r.SetPathValue("unit", unit)
	s.owners = ownerCache{} // each case is a fresh ledger read
	value, err := s.owner(r)
	if err != nil {
		t.Fatal(err)
	}
	owner := value.(store.Document)
	if owner["address"] != wallet || owner["stakeAddress"] != cardano.Stake(wallet) || richRequests.Load() != 0 {
		t.Fatalf("owner read hydrated unrelated output data: owner=%v richRequests=%d", owner, richRequests.Load())
	}
	// A verified payment-only holder is a successful owner lookup with no
	// stake credential. An unrecognized script is not a wallet owner.
	enterprise, err := cardano.FromKeys(strings.Repeat("c", 56), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	script, err := common.NewAddressFromParts(common.AddressTypeScriptNone, cardano.NetworkID("mainnet"), key, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, address string
		want          any
	}{
		{"enterprise", enterprise, enterprise},
		{"unknown-script", script.String(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			returnedAddress.Store(tc.address)
			s.owners = ownerCache{} // each case is a fresh ledger read
			value, err := s.owner(r)
			if err != nil {
				t.Fatal(err)
			}
			got := value.(store.Document)
			if got["address"] != tc.want || got["stakeAddress"] != nil || richRequests.Load() != 0 {
				t.Fatalf("payment-only/undecodable script owner fabricated: %v", got)
			}
		})
	}
	// Acquired ledger reads retain a known venue's seller datum and never
	// present the locking script as the owner.
	venueOutput.Store(true)
	s.owners = ownerCache{} // each case is a fresh ledger read
	value, err = s.owner(r)
	if err != nil {
		t.Fatal(err)
	}
	owner = value.(store.Document)
	if owner["address"] != wallet || richRequests.Load() != 0 {
		t.Fatalf("venue owner was lost or replaced by its script: %v", owner)
	}
	opaqueVenueDatum.Store(true)
	s.owners = ownerCache{} // each case is a fresh ledger read
	value, err = s.owner(r)
	if err != nil {
		t.Fatal(err)
	}
	owner = value.(store.Document)
	if owner["address"] != nil || owner["stakeAddress"] != nil || richRequests.Load() != 0 {
		t.Fatalf("opaque venue datum fabricated owner: %v", owner)
	}
}
