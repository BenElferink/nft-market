package releaserehearsal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend"
)

func TestPreservedListingIncludesActualPublicContractRequiredFields(t *testing.T) {
	var contract struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string `json:"required"`
				Properties map[string]struct {
					Type json.RawMessage `json:"type"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if json.Unmarshal(backend.OpenAPI, &contract) != nil {
		t.Fatal("actual embedded API contract unavailable")
	}
	listing := preservedListing()
	for schemaName, object := range map[string]map[string]any{"Listing": listing, "AssetRef": listing["asset"].(map[string]any), "UtxoRef": listing["utxo"].(map[string]any)} {
		schema, exists := contract.Components.Schemas[schemaName]
		if !exists || len(schema.Required) == 0 {
			t.Fatal("actual required contract missing", schemaName)
		}
		for _, field := range schema.Required {
			value, present := object[field]
			if !present || value == nil {
				t.Fatal("fixture omits actual required field", schemaName, field)
			}
			if string(schema.Properties[field].Type) == `"string"` {
				if _, ok := value.(string); !ok {
					t.Fatal("fixture required string has wrong type", schemaName, field)
				}
			}
		}
	}
	if listing["name"] != fixtureListingName || listing["image"] != "" || listing["priceLovelace"] != "9007199254740993" {
		t.Fatal("synthetic display/economic fields differ")
	}
	raw, _ := json.Marshal(map[string]any{"items": []any{listing}})
	if exact, count, known := exactListingPage(raw); !exact || count != 1 || !known {
		t.Fatal("fully formed synthetic Listing rejected")
	}
}

func TestListingWireShapeFailuresStayUnknownOrInexact(t *testing.T) {
	for _, field := range []string{"name", "image", "asset", "utxo"} {
		t.Run(field, func(t *testing.T) {
			listing := preservedListing()
			delete(listing, field)
			raw, _ := json.Marshal(map[string]any{"items": []any{listing}})
			if exact, _, _ := exactListingPage(raw); exact {
				t.Fatal("incomplete wire item accepted")
			}
		})
	}
	for _, raw := range []string{`{"error":"temporarily unavailable"}`, `{}`, `{"items":null}`, `{"items":[`, strings.Repeat("x", 32)} {
		if exact, _, known := exactListingPage([]byte(raw)); exact || known {
			t.Fatal("unreadable API response became known listing shape")
		}
	}
}
