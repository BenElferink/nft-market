package api

import (
	"context"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRawOfferTargetAssetHTTPPreservesUnknownSupply(t *testing.T) {
	for _, kind := range []string{"missing", "metadata-unknown", "wildcard"} {
		t.Run(kind, func(t *testing.T) {
			db, ctx := integrationDB(t), context.Background()
			unit := strings.Repeat("a", 56) + "41"
			profile := "jpg-v2-swap"
			ref := cardano.Ref{TxHash: strings.Repeat("c", 64)}
			id := profile + ":" + ref.String()
			hash, _ := cardano.Bytes(cardano.JPGV2ScriptHash)
			address, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, common.AddressNetworkMainnet, hash, nil)
			exact := store.Document{"lovelace": "0", "assets": []store.Document{{"unit": unit, "quantity": "7"}}}
			row := store.Document{"payoutIndex": 0, "address": "maker", "exact": exact}
			if kind == "wildcard" {
				exact["assets"] = []store.Document{}
				row["wildcards"] = []store.Document{{"policyId": unit[:56], "quantity": "3"}}
			}
			manifest := store.Document{"version": 1, "orderId": id, "profile": profile, "network": "mainnet", "source": store.Document{"ref": ref, "address": address.String(), "datumHash": strings.Repeat("d", 64), "value": store.Document{"lovelace": "100000000"}}, "makerAuthority": strings.Repeat("e", 56), "refundAddress": "maker", "offered": []store.Document{}, "obligations": []store.Document{row}}
			offer := store.Document{"id": id, "chain": "cardano", "venue": "jpg-v2", "utxo": ref, "kind": "asset", "policyId": unit[:56], "assetName": "41", "amountLovelace": "100000000", "offeror": "maker", "marketProfile": profile, "marketAddress": address.String(), "marketOrder": manifest}
			if e := store.UpsertOffer(ctx, db.Pool, offer, "raw-target"); e != nil {
				t.Fatal(e)
			}
			if kind == "metadata-unknown" {
				if e := store.UpsertAsset(ctx, db.Pool, store.Document{"unit": unit, "name": "Known metadata", "quantity": nil}); e != nil {
					t.Fatal(e)
				}
			}
			s := Server{DB: db}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/assets/cardano/"+unit, nil))
			if w.Code != 200 {
				t.Fatal("raw target response schema or route", w.Code, w.Body.String())
			}
			var result struct {
				Resolved struct {
					Listed  bool `json:"listed"`
					Listing struct {
						Asset       map[string]any `json:"asset"`
						Seller      string         `json:"seller"`
						MarketOrder any            `json:"marketOrder"`
					} `json:"listing"`
				} `json:"resolved"`
				Catalog struct {
					Offers []json.RawMessage `json:"offers"`
				} `json:"catalog"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
			if result.Resolved.Listed || result.Resolved.Listing.Asset["unit"] != unit || result.Resolved.Listing.Asset["quantity"] != nil || result.Resolved.Listing.Seller != "" || result.Resolved.Listing.MarketOrder != nil || len(result.Catalog.Offers) != 1 {
				t.Fatal("presentation invented supply/source or lost original offer", w.Body.String())
			}
		})
	}
}
