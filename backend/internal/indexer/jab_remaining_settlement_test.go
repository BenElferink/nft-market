package indexer

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"strings"
	"testing"
	"time"
)

func jabRemainingHistoryFixture(t *testing.T, pointer, receipt bool) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, []cardano.UTxO, string, string) {
	t.Helper()
	e := legacyJPGEngine()
	e.Provider.Config.Public.Release = &config.Release{Network: "mainnet", ServiceFeeVersion: "holder-v1", FeeAuthorizationKeyHash: strings.Repeat("55", 28)}
	owner := cardano.JabAddress{Payment: cardano.JabCredential{Kind: "key", Hash: strings.Repeat("11", 28)}}
	if pointer {
		owner.Pointer = &cardano.JabPointer{Slot: 0xffffffff, TxIndex: 0xffff, CertIndex: 0xffff}
	}
	address, err := cardano.JabAddressBech32(owner, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	data, err := cardano.JabAddressData(owner)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := hex.DecodeString(strings.Repeat("aa", 28))
	tag := func(fields ...any) cbor.Tag { return cbor.Tag{Number: 121, Content: fields} }
	wire, err := cardano.PlutusDataCBOR(tag(data, uint64(100000000), tag(p, []byte{}), cbor.Tag{Number: 122, Content: []any{}}))
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(wire)
	script, _ := hex.DecodeString(cardano.JabLegacyHash)
	lock, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, script, nil)
	if err != nil {
		t.Fatal(err)
	}
	unit, incidental := strings.Repeat("aa", 28), strings.Repeat("99", 28)
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: lock.String(), Lovelace: "2000000", Datum: hex.EncodeToString(wire), DatumType: "hash", DatumHash: hex.EncodeToString(hash[:]), Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}, {Unit: incidental, Quantity: "18446744073709551615"}}}
	plan, err := cardano.PlanJabLegacyPurchase(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	actor := strings.Repeat("66", 28)
	buyer, _ := cardano.FromKeys(actor, "", "mainnet")
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: fmt.Sprintf("%064x", 1)}, Address: buyer, Lovelace: "1000000000"}
	outputs := map[uint32]cardano.UTxO{}
	for _, row := range plan.Payouts {
		out := cardano.UTxO{Address: row.Address, Lovelace: row.Lovelace.String()}
		if row.Address == address {
			out.Assets = append([]cardano.Asset{}, plan.IncidentalAssets...)
		}
		outputs[uint32(len(outputs))] = out
	}
	delivered := []cardano.Asset{{Unit: unit, Quantity: "1"}}
	receiptUnit := ""
	if receipt {
		r, err := cardano.NewLegacyFeeReceipt(e.Provider.Config.Public.Release.FeeAuthorizationKeyHash, source.Ref)
		if err != nil {
			t.Fatal(err)
		}
		receiptUnit = r.Unit
		delivered = append(delivered, cardano.Asset{Unit: r.Unit, Quantity: "1"})
	}
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: buyer, Lovelace: "2000000", Assets: delivered}
	change := new(big.Int).Add(source.Quantity("lovelace"), funding.Quantity("lovelace"))
	for _, out := range outputs {
		change.Sub(change, out.Quantity("lovelace"))
	}
	change.Sub(change, big.NewInt(200000))
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: buyer, Lovelace: change.String()}
	return e, source, outputs, []cardano.UTxO{source, funding}, actor, receiptUnit
}
func TestJabRemainingHistoryNamedPriceAndCompleteRefund(t *testing.T) {
	for _, pointer := range []bool{false, true} {
		for _, receipt := range []bool{false, true} {
			e, s, o, in, a, r := jabRemainingHistoryFixture(t, pointer, receipt)
			proof := e.jabLegacySaleEvidence(s, 0, 0, in, o, a, r, big.NewInt(200000))
			if proof.Action != "buy" || proof.PriceLovelace != "100000000" || len(proof.Members) != 1 || proof.Members[0] != s.Assets[0] {
				t.Fatal("source escrow became merchandise/price", proof)
			}
		}
	}
}
func TestJabRemainingHistoryRejectsIncompleteRefundOrActor(t *testing.T) {
	for _, mutation := range []string{"refund-diversion", "wrong-pointer", "split-seller", "buyer", "actor", "receipt", "source-nft", "missing-funding", "extra-native", "unknown-fee", "branch"} {
		t.Run(mutation, func(t *testing.T) {
			e, s, o, in, a, r := jabRemainingHistoryFixture(t, true, true)
			branch := uint64(0)
			fee := big.NewInt(200000)
			switch mutation {
			case "refund-diversion":
				out := o[0]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				out.Assets[0].Quantity = "18446744073709551614"
				o[0] = out
				delivery := o[2]
				delivery.Assets = append(delivery.Assets, cardano.Asset{Unit: s.Assets[1].Unit, Quantity: "1"})
				o[2] = delivery
			case "wrong-pointer":
				out := o[0]
				out.Address, _ = cardano.JabAddressBech32(cardano.JabAddress{Payment: cardano.JabCredential{Kind: "key", Hash: strings.Repeat("11", 28)}, Pointer: &cardano.JabPointer{Slot: 1, TxIndex: 2, CertIndex: 3}}, "mainnet")
				o[0] = out
			case "split-seller":
				out := o[0]
				out.Lovelace = "99000000"
				o[0] = out
				o[uint32(len(o))] = cardano.UTxO{Address: out.Address, Lovelace: "1000000"}
			case "buyer":
				out := o[2]
				out.Address = o[0].Address
				o[2] = out
			case "actor":
				a = strings.Repeat("77", 28)
			case "receipt":
				out := o[2]
				out.Assets = out.Assets[:1]
				o[2] = out
				out = o[3]
				out.Assets = []cardano.Asset{{Unit: r, Quantity: "1"}}
				o[3] = out
			case "source-nft":
				s.Assets = append([]cardano.Asset{}, s.Assets...)
				s.Assets[0].Quantity = "2"
				in[0] = s
			case "missing-funding":
				in = in[:1]
			case "extra-native":
				out := o[3]
				out.Assets = []cardano.Asset{{Unit: strings.Repeat("77", 28), Quantity: "1"}}
				o[3] = out
			case "unknown-fee":
				fee = nil
			case "branch":
				branch = 1
			}
			if got := e.jabLegacySaleEvidence(s, branch, 0, in, o, a, r, fee); got.Action != "" {
				t.Fatal("invalid proof manufactured volume", mutation, got)
			}
		})
	}
}
func TestJabRemainingCanonicalHistoryRollbackReplay(t *testing.T) {
	for _, pointer := range []bool{false, true} {
		t.Run(fmt.Sprint(pointer), func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
			base, source, outputs, inputs, actor, receipt := jabRemainingHistoryFixture(t, pointer, true)
			e.Provider.Config.Public.Release = base.Provider.Config.Public.Release
			e.Venues = []Venue{{Venue: "jamonbread", Address: source.Address}}
			ctx := context.Background()
			create := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(inputs[1].Address, "2000000", "", "", ""), legacyJPGValueRawOutput(source)}, nil)
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			funding := historyRawTx(inputs[1].TxHash, []any{}, []any{legacyJPGValueRawOutput(inputs[1]), historyRawOutput(source.Address, "2000000", "", "", "")}, nil)
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: []store.Document{create, funding}})
			listing, _, err := cardano.DecodeMarket("jamonbread", source, "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			listing["listedAtMs"] = time.Now().UnixMilli()
			if err = store.UpsertListing(ctx, e.DB.Pool, listing, ""); err != nil {
				t.Fatal(err)
			}
			page, err := e.DB.AssetPage(ctx, source.Assets[0].Unit)
			if err != nil || page == nil {
				t.Fatal("actual source API read model missing", page, err)
			}
			produced := []any{}
			for i := 0; i < len(outputs); i++ {
				produced = append(produced, legacyJPGValueRawOutput(outputs[uint32(i)]))
			}
			spent := historyRawTx(strings.Repeat("cc", 32), []any{historyBatchInput(inputs[1].TxHash), store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}}, produced, store.Document{receipt[:56]: store.Document{receipt[56:]: "1"}})
			spent["requiredExtraSignatories"] = []any{actor}
			spent["fee"] = store.Document{"ada": store.Document{"lovelace": "200000"}}
			spent["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 1}, "redeemer": cborHex(t, cbor.Tag{Number: 121, Content: []any{}})}}
			persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("ee", 32), Transactions: []store.Document{spent}})
			tokenRiotHistoryOnlyUpstream(t, e, 5000)
			var match provider.Match
			if err = e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&match); err != nil {
				t.Fatal(err)
			}
			retained, err := e.historyMatches(ctx, "*@"+match.Spent.TxHash, nil)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, match, "jamonbread", retained)
			if err != nil || proof.Action != "buy" || len(proof.Members) != 1 || proof.PriceLovelace != "100000000" {
				t.Fatalf("JAB canonical proof=%+v err=%v", proof, err)
			}
			at := time.Unix(200, 0)
			event := aggregateSpendEvent(match.Spent.TxHash, at.Format(time.RFC3339), listing, proof, false)
			sale := saleFromEvent(match.Spent.TxHash, at, event)
			forced := errors.New("forced JOB history rollback")
			if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := PersistEvent(ctx, tx, event); err != nil {
					return err
				}
				if err := store.UpsertSale(ctx, tx, sale); err != nil {
					return err
				}
				return forced
			}); !errors.Is(err, forced) {
				t.Fatal(err)
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales`).Scan(&count); err != nil || count != 0 {
				t.Fatal("rollback leaked", count, err)
			}
			work := Work{Kind: "spend-tx", Venue: "jamonbread", Address: source.Address, TxHash: match.Spent.TxHash, Match: &match}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
			}
			var members, extra int
			var price string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),COALESCE(sum(price_lovelace::numeric),0)::text FROM sales`).Scan(&count, &price); err != nil {
				t.Fatal(err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE unit=$1) FROM sale_members`, source.Assets[1].Unit).Scan(&members, &extra); err != nil || count != 1 || members != 1 || extra != 0 || price != "100000000" {
				t.Fatal("refunded escrow duplicated merchandise/volume", count, members, extra, price, err)
			}
		})
	}
}
