package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/mediadelivery"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const deliveryCID = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"

func deliveryServer() *Server {
	return &Server{Config: config.Config{MediaDeliveryProvider: "wsrv"}}
}

func TestMediaDeliveryEnrichesNestedResponsesWithoutChangingOriginals(t *testing.T) {
	image := "https://gateway.pinata.cloud/ipfs/" + deliveryCID
	file := store.Document{"src": image + "/movie.mp4", "mime": "video/mp4"}
	input := store.Document{"listings": []store.Document{{"image": image, "files": []any{file}}}, "collections": []any{store.Document{"logo": image, "banner": "https://cdn.example/banner.png"}}, "activity": []any{store.Document{"image": image, "collectionLogo": image}}, "collection": store.Document{"title": "Known"}, "latestMintImage": image}
	out := deliveryServer().enrichMedia(input).(map[string]any)
	listings := out["listings"].([]any)
	listing := listings[0].(map[string]any)
	descriptor, ok := listing["imageDelivery"].(*mediadelivery.Delivery)
	if !ok {
		t.Fatal("missing provider descriptor", listing)
	}
	parsed, err := url.Parse(descriptor.Small)
	if err != nil || parsed.Host != "wsrv.nl" || parsed.Query().Get("url") != image {
		t.Fatal("unexpected provider descriptor", descriptor, err)
	}
	if listing["image"] != image || listing["imageDelivery"] == nil {
		t.Fatal(listing)
	}
	files := listing["files"].([]any)
	if files[0].(map[string]any)["src"] != file["src"] || files[0].(map[string]any)["delivery"] == nil {
		t.Fatal(files)
	}
	collection := out["collection"].(map[string]any)
	if collection["latestMintImage"] != image || collection["latestMintImageDelivery"] == nil {
		t.Fatal(collection)
	}
	collections := out["collections"].([]any)
	if collections[0].(map[string]any)["logoDelivery"] == nil || collections[0].(map[string]any)["bannerDelivery"] != nil {
		t.Fatal(collections)
	}
	if _, ok := input["imageDelivery"]; ok || file["delivery"] != nil {
		t.Fatal("input mutated")
	}
}

func TestMediaDeliveryBeforeProjectionAndNoArbitraryDeliveryEndpoint(t *testing.T) {
	s := deliveryServer()
	r := httptest.NewRequest("GET", "https://api.aggro.pro/collections/cardano/policy/mint-image", nil)
	r.Pattern = "GET /collections/{chain}/{policy}/mint-image"
	w := httptest.NewRecorder()
	s.wrap(func(*http.Request) (any, error) {
		return store.Document{"image": "ipfs://" + deliveryCID, "privateKey": "hidden"}, nil
	}, 0)(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "imageDelivery") || strings.Contains(w.Body.String(), "hidden") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/v1/image?cid="+deliveryCID, nil))
	if w.Code != 404 {
		t.Fatal("API exposed an arbitrary delivery endpoint", w.Code)
	}
}

func TestDisabledDeliveryRemovesUntrustedExistingDescriptors(t *testing.T) {
	s := &Server{}
	input := store.Document{"image": "ipfs://" + deliveryCID, "imageDelivery": store.Document{"small": "https://evil.example", "large": "https://evil.example"}}
	out := s.enrichMedia(input).(map[string]any)
	if out["imageDelivery"] != nil || out["image"] != input["image"] {
		t.Fatal(out)
	}
}

func TestDeskLatestMintClearsStaleCollectionDescriptor(t *testing.T) {
	input := store.Document{"collection": store.Document{"latestMintImage": "ipfs://" + deliveryCID}, "latestMintImage": ""}
	out := deliveryServer().enrichMedia(input).(map[string]any)["collection"].(map[string]any)
	if out["latestMintImage"] != "" || out["latestMintImageDelivery"] != nil {
		t.Fatal(out)
	}
}

func TestDeskLatestMintOverridesNestedIdentityAndDescriptor(t *testing.T) {
	old := "ipfs://" + deliveryCID + "/old.png"
	latest := "ipfs://" + deliveryCID + "/new.png"
	input := store.Document{"collection": store.Document{"latestMintImage": old}, "latestMintImage": latest}
	out := deliveryServer().enrichMedia(input).(map[string]any)
	collection := out["collection"].(map[string]any)
	if collection["latestMintImage"] != latest || *collection["latestMintImageDelivery"].(*mediadelivery.Delivery) != *out["latestMintImageDelivery"].(*mediadelivery.Delivery) {
		t.Fatal(collection)
	}
	if input["collection"].(map[string]any)["latestMintImage"] != old {
		t.Fatal("input collection mutated", input)
	}
}

func TestMediaDeliveryPreservesJSONNullValues(t *testing.T) {
	var document store.Document
	var documents []store.Document
	var values []any
	for _, input := range []any{document, documents, values, store.Document{"collection": document, "latestMintImage": "", "documents": documents, "values": values}} {
		before, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		after, err := json.Marshal(deliveryServer().enrichMedia(input))
		if err != nil || string(before) != string(after) {
			t.Fatalf("JSON null changed: before=%s after=%s error=%v", before, after, err)
		}
	}
}

func TestDeliverySchemasPreserveNestedDescriptors(t *testing.T) {
	d := &mediadelivery.Delivery{Small: "https://images.example/small", Large: "https://images.example/large"}
	for _, test := range []struct {
		name  string
		value any
		field string
	}{{"AssetMedia", store.Document{"src": "ipfs://" + deliveryCID, "delivery": d}, "delivery"}, {"CollectionRecord", store.Document{"policyId": strings.Repeat("a", 56), "title": "Collection", "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": "", "latestMintImage": "ipfs://" + deliveryCID, "latestMintImageDelivery": d}, "latestMintImageDelivery"}} {
		b, _ := json.Marshal(test.value)
		var wire any
		json.Unmarshal(b, &wire)
		out, err := project(contractRef("#/components/schemas/"+test.name), wire)
		if err != nil || out.(map[string]any)[test.field] == nil {
			t.Fatal(test.name, out, err)
		}
	}
}
