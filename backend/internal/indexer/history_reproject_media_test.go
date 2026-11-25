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
