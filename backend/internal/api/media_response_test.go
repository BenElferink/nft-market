package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestMediaResponseKeepsOriginalAndStripsRetiredDescriptors(t *testing.T) {
	image := "ipfs://QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/art.png"
	input := store.Document{"image": image, "imageDelivery": store.Document{"small": "https://obsolete.example/small"}, "privateKey": "hidden"}
	r := httptest.NewRequest("GET", "https://api.aggro.pro/collections/cardano/policy/mint-image", nil)
	r.Pattern = "GET /collections/{chain}/{policy}/mint-image"
	w := httptest.NewRecorder()
	(&Server{}).wrap(func(*http.Request) (any, error) { return input, nil }, 0)(w, r)
	var out store.Document
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || out["image"] != image || len(out) != 1 {
		t.Fatal(w.Code, out)
	}
	if input["imageDelivery"] == nil {
		t.Fatal("response projection mutated its source")
	}
}

func TestDeskResponsePreservesKnownPreviewAndNullCollection(t *testing.T) {
	for _, preview := range []string{"", "ipfs://known/latest.png"} {
		for _, exists := range []bool{false, true} {
			var collection store.Document
			if exists {
				collection = store.Document{"policyId": strings.Repeat("a", 56), "title": "Known", "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": "", "latestMintImage": preview}
			}
			value := store.Document{"collection": collection, "listings": []store.Document{}, "offers": []store.Document{}, "sales": []store.Document{}, "latestMintImage": preview, "hasMore": false}
			projected, err := projectResponse("GET /collections/{chain}/{policy}/desk", value)
			if err != nil {
				t.Fatal(err)
			}
			out := projected.(map[string]any)
			if out["latestMintImage"] != preview {
				t.Fatal(out)
			}
			if exists {
				if out["collection"].(map[string]any)["latestMintImage"] != preview {
					t.Fatal(out)
				}
			} else if out["collection"] != nil {
				t.Fatal("null collection changed", out)
			}
		}
	}
}
