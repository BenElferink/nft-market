package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/coder/websocket"
	"golang.org/x/crypto/blake2b"
)

// Constructed ledger-format bytes, not a signed/consensus-valid mainnet block.
// Both branches contain the exact same create/spend bodies and witnesses. The
// replacement adds an unrelated transaction first, changing their ordinals and
// the authenticated block identity without re-encoding those transaction bytes.
func reinclusionSaleBlocks(t *testing.T) (provider.OriginalBlock, Block, provider.OriginalBlock, Block, string, string, string) {
	t.Helper()
	encode := func(v any) cbor.RawMessage {
		raw, err := cbor.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	addressBytes := func(s string) []byte {
		a, err := common.NewAddress(s)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := a.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	policy := bytes.Repeat([]byte{0xaa}, 28)
	unit := hex.EncodeToString(policy) + "41"
	assets := map[cbor.ByteString]any{cbor.NewByteString(policy): map[cbor.ByteString]any{cbor.NewByteString([]byte{0x41}): uint64(1)}}
	datum := encode(cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), uint64(10000000), policy, []byte{0x41}, bytes.Repeat([]byte{0x33}, 28), uint64(0)}})
	datumHash := blake2b.Sum256(datum)
	createBody := encode(map[uint]any{
		0: []any{[]any{bytes.Repeat([]byte{0x99}, 32), uint64(0)}},
		1: []any{map[uint]any{0: addressBytes(cardano.LegacyJPGAddress), 1: []any{uint64(2000000), assets}, 2: []any{uint64(0), datumHash[:]}}},
		2: uint64(200000), 9: assets,
	})
	createHash := blake2b.Sum256(createBody)
	seller, err := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	buyer, err := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	market, err := cardano.FromKeys(cardano.LegacyJPGMarketplaceKey, "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	spendBody := encode(map[uint]any{
		0: []any{[]any{createHash[:], uint64(0)}},
		1: []any{map[uint]any{0: addressBytes(seller), 1: uint64(9000000)}, map[uint]any{0: addressBytes(buyer), 1: []any{uint64(2000000), assets}}, map[uint]any{0: addressBytes(market), 1: uint64(1000000)}},
		2: uint64(200000),
	})
	spendHash := blake2b.Sum256(spendBody)
	createWitness := encode(map[uint]any{4: []any{datum}})
	spendWitness := encode(map[uint]any{4: []any{datum}, 5: []any{[]any{uint64(0), uint64(0), cbor.RawMessage{0xd8, 0x79, 0x80}, []any{uint64(1), uint64(2)}}}})
	fillerBody := encode(map[uint]any{0: []any{[]any{bytes.Repeat([]byte{0x88}, 32), uint64(0)}}, 1: []any{map[uint]any{0: addressBytes(buyer), 1: uint64(3000000)}}, 2: uint64(200000)})
	template, templateBlock := nativeFixture(t, "conway", ledger.BlockTypeConway)
	build := func(replacement bool) (provider.OriginalBlock, Block) {
		var parts, header, headerBody []cbor.RawMessage
		if _, err := cbor.Decode(template.Original.CBOR, &parts); err != nil {
			t.Fatal(err)
		}
		if _, err := cbor.Decode(parts[0], &header); err != nil {
			t.Fatal(err)
		}
		if _, err := cbor.Decode(header[0], &headerBody); err != nil {
			t.Fatal(err)
		}
		bodies, witnesses := []cbor.RawMessage{createBody, spendBody}, []cbor.RawMessage{createWitness, spendWitness}
		if replacement {
			bodies = append([]cbor.RawMessage{fillerBody}, bodies...)
			witnesses = append([]cbor.RawMessage{encode(map[uint]any{})}, witnesses...)
			headerBody[1] = encode(uint64(templateBlock.Slot + 1))
		}
		parts[1], parts[2], parts[3], parts[4] = encode(bodies), encode(witnesses), encode(map[uint]any{}), encode([]uint{})
		var hashes []byte
		var bodyBytes uint64
		for _, part := range parts[1:] {
			h := blake2b.Sum256(part)
			hashes = append(hashes, h[:]...)
			bodyBytes += uint64(len(part))
		}
		hash := blake2b.Sum256(hashes)
		headerBody[6], headerBody[7] = encode(bodyBytes), encode(hash[:])
		header[0] = encode(headerBody)
		parts[0] = encode(header)
		wire := encode(parts)
		native, err := ledger.NewBlockFromCbor(ledger.BlockTypeConway, wire)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: native.Hash().String()}, wire, evidence.Provenance{Source: "synthetic-reinclusion", BlockHash: native.Hash().String()})
		if err != nil {
			t.Fatal(err)
		}
		original := provider.OriginalBlock{BlockType: ledger.BlockTypeConway, Height: int64(native.BlockNumber()), Point: provider.Point{Slot: int64(native.SlotNumber()), Hash: native.Hash().String()}, Ancestor: native.PrevHash().String(), Original: payload}
		block, err := DecodeOriginalBlock(original, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		return original, block
	}
	old, oldBlock := build(false)
	canonical, canonicalBlock := build(true)
	return old, oldBlock, canonical, canonicalBlock, hex.EncodeToString(createHash[:]), hex.EncodeToString(spendHash[:]), unit
}

