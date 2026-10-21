package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

// Construct externally authored legacy orders whose actual target is an issued
// receipt, rather than merely including a receipt beside a normal NFT delivery.
func legacyReceiptTarget(t *testing.T, profile, kind string) (*Engine, provider.Match, []provider.Match, string) {
	t.Helper()
	e, source, outputs, previous := legacySettlementContext(t, profile, kind, false)
	key := strings.Repeat("55", 28)
	e.Provider.Config.Public.Release = &config.Release{Network: "mainnet", ServiceFeeVersion: "holder-v1", FeeAuthorizationKeyHash: key}
	receipt, err := cardano.NewLegacyFeeReceipt(key, source.UTxO().Ref)
	if err != nil {
		t.Fatal(err)
	}
	data, err := cardano.Datum(source.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, constructor := cardano.Constr(data)
	if !constructor {
		// Genesis originally encoded C0 with general constructor tag 102.
		if tag, ok := data.(cbor.Tag); ok && tag.Number == 102 {
			fields = tag.Content.([]any)[1].([]any)
		}
	}
	if len(fields) == 0 {
		t.Fatal("source constructor unavailable")
	}
	policy, _ := hex.DecodeString(receipt.Policy)
	name, _ := hex.DecodeString(receipt.Unit[56:])
	switch profile {
	case "jpg-legacy-buysell":
		fields[2], fields[3] = policy, name
	case "genesis-v2", "genesis-v3":
		fields[0], fields[1] = policy, name
	case "jpg-legacy-offers":
		if kind != "ask" {
			order, _ := cardano.ParseLegacyJPGOrder(source.UTxO(), "mainnet")
			rows := fields[1].([]any)
			for index, payout := range order.Payouts {
				if _, target := payout.Expected[order.Policy]; !target {
					continue
				}
				_, values, _ := cardano.Constr(rows[index])
				tokens, wildcard := map[any]any{}, uint64(1)
				if kind == "asset" {
					tokens[cbor.ByteString(string(name))], wildcard = uint64(1), 0
				}
				expected := map[any]any{cbor.ByteString(string(policy)): cbor.Tag{Number: 121, Content: []any{wildcard, tokens}}}
				rows[index] = cbor.Tag{Number: 121, Content: []any{values[0], expected}}
			}
		}
	}
	input := source.UTxO()
	for index := range input.Assets {
		if input.Assets[index].Unit == previous {
			input.Assets[index].Unit = receipt.Unit
		}
	}
	input = legacySettlementRebind(t, input, cbor.Tag{Number: 121, Content: fields})
	modified := legacySettlementMatch(input)
	modified.Created, modified.Spent = source.Created, source.Spent
	for index := range outputs {
		if quantity, ok := outputs[index].Value.Assets[previous]; ok {
			outputs[index].Value.Assets = map[string]json.Number{receipt.Unit: quantity}
		}
	}
	return e, modified, outputs, receipt.Unit
}

func TestReceiptCannotBecomeExternalLegacySaleTarget(t *testing.T) {
	for _, form := range []struct{ profile, kind string }{{"jpg-legacy-buysell", "ask"}, {"genesis-v2", "ask"}, {"genesis-v3", "ask"}, {"jpg-legacy-offers", "ask"}, {"jpg-legacy-offers", "asset"}, {"jpg-legacy-offers", "collection"}} {
		t.Run(form.profile+"/"+form.kind, func(t *testing.T) {
			e, source, outputs, receipt := legacyReceiptTarget(t, form.profile, form.kind)
			// The real decoder accepts this independently created order. Only the
			// indexer's reviewed protocol policy exclusion prevents its projection.
			if _, _, err := cardano.DecodeMarket(e.Venues[0].Venue, source.UTxO(), "mainnet", nil); err != nil {
				t.Fatal("external receipt target did not reach market boundary", err)
			}
			proof, err := legacySettlementPureEvidence(e, source, e.Venues[0].Venue, outputs, strings.Repeat("22", 28))
			if err != nil || proof.Action != "" {
				t.Fatal("protocol receipt fabricated sale evidence", proof, err)
			}
			// A different-network release cannot suppress an arbitrary policy on
			// this chain. The ordinary quantities remain recognizable unchanged.
			e.Provider.Config.Public.Release.Network = "preprod"
			proof, err = legacySettlementPureEvidence(e, source, e.Venues[0].Venue, outputs, strings.Repeat("22", 28))
			if err != nil || proof.Action == "" || proof.Unit != receipt {
				t.Fatal("unreviewed network key suppressed ordinary market asset", proof, err)
			}
		})
	}
}

func TestReceiptBookRejectionPreservesRawLedgerValue(t *testing.T) {
	for _, form := range []struct{ profile, kind string }{{"jpg-legacy-buysell", "ask"}, {"genesis-v2", "ask"}, {"genesis-v3", "ask"}, {"jpg-legacy-offers", "ask"}, {"jpg-legacy-offers", "asset"}, {"jpg-legacy-offers", "collection"}} {
		t.Run(form.profile+"/"+form.kind, func(t *testing.T) {
			e := integrationEngine(t)
			fixture, source, _, unit := legacyReceiptTarget(t, form.profile, form.kind)
			e.Venues = fixture.Venues
			e.Provider.Config.Public = fixture.Provider.Config.Public
			e.Provider.Config.HistorySource = "ogmios"
			ctx := context.Background()
			output := historyRawOutput(source.Address, source.Value.Coins.String(), "", "", "")
			output["datumHash"] = source.DatumHash
			for asset, quantity := range source.Value.Assets {
				mapOf(output["value"])[asset[:56]] = store.Document{asset[56:]: quantity}
			}
			// Ordinary wallet receipt value is retained in the full transaction,
			// even though that wallet output is not a watched market output.
			fundingReceipt, _ := cardano.NewLegacyFeeReceipt(strings.Repeat("55", 28), cardano.Ref{TxHash: strings.Repeat("c", 64)})
			funding := historyRawOutput(historyAddress(t, "2"), "2000000", fundingReceipt.Unit, "1", "")
			create := historyRawTx(source.TxHash, []any{}, []any{output, funding}, nil)
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
			if _, _, err := e.decoded(ctx, source, e.Venues[0].Venue); !errors.Is(err, errUnsupportedMarketOutput) {
				t.Fatal("receipt target entered market decoder", err)
			}
			work := Work{Kind: "scan-output", Address: source.Address, Venue: e.Venues[0].Venue, Match: &source}
			for range 2 {
				if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal("receipt rejection not replayable", err)
				}
			}
			var retained []provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT outputs FROM chain_history_transactions WHERE transaction_id=$1`, source.TxHash).Scan(&retained); err != nil || len(retained) != 2 || retained[1].UTxO().Quantity(fundingReceipt.Unit).String() != "1" || retained[1].Value.Coins != "2000000" {
				t.Fatal("market rejection removed ordinary wallet receipt value", retained, err)
			}
			var raw provider.Match
			var books, events, rejections int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.UTxO().Ref.String()).Scan(&raw); err != nil || raw.Value.Coins != source.Value.Coins || raw.UTxO().Quantity(unit).Cmp(source.UTxO().Quantity(unit)) != 0 {
				t.Fatal("market exclusion changed raw receipt value", raw, err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings)+(SELECT count(*) FROM offers),(SELECT count(*) FROM sales)+(SELECT count(*) FROM activity),(SELECT count(*) FROM index_sync_failures WHERE id=$1)`, "market-reject:"+source.UTxO().Ref.String()).Scan(&books, &events, &rejections); err != nil || books != 0 || events != 0 || rejections != 1 {
				t.Fatal("receipt rejection projected or duplicated market rows", books, events, rejections, err)
			}
		})
	}
}
