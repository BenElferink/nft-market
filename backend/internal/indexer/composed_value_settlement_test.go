package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

func composedValueMatch(u cardano.UTxO) provider.Match {
	m := provider.Match{TxHash: u.TxHash, Index: u.Index, Address: u.Address, DatumHash: u.DatumHash, Datum: u.Datum, DatumType: u.DatumType, Created: &provider.Point{Slot: 100, Hash: strings.Repeat("dd", 32)}}
	m.Value.Coins = json.Number(u.Lovelace)
	m.Value.Assets = map[string]json.Number{}
	for _, a := range u.Assets {
		m.Value.Assets[a.Unit[:56]+"."+a.Unit[56:]] = json.Number(a.Quantity)
	}
	return m
}

func composedValueFixture(t *testing.T, profiles []string) (*Engine, composedValueHistory, map[uint32]cardano.UTxO, []provider.Match) {
	t.Helper()
	e := legacyJPGEngine()
	e.Provider.Config.Public.Release = privateMarketRelease(t)
	history := composedValueHistory{Sources: map[cardano.Ref]provider.Match{}}
	outputs := map[uint32]cardano.UTxO{}
	buyer, _ := cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
	spentHash := strings.Repeat("cc", 32)
	appendOutput := func(out cardano.UTxO) {
		out.Ref = cardano.Ref{TxHash: spentHash, Index: uint32(len(outputs))}
		outputs[out.Index] = out
	}
	aggro := false
	for n, profile := range profiles {
		var source cardano.UTxO
		var local map[uint32]cardano.UTxO
		if profile == "jpg-v3-ask" {
			_, source, local, _ = jpgV3BasketSettlementFixture(t)
		} else if profile == "wayup-ask" {
			var plan *cardano.VenueValuePlan
			_, source, local, _, plan = venueValueHistoryFixture(t, profile)
			delete(local, uint32(len(plan.Outputs))) // ordinary wallet change is recomputed once for the whole batch
			oldBuyer, _ := cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
			for i, o := range local {
				if o.Address == oldBuyer {
					o.Address = buyer
					local[i] = o
				}
			}
		} else if profile == "aggro" {
			aggro = true
			m := marketMatch(t, "41", 1, spentHash)
			source = m.UTxO()
			source.Address = e.Provider.Config.Public.Release.Scripts["ask"].Address
		} else {
			t.Fatal(profile)
		}
		source.Ref = cardano.Ref{TxHash: strings.Repeat(fmt.Sprintf("%02x", 0x80+n), 32), Index: 1}
		index := uint32(len(history.Inputs))
		match := composedValueMatch(source)
		match.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 200, Hash: strings.Repeat("ee", 32)}, TxHash: spentHash, InputIndex: &index}
		offset := uint64(len(outputs))
		if profile == "aggro" {
			match.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 123, Content: []any{bytes.Repeat([]byte{0x66}, 28), cbor.Tag{Number: 122, Content: []any{}}}})
			seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
			for _, p := range []provider.Match{taggedMatch(t, match, uint32(len(outputs)), 0, seller, "12000000", nil), taggedMatch(t, match, uint32(len(outputs)+1), 3, buyer, "2000000", match.Value.Assets)} {
				appendOutput(p.UTxO())
			}
		} else {
			match.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{offset}})
			var tag []byte
			var err error
			if profile == "jpg-v3-ask" {
				tag, err = cardano.JPGV3PaymentTag(source.Ref)
			} else {
				tag, err = cardano.WayupPayoutTag(source.TxHash, source.Index)
			}
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < len(local); i++ {
				out := local[uint32(i)]
				if i == 0 {
					out.Datum = cborHex(t, tag)
				}
				appendOutput(out)
			}
		}
		history.Inputs = append(history.Inputs, source)
		history.Sources[source.Ref] = match
	}
	if aggro {
		anySource := history.Sources[history.Inputs[0].Ref]
		appendOutput(taggedMatch(t, anySource, uint32(len(outputs)), 5, e.Provider.Config.Public.Release.ServiceAddress, "2000000", nil).UTxO())
	}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("99", 32)}, Address: buyer, Lovelace: "2000000000", Assets: []cardano.Asset{}}
	history.Inputs = append(history.Inputs, funding)
	change := funding.Quantity("lovelace")
	for _, u := range history.Inputs[:len(history.Inputs)-1] {
		change.Add(change, u.Quantity("lovelace"))
	}
	for _, o := range outputs {
		change.Sub(change, o.Quantity("lovelace"))
	}
	change.Sub(change, big.NewInt(200000))
	if change.Sign() <= 0 {
		t.Fatal("fixture funding")
	}
	appendOutput(cardano.UTxO{Address: buyer, Lovelace: change.String(), Assets: []cardano.Asset{}})
	produced := []provider.Match{}
	for i := 0; i < len(outputs); i++ {
		m := composedValueMatch(outputs[uint32(i)])
		m.Created = &provider.Point{Slot: 200, Hash: strings.Repeat("ee", 32)}
		produced = append(produced, m)
	}
	return e, history, outputs, produced
}

