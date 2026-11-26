package indexer

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// #289: reprojecting an asset must store the ipfs:// reference form and never the
// Pinata gateway URL, whether the metadata image was written as ipfs://,
// ipfs://ipfs/ or a raw CID, or the retained history row still holds the form
// the indexer wrote before #251.
func TestReprojectionStoresIPFSReferenceNeverPinataGateway(t *testing.T) {
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	const gateway = "https://gateway.pinata.cloud/ipfs/"
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	p := strings.Repeat("b", 56)
	seedHistoryCursor(t, e, 5000)
	inputs := map[string]string{"01": "ipfs://" + cid, "02": "ipfs://ipfs/" + cid, "03": cid, "04": "ipfs://" + cid}
	var txs []store.Document
	for name, image := range inputs {
		txs = append(txs, metadataTx(p, name, "1", store.Document{"name": "N" + name, "image": image, "files": []any{store.Document{"src": image, "mediaType": "image/png"}}}))
	}
	commitHistoryPull(t, e, []Block{{Slot: 100, Transactions: txs}})
	// Simulate a history row written before #251: display fields in gateway form.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_assets SET metadata=jsonb_set(jsonb_set(metadata,'{image}',to_jsonb($2::text)),'{files}',jsonb_build_array(jsonb_build_object('src',$2::text,'mime','image/png'))) WHERE unit=$1`, p+"04", gateway+cid); err != nil {
		t.Fatal(err)
	}
	for name := range inputs {
		unit := p + name
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.projectHistoryAsset(ctx, tx, unit) }); err != nil {
			t.Fatal(err)
		}
		var image, body string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT image,(body-'metadata')::text FROM assets WHERE unit=$1`, unit).Scan(&image, &body); err != nil {
			t.Fatal(unit, err)
		}
		if image != "ipfs://"+cid || strings.Contains(body, "gateway.pinata.cloud") || !strings.Contains(body, `"src": "ipfs://`+cid+`"`) && !strings.Contains(body, `"src":"ipfs://`+cid+`"`) {
			t.Fatalf("asset %s stored image=%q body=%s", name, image, body)
		}
	}
	var logo, banner string
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT logo,banner FROM collections WHERE policy_id=$1`, p).Scan(&logo, &banner); err != nil {
		t.Fatal("collection row missing", err)
	}
	if logo != "ipfs://"+cid || banner != "ipfs://"+cid {
		t.Fatal("collection media not in ipfs form", logo, banner)
	}
}

func TestCanonicalizeAssetMediaKeepsRawMetadata(t *testing.T) {
	d := store.Document{"image": "https://gateway.pinata.cloud/ipfs/QmX/a%20b.png#f", "files": []store.Document{{"src": "https://gateway.pinata.cloud/ipfs/QmX/a%20b.png#f"}, {"src": "https://cdn.example/a.png"}}, "metadata": store.Document{"image": "https://gateway.pinata.cloud/ipfs/QmX"}}
	canonicalizeAssetMedia(d)
	files := d["files"].([]store.Document)
	if d["image"] != "ipfs://QmX/a%20b.png#f" || files[0]["src"] != "ipfs://QmX/a%20b.png#f" || files[1]["src"] != "https://cdn.example/a.png" || d["metadata"].(store.Document)["image"] != "https://gateway.pinata.cloud/ipfs/QmX" {
		t.Fatal(d)
	}
}

// #289: an asset the #252 backfill already converted stays in ipfs:// form when
// it is reprojected from a history row that still holds the pre-#251 gateway
// form, through the window projection and through the metadata repair UPDATE.
func TestReprojectingBackfilledAssetNeverStoresGatewayMedia(t *testing.T) {
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	const gateway = "https://gateway.pinata.cloud/ipfs/"
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	p := strings.Repeat("c", 56)
	unit := p + "01"
	seedHistoryCursor(t, e, 5000)
	commitHistoryPull(t, e, []Block{{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "N", "image": "ipfs://" + cid + "/a%20b.png", "files": []any{store.Document{"src": "ipfs://" + cid + "/a%20b.png", "mediaType": "image/png"}}})}}})
	// The retained history row holds the gateway form; the catalogue row is backfilled.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_assets SET metadata=jsonb_set(jsonb_set(metadata,'{image}',to_jsonb($2::text)),'{files}',jsonb_build_array(jsonb_build_object('src',$2::text,'mime','image/png'))) WHERE unit=$1`, unit, gateway+cid+"/a%20b.png"); err != nil {
		t.Fatal(err)
	}
	check := func(path string) {
		t.Helper()
		var image, body string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT image,(body-'metadata')::text FROM assets WHERE unit=$1`, unit).Scan(&image, &body); err != nil {
			t.Fatal(path, err)
		}
		if image != "ipfs://"+cid+"/a%20b.png" || strings.Contains(body, "gateway.pinata.cloud") {
			t.Fatalf("%s stored image=%q body=%s", path, image, body)
		}
	}
	for _, path := range []struct {
		name    string
		project func(tx pgx.Tx) error
	}{
		{"window projection", func(tx pgx.Tx) error { return e.projectHistoryAsset(ctx, tx, unit) }},
		{"metadata repair", func(tx pgx.Tx) error { return e.updateRepairedAsset(ctx, tx, unit) }},
	} {
		if _, err := e.DB.Pool.Exec(ctx, `UPDATE assets SET image=replace(image,$2,'ipfs://'),body=replace(body::text,$2,'ipfs://')::jsonb WHERE unit=$1`, unit, gateway); err != nil {
			t.Fatal(err)
		}
		if err := e.DB.WithTx(ctx, path.project); err != nil {
			t.Fatal(path.name, err)
		}
		check(path.name)
	}
}

// #289: activity copies media from a stored listing snapshot, which can predate
// the backfill; the write itself converts it, on insert and on conflict update.
func TestPersistEventSwapsGatewayMedia(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("d", 56)
	for _, cid := range []string{"QmInsert", "QmConflict"} {
		d := store.Document{"id": "list:guard", "kind": "list", "venue": "aggro", "chain": "cardano", "at": "2026-11-26T00:00:00Z", "policyId": p, "unit": p + "01", "name": "n", "image": "https://gateway.pinata.cloud/ipfs/" + cid, "amountLovelace": "5"}
		if err := PersistEvent(ctx, e.DB.Pool, d); err != nil {
			t.Fatal(err)
		}
		var image, body string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body->>'image',body::text FROM activity WHERE chain='cardano' AND id='list:guard'`).Scan(&image, &body); err != nil {
			t.Fatal(err)
		}
		if image != "ipfs://"+cid || strings.Contains(body, "gateway.pinata.cloud") {
			t.Fatalf("activity stored image=%q", image)
		}
	}
}