func TestNativeReinclusionChangesBlockAndOrdinalWithoutDuplicatingEffects(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "adder"
	e.Venues = []Venue{{Venue: "jpg-v2", Address: cardano.LegacyJPGAddress}}
	old, oldBlock, canonical, block, createID, spendID, unit := reinclusionSaleBlocks(t)
	if oldBlock.Hash == block.Hash || oldBlock.Slot+1 != block.Slot || oldBlock.Height != block.Height || oldBlock.Ancestor != block.Ancestor {
		t.Fatal("fixture does not describe alternative children of one retained point")
	}
	for i, id := range []string{createID, spendID} {
		before, after := oldBlock.OriginalEvidence[id], block.OriginalEvidence[id]
		if len(before) != 2 || len(after) != 2 {
			t.Fatal("missing original components")
		}
		for j := range before {
			if before[j].Key != after[j].Key || !bytes.Equal(before[j].CBOR, after[j].CBOR) || before[j].SHA256 != after[j].SHA256 || *before[j].Provenance.TransactionIndex != uint32(i) || *after[j].Provenance.TransactionIndex != uint32(i+1) {
				t.Fatal("re-inclusion changed transaction bytes or failed to change ordinal")
			}
		}
	}
	seedNativeCursor(t, e, oldBlock)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	retained := &provider.Point{Slot: oldBlock.Slot - 1, Hash: oldBlock.Ancestor}
	tip := provider.Point{Slot: block.Slot, Hash: block.Hash}
	stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{
		{Direction: provider.ChainForward, Block: &old, Tip: old.Point},
		{Direction: provider.ChainBackward, RollbackTo: retained, Tip: *retained},
		{Direction: provider.ChainForward, Block: &canonical, Tip: tip},
	}, terminal: provider.ErrChainSourceYield}}
	source := &recordingNativeSource{stream: stream}
	e.ChainSource = source
	installNativeStabilityPeer(t, e, canonical.Point, stream)
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); err != nil {
		t.Fatal(err)
	}
	if !stream.closed || len(stream.acks) != 1 || stream.acks[0].Point == nil || *stream.acks[0].Point != canonical.Point {
		t.Fatal("canonical commit not acknowledged", stream.acks)
	}
	checkHistory := func() {
		t.Helper()
		var quantity, hash string
		var slot int64
		var transactions, outputs, components int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT quantity::text FROM chain_history_assets WHERE unit=$1),(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM chain_history_outputs WHERE transaction_id=$2 AND spent_slot=$3 AND spend_tx=$4 AND created_tx_index=1 AND spent_tx_index=2),(SELECT count(*) FROM evidence_archive_records WHERE kind IN ('transaction-body','witness-set')),slot,block_hash FROM chain_history_cursor`, unit, createID, block.Slot, spendID).Scan(&quantity, &transactions, &outputs, &components, &slot, &hash); err != nil || quantity != "1" || transactions != 2 || outputs != 1 || components != 4 || slot != block.Slot || hash != block.Hash {
			t.Fatal("canonical projection or once-only supply differs", quantity, transactions, outputs, components, slot, hash, err)
		}
		var outputJSON []byte
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, createID+"#0").Scan(&outputJSON); err != nil {
			t.Fatal(err)
		}
		var output provider.Match
		if err := json.Unmarshal(outputJSON, &output); err != nil {
			t.Fatal(err)
		}
		utxo := output.UTxO()
		if utxo.Ref.String() != createID+"#0" || utxo.Address != cardano.LegacyJPGAddress || utxo.Lovelace != "2000000" || len(utxo.Assets) != 1 || utxo.Assets[0].Unit != unit || utxo.Assets[0].Quantity != "1" {
			t.Fatal("canonical output lost exact identity/value", utxo)
		}
		profile, err := cardano.MarketProfileForAddress(utxo.Address, "mainnet")
		if err != nil || profile.ID != "jpg-legacy-buysell" {
			t.Fatal("unexpected settlement profile", profile.ID, err)
		}
		var datum string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, output.DatumHash).Scan(&datum); err != nil {
			t.Fatal(err)
		}
		output.Datum = datum
		listing, offer, err := cardano.DecodeMarket("jpg-v2", output.UTxO(), "mainnet", nil)
		seller, addressErr := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
		if err != nil || addressErr != nil || listing == nil || offer != nil || listing["id"] != "jpg-v2:"+createID+"#0" || listing["seller"] != seller || listing["priceLovelace"] != "10000000" || listingUnit(listing) != unit {
			t.Fatal("canonical original datum lost decoded seller/order/price", listing, err, addressErr)
		}
		var spendOutputsJSON []byte
		if err := e.DB.Pool.QueryRow(ctx, `SELECT outputs FROM chain_history_transactions WHERE transaction_id=$1`, spendID).Scan(&spendOutputsJSON); err != nil {
			t.Fatal(err)
		}
		var spendOutputs []provider.Match
		if err := json.Unmarshal(spendOutputsJSON, &spendOutputs); err != nil || len(spendOutputs) != 3 {
			t.Fatal("settlement output cardinality", len(spendOutputs), err)
		}
		for index, want := range []struct{ key, amount string }{{strings.Repeat("11", 28), "9000000"}, {strings.Repeat("22", 28), "2000000"}, {cardano.LegacyJPGMarketplaceKey, "1000000"}} {
			address, err := cardano.FromKeys(want.key, "", "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			got := spendOutputs[index].UTxO()
			if got.Ref.TxHash != spendID || got.Ref.Index != uint32(index) || got.Address != address || got.Lovelace != want.amount {
				t.Fatal("seller/buyer/market payout identity or amount differs", got)
			}
			if index == 1 {
				if len(got.Assets) != 1 || got.Assets[0].Unit != unit || got.Assets[0].Quantity != "1" {
					t.Fatal("buyer did not receive exact NFT", got.Assets)
				}
			} else if len(got.Assets) != 0 {
				t.Fatal("unexpected payout assets", got.Assets)
			}
		}
		for i, id := range []string{createID, spendID} {
			var ordinal int
			var fee string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT transaction_index,transaction_fee FROM chain_history_transactions WHERE transaction_id=$1 AND slot=$2`, id, block.Slot).Scan(&ordinal, &fee); err != nil || ordinal != i+1 || fee != "200000" {
				t.Fatal("canonical ordinal/fee differs", ordinal, fee, err)
			}
			for _, part := range block.OriginalEvidence[id] {
				var metadata, raw []byte
				if err := e.DB.Pool.QueryRow(ctx, `SELECT metadata,hot_payload FROM evidence_archive_records WHERE hash=$1 AND kind=$2`, id, string(part.Key.Kind)).Scan(&metadata, &raw); err != nil {
					t.Fatal(err)
				}
				var stored evidence.Payload
				if err := json.Unmarshal(metadata, &stored); err != nil || stored.Provenance.BlockHash != block.Hash || stored.Provenance.TransactionIndex == nil || *stored.Provenance.TransactionIndex != uint32(i+1) || stored.SHA256 != part.SHA256 || !bytes.Equal(raw, part.CBOR) {
					t.Fatal("orphan provenance or changed bytes retained", stored.Provenance, err)
				}
			}
		}
	}
	checkHistory()
	// A canonical replay is a no-op; a later attempt to roll back before this
	// committed point is rejected before any writes or acknowledgement.
	for _, deep := range []bool{false, true} {
		events := []provider.ChainEvent{{Direction: provider.ChainForward, Block: &canonical, Tip: tip}}
		want := provider.ErrChainSourceYield
		if deep {
			events = []provider.ChainEvent{{Direction: provider.ChainBackward, RollbackTo: retained, Tip: *retained}, {Direction: provider.ChainForward, Block: &old, Tip: old.Point}}
			want = errHistoryRollback
		}
		replay := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: events, terminal: provider.ErrChainSourceYield}}
		source.stream = replay
		if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); !errors.Is(err, want) || !replay.closed || len(replay.acks) != 0 {
			t.Fatal("duplicate/committed rollback did not remain fenced", deep, err, replay.acks)
		}
		checkHistory()
	}
	// Exercise ordinary market work over retained canonical create/spend facts.
	// The only upstream is a loopback fixture authenticating the exact canonical
	// slot/hash. The general checkpointTransport fixture has a different fixed
	// hash, which must not authenticate this constructed branch.
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			var rpc struct {
				Method string `json:"method"`
			}
			if json.NewDecoder(r.Body).Decode(&rpc) != nil || rpc.Method != "queryNetwork/tip" {
				t.Error("unexpected HTTP upstream request")
				w.WriteHeader(400)
				return
			}
			// This independent network head is distinct from the retained native
			// action cursor above; market-window stability uses this head slot.
			_ = json.NewEncoder(w).Encode(store.Document{"result": store.Document{"slot": block.Slot + StabilitySlots}})
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var rpc struct {
				ID     any    `json:"id"`
				Method string `json:"method"`
				Params struct {
					Points []struct {
						Slot int64  `json:"slot"`
						Hash string `json:"id"`
					} `json:"points"`
				} `json:"params"`
			}
			if json.Unmarshal(raw, &rpc) != nil || rpc.Method != "findIntersection" || len(rpc.Params.Points) != 1 || rpc.Params.Points[0].Slot != block.Slot || rpc.Params.Points[0].Hash != block.Hash {
				t.Error("intersection did not bind canonical branch")
				return
			}
			if err := conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": rpc.ID, "result": store.Document{"intersection": store.Document{"slot": block.Slot, "id": block.Hash}}})); err != nil {
				return
			}
		}
	}))
	t.Cleanup(peer.Close)
	e.Provider.Config.OgmiosURL = peer.URL
	e.Provider.HTTP = peer.Client()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,jsonb_build_object('createdSlot',$2::bigint,'spentSlot',$2::bigint))`, cardano.LegacyJPGAddress, block.Slot-1); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: cardano.LegacyJPGAddress, Venue: "jpg-v2", Stream: "spent"})); err != nil {
		t.Fatal(err)
	}
	child, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || child == nil {
		t.Fatal("missing canonical settlement child", err)
	}
	var work Work
	if err := json.Unmarshal(child.Payload, &work); err != nil || work.Kind != "spend-tx" {
		t.Fatal("unexpected market work", work, err)
	}
	for i := 0; i < 2; i++ {
		if i > 0 {
			child = claimWork(t, e, work)
		}
		if err := e.Process(ctx, child); err != nil {
			t.Fatal(err)
		}
		var sales, events, listings, tombstones int
		var volume string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='sale'),(SELECT count(*) FROM listings),(SELECT count(*) FROM spent_market_outputs),(SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$1)`, unit[:56]).Scan(&sales, &events, &listings, &tombstones, &volume); err != nil || sales != 1 || events != 1 || listings != 0 || tombstones != 1 || volume != "10000000" {
			t.Fatal("re-inclusion/retry duplicated or lost settlement economics", sales, events, listings, tombstones, volume, err)
		}
		var spentBy string
		var spentSlot int64
		if err := e.DB.Pool.QueryRow(ctx, `SELECT spend_tx,spent_slot FROM spent_market_outputs WHERE outref=$1`, createID+"#0").Scan(&spentBy, &spentSlot); err != nil || spentBy != spendID || spentSlot != block.Slot {
			t.Fatal("canonical consumption tuple differs", spentBy, spentSlot, err)
		}
		var saleJSON []byte
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM sales WHERE chain='cardano' AND unit=$1 AND collection_policy_id=$2 AND price_lovelace='10000000'`, unit, unit[:56]).Scan(&saleJSON); err != nil {
			t.Fatal(err)
		}
		var sale struct {
			ID     string        `json:"id"`
			Venue  string        `json:"venue"`
			Chain  string        `json:"chain"`
			Policy string        `json:"collectionPolicyId"`
			Price  string        `json:"priceLovelace"`
			Asset  cardano.Asset `json:"asset"`
		}
		if err := json.Unmarshal(saleJSON, &sale); err != nil {
			t.Fatal(err)
		}
		if sale.ID != "sale:"+spendID+":"+unit || sale.Venue != "jpg-v2" || sale.Chain != "cardano" || sale.Policy != unit[:56] || sale.Price != "10000000" || sale.Asset.Unit != unit || sale.Asset.Quantity != "1" {
			t.Fatal("projected sale lost transaction/asset/economic identity", sale)
		}
		// This legacy single-asset sale contract has no buyer/seller/profile
		// fields. Its decoded seller/profile and exact buyer delivery are checked
		// above against canonical original datum and retained spend outputs.
		activity, err := e.DB.Activity(ctx, unit[:56], unit)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, event := range activity {
			if event["kind"] == "sale" {
				found++
				if event["txHash"] != spendID || event["venue"] != "jpg-v2" || event["unit"] != unit || event["amountLovelace"] != "10000000" {
					t.Fatal("sale identity/consideration changed", event)
				}
			}
		}
		if found != 1 {
			t.Fatal("canonical sale absent from read model", activity)
		}
		checkHistory()
	}
}
