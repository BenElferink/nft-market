package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"testing"
)

func jpgOwnerCancelHistoryValues(t *testing.T, mixed bool) jpgBatchHistoryFixture {
	f := jpgBatchHistoryValues(t, true, false, true)
	for i := range 2 {
		if !mixed || i == 0 {
			f.history.Inputs[i+1].Assets = []cardano.Asset{}
			out := f.outputs[f.refund[i]]
			out.Assets = []cardano.Asset{}
			f.outputs[f.refund[i]] = out
		}
		g, err := cardano.ParseJPGOwnerCancelSource(f.history.Inputs[i+1], "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		f.orders[i] = g
	}
	return f
}
func TestJPGOwnerCancelBatchHistorySourceShapes(t *testing.T) {
	e := legacyJPGEngine()
	for _, mixed := range []bool{false, true} {
		f := jpgOwnerCancelHistoryValues(t, mixed)
		proofs, ok := e.jpgGeneralBatchSaleEvidence(f.history, 0, f.outputs, f.fee)
		if !ok || len(proofs) != 2 {
			t.Fatal("C0 offer/source group proof missing", mixed, proofs)
		}
		for i, u := range f.history.Inputs[1:] {
			p := proofs[u.Ref]
			want := "cancel-offer"
			if mixed && i == 1 {
				want = "unlist"
			}
			if p.Action != want || p.PriceLovelace != "0" || len(p.Members) != len(u.Assets) {
				t.Fatal("offer targets became returned or sold source assets", p, u)
			}
		}
		bad := f.outputs[f.refund[0]]
		bad.Lovelace = "0"
		f.outputs[f.refund[0]] = bad
		if _, ok = e.jpgGeneralBatchSaleEvidence(f.history, 0, f.outputs, f.fee); ok {
			t.Fatal("source ADA diversion accepted")
		}
	}
}
func TestJPGOwnerCancelBatchCanonicalSQLRollbackReplay(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		name := "offers"
		if mixed {
			name = "mixed"
		}
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := jpgOwnerCancelHistoryValues(t, mixed)
			sources, outs := persistJPGGeneralBatchHistory(t, e, f, 0)
			for i, source := range sources {
				p, err := e.spendEvidence(ctx, source, "jpg-v2", outs)
				want := "cancel-offer"
				if mixed && i == 1 {
					want = "unlist"
				}
				if err != nil || p.Action != want || p.OrderID != f.orders[i].Manifest.OrderID || p.PriceLovelace != "0" {
					t.Fatal("canonical C0 shape", p, err)
				}
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_c0_fail_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced C0 rollback'; END $$; CREATE TRIGGER jpg_c0_fail_event BEFORE INSERT ON activity FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_c0_fail_event()`); err != nil {
				t.Fatal(err)
			}
			job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: sources[0].Address, TxHash: sources[0].Spent.TxHash, Match: &sources[0]})
			if err := e.Process(ctx, job); err == nil {
				t.Fatal("forced rollback missing")
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity)+(SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial cancellation accounting", count, err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_c0_fail_event ON activity; DROP FUNCTION application.jpg_c0_fail_event()`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "jpg-v2", Address: sources[0].Address, TxHash: sources[0].Spent.TxHash, Match: &sources[0]})
				if err := e.Process(ctx, job); err != nil {
					t.Fatal(err)
				}
			}
			var events, allEvents, sales, members int
			var volume string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity WHERE body->>'txHash'=$1),(SELECT count(*) FROM activity),(SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`, sources[0].Spent.TxHash).Scan(&events, &allEvents, &sales, &members, &volume); err != nil || events != 2 || allEvents != 4 || sales != 0 || members != 0 || volume != "0" {
				t.Fatal("cancellation duplicated or created sales", events, allEvents, sales, members, volume, err)
			}
		})
	}
}
