package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func TestTokenRiotRawPeerAssetHTTPPublishesOriginalPeerWithoutAssetRow(t *testing.T) {
	for _, historical := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "recorded-only"}[historical], func(t *testing.T) {
			db, ctx := integrationDB(t), context.Background()
			unit := strings.Repeat("a", 56) + "41"
			hash, _ := cardano.Bytes(cardano.TokenRiotMarketHash)
			address, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, hash, nil)
			maker, _ := cardano.TokenRiotPayToAddress(cardano.TokenRiotPayTo{Payment: strings.Repeat("e", 56)}, "mainnet")
			owner, _ := cardano.TokenRiotPayToAddress(cardano.TokenRiotPayTo{Payment: strings.Repeat("f", 56)}, "mainnet")
			source, peer := cardano.Ref{TxHash: strings.Repeat("c", 64)}, cardano.Ref{TxHash: strings.Repeat("d", 64), Index: 1}
			p := cardano.MarketOrderManifest{Version: 1, OrderID: "tokenriot-market:" + peer.String(), Profile: "tokenriot-market", Network: "mainnet", Source: cardano.MarketOrderSource{Ref: peer, Address: address.String(), DatumHash: strings.Repeat("b", 64), Value: cardano.MarketOrderValue{Lovelace: "60000000"}}, MakerAuthority: strings.Repeat("f", 56), RefundAddress: owner, Offered: []cardano.Asset{}, Obligations: []cardano.MarketOrderObligation{}}
			m := cardano.MarketOrderManifest{Version: 1, OrderID: "tokenriot-market:" + source.String(), Profile: "tokenriot-market", Network: "mainnet", Source: cardano.MarketOrderSource{Ref: source, Address: address.String(), DatumHash: strings.Repeat("a", 64), Value: cardano.MarketOrderValue{Lovelace: "4000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "17"}}}}, MakerAuthority: strings.Repeat("e", 56), RefundAddress: maker, Offered: []cardano.Asset{{Unit: unit, Quantity: "17"}}, Obligations: []cardano.MarketOrderObligation{{Address: maker, Exact: cardano.MarketOrderValue{Lovelace: "60000000"}}}}
			offer := store.Document{"id": "tokenriot-offer:" + source.String(), "venue": "tokenriot", "chain": "cardano", "utxo": source, "kind": "asset", "policyId": unit[:56], "assetName": "41", "amountLovelace": "4000000", "amountAssets": m.Offered, "offeror": maker, "marketProfile": "tokenriot-market", "marketAddress": address.String(), "marketOrder": m, "targetSourceOrder": p, "targetListing": peer}
			if historical {
				event := store.Document{"id": "accept:raw-peer", "venue": "tokenriot", "chain": "cardano", "kind": "accept", "policyId": unit[:56], "unit": unit, "orderId": m.OrderID, "priceScope": "order", "marketOrder": m, "targetSourceOrder": p, "amountLovelace": "0", "amountAssets": m.Offered, "at": "2026-10-23T00:00:00Z", "atMs": int64(1792713600000)}
				if _, e := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,$4,'accept',$5::jsonb)`, event["id"], event["policyId"], unit, event["atMs"], store.JSON(event)); e != nil {
					t.Fatal(e)
				}
			} else if e := store.UpsertOffer(ctx, db.Pool, offer, "raw-peer"); e != nil {
				t.Fatal(e)
			}
			w := httptest.NewRecorder()
			s := Server{DB: db}
			s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/assets/cardano/"+unit, nil))
			if w.Code != 200 {
				t.Fatal("actual raw peer API schema failed", w.Code, w.Body.String())
			}
			var body struct {
				Resolved struct {
					Listed  bool           `json:"listed"`
					Listing map[string]any `json:"listing"`
				} `json:"resolved"`
				Catalog struct {
					Offers []map[string]any `json:"offers"`
				} `json:"catalog"`
				Story struct {
					Events []map[string]any `json:"events"`
				} `json:"story"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
				t.Fatal(e)
			}
			asset, _ := body.Resolved.Listing["asset"].(map[string]any)
			if body.Resolved.Listed || body.Resolved.Listing["marketOrder"] != nil || body.Resolved.Listing["seller"] != "" || asset["quantity"] != nil || asset["unit"] != unit {
				t.Fatal("API invented source ask or supply", w.Body.String())
			}
			if historical {
				if len(body.Catalog.Offers) != 0 || len(body.Story.Events) != 1 || body.Story.Events[0]["targetSourceOrder"] == nil || body.Story.Events[0]["members"] != nil {
					t.Fatal("read-only history was fabricated or lost", w.Body.String())
				}
			} else if len(body.Catalog.Offers) != 1 || body.Catalog.Offers[0]["targetSourceOrder"] == nil {
				t.Fatal("original peer is missing without a listing", w.Body.String())
			}
		})
	}
}
