package store

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestAssetImageGateListsOnlyImagesAndDetectsGIF(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("c", 56)
	put := func(name, image string, files any) string {
		doc := Document{"unit": p + name, "policyId": p, "assetName": name, "quantity": "1", "name": name, "image": image, "createdAtSlot": int64(1), "fetchedAt": int64(1), "complete": true}
		if files != nil {
			doc["files"] = files
		}
		if err := UpsertAsset(ctx, db.Pool, doc); err != nil {
			t.Fatal(err)
		}
		return p + name
	}
	for _, test := range []struct {
		name string
		unit string
		want AssetImage
	}{
		{"no image", put("01", "", nil), AssetImage{}},
		{"png", put("02", "ipfs://QmA/a.png", nil), AssetImage{Listed: true}},
		{"gif path", put("03", "ipfs://QmA/a.GIF", nil), AssetImage{Listed: true, GIF: true}},
		{"gif with query", put("04", "https://x.example/a.gif?v=1", nil), AssetImage{Listed: true, GIF: true}},
		{"gif mime", put("05", "ipfs://QmA/opaque", []any{map[string]any{"src": "ipfs://QmA/opaque", "mime": "Image/GIF"}}), AssetImage{Listed: true, GIF: true}},
		{"other mime", put("06", "ipfs://QmA/opaque", []any{map[string]any{"mime": "image/png"}, "junk"}), AssetImage{Listed: true}},
		{"gif-like name", put("07", "ipfs://QmA/agif", nil), AssetImage{Listed: true}},
		{"not catalogued", p + "ff", AssetImage{}},
	} {
		got, err := db.AssetImageGate(ctx, test.unit)
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got %+v err=%v want %+v", test.name, got, err, test.want)
		}
	}
}