func TestComposedValueSettlementCountsEachSourceOnce(t *testing.T) {
	for _, profiles := range [][]string{{"jpg-v3-ask", "wayup-ask"}, {"wayup-ask", "jpg-v3-ask", "aggro"}, {"jpg-v3-ask", "jpg-v3-ask", "wayup-ask"}, {"wayup-ask", "wayup-ask"}} {
		t.Run(strings.Join(profiles, "+"), func(t *testing.T) {
			e, h, outputs, produced := composedValueFixture(t, profiles)
			proofs, valid, err := e.composedValueSaleEvidence(context.Background(), h, outputs, produced)
			if err != nil || !valid || len(proofs) != len(profiles) {
				t.Fatal("complete mixed basket rejected", proofs, valid, err)
			}
			for i, profile := range profiles {
				source := h.Inputs[i]
				proof := proofs[source.Ref]
				wantPrice := "50000000"
				if profile == "wayup-ask" {
					wantPrice = "100000000"
				}
				if profile == "aggro" {
					wantPrice = "10000000"
				}
				if proof.Action != "buy" || proof.PriceLovelace != wantPrice {
					t.Fatal("price duplicated or changed", proof)
				}
				if profile == "aggro" {
					if proof.OrderID != "" || proof.Members != nil {
						t.Fatal("legacy singleton identity changed", proof)
					}
					continue
				}
				order, err := cardano.DecodeForeignOrder(source, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				var manifest *cardano.MarketOrderManifest
				if order.JPGV3Basket != nil {
					manifest = &order.JPGV3Basket.Manifest
				} else if order.VenueValue != nil {
					manifest = &order.VenueValue.Manifest
				}
				if manifest == nil || proof.OrderID != profile+":"+source.Ref.String() || !reflect.DeepEqual(proof.Members, manifest.Offered) {
					t.Fatal("source membership differs", proof, manifest)
				}
			}
		})
	}
}

func TestComposedValueSettlementRejectsReuseAndIncompleteEvidence(t *testing.T) {
	for _, name := range []string{"offset", "tag", "payout-order", "owner-refund-reuse", "member-underdelivery", "gross-existing-holdings", "missing-funding", "unknown-script", "cancel", "native-nonconservation", "physical-overflow", "duplicate-source"} {
		t.Run(name, func(t *testing.T) {
			e, h, outputs, produced := composedValueFixture(t, []string{"jpg-v3-ask", "jpg-v3-ask"})
			source := h.Inputs[1]
			m := h.Sources[source.Ref]
			switch name {
			case "offset":
				m.Spent.Redeemer = h.Sources[h.Inputs[0].Ref].Spent.Redeemer
				h.Sources[source.Ref] = m
			case "tag":
				o := outputs[5]
				o.Datum = cborHex(t, make([]byte, 32))
				outputs[5] = o
			case "payout-order":
				outputs[6], outputs[7] = outputs[7], outputs[6]
			case "owner-refund-reuse":
				o := outputs[8]
				o.Lovelace = "0"
				outputs[8] = o
			case "member-underdelivery":
				o := outputs[9]
				o.Assets = append([]cardano.Asset{}, o.Assets...)
				o.Assets[0].Quantity = "6"
				outputs[9] = o
				owner := outputs[8]
				owner.Assets = []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "1"}}
				outputs[8] = owner
			case "gross-existing-holdings":
				h.Inputs[2].Assets = []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "100"}}
				o := outputs[9]
				o.Assets = append([]cardano.Asset{}, o.Assets...)
				o.Assets[0].Quantity = "100"
				outputs[9] = o
				owner := outputs[8]
				owner.Assets = []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "7"}}
				outputs[8] = owner
			case "missing-funding":
				h.Inputs = h.Inputs[:2]
			case "unknown-script":
				h.Inputs[1].Address = "unapproved-script"
			case "cancel":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
				h.Sources[source.Ref] = m
			case "native-nonconservation":
				o := outputs[9]
				o.Assets = append([]cardano.Asset{}, o.Assets...)
				o.Assets[0].Quantity = "8"
				outputs[9] = o
			case "physical-overflow":
				o := outputs[9]
				o.Assets = append([]cardano.Asset{}, o.Assets...)
				o.Assets[3].Quantity = "18446744073709551616"
				outputs[9] = o
			case "duplicate-source":
				h.Inputs = append(h.Inputs, h.Inputs[0])
			}
			if proof, valid, err := e.composedValueSaleEvidence(context.Background(), h, outputs, produced); err != nil || valid || len(proof) > 0 {
				t.Fatal("unbound mixed economic evidence accepted", proof, valid, err)
			}
		})
	}
}

