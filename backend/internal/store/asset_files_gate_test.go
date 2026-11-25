package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestAssetFilesGateReturnsFilesAndRawMetadataFiles(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("d", 56)
	put := func(name string, doc Document) string {
		base := Document{"unit": p + name, "policyId": p, "assetName": name, "quantity": "1", "name": name, "image": "", "createdAtSlot": int64(1), "fetchedAt": int64(1), "complete": true}
		for k, v := range doc {
			base[k] = v
		}
		if err := UpsertAsset(ctx, db.Pool, base); err != nil {
			t.Fatal(err)
		}
		return p + name
	}
	both := put("01", Document{
		"files":    []any{map[string]any{"src": "ipfs://QmA/a.png"}, map[string]any{"src": "ipfs://QmB/index.html", "mime": "text/html"}},
		"metadata": map[string]any{"image": "ipfs://QmA/a.png", "files": []any{map[string]any{"src": "ipfs://QmB/index.html", "mediaType": "text/html"}}},
	})
	bare := put("02", Document{})
	objectFiles := put("03", Document{"metadata": map[string]any{"files": map[string]any{"src": "ipfs://QmA/a.png"}}})

	got, err := db.AssetFilesGate(ctx, both)
	if err != nil || !got.Listed {
		t.Fatalf("both: %+v err=%v", got, err)
	}
	var files []map[string]any
	var meta struct {
		Files []map[string]any `json:"files"`
	}
	if json.Unmarshal(got.Files, &files) != nil || len(files) != 2 || files[1]["src"] != "ipfs://QmB/index.html" {
		t.Errorf("files %s", got.Files)
	}
	if json.Unmarshal(got.Metadata, &meta) != nil || len(meta.Files) != 1 || meta.Files[0]["src"] != "ipfs://QmB/index.html" {
		t.Errorf("metadata %s", got.Metadata)
	}
	// Missing or non-array lists come back as empty arrays, never NULL.
	for name, unit := range map[string]string{"no files": bare, "object files": objectFiles} {
		got, err := db.AssetFilesGate(ctx, unit)
		if err != nil || !got.Listed || string(got.Metadata) != `{"files": []}` {
			t.Errorf("%s: %+v err=%v", name, got, err)
		}
	}
	if got, err := db.AssetFilesGate(ctx, p+"ff"); err != nil || got.Listed {
		t.Errorf("not catalogued: %+v err=%v", got, err)
	}
}

// #289: the assets write never stores the Pinata gateway form.
func TestUpsertAssetSwapsGatewayMediaToIPFSReference(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("e", 56)
	const gw = "https://gateway.pinata.cloud/ipfs/"
	d := Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1", "name": "n", "image": gw + "QmA/a%20b.png#f", "createdAtSlot": int64(1), "fetchedAt": int64(1), "complete": true,
		"files": []Document{{"src": gw + "QmA/a%20b.png#f"}, {"src": "https://cdn.example/x.png"}}, "metadata": Document{"image": gw + "QmRaw"}}
	if err := UpsertAsset(ctx, db.Pool, d); err != nil {
		t.Fatal(err)
	}
	var image, src0, src1, raw string
	if err := db.Pool.QueryRow(ctx, `SELECT image,body->'files'->0->>'src',body->'files'->1->>'src',body->'metadata'->>'image' FROM assets WHERE unit=$1`, p+"01").Scan(&image, &src0, &src1, &raw); err != nil {
		t.Fatal(err)
	}
	if image != "ipfs://QmA/a%20b.png#f" || src0 != image || src1 != "https://cdn.example/x.png" || raw != gw+"QmRaw" {
		t.Fatal(image, src0, src1, raw)
	}
}
