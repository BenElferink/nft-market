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
	var venueOutput atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/checkpoints":
			fmt.Fprintf(w, `[{"slot_no":100,"header_hash":%q}]`, hash)
		case strings.HasPrefix(r.URL.Path, "/matches/"):
			if venueOutput.Load() {
				w.Write(store.JSON([]store.Document{{
					"transaction_id": hash, "output_index": 0,
					"address": "addr1x8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7efvjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8ekstg4qrx",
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
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				return
			}
			var request store.Document
			if err := json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
				return
			}
			socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": store.Document{"intersection": store.Document{"slot": 100, "id": hash}}}))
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
	value, err := s.owner(r)
	if err != nil {
		t.Fatal(err)
	}
	owner := value.(store.Document)
	if owner["address"] != wallet || owner["stakeAddress"] != cardano.Stake(wallet) || richRequests.Load() != 0 {
		t.Fatalf("owner read hydrated unrelated output data: owner=%v richRequests=%d", owner, richRequests.Load())
	}
	// Raw reads must retain a known venue's embedded seller datum and never
	// present the locking script as the owner.
	venueOutput.Store(true)
	value, err = s.owner(r)
	if err != nil {
		t.Fatal(err)
	}
	owner = value.(store.Document)
	if owner["address"] != wallet || richRequests.Load() != 0 {
		t.Fatalf("venue owner was lost or replaced by its script: %v", owner)
	}
}
