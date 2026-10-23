package transactions

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func constrainFixtureListing(f *fixture) {
	source := f.provider.rows[0].Ref
	f.request.Intent.Build.Items[0].SourceUTxO = &source
	f.request.Intent.Build.Items[0].MaxRoyaltyBPS = "0"
}

func TestPrepareExactSourceListingReviewsCurrentRoyaltyWithoutMutatingDraft(t *testing.T) {
	f := newFixture(t)
	constrainFixtureListing(f)
	f.request.Intent.Build.Items[0].MaxRoyaltyBPS = ""
	prepared, err := f.service.Prepare(context.Background(), PrepareRequest{Intent: f.request.Intent, Wallet: f.request.Wallet})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Build.Items[0].MaxRoyaltyBPS != "0" || prepared.Build.Items[0].SourceUTxO == nil || *prepared.Build.Items[0].SourceUTxO != f.provider.rows[0].Ref || !prepared.AggroService || prepared.Venue != "aggro" {
		t.Fatalf("wrong prepared listing: %#v", prepared)
	}
	if f.request.Intent.Build.Items[0].MaxRoyaltyBPS != "" {
		t.Fatal("preparation mutated the unreviewed caller draft")
	}
	f.request.Intent = prepared
	if _, err = f.service.Validate(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
	f.sign(t, f.key)
	if _, err = f.service.Submit(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareExactSourceListingRefreshesNonzeroRoyaltyCeiling(t *testing.T) {
	f := newFixture(t)
	constrainFixtureListing(f)
	key, _ := paymentKey(f.wallet, "mainnet")
	f.provider.rows[1].Datum = registryData(t, f.unit[:56], key, 500, strings.Repeat("99", 32), "", "")
	prepared, err := f.service.Prepare(context.Background(), PrepareRequest{Intent: f.request.Intent, Wallet: f.request.Wallet})
	if err != nil || prepared.Build.Items[0].MaxRoyaltyBPS != "500" {
		t.Fatalf("fresh registry ceiling was not returned: %#v %v", prepared, err)
	}
	if f.request.Intent.Build.Items[0].MaxRoyaltyBPS != "0" {
		t.Fatal("preparation mutated the old review")
	}
	f.request.Intent = prepared
	ask := constr(0, decodeHex(t, key), decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:]), uint64(50000000), constr(1), constr(1), uint64(500))
	f.outputs[0] = output(t, f.service.Release.Scripts["ask"].Address, 2000000, f.unit, 1, ask)
	f.refresh(t)
	if _, err = f.service.Validate(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
}

func TestExactSourceListingRejectsUnprovenSourcesAndRoyaltyChanges(t *testing.T) {
	cases := map[string]func(*fixture){
		"another current output with same NFT": func(f *fixture) {
			another := f.provider.rows[0]
			another.TxHash = strings.Repeat("cd", 32)
			f.provider.rows = append(f.provider.rows, another)
			f.request.Intent.Build.Items[0].SourceUTxO = &another.Ref
		},
		"source missing":             func(f *fixture) { f.provider.rows = f.provider.rows[1:] },
		"wrong source index":         func(f *fixture) { f.request.Intent.Build.Items[0].SourceUTxO.Index = 1 },
		"missing reviewed royalty":   func(f *fixture) { f.request.Intent.Build.Items[0].MaxRoyaltyBPS = "" },
		"malformed reviewed royalty": func(f *fixture) { f.request.Intent.Build.Items[0].MaxRoyaltyBPS = "-1" },
		"stale reviewed royalty":     func(f *fixture) { f.request.Intent.Build.Items[0].MaxRoyaltyBPS = "500" },
		"unbounded reviewed royalty": func(f *fixture) { f.request.Intent.Build.Items[0].MaxRoyaltyBPS = "2501" },
		"batch with ordinary listing": func(f *fixture) {
			f.request.Intent.Build.Items = append(f.request.Intent.Build.Items, Item{Unit: strings.Repeat("bb", 28) + "01", Quantity: "1", Price: "50000000"})
		},
		"token quantity": func(f *fixture) { f.request.Intent.Build.Items[0].Quantity = "2" },
		"source datum": func(f *fixture) {
			f.provider.rows[0].DatumType, f.provider.rows[0].DatumHash = "hash", strings.Repeat("ee", 32)
		},
		"source reference script": func(f *fixture) {
			f.provider.rows[0].ReferenceScript = &cardano.Script{Language: "Native", CBOR: "8200581c" + strings.Repeat("11", 28)}
		},
		"ceiling changed in ask": func(f *fixture) {
			owner, _ := paymentKey(f.wallet, "mainnet")
			ask := constr(0, decodeHex(t, owner), decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:]), uint64(50000000), constr(1), constr(1), uint64(500))
			f.outputs[0] = output(t, f.service.Release.Scripts["ask"].Address, 2000000, f.unit, 1, ask)
			f.refresh(t)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			constrainFixtureListing(f)
			mutate(f)
			if _, err := f.service.Validate(context.Background(), f.request); err == nil {
				t.Fatal("unverified or changed exact-source listing was accepted")
			}
			if f.provider.submissions != 0 {
				t.Fatal("validation submitted a transaction")
			}
		})
	}
}

func TestPrepareExactSourceListingRejectsForeignOrNonWalletOutputs(t *testing.T) {
	cases := map[string]func(*fixture){
		"missing source":          func(f *fixture) { f.provider.rows = f.provider.rows[1:] },
		"wrong owner":             func(f *fixture) { f.provider.rows[0].Address = f.service.Release.ServiceAddress },
		"script owner":            func(f *fixture) { f.provider.rows[0].Address = f.service.Release.Scripts["ask"].Address },
		"source datum":            func(f *fixture) { f.provider.rows[0].DatumType = "inline" },
		"source reference script": func(f *fixture) { f.provider.rows[0].ReferenceScript = &cardano.Script{} },
		"wrong NFT":               func(f *fixture) { f.provider.rows[0].Assets[0].Unit = strings.Repeat("bb", 28) + "01" },
		"token quantity":          func(f *fixture) { f.provider.rows[0].Assets[0].Quantity = "2" },
		"mixed batch": func(f *fixture) {
			f.request.Intent.Build.Items = append(f.request.Intent.Build.Items, f.request.Intent.Build.Items[0])
		},
		"third party target":                func(f *fixture) { f.request.Intent.Venue = "jpg-v2" },
		"malformed ref":                     func(f *fixture) { f.request.Intent.Build.Items[0].SourceUTxO.Index = 65536 },
		"uncontrolled extra wallet address": func(f *fixture) { f.request.Wallet.Addresses = []string{"not-an-address"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			constrainFixtureListing(f)
			mutate(f)
			if _, err := f.service.Prepare(context.Background(), PrepareRequest{Intent: f.request.Intent, Wallet: f.request.Wallet}); err == nil {
				t.Fatal("unverified exact-source preparation was accepted")
			}
		})
	}
}

func TestExactSourceListingSubmissionRechecksCurrentRegistry(t *testing.T) {
	f := newFixture(t)
	constrainFixtureListing(f)
	if _, err := f.service.Validate(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
	key, _ := paymentKey(f.wallet, "mainnet")
	f.provider.rows[1].Datum = registryData(t, f.unit[:56], key, 500, strings.Repeat("99", 32), "", "")
	f.sign(t, f.key)
	if _, err := f.service.Submit(context.Background(), f.request); err == nil {
		t.Fatal("submission accepted a royalty change after confirmation")
	}
	if f.provider.submissions != 0 {
		t.Fatal("changed listing reached the node")
	}
}
