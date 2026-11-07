package indexer

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func trRawPeerFixture(t *testing.T) tokenRiotCompleteHistoryFixture {
	t.Helper()
	f := trCompleteFixture(t, "pair")
	f.ask.Assets = nil
	f.ask.Lovelace = "60000000"
	auth, err := cardano.AuthenticateTokenRiotCompleteOrder(f.ask, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	actor, err := cardano.TokenRiotPayToAddress(auth.Datum.Owner, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.plan, err = cardano.PlanTokenRiotCompleteOffer(f.ask, *f.offer, f.configuration, actor, nil, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.inputs = []cardano.UTxO{f.ask, f.funding, *f.offer}
	f.outputs = map[uint32]cardano.UTxO{}
	total := new(big.Int)
	for _, u := range f.inputs {
		total.Add(total, u.Quantity("lovelace"))
	}
	for i, out := range f.plan.Outputs {
		coins := new(big.Int).Set(out.Lovelace)
		if coins.Cmp(big.NewInt(1000000)) < 0 {
			coins.SetInt64(1000000)
		}
		f.outputs[uint32(i)] = cardano.UTxO{Address: out.Address, Lovelace: coins.String(), Assets: append([]cardano.Asset{}, out.Assets...)}
		total.Sub(total, coins)
	}
	total.Sub(total, f.fee)
	f.outputs[3] = cardano.UTxO{Address: actor, Lovelace: total.String(), Assets: append([]cardano.Asset{}, f.funding.Assets...)}
	return f
}
func TestTokenRiotRawPeerHistoryDirectionAndNetAcquisition(t *testing.T) {
	e := legacyJPGEngine()
	f := trRawPeerFixture(t)
	proof := e.tokenRiotCompleteSaleProof(f.ask, f.offer, f.offer.Ref, f.plan, f.inputs, f.outputs, f.fee)
	if proof.Action != "raw-swap" || proof.TargetSourceOrder == nil || proof.TargetSourceOrder.Source.Ref != f.ask.Ref || proof.OrderID != f.plan.Manifest.OrderID || proof.PriceLovelace != "0" || len(proof.Members) != 0 || len(proof.PriceAssets) != 2 {
		t.Fatal("raw exchange identities or zero-volume proof lost", proof)
	}
	for _, kind := range []string{"maker-self-funded-ada", "native-destination", "peer-ada-shortfall", "wrong-fee", "missing-funding", "duplicate-source"} {
		t.Run(kind, func(t *testing.T) {
			f := trRawPeerFixture(t)
			switch kind {
			case "maker-self-funded-ada":
				f.inputs = append(f.inputs, cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("8", 64)}, Address: f.plan.Outputs[1].Address, Lovelace: f.ask.Lovelace})
				out := f.outputs[3]
				out.Lovelace = new(big.Int).Add(out.Quantity("lovelace"), f.ask.Quantity("lovelace")).String()
				f.outputs[3] = out
			case "native-destination":
				out := f.outputs[0]
				out.Address = f.plan.Outputs[1].Address
				f.outputs[0] = out
			case "peer-ada-shortfall":
				out := f.outputs[1]
				out.Lovelace = "59999999"
				f.outputs[1] = out
				change := f.outputs[3]
				change.Lovelace = new(big.Int).Add(change.Quantity("lovelace"), big.NewInt(1)).String()
				f.outputs[3] = change
			case "wrong-fee":
				out := f.outputs[2]
				out.Lovelace = "0"
				f.outputs[2] = out
			case "missing-funding":
				f.inputs = []cardano.UTxO{f.ask, *f.offer}
			case "duplicate-source":
				f.inputs = append(f.inputs, f.ask)
			}
			if got := e.tokenRiotCompleteSaleProof(f.ask, f.offer, f.offer.Ref, f.plan, f.inputs, f.outputs, f.fee); got.Action != "" {
				t.Fatal("invalid raw swap admitted", kind, got)
			}
		})
	}
}
func TestTokenRiotRawPeerCanonicalSQLRollbackReplayAndDiscovery(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	f := trRawPeerFixture(t)
	_, offer, err := cardano.TokenRiotMarketDocuments(*f.offer, &f.ask, "mainnet")
	if err != nil || offer == nil || offer["targetSourceOrder"] == nil {
		t.Fatal("raw peer live readmodel missing", offer, err)
	}
	if err = store.UpsertOffer(ctx, e.DB.Pool, offer, "raw-peer"); err != nil {
		t.Fatal(err)
	}
	for _, a := range f.offer.Assets {
		page, err := e.DB.AssetPage(ctx, a.Unit)
		if err != nil || page["resolved"] == nil || len(page["catalog"].(store.Document)["offers"].([]store.Document)) != 1 {
			t.Fatal("actual offered-member discovery failed", page, err)
		}
		l := page["resolved"].(store.Document)["listing"].(store.Document)
		if l["seller"] != "" || l["marketOrder"] != nil || l["asset"].(store.Document)["quantity"] != nil {
			t.Fatal("raw source fabricated an NFT ask", l)
		}
	}
	source, outputs := persistTRCompleteHistory(t, e, f)
	proof, err := e.spendEvidence(ctx, source, "tokenriot", outputs)
	if err != nil || proof.Action != "raw-swap" {
		t.Fatal("retained raw swap proof missing", proof, err)
	}
	listing, offer, err := e.decoded(ctx, source, "tokenriot")
	if err != nil || listing != nil || offer == nil || offer["targetSourceOrder"] == nil {
		t.Fatal("authentic raw peer readmodel lost", listing, offer, err)
	}
	tokenRiotHistoryOnlyUpstream(t, e, 131)
	work := Work{Kind: "spend-tx", Venue: "tokenriot", Address: f.ask.Address, TxHash: source.Spent.TxHash, Match: &source}
	if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.tr_raw_peer_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced raw peer atomic rollback'; END $$; CREATE TRIGGER tr_raw_peer_fail BEFORE INSERT ON activity FOR EACH STATEMENT EXECUTE FUNCTION application.tr_raw_peer_fail()`); err != nil {
		t.Fatal(err)
	}
	if err = e.Process(ctx, claimWork(t, e, work)); err == nil {
		t.Fatal("forced raw peer rollback did not fail")
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity)+(SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("raw peer rollback leaked", count, err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER tr_raw_peer_fail ON activity; DROP FUNCTION application.tr_raw_peer_fail()`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
			t.Fatal("raw peer canonical replay failed", err)
		}
	}
	var events, sales, traded, books int
	var volume string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity WHERE kind='accept'),(SELECT count(*) FROM sales),(SELECT count(*) FROM activity_members WHERE role='traded')+(SELECT count(*) FROM sale_members),(SELECT count(*) FROM offers),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&events, &sales, &traded, &books, &volume); err != nil || events != 1 || sales != 0 || traded != 0 || books != 0 || volume != "0" {
		t.Fatal("raw peer duplicated or inferred NFT/volume", events, sales, traded, books, volume, err)
	}
	var event store.Document
	if err = e.DB.Pool.QueryRow(ctx, `SELECT body FROM activity WHERE kind='accept'`).Scan(&event); err != nil {
		t.Fatal(err)
	}
	a := store.MarketOrderDocument(event)
	b := store.MarketOrderDocument(store.Document{"marketOrder": event["targetSourceOrder"]})
	if a == nil || b == nil || store.String(a, "orderId") != f.plan.Manifest.OrderID || store.String(b, "orderId") != f.plan.TargetManifest.OrderID || event["members"] != nil {
		t.Fatal("both original source identities were not retained", event)
	}
}
