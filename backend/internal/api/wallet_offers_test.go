package api

import (
	"context"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWalletOffersHTTPRetainsOriginalOwnerAndRejectsHints(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	key := strings.Repeat("11", 28)
	owner, _ := cardano.FromKeys(key, strings.Repeat("22", 28), "mainnet")
	hint, _ := cardano.FromKeys(key, "", "mainnet")
	policy := strings.Repeat("aa", 28)
	sourceAddress := "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh"
	ref := cardano.Ref{TxHash: strings.Repeat("c", 64)}
	manifest := store.Document{"version": 1, "orderId": "jpg-v2-swap:" + ref.String(), "profile": "jpg-v2-swap", "network": "mainnet", "makerAuthority": key, "refundAddress": owner, "source": store.Document{"ref": ref, "address": sourceAddress, "datumHash": strings.Repeat("d", 64), "value": store.Document{"lovelace": "100000000"}}, "offered": []store.Document{}, "obligations": []store.Document{{"payoutIndex": 0, "address": owner, "exact": store.Document{"lovelace": "0", "assets": []store.Document{{"unit": policy, "quantity": "7"}}}}}}
	body := store.Document{"id": "jpg-existing-offer", "chain": "cardano", "venue": "jpg-v2", "utxo": ref, "kind": "asset", "policyId": policy, "assetName": "", "amountLovelace": "100000000", "offeror": owner, "marketProfile": "jpg-v2-swap", "marketAddress": sourceAddress, "marketOrder": manifest}
	if err := store.UpsertOffer(ctx, db.Pool, body, "wallet-owner"); err != nil {
		t.Fatal(err)
	}
	s := Server{DB: db, Config: config.Config{Public: config.Public{Network: "mainnet"}}}
	endpoint := "/wallet/cardano/offers?address=" + url.QueryEscape(cardano.Stake(owner)) + "&paymentAddresses=" + url.QueryEscape(hint)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", endpoint, nil))
	var offers []store.Document
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &offers) != nil || len(offers) != 1 || store.String(offers[0], "offeror") != owner || offers[0]["marketOrder"] == nil {
		t.Fatal("owner response lost original full source", w.Code, w.Body.String())
	}
	testnet, _ := cardano.FromKeys(key, "", "preprod")
	for _, bad := range []string{"bad", testnet, strings.Repeat(hint+",", 200) + hint} {
		w = httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/wallet/cardano/offers?address="+url.QueryEscape(owner)+"&paymentAddresses="+url.QueryEscape(bad), nil))
		if w.Code != 400 {
			t.Fatal("invalid owner hint accepted", w.Code)
		}
	}
}