func composedValueRawOutput(out cardano.UTxO) store.Document {
	row := historyRawOutput(out.Address, out.Lovelace, "", "", "")
	value := mapOf(row["value"])
	for _, a := range out.Assets {
		if mapOf(value[a.Unit[:56]]) == nil {
			value[a.Unit[:56]] = store.Document{}
		}
		mapOf(value[a.Unit[:56]])[a.Unit[56:]] = a.Quantity
	}
	if out.DatumType == "inline" {
		row["datum"] = out.Datum
	} else if out.DatumHash != "" {
		row["datumHash"] = out.DatumHash
	}
	return row
}

func seedComposedValueHistory(t *testing.T, e *Engine, profiles []string) (composedValueHistory, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	fixture, h, outputs, _ := composedValueFixture(t, profiles)
	e.Provider.Config.Public.Release = fixture.Provider.Config.Public.Release
	e.Provider.Config.HistorySource = "ogmios"
	e.Venues = []Venue{}
	creations := []store.Document{}
	for _, source := range h.Inputs[:len(h.Inputs)-1] {
		venue := "aggro"
		if p, err := cardano.MarketProfileForAddress(source.Address, "mainnet"); err == nil {
			venue = p.Venue
		}
		e.Venues = append(e.Venues, Venue{Venue: venue, Address: source.Address})
		tx := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(h.Inputs[len(h.Inputs)-1].Address, "2000000", "", "", ""), composedValueRawOutput(source)}, nil)
		if source.DatumType != "inline" {
			tx["datums"] = store.Document{source.DatumHash: source.Datum}
		}
		creations = append(creations, tx)
	}
	funding := h.Inputs[len(h.Inputs)-1]
	// Its watched sibling retains this exact creator transaction, while ordinary
	// funding is deliberately absent from selective chain_history_outputs.
	creations = append(creations, historyRawTx(funding.TxHash, []any{}, []any{composedValueRawOutput(funding), historyRawOutput(h.Inputs[0].Address, "2000000", "", "", "")}, nil))
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: creations})
	refs := []any{}
	redeemers := []any{}
	for i, in := range h.Inputs {
		refs = append(refs, store.Document{"transaction": store.Document{"id": in.TxHash}, "index": int64(in.Index)})
		if source, ok := h.Sources[in.Ref]; ok {
			redeemers = append(redeemers, store.Document{"validator": store.Document{"purpose": "spend", "index": i}, "redeemer": source.Spent.Redeemer})
		}
	}
	produced := []any{}
	for i := 0; i < len(outputs); i++ {
		produced = append(produced, composedValueRawOutput(outputs[uint32(i)]))
	}
	spend := historyRawTx(strings.Repeat("cc", 32), refs, produced, nil)
	spend["requiredExtraSignatories"] = []any{strings.Repeat("66", 28)}
	spend["redeemers"] = redeemers
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": "200000"}}
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("ee", 32), Transactions: []store.Document{spend}})
	for ref := range h.Sources {
		var m provider.Match
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, ref.String()).Scan(&m); err != nil {
			t.Fatal(err)
		}
		h.Sources[ref] = m
	}
	retained, err := e.historyMatches(ctx, "*@"+strings.Repeat("cc", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	return h, retained
}

func TestComposedValueCanonicalHistorySQLRollbackReplay(t *testing.T) {
	for _, profiles := range [][]string{{"jpg-v3-ask", "wayup-ask"}, {"wayup-ask", "aggro", "jpg-v3-ask"}, {"jpg-v3-ask", "jpg-v3-ask", "wayup-ask"}} {
		t.Run(strings.Join(profiles, "+"), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			h, produced := seedComposedValueHistory(t, e, profiles)
			at := time.Unix(200, 0)
			events := []store.Document{}
			sales := []store.Document{}
			total := new(big.Int)
			memberCount := 0
			for i, profile := range profiles {
				source := h.Inputs[i]
				match := h.Sources[source.Ref]
				venue := "aggro"
				if p, err := cardano.MarketProfileForAddress(source.Address, "mainnet"); err == nil {
					venue = p.Venue
				}
				proof, err := e.spendEvidence(ctx, match, venue, produced)
				if err != nil || proof.Action != "buy" {
					t.Fatal("canonical mixed order was not proven", profile, proof, err)
				}
				listing, _, err := cardano.DecodeMarket(venue, source, "mainnet", e.Provider.Config.Public.Release)
				if err != nil {
					t.Fatal(err)
				}
				var event store.Document
				if profile == "aggro" {
					txOutputs := []TxOutput{}
					for _, row := range produced {
						out := row.UTxO()
						units := []string{}
						for _, a := range out.Assets {
							units = append(units, a.Unit)
						}
						txOutputs = append(txOutputs, TxOutput{Address: out.Address, Lovelace: out.Quantity("lovelace"), Units: units})
					}
					for _, row := range EventsFromSpend(strings.Repeat("cc", 32), at, []store.Document{listing}, nil, nil, nil, txOutputs, nil, map[string]SpendEvidence{store.String(listing, "id"): proof}) {
						if row["kind"] == "sale" {
							event = row
						}
					}
				} else {
					event = aggregateSpendEvent(strings.Repeat("cc", 32), at.Format(time.RFC3339), listing, proof, false)
				}
				events = append(events, event)
				sale := saleFromEvent(strings.Repeat("cc", 32), at, event)
				if sale == nil {
					t.Fatal("missing canonical sale", event)
				}
				sales = append(sales, sale)
				total.Add(total, mustMarketQuantity(store.String(sale, "priceLovelace")))
				memberCount += len(proof.Members)
			}
			persist := func(tx pgx.Tx) error {
				for i, event := range events {
					if err := PersistEvent(ctx, tx, event); err != nil {
						return err
					}
					if err := store.UpsertSale(ctx, tx, sales[i]); err != nil {
						return err
					}
				}
				return nil
			}
			forced := errors.New("forced composed-order rollback")
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := persist(tx); err != nil {
					return err
				}
				return forced
			}); !errors.Is(err, forced) {
				t.Fatal(err)
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales`).Scan(&count); err != nil || count != 0 {
				t.Fatal("rollback leaked", count, err)
			}
			for range 2 {
				if err := e.DB.WithTx(ctx, persist); err != nil {
					t.Fatal(err)
				}
			}
			var members int
			var volume string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),(SELECT coalesce(sum(volume_lovelace),0)::text FROM market_volume_totals)`).Scan(&count, &members, &volume); err != nil || count != len(profiles) || members != memberCount || volume != total.String() {
				t.Fatal("replay multiplied basket price or lost raw members", count, members, volume, total, err)
			}
		})
	}
}

