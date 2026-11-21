package api

import (
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestDeskResponsePassesLatestMintUnitOnlyWhenPresent(t *testing.T) {
	unit := strings.Repeat("a", 56) + "000de14001"
	for _, present := range []bool{true, false} {
		collection := store.Document{"policyId": strings.Repeat("a", 56), "title": "Known", "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": "", "latestMintImage": "ipfs://known"}
		value := store.Document{"collection": collection, "listings": []store.Document{}, "offers": []store.Document{}, "sales": []store.Document{}, "latestMintImage": "ipfs://known", "hasMore": false}
		if present {
			collection["latestMintUnit"] = unit
			value["latestMintUnit"] = unit
		}
		projected, err := projectResponse("GET /collections/{chain}/{policy}/desk", value)
		if err != nil {
			t.Fatal(err)
		}
		out := projected.(map[string]any)
		inner := out["collection"].(map[string]any)
		if present {
			if out["latestMintUnit"] != unit || inner["latestMintUnit"] != unit {
				t.Fatalf("unit dropped by projection: %v", out)
			}
			continue
		}
		if _, has := out["latestMintUnit"]; has {
			t.Fatalf("absent unit appeared at top level: %v", out)
		}
		if _, has := inner["latestMintUnit"]; has {
			t.Fatalf("absent unit appeared on collection: %v", out)
		}
	}
}
