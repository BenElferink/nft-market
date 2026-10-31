package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/fxamacker/cbor/v2"
)

func composedSettlementFixture(t *testing.T, e *Engine) ([]provider.Match, []provider.Match) {
	t.Helper()
	r := privateMarketRelease(t)
	e.Provider.Config.Public.Release, e.Provider.Config.KupoURL = r, "https://kupo.fixture"
	hash := strings.Repeat("b", 64)
	aggro := marketMatch(t, "41", 0, hash)
	aggro.Address = r.Scripts["ask"].Address
	aggro.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 123, Content: []any{bytes.Repeat([]byte{0x22}, 28), cbor.Tag{Number: 122, Content: []any{}}}})
	seller, buyer := historyAddress(t, "1"), historyAddress(t, "2")
	outputs := []provider.Match{
		taggedMatch(t, aggro, 0, 0, seller, "12000000", nil),
		taggedMatch(t, aggro, 1, 3, buyer, "2000000", map[string]json.Number{strings.Repeat("a", 56) + ".41": "1"}),
		taggedMatch(t, aggro, 2, 5, r.ServiceAddress, "5000000", nil),
	}
	jpg := marketMatch(t, "42", 1, hash)
	jpg.Address = "addr1w8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7eg0fcr8k"
	jpg.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{[]any{cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x33), uint64(5_000_000)}}, cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x11), uint64(95_000_000)}}}, bytes.Repeat([]byte{0x11}, 28)}})
	jpg.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(3)}})
	jpgTag, err := cardano.JPGV3PaymentTag(jpg.UTxO().Ref)
	if err != nil {
		t.Fatal(err)
	}
	royalty, _ := cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
	outputs = append(outputs,
		foreignEvidenceOutput(t, jpg, 3, cardano.JPGMarketplaceAddress, "2040816", nil, jpgTag),
		foreignEvidenceOutput(t, jpg, 4, royalty, "5000000", nil, nil),
		foreignEvidenceOutput(t, jpg, 5, seller, "95000000", nil, nil),
		foreignEvidenceOutput(t, jpg, 6, buyer, "2000000", map[string]json.Number{strings.Repeat("a", 56) + ".42": "1"}, nil),
	)
	_, wayup, wayupOutputs := wayupNormalWitness(t)
	wayup.Spent.TxHash, wayup.Spent.Point = hash, aggro.Spent.Point
	wayup.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(7)}})
	wayup.Created = aggro.Created
	wayupOutputs[3].Address, _ = cardano.FromKeys(strings.Repeat("77", 28), strings.Repeat("88", 28), "mainnet")
	for i := range wayupOutputs {
		wayupOutputs[i].TxHash, wayupOutputs[i].Index = hash, uint32(i+7)
		wayupOutputs[i].Created = outputs[0].Created
	}
	outputs = append(outputs, wayupOutputs...)
	e.Venues = []Venue{{Venue: "jpg-v3", Address: jpg.Address}, {Venue: "wayup", Address: wayup.Address}}
	return []provider.Match{aggro, jpg, wayup}, outputs
}

func TestComposedSettlementIndexesEachExactOrderOnce(t *testing.T) {
	for _, scenario := range []string{"buy", "foreign-fee-underpaid", "foreign-tag-wrong-outref", "foreign-offset-reuse", "aggro-tag-wrong-outref", "wayup-tag-wrong-outref", "unlist", "duplicate-output", "rollback"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			inputs, outputs := composedSettlementFixture(t, e)
			want := map[string]string{"aggro": "10000000", "jpg-v3": "102040816", "wayup": "10000000"}
			switch scenario {
			case "foreign-fee-underpaid":
				outputs[3].Value.Coins = "2040815"
				delete(want, "jpg-v3")
			case "foreign-tag-wrong-outref":
				wrongTag, _ := cardano.JPGV3PaymentTag(inputs[0].UTxO().Ref)
				outputs[3].Datum = cborHex(t, wrongTag)
				delete(want, "jpg-v3")
			case "foreign-offset-reuse":
				inputs[1].Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(7)}})
				delete(want, "jpg-v3")
			case "aggro-tag-wrong-outref":
				outputs[0] = taggedMatch(t, inputs[1], 0, 0, outputs[0].Address, "12000000", nil)
				delete(want, "aggro")
			case "wayup-tag-wrong-outref":
				wrongTag, _ := cardano.JPGV3PaymentTag(inputs[1].UTxO().Ref)
				outputs[7].Datum = cborHex(t, wrongTag)
				delete(want, "wayup")
			case "unlist":
				inputs[0].Spent.Redeemer = "d87980"
				inputs[1].Spent.Redeemer, inputs[2].Spent.Redeemer = "d87a80", "d87a80"
				want = map[string]string{}
			case "duplicate-output":
				outputs = append(outputs, outputs[3])
				want = map[string]string{}
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, inputs[0].Spent.TxHash) {
					return upstreamJSON(outputs), nil
				}
				for _, input := range inputs {
					if strings.HasSuffix(req.URL.Path, input.Address) {
						return upstreamJSON([]provider.Match{input}), nil
					}
				}
				return upstreamJSON([]provider.Match{}), nil
			}))}
			work := Work{Kind: "spend-tx", TxHash: inputs[0].Spent.TxHash, Match: &inputs[0], Venue: "aggro", Address: inputs[0].Address}
			if scenario == "duplicate-output" {
				if err := e.Process(ctx, claimWork(t, e, work)); err == nil || !strings.Contains(err.Error(), "duplicate transaction output proof") {
					t.Fatal("duplicate outref reached mixed accounting", err)
				}
				var leaked int
				if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM spent_market_outputs)`).Scan(&leaked); err != nil || leaked != 0 {
					t.Fatal("invalid produced set leaked projections", leaked, err)
				}
				return
			}
			if scenario == "rollback" {
				if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.nft173_fail_composed_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced composed rollback'; END $$; CREATE TRIGGER nft173_fail_composed_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.nft173_fail_composed_sale()`); err != nil {
					t.Fatal(err)
				}
				if err := e.Process(ctx, claimWork(t, e, work)); err == nil {
					t.Fatal("forced composed projection rollback succeeded")
				}
				var leaked int
				if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM spent_market_outputs)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&leaked); err != nil || leaked != 0 {
					t.Fatal("composed failure leaked partial projections", leaked, err)
				}
				if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER nft173_fail_composed_sale ON sales; DROP FUNCTION application.nft173_fail_composed_sale()`); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
				var sales, tombstones, books int
				var volume string
				if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM spent_market_outputs),(SELECT count(*) FROM listings)+(SELECT count(*) FROM offers),(SELECT COALESCE(sum(volume_lovelace),0)::text FROM market_volume_totals)`).Scan(&sales, &tombstones, &books, &volume); err != nil || sales != len(want) || tombstones != 3 || books != 0 {
					t.Fatal("composed reconciliation duplicated or omitted orders", sales, tombstones, books, volume, want, err)
				}
				expectedVolume := int64(0)
				for venue, price := range want {
					var count int
					if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales WHERE body->>'venue'=$1 AND price_lovelace=$2`, venue, price).Scan(&count); err != nil || count != 1 {
						t.Fatal("per-order gross price or venue lost", venue, count, err)
					}
					amount, _ := strconv.ParseInt(price, 10, 64)
					expectedVolume += amount
				}
				if volume != strconv.FormatInt(expectedVolume, 10) {
					t.Fatal("fees or deposits inflated composed volume", volume, expectedVolume)
				}
			}
		})
	}
}
