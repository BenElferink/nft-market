package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestResponseProjectionStripsPrivateFieldsIncludingNestedRecords(t *testing.T) {
	value := store.Document{"network": "mainnet", "networkMagic": 764824073, "storefrontOrigin": "https://aggro.pro", "apiOrigin": "https://api.aggro.pro", "release": nil, "tradingAvailable": false, "databaseUrl": "private-database", "kupoApiKey": "private-kupo", "ogmiosUrl": "private-ogmios"}
	projected, err := projectResponse("GET /config", value)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private-") {
		t.Fatalf("private public-config fields leaked: %s", raw)
	}
	collection := store.Document{"policyId": strings.Repeat("a", 56), "title": "QA", "description": "", "logo": "", "banner": "", "socials": store.Document{"twitter": "qa", "databasePassword": "private-social-secret"}, "ownerAddress": "", "catalogWindow": store.Document{"pending": 2, "upstreamToken": "private-token"}, "body": store.Document{"apiKey": "private-key"}, "privateStorageKey": "private-object", "policyLocked": false, "policyExpiresAt": "2099-07-18T14:23:45Z", "policyCheckedAt": "2026-11-10T00:00:00Z", "policyExpiryUnix": 4088067825}
	projected, err = projectResponse("GET /collections/{chain}/{policy}", collection)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "catalogWindow") || strings.Contains(string(raw), "policyExpiryUnix") {
		t.Fatalf("private collection fields leaked: %s", raw)
	}
	if !strings.Contains(string(raw), `"policyExpiresAt":"2099-07-18T14:23:45Z"`) || !strings.Contains(string(raw), `"policyLocked":false`) {
		t.Fatalf("public policy evidence dropped: %s", raw)
	}
}
func TestMalformedDTOsFailClosedWithoutExposingRawData(t *testing.T) {
	valid := store.Document{"network": "mainnet", "networkMagic": 764824073, "storefrontOrigin": "https://aggro.pro", "apiOrigin": "https://api.aggro.pro", "release": nil, "tradingAvailable": false}
	for _, mode := range []string{"missing-required", "invalid-enum", "wrong-type", "noninteger"} {
		t.Run(mode, func(t *testing.T) {
			value := store.Document{}
			for k, v := range valid {
				value[k] = v
			}
			switch mode {
			case "missing-required":
				delete(value, "apiOrigin")
			case "invalid-enum":
				value["network"] = "private-invalid-network"
			case "wrong-type":
				value["tradingAvailable"] = "private-invalid-boolean"
			case "noninteger":
				value["networkMagic"] = 1.5
			}
			if _, err := projectResponse("GET /config", value); err == nil {
				t.Fatal("malformed public DTO accepted")
			}
			r := httptest.NewRequest("GET", "https://api.aggro.pro/config", nil)
			r.Pattern = "GET /config"
			w := httptest.NewRecorder()
			s := Server{Config: config.Config{}}
			s.wrap(func(*http.Request) (any, error) { return value, nil }, 0)(w, r)
			if w.Code != 503 || strings.Contains(w.Body.String(), "private-") || !strings.Contains(w.Body.String(), "temporarily unavailable") {
				t.Fatalf("malformed DTO response: status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}
func TestProjectionPreservesExactMonetaryStrings(t *testing.T) {
	unit := strings.Repeat("a", 56) + "00"
	listing := store.Document{"id": "qa", "venue": "aggro", "utxo": store.Document{"txHash": strings.Repeat("b", 64), "index": 0}, "asset": store.Document{"policyId": unit[:56], "assetName": "00", "unit": unit, "quantity": "1"}, "name": "QA", "image": "", "priceLovelace": "9007199254740993", "seller": "", "collectionPolicyId": unit[:56], "privateProviderKey": "private-secret"}
	projected, err := projectResponse("GET /listings", []store.Document{listing})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"priceLovelace":"9007199254740993"`) || strings.Contains(string(raw), "private-secret") {
		t.Fatalf("projection rounded money or exposed internal fields: %s", raw)
	}
	listing["priceLovelace"] = json.Number("9007199254740993")
	if _, err = projectResponse("GET /listings", []store.Document{listing}); err == nil {
		t.Fatal("monetary number accepted instead of decimal string")
	}
}