func TestComposedValueCanonicalHistoryRequiresWholeContext(t *testing.T) {
	for _, mutation := range []string{"mint", "missing-mint", "missing-funding-creator", "redeemer-input", "redeemer-order", "created-order", "spent-order", "v3-discount-signer"} {
		t.Run(mutation, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			h, produced := seedComposedValueHistory(t, e, []string{"jpg-v3-ask", "wayup-ask"})
			spend := strings.Repeat("cc", 32)
			var query string
			var args []any
			switch mutation {
			case "mint":
				query = `UPDATE chain_history_transactions SET transaction_mint=$2 WHERE transaction_id=$1`
				args = []any{spend, store.JSON(map[string]string{h.Inputs[0].Assets[0].Unit: "1"})}
			case "missing-mint":
				query = `UPDATE chain_history_transactions SET transaction_mint=NULL WHERE transaction_id=$1`
				args = []any{spend}
			case "missing-funding-creator":
				query = `DELETE FROM chain_history_transactions WHERE transaction_id=$1`
				args = []any{h.Inputs[len(h.Inputs)-1].TxHash}
			case "redeemer-input":
				query = `UPDATE chain_history_transactions SET spending_redeemers='{"0":"d8798100","2":"d8798105"}'::jsonb WHERE transaction_id=$1`
				args = []any{spend}
			case "redeemer-order":
				query = `UPDATE chain_history_transactions SET spending_redeemers='{"0":"d8798105","1":"d8798100"}'::jsonb WHERE transaction_id=$1`
				args = []any{spend}
			case "created-order":
				query = `UPDATE chain_history_outputs SET created_slot=200,created_tx_index=0 WHERE outref=$1`
				args = []any{h.Inputs[1].Ref.String()}
			case "spent-order":
				query = `UPDATE chain_history_outputs SET spent_tx_index=99 WHERE outref=$1`
				args = []any{h.Inputs[1].Ref.String()}
			case "v3-discount-signer":
				query = `UPDATE chain_history_transactions SET required_extra_signatories=$2 WHERE transaction_id=$1`
				args = []any{spend, store.JSON([]string{"15df89fe62968415bac4de9d8576da39c34db4717f46332572aca3eb"})}
			}
			if _, err := e.DB.Pool.Exec(ctx, query, args...); err != nil {
				t.Fatal(err)
			}
			for _, source := range h.Inputs[:2] {
				m := h.Sources[source.Ref]
				p, _ := cardano.MarketProfileForAddress(source.Address, "mainnet")
				proof, err := e.spendEvidence(ctx, m, p.Venue, produced)
				if err != nil || proof.Action != "" {
					t.Fatal("incomplete composed history became a sale", mutation, proof, err)
				}
			}
		})
	}
}
