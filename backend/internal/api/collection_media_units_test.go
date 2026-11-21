package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestMintImageReturnsUnitOnlyWhenAnNFTSuppliesIt(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	s := &Server{DB: db}
	p := strings.Repeat("c", 56)
	call := func() store.Document {
		t.Helper()
		r := httptest.NewRequest("GET", "https://api.aggro.pro/collections/cardano/"+p+"/mint-image", nil)
		r.SetPathValue("chain", "cardano")
		r.SetPathValue("policy", p)
		out, err := s.mintImage(r)
		if err != nil {
			t.Fatal(err)
		}
		return out.(store.Document)
	}
	if got := call(); got["image"] != "" || got["unit"] != nil {
		t.Fatalf("empty collection: %v", got)
	}
	for _, a := range []struct {
		name, image string
		slot        int64
	}{{"000de14001", "ipfs://old", 10}, {"000de14002", "ipfs://new", 20}} {
		if err := store.UpsertAsset(ctx, db.Pool, store.Document{"unit": p + a.name, "policyId": p, "assetName": a.name, "quantity": "1", "name": "N", "image": a.image, "createdAtSlot": a.slot, "fetchedAt": int64(1), "complete": true}); err != nil {
			t.Fatal(err)
		}
	}
	got := call()
	if got["image"] != "ipfs://new" || got["unit"] != p+"000de14002" {
		t.Fatalf("mint image: %v", got)
	}
	projected, err := projectResponse("GET /collections/{chain}/{policy}/mint-image", got)
	if err != nil || projected.(map[string]any)["unit"] != p+"000de14002" {
		t.Fatalf("unit dropped by the contract projection: %v %v", projected, err)
	}
}

func TestSignedSettingsSaveSetsLogoAndBannerUnits(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	// Existing owner-approved IPFS media (an unchanged value passes approvedMedia).
	logo, banner := "https://gateway.pinata.cloud/ipfs/bafysetlogo", "ipfs://bafysetbanner"
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET logo=$2,banner=$3,body=body||jsonb_build_object('logo',$2::text,'banner',$3::text) WHERE policy_id=$1`, f.policy, logo, banner); err != nil {
		t.Fatal(err)
	}
	for _, a := range []struct{ name, image string }{{"000de14001", "ipfs://bafysetlogo"}, {"000de14002", "https://gateway.pinata.cloud/ipfs/bafysetbanner"}} {
		if err := store.UpsertAsset(ctx, db.Pool, store.Document{"unit": f.policy + a.name, "policyId": f.policy, "assetName": a.name, "quantity": "1", "name": "N", "image": a.image, "createdAtSlot": int64(5), "fetchedAt": int64(1), "complete": true}); err != nil {
			t.Fatal(err)
		}
	}
	b := f.settings("Units")
	b.Logo, b.Banner = logo, banner
	stake, address, signer := f.ownerDetails()
	signed := stake
	if signed == "" {
		signed = address
	}
	b.proof = signProof(t, settingsMessage(f.policy, b), signed, signer, b.Timestamp)
	result, err := f.server.settings(f.settingsRequest(b))
	if err != nil {
		t.Fatal(err)
	}
	doc := result.(store.Document)
	if store.String(doc, "logoUnit") != f.policy+"000de14001" || store.String(doc, "bannerUnit") != f.policy+"000de14002" {
		t.Fatalf("settings response units: %v", doc)
	}
	var stored string
	if err := db.Pool.QueryRow(ctx, `SELECT body->>'logoUnit' FROM collections WHERE policy_id=$1`, f.policy).Scan(&stored); err != nil || stored != f.policy+"000de14001" {
		t.Fatalf("stored logoUnit=%q %v", stored, err)
	}
}
