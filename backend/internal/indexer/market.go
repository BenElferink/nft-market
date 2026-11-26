package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"log/slog"
	"math/big"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// collectionMediaUnitBatch bounds one periodic media-unit pass, and
// collectionArtBatch one periodic art re-derivation pass. The art backlog is
// a few hundred collections and one policy's refresh scans only that policy
// (a token-only policy once more), so a larger batch drains it in hours, not
// days; a drained pass selects none.
const (
	collectionMediaUnitBatch = 50
	collectionArtBatch       = 100
)

func (e *Engine) marketStart(ctx context.Context, j *queue.Job) error {
	if err := e.DB.RefreshHome(ctx); err != nil {
		return err
	}
	e.collectionMediaPasses(ctx)
	return e.marketDispatch(ctx, j)
}

// collectionMediaPasses runs the bounded, idempotent periodic collection media
// passes: first the logo/banner units for collections no catalogue refresh has
// touched since archived NFT-429, then the re-derivation of art taken from a
// non-NFT token, which has no unit (#282). Failures are logged and never block
// dispatch.
func (e *Engine) collectionMediaPasses(ctx context.Context) {
	if settled, err := e.DB.BackfillCollectionMediaUnits(ctx, collectionMediaUnitBatch); err != nil {
		slog.Warn("collection media unit pass failed", "error", err)
	} else if settled > 0 {
		slog.Info("collection media unit pass", "settled", settled)
	}
	if settled, err := e.DB.BackfillCollectionArt(ctx, collectionArtBatch); err != nil {
		slog.Warn("collection art pass failed", "error", err)
	} else if settled > 0 {
		slog.Info("collection art pass", "settled", settled)
	}
}

// Continuations schedule fairly without recomputing the whole home rollup on
// every historical address window. The periodic market-start retains that job.
func (e *Engine) marketDispatch(ctx context.Context, j *queue.Job) error {
	if err := e.refreshWatchActivation(ctx, e.DB.Pool); err != nil {
		return err
	}
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		if e.historyEnabled() {
			if err := e.retryHistoryFailures(ctx, tx, "market"); err != nil {
				return err
			}
			if err := e.recoverParkedMarketDatums(ctx, tx); err != nil {
				return err
			}
		}
		if err := e.recoverMissingDatumRepairs(ctx, tx); err != nil {
			return err
		}
		for _, v := range e.Watch() {
			state := store.Document{"createdSlot": 1, "spentSlot": 1, "createdSpan": WindowSpan, "spentSpan": WindowSpan}
			_, err := tx.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,$2::jsonb) ON CONFLICT DO NOTHING`, v.Address, store.JSON(state))
			if err != nil {
				return err
			}
		}
		var active int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM discover_addresses WHERE chain='cardano' AND COALESCE((body->>'leaseUntil')::bigint,0)>$1`, time.Now().UnixMilli()).Scan(&active)
		if err != nil {
			return err
		}
		capacity := max(0, 2-active)
		if capacity == 0 {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT address,body FROM discover_addresses WHERE chain='cardano' AND COALESCE((body->>'leaseUntil')::bigint,0)<=$1 ORDER BY COALESCE((body->>'lastStepAt')::bigint,0),address LIMIT $2 FOR UPDATE SKIP LOCKED`, time.Now().UnixMilli(), capacity)
		if err != nil {
			return err
		}
		type candidate struct {
			address string
			body    store.Document
		}
		chosen := []candidate{}
		for rows.Next() {
			var c candidate
			if err = rows.Scan(&c.address, &c.body); err != nil {
				rows.Close()
				return err
			}
			chosen = append(chosen, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, c := range chosen {
			stream := "created"
			if store.Number(c.body, "createdSlot") > store.Number(c.body, "spentSlot") {
				stream = "spent"
			}
			venue := ""
			for _, v := range e.Watch() {
				if v.Address == c.address {
					venue = v.Venue
					break
				}
			}
			if venue == "" {
				continue
			}
			_, err = tx.Exec(ctx, `UPDATE discover_addresses SET body=body||jsonb_build_object('leaseUntil',$2::bigint,'lastStepAt',$3::bigint) WHERE chain='cardano' AND address=$1`, c.address, time.Now().Add(3*time.Minute).UnixMilli(), time.Now().UnixMilli())
			if err != nil {
				return err
			}
			_, err = queue.Enqueue(ctx, tx, "market-indexer", Work{Kind: "market-window", Address: c.address, Venue: venue, Stream: stream}, "market:"+c.address, 0)
			if err != nil {
				return err
			}
		}
		return nil
	})
}
func (e *Engine) marketState(ctx context.Context, w Work) (store.Document, error) {
	if w.Policy != "" {
		return e.DB.Document(ctx, `SELECT body FROM market_resync_windows WHERE chain='cardano' AND address=$1 AND policy_id=$2`, w.Address, w.Policy)
	}
	return e.DB.Document(ctx, `SELECT body FROM discover_addresses WHERE chain='cardano' AND address=$1`, w.Address)
}
func (e *Engine) updateMarket(ctx context.Context, tx pgx.Tx, w Work, fields store.Document) error {
	var err error
	if w.Policy != "" {
		_, err = tx.Exec(ctx, `UPDATE market_resync_windows SET body=body||$3::jsonb WHERE chain='cardano' AND address=$1 AND policy_id=$2`, w.Address, w.Policy, store.JSON(fields))
	} else {
		_, err = tx.Exec(ctx, `UPDATE discover_addresses SET body=body||$2::jsonb WHERE chain='cardano' AND address=$1`, w.Address, store.JSON(fields))
	}
	return err
}
func (e *Engine) marketWindow(ctx context.Context, j *queue.Job, w Work) error {
	if w.Stream != "created" && w.Stream != "spent" {
		return errors.New("invalid market stream")
	}
	state, err := e.marketState(ctx, w)
	if err != nil {
		return err
	}
	if state == nil {
		return errors.New("missing market state")
	}
	if existing := store.String(state, w.Stream+"Window"); existing != "" {
		return e.commitMarket(ctx, j, w, func(pgx.Tx) error { return nil })
	}
	if w.Policy != "" && store.Number(state, "epoch") != w.Epoch {
		return e.commitMarket(ctx, j, w, func(pgx.Tx) error { return nil })
	}
	start := max(1, store.Number(state, w.Stream+"Slot"))
	w.Start = start
	w.GapID = store.String(state, w.Stream+"Gap")
	w.queryGap = w.GapID
	span := store.Number(state, w.Stream+"Span")
	if span <= 0 {
		span = WindowSpan
	}
	w.querySpan = span
	tip, err := e.Provider.Tip(ctx)
	if err != nil {
		return err
	}
	indexed, err := e.indexedTip(ctx, []string{w.Address})
	if err != nil {
		return err
	}
	end := min(start+span, tip-StabilitySlots, indexed)
	if w.Policy != "" {
		end = min(end, store.Number(state, "targetSlot"))
	}
	if end <= start {
		return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
			if err := e.updateMarket(ctx, tx, w, store.Document{"leaseUntil": 0}); err != nil {
				return err
			}
			return e.scheduleMarketResync(ctx, tx, w, 60, "resync-idle:"+j.ID)
		})
	}
	var rows []provider.Match
	for {
		q := url.Values{w.Stream + "_after": {strconv.FormatInt(start, 10)}, w.Stream + "_before": {strconv.FormatInt(end, 10)}}
		if w.Stream == "spent" {
			q.Set("spent", "")
		}
		rows, err = e.matchesThrough(ctx, w.Address, q, end)
		if !errors.Is(err, provider.ErrMatchOverflow) {
			break
		}
		// Dense history can require smaller intervals than the normal 16k
		// tuning floor. Inclusive boundaries intentionally overlap; outrefs
		// and durable item receipts make that overlap idempotent.
		if end-start <= 1 {
			return e.parkMarketWindow(ctx, j, w, start, end)
		}
		end = start + (end-start)/2
		span = end - start
	}
	if err != nil {
		return err
	}
	if w.Stream == "spent" {
		for _, m := range rows {
			if m.Spent == nil || m.Spent.Slot <= 0 || !cardano.Hash.MatchString(m.Spent.TxHash) {
				return errors.New("spent probe lacks a confirmed transaction and slot")
			}
		}
	}
	items := []Work{}
	seen := map[string]bool{}
	for i := range rows {
		m := rows[i]
		if w.Policy != "" {
			has := false
			for unit := range m.Value.Assets {
				if strings.HasPrefix(strings.ReplaceAll(unit, ".", ""), w.Policy) {
					has = true
				}
			}
			if r := e.Provider.Config.Public.Release; w.Venue == "aggro" && r != nil && w.Address == r.Scripts["bid"].Address {
				// Bids escrow ADA; their target policy is in the datum, not value.
				// Unknown datums still get bounded child hydration/rejection. A
				// revealed valid target is checked again before any book write.
				bid, err := cardano.DecodeBid(m.Datum)
				has = err != nil || bid.Policy == w.Policy
			}
			if !has && foreignOfferWindowCandidate(m, w.Venue, e.Provider.Config.Public.Network) {
				// Foreign bids also escrow only ADA. Hydrate known offer/swap
				// deployments inside this same bounded address window, then let
				// scanOutput filter the authenticated target policy before writes.
				has = true
			}
			if !has {
				continue
			}
		}
		key := m.UTxO().Ref.String()
		kind := "scan-output"
		txHash := ""
		if w.Stream == "spent" {
			kind = "spend-tx"
			txHash = m.Spent.TxHash
			key = txHash
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, Work{Kind: kind, Address: w.Address, Venue: w.Venue, Policy: w.Policy, Stream: w.Stream, Epoch: w.Epoch, Match: &m, Item: key, TxHash: txHash, Slot: m.UTxO().CreatedSlot})
	}
	window := windowID("market-"+w.Stream, w.Address+":"+w.Policy, start, end, w.Epoch)
	w.Window = window
	w.Start = start
	w.End = end
	w.Slot = span
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,epoch,completed_at) VALUES($1,'market',$2,$3,$4,$5,$6::jsonb,$7,CASE WHEN $5=0 THEN now() ELSE NULL END) ON CONFLICT DO NOTHING`, window, w.Address, start, end, len(items), store.JSON(w), w.Epoch)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			w.Slot = min(span*2, MaximumMarketSpan)
			return e.finishMarketWindow(ctx, tx, w)
		}
		if err = e.updateMarket(ctx, tx, w, store.Document{w.Stream + "Window": window, "leaseUntil": time.Now().Add(3 * time.Minute).UnixMilli()}); err != nil {
			return err
		}
		for _, item := range items {
			item.Window = window
			_, err = queue.Enqueue(ctx, tx, "market-indexer-item", item, "market-item:"+window+":"+item.Item, 0)
			if err != nil {
				return err
			}
		}
		return nil
	})
}
func (e *Engine) finishMarketWindow(ctx context.Context, tx pgx.Tx, w Work) error {
	span := w.Slot
	if span <= 0 {
		span = WindowSpan
	}
	if w.GapID != "" {
		if _, err := tx.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$2 WHERE id=$1 AND reason='market_window_parked'`, w.GapID, time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	if err := e.updateMarket(ctx, tx, w, store.Document{w.Stream + "Slot": w.End, w.Stream + "Window": "", w.Stream + "Gap": "", w.Stream + "Span": span, "leaseUntil": 0, "lastStepAt": time.Now().UnixMilli()}); err != nil {
		return err
	}
	return e.scheduleMarketResync(ctx, tx, w, 0, "resync-next:"+w.Window)
}
func (e *Engine) completeMarket(ctx context.Context, tx pgx.Tx, w Work) error {
	if w.Window == "" {
		return nil
	}
	finished, err := queue.CompleteWindow(ctx, tx, w.Window, w.Item)
	if err != nil {
		return err
	}
	if !finished {
		return nil
	}
	var raw []byte
	if err = tx.QueryRow(ctx, `SELECT body FROM work_windows WHERE id=$1`, w.Window).Scan(&raw); err != nil {
		return err
	}
	var parent Work
	if err = json.Unmarshal(raw, &parent); err != nil {
		return err
	}
	// Sparse successful windows can grow again after a dense range.
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM window_completions WHERE window_id=$1`, w.Window).Scan(&count); err != nil {
		return err
	}
	if count < 100 {
		parent.Slot = min(MaximumMarketSpan, parent.Slot*2)
	} else {
		parent.Slot = min(WindowSpan, parent.Slot)
	}
	return e.finishMarketWindow(ctx, tx, parent)
}
func SlotTime(slot int64, network string) time.Time {
	base, offset := int64(1596059091), int64(4492800)
	if network == "preprod" {
		base, offset = 1654041600, 0
	} else if network == "preview" {
		base, offset = 1666656000, 0
	}
	return time.Unix(base+slot-offset, 0).UTC()
}
func (e *Engine) decoded(ctx context.Context, m provider.Match, venue string) (store.Document, store.Document, error) {
	u := m.UTxO()
	if r := e.Provider.Config.Public.Release; venue == "aggro" && r != nil && u.Address == r.Scripts["bid"].Address && u.DatumType != "inline" {
		return nil, nil, fmt.Errorf("%w: Bid output requires an inline datum", errUnsupportedMarketOutput)
	}
	if u.DatumHash != "" {
		if err := e.acceptedDatum(ctx, m); err != nil {
			var deferred *deferredDatum
			if errors.As(err, &deferred) {
				return nil, nil, fmt.Errorf("%w: %w", errMarketDatumUnavailable, err)
			}
			return nil, nil, err
		}
	}
	if u.Datum == nil && u.DatumHash != "" {
		d, err := e.historyDatum(ctx, u.DatumHash)
		if err != nil {
			var deferred *deferredDatum
			if errors.Is(err, provider.ErrDatumUnavailable) || errors.As(err, &deferred) {
				return nil, nil, fmt.Errorf("%w: %w", errMarketDatumUnavailable, err)
			}
			return nil, nil, err
		}
		u.Datum = d
	}
	var listing, offer store.Document
	var err error
	if venue == "tokenriot" {
		var target *cardano.UTxO
		auth, authErr := cardano.AuthenticateTokenRiotCompleteOrder(u, e.Provider.Config.Public.Network)
		if authErr != nil {
			err = authErr
		} else {
			if auth.Datum.Kind == "offer" {
				target, err = e.tokenRiotOriginalTarget(ctx, u)
			}
			if err == nil {
				listing, offer, err = cardano.TokenRiotMarketDocuments(u, target, e.Provider.Config.Public.Network)
			}
		}
	} else {
		listing, offer, err = cardano.DecodeMarket(venue, u, e.Provider.Config.Public.Network, e.Provider.Config.Public.Release)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", errUnsupportedMarketOutput, err)
	}
	for _, d := range []store.Document{listing, offer} {
		for _, policy := range store.MarketDocumentPolicies(d) {
			if e.isFeeReceiptPolicy(policy) {
				return nil, nil, fmt.Errorf("%w: fee authorization receipts cannot be market targets", errUnsupportedMarketOutput)
			}
		}
	}
	if listing != nil {
		listing["listedAt"] = SlotTime(u.CreatedSlot, e.Provider.Config.Public.Network).Format(time.RFC3339)
		listing["listedAtMs"] = SlotTime(u.CreatedSlot, e.Provider.Config.Public.Network).UnixMilli()
		listing["sellerStake"] = cardano.Stake(store.String(listing, "seller"))
		a := mapOf(listing["asset"])
		meta, err := e.DB.Asset(ctx, store.String(a, "unit"))
		if err != nil {
			return nil, nil, err
		}
		// The listing shares meta's files slice; UpsertListing swaps gateway media
		// in place, which converts both sides. That is harmless: meta is not
		// written back, so do not copy only one side to "fix" it (#289).
		for _, k := range []string{"name", "image", "files", "description", "traits"} {
			if v := meta[k]; v != nil {
				listing[k] = v
			}
		}
	}
	if offer != nil {
		offer["createdAtSlot"] = u.CreatedSlot
		offer["postedAt"] = SlotTime(u.CreatedSlot, e.Provider.Config.Public.Network).Format(time.RFC3339)
	}
	return listing, offer, nil
}
func (e *Engine) scanOutput(ctx context.Context, j *queue.Job, w Work) error {
	if w.Match == nil {
		return errors.New("missing market output")
	}
	m := *w.Match
	if r := e.Provider.Config.Public.Release; r != nil && w.Address == r.Scripts["registry"].Address {
		return e.registryOutput(ctx, j, w)
	}
	listing, offer, err := e.decoded(ctx, m, w.Venue)
	if err != nil {
		if errors.Is(err, errMarketDatumUnavailable) {
			if w.Window == "" {
				return err
			}
			return e.deferMarketDatum(ctx, j, w, err)
		}
		if errors.Is(err, errUnsupportedMarketOutput) {
			return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
				if err := e.rejectMarketOutput(ctx, tx, m, w.Venue, "unsupported_market_output"); err != nil {
					return err
				}
				return e.completeMarket(ctx, tx, w)
			})
		}
		return err
	}
	if w.Policy != "" && ((listing != nil && !documentHasPolicy(listing, w.Policy)) || (offer != nil && !documentHasPolicy(offer, w.Policy))) {
		return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error { return e.completeMarket(ctx, tx, w) })
	}
	live, err := e.marketLiveRef(ctx, m.UTxO().Ref)
	if err != nil {
		return err
	}
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$2 WHERE id=$1`, "market-datum:"+m.UTxO().Ref.String(), time.Now().UnixMilli()); err != nil {
			return err
		}
		if len(live) > 0 {
			if listing != nil {
				if err = store.EnsureCollection(ctx, tx, store.String(listing, "collectionPolicyId")); err != nil {
					return err
				}
				if err = store.UpsertListing(ctx, tx, listing, w.Window); err != nil {
					return err
				}
				if err = e.openEvent(ctx, tx, listing, "list"); err != nil {
					return err
				}
				if err = refreshMarketDocument(ctx, tx, listing); err != nil {
					return err
				}
			}
			if offer != nil {
				if err = store.EnsureCollection(ctx, tx, store.String(offer, "policyId")); err != nil {
					return err
				}
				if err = store.UpsertOffer(ctx, tx, offer, w.Window); err != nil {
					return err
				}
				if err = e.openEvent(ctx, tx, offer, "bid"); err != nil {
					return err
				}
				if err = refreshMarketDocument(ctx, tx, offer); err != nil {
					return err
				}
			}
		}
		return e.completeMarket(ctx, tx, w)
	})
}
func (e *Engine) openEvent(ctx context.Context, tx pgx.Tx, d store.Document, kind string) error {
	var event store.Document
	if kind == "bid" {
		event = bidEvent(d, store.String(d, "postedAt"))
	} else {
		event = listingEvent(d, store.String(d, "listedAt"))
	}
	if event == nil {
		return nil
	}
	return PersistEvent(ctx, tx, event)
}
func PersistEvent(ctx context.Context, q store.Querier, d store.Document) error {
	if store.Number(d, "atMs") == 0 {
		if at, err := time.Parse(time.RFC3339Nano, store.String(d, "at")); err == nil {
			d["atMs"] = at.UnixMilli()
		}
	}
	store.SwapGatewayMedia(d)
	_, err := q.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,NULLIF($3,''),$4,$5,market_order_price_scope($6::jsonb)) ON CONFLICT(chain,id) DO UPDATE SET policy_id=EXCLUDED.policy_id,unit=EXCLUDED.unit,kind=EXCLUDED.kind,at_ms=EXCLUDED.at_ms,body=EXCLUDED.body`, d["id"], d["policyId"], d["unit"], store.Number(d, "atMs"), d["kind"], store.JSON(d))
	return err
}
func (e *Engine) registryOutput(ctx context.Context, j *queue.Job, w Work) error {
	u := w.Match.UTxO()
	release := e.Provider.Config.Public.Release
	if release == nil {
		return errors.New("registry release unavailable")
	}
	authenticatedToken := false
	for _, asset := range u.Assets {
		if len(asset.Unit) == 112 && strings.HasPrefix(asset.Unit, release.Scripts["registry"].Hash) && asset.Quantity == "1" {
			authenticatedToken = true
		}
	}
	if !authenticatedToken {
		return e.rejectRegistryOutput(ctx, j, w)
	}
	if u.Datum == nil && u.DatumHash != "" {
		var err error
		u.Datum, err = e.historyDatum(ctx, u.DatumHash)
		if err != nil {
			return err
		}
	}
	r, err := cardano.DecodeRegistry(u.Datum)
	if err != nil {
		return e.rejectRegistryOutput(ctx, j, w)
	}
	policy := r.Policy
	unit := release.Scripts["registry"].Hash + policy
	if u.Quantity(unit).String() != "1" {
		return e.rejectRegistryOutput(ctx, j, w)
	}
	live, err := e.Provider.ByUnit(ctx, unit)
	if err != nil {
		return err
	}
	if len(live) != 1 || live[0].Address != release.Scripts["registry"].Address || live[0].Quantity(unit).String() != "1" {
		return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error { return e.completeMarket(ctx, tx, w) })
	}
	u = live[0]
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = e.historyDatum(ctx, u.DatumHash)
		if err != nil {
			return err
		}
	}
	r, err = cardano.DecodeRegistry(u.Datum)
	if err != nil || r.Policy != policy {
		return e.rejectRegistryOutput(ctx, j, w)
	}
	owner, err := cardano.FromKeys(r.Owner, r.Stake, release.Network)
	if err != nil {
		return err
	}
	stake := cardano.Stake(owner)
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		if err = store.EnsureCollection(ctx, tx, r.Policy); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collections SET owner_address=$2,owner_stake_key=$3,royalty_bps=$4,body=body||jsonb_build_object('ownerAddress',$2::text,'ownerStakeKey',$3::text,'royaltyBps',$4::bigint) WHERE chain='cardano' AND policy_id=$1`, r.Policy, owner, stake, r.RoyaltyBPS)
		if err != nil {
			return err
		}
		return e.completeMarket(ctx, tx, w)
	})
}

type TxOutput struct {
	Address  string
	Lovelace *big.Int
	Units    []string
}

func SameWallet(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return cardano.Enterprise(a) != "" && cardano.Enterprise(a) == cardano.Enterprise(b)
}
func (e *Engine) spendTx(ctx context.Context, j *queue.Job, w Work) error {
	if e.historyEnabled() {
		if _, err := e.historyPoint(ctx); err != nil {
			return err
		}
	}
	if !cardano.Hash.MatchString(w.TxHash) || w.Match == nil || w.Match.Spent == nil {
		return errors.New("missing spend proof")
	}
	outputs := []TxOutput{}
	type rejection struct {
		match provider.Match
		venue string
	}
	rejected := []rejection{}
	type deferredOutput struct {
		work  Work
		cause error
	}
	deferred := []deferredOutput{}
	createdListings, createdOffers := []store.Document{}, []store.Document{}
	produced, err := e.matches(ctx, "*@"+w.TxHash, url.Values{})
	if err != nil {
		return err
	}
	// Local history distinguishes a retained, authenticated empty transaction
	// from an unavailable row. Kupo's empty response cannot establish that proof.
	if len(produced) == 0 && !e.historyEnabled() {
		return errors.New("transaction outputs unavailable from history source")
	}
	producedRefs := map[uint32]bool{}
	for _, m := range produced {
		if m.TxHash != w.TxHash {
			return errors.New("mismatched transaction output proof")
		}
		if producedRefs[m.Index] {
			return errors.New("duplicate transaction output proof")
		}
		producedRefs[m.Index] = true
		u := m.UTxO()
		coins, ok := new(big.Int).SetString(u.Lovelace, 10)
		if !ok {
			return errors.New("invalid output coins")
		}
		units := []string{}
		for _, a := range u.Assets {
			if positiveAmount(a.Quantity) {
				units = append(units, a.Unit)
			}
		}
		outputs = append(outputs, TxOutput{u.Address, coins, units})
		for _, v := range e.Watch() {
			if v.Address == u.Address {
				l, o, err := e.decoded(ctx, m, v.Venue)
				if err != nil {
					if errors.Is(err, errMarketDatumUnavailable) {
						deferred = append(deferred, deferredOutput{Work{Kind: "scan-output", Address: m.Address, Venue: v.Venue, Match: &m}, err})
						continue
					}
					if errors.Is(err, errUnsupportedMarketOutput) {
						rejected = append(rejected, rejection{m, v.Venue})
						continue
					}
					return err
				}
				if l != nil {
					createdListings = append(createdListings, l)
				}
				if o != nil {
					createdOffers = append(createdOffers, o)
				}
			}
		}
	}
	// Deduplication is per transaction, so hydrate every watched spent input from
	// the bounded slot before reconciling. This works with an empty book database.
	listings, offers := []store.Document{}, []store.Document{}
	proofs := map[string]SpendEvidence{}
	seen := map[string]string{}
	for _, venue := range e.Watch() {
		rows, err := e.spentMatches(ctx, venue.Address, w.Match.Spent.Slot, w.TxHash)
		if err != nil {
			return err
		}
		for _, m := range rows {
			if m.Spent == nil || m.Spent.TxHash != w.TxHash || m.Spent.Slot != w.Match.Spent.Slot {
				continue
			}
			id := fmt.Sprintf("%s#%d", m.TxHash, m.Index)
			if seen[id] != "" {
				continue
			}
			seen[id] = venue.Venue
			l, o, err := e.decoded(ctx, m, venue.Venue)
			if err != nil {
				if errors.Is(err, errUnsupportedMarketOutput) {
					rejected = append(rejected, rejection{m, venue.Venue})
					continue
				}
				return err
			}
			if l != nil {
				proof, err := e.spendEvidence(ctx, m, venue.Venue, produced)
				if err != nil {
					return err
				}
				proofs[store.String(l, "id")] = proof
				l["postedAt"] = l["listedAt"]
				listings = append(listings, l)
			}
			if o != nil {
				proof, err := e.spendEvidence(ctx, m, venue.Venue, produced)
				if err != nil {
					return err
				}
				proofs[store.String(o, "id")] = proof
				offers = append(offers, o)
			}
		}
	}
	if len(seen) == 0 {
		return errors.New("spent inputs unavailable from history source")
	}
	at := SlotTime(w.Match.Spent.Slot, e.Provider.Config.Public.Network)
	events := EventsFromSpend(w.TxHash, at, listings, offers, createdListings, createdOffers, outputs, e.Watch(), proofs)
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		for _, retry := range deferred {
			if err := e.enqueueMarketDatum(ctx, tx, retry.work, retry.cause); err != nil {
				return err
			}
		}
		for _, row := range rejected {
			if err := e.rejectMarketOutput(ctx, tx, row.match, row.venue, "unsupported_market_output"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$2 WHERE id=$1 AND reason='spent_hydration_parked'`, "market-spend-gap:"+w.TxHash, time.Now().UnixMilli()); err != nil {
			return err
		}
		policies := map[string]bool{}
		for _, d := range listings {
			for _, policy := range store.MarketDocumentPolicies(d) {
				policies[policy] = true
			}
		}
		for _, d := range offers {
			for _, policy := range store.MarketDocumentPolicies(d) {
				policies[policy] = true
			}
		}
		for _, event := range events {
			if err = PersistEvent(ctx, tx, event); err != nil {
				return err
			}
			if event["kind"] == "sale" || event["kind"] == "accept" {
				sale := saleFromEvent(w.TxHash, at, event)
				if sale == nil {
					continue
				}
				err = store.UpsertSale(ctx, tx, sale)
				if err != nil {
					return err
				}
				for _, policy := range store.MarketDocumentPolicies(sale) {
					policies[policy] = true
				}
			}
		}
		for id, venue := range seen {
			if _, err = tx.Exec(ctx, `INSERT INTO spent_market_outputs(outref,spend_tx,spent_slot) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, w.TxHash, w.Match.Spent.Slot); err != nil {
				return err
			}
			// Consumption is proven by the outref, independently of decoding.
			removed, err := store.Documents(ctx, tx, `WITH l AS(DELETE FROM listings WHERE chain='cardano' AND id=ANY($1::text[]) RETURNING collection_policy_id AS policy),o AS(DELETE FROM offers WHERE chain='cardano' AND id=ANY($1::text[]) RETURNING policy_id AS policy) SELECT jsonb_build_object('policy',policy) FROM l UNION SELECT jsonb_build_object('policy',policy) FROM o`, []string{venue + ":" + id, venue + "-offer:" + id})
			if err != nil {
				return err
			}
			for _, d := range removed {
				policies[store.String(d, "policy")] = true
			}
		}
		liveProduced := map[string]bool{}
		for _, m := range produced {
			if m.Spent == nil {
				liveProduced[m.UTxO().Ref.String()] = true
			}
		}
		for _, l := range createdListings {
			ref := mapOf(l["utxo"])
			id := fmt.Sprintf("%s#%d", store.String(ref, "txHash"), store.Number(ref, "index"))
			if liveProduced[id] {
				if err = store.UpsertListing(ctx, tx, l, w.Window); err != nil {
					return err
				}
				for _, policy := range store.MarketDocumentPolicies(l) {
					policies[policy] = true
				}
			}
		}
		for _, o := range createdOffers {
			ref := mapOf(o["utxo"])
			id := fmt.Sprintf("%s#%d", store.String(ref, "txHash"), store.Number(ref, "index"))
			if liveProduced[id] {
				if err = store.UpsertOffer(ctx, tx, o, w.Window); err != nil {
					return err
				}
				for _, policy := range store.MarketDocumentPolicies(o) {
					policies[policy] = true
				}
			}
		}
		orderedPolicies := make([]string, 0, len(policies))
		for policy := range policies {
			if policy != "" {
				orderedPolicies = append(orderedPolicies, policy)
			}
		}
		sort.Strings(orderedPolicies)
		for _, policy := range orderedPolicies {
			if err = store.RefreshMarketCollection(ctx, tx, policy); err != nil {
				return err
			}
		}
		return e.completeMarket(ctx, tx, w)
	})
}

func listingEvent(d store.Document, at string) store.Document {
	if at == "" || store.String(d, "seller") == "" || d["recoveryOnly"] == true || (!positiveAmount(d["priceLovelace"]) && d["nativePrice"] == nil && !hasNativeConsideration(d["priceAssets"]) && store.MarketOrderDocument(d) == nil) {
		return nil
	}
	out := store.Document{"id": "list:" + store.String(d, "id"), "kind": "list", "venue": d["venue"], "chain": "cardano", "at": at, "policyId": d["collectionPolicyId"], "unit": listingUnit(d), "name": d["name"], "image": d["image"], "amountLovelace": d["priceLovelace"], "listingId": d["id"], "txHash": mapOf(d["utxo"])["txHash"]}
	if d["priceAssets"] != nil {
		out["amountAssets"] = d["priceAssets"]
	}
	if d["nativePrice"] != nil {
		out["nativePrice"] = d["nativePrice"]
	}
	copyOrderEvent(out, d)
	return out
}
func offerUnit(d store.Document) string {
	name, named := d["assetName"].(string)
	policy := store.String(d, "policyId")
	if d["kind"] == "asset" && named && cardano.Policy.MatchString(policy) && cardano.Unit.MatchString(policy+name) {
		return policy + name
	}
	return ""
}
func listingUnit(d store.Document) string { return store.String(mapOf(d["asset"]), "unit") }
func sameMarketPrice(a, b store.Document) bool {
	if a["priceLovelace"] != b["priceLovelace"] {
		return false
	}
	normalized := func(value any) string {
		var decoded any
		if json.Unmarshal(store.JSON(value), &decoded) != nil {
			return "invalid"
		}
		return string(store.JSON(decoded))
	}
	return normalized(a["nativePrice"]) == normalized(b["nativePrice"]) && normalized(a["priceAssets"]) == normalized(b["priceAssets"]) && a["recoveryOnly"] == b["recoveryOnly"]
}

func positiveAmount(v any) bool {
	n, ok := new(big.Int).SetString(JoinText(v), 10)
	return ok && n.Sign() > 0
}
func bidEvent(d store.Document, at string) store.Document {
	if at == "" || d["recoveryOnly"] == true || (!positiveAmount(d["amountLovelace"]) && !hasNativeConsideration(d["amountAssets"]) && store.MarketOrderDocument(d) == nil) {
		return nil
	}
	out := store.Document{"id": "bid:" + store.String(d, "id"), "kind": "bid", "venue": d["venue"], "chain": "cardano", "at": at, "policyId": d["policyId"], "offerKind": d["kind"], "amountLovelace": d["amountLovelace"], "txHash": mapOf(d["utxo"])["txHash"]}
	if d["amountAssets"] != nil {
		out["amountAssets"] = d["amountAssets"]
	}
	if u := offerUnit(d); u != "" {
		out["unit"] = u
	}
	copyOrderEvent(out, d)
	return out
}
func EventsFromSpend(hash string, at time.Time, listings, offers, createdListings, createdOffers []store.Document, outputs []TxOutput, watch []Venue, evidence ...map[string]SpendEvidence) []store.Document {
	events := []store.Document{}
	proofs := map[string]SpendEvidence{}
	if len(evidence) == 1 {
		proofs = evidence[0]
	}
	suppressed := map[string]bool{}
	watching := map[string]bool{}
	for _, v := range watch {
		watching[v.Address] = true
	}
	stamp := at.Format(time.RFC3339Nano)
	add := func(d store.Document) {
		if d != nil {
			events = append(events, d)
		}
	}
	target := func(d store.Document, out TxOutput) string {
		for _, u := range out.Units {
			if exact := offerUnit(d); exact != "" {
				if u == exact {
					return u
				}
			} else if d["kind"] == "collection" && cardano.Policy.MatchString(store.String(d, "policyId")) && cardano.Unit.MatchString(u) && strings.HasPrefix(u, store.String(d, "policyId")) {
				return u
			}
		}
		return ""
	}
	for _, offer := range offers {
		add(bidEvent(offer, store.String(offer, "postedAt")))
		if store.MarketOrderDocument(offer) != nil {
			add(aggregateSpendEvent(hash, stamp, offer, proofs[store.String(offer, "id")], true))
			continue
		}
		moved := ""
		refund, retained := false, false
		for _, out := range outputs {
			if SameWallet(out.Address, store.String(offer, "offeror")) {
				if u := target(offer, out); u != "" {
					moved = u
				}
				if out.Lovelace.Sign() > 0 {
					refund = true
				}
			}
			if target(offer, out) != "" {
				retained = true
			}
		}
		unit := moved
		if unit == "" {
			unit = offerUnit(offer)
		}
		event := store.Document{"venue": offer["venue"], "chain": "cardano", "at": stamp, "policyId": offer["policyId"], "offerKind": offer["kind"], "amountLovelace": offer["amountLovelace"], "txHash": hash}
		if unit != "" {
			event["unit"] = unit
			event["name"] = unit[max(0, len(unit)-12):]
		}
		kind := "cancel"
		samePrice := false
		for _, old := range listings {
			matches := listingUnit(old) == offerUnit(offer) || (offer["kind"] == "collection" && old["collectionPolicyId"] == offer["policyId"])
			if matches {
				for _, next := range createdListings {
					if listingUnit(next) == listingUnit(old) && sameMarketPrice(next, old) {
						samePrice = true
					}
				}
			}
		}
		proof := proofs[store.String(offer, "id")]
		if moved != "" && proof.Action == "accept" && proof.Unit == moved && proofConsideration(proof, offer["amountLovelace"]) {
			kind = "accept"
			if positiveAmount(proof.PriceLovelace) {
				event["amountLovelace"] = proof.PriceLovelace
			}
			if validNativeConsideration(proof.PriceAssets) {
				event["amountAssets"] = proof.PriceAssets
			}
		} else if moved == "" && refund && (retained || samePrice) {
			kind = "reject"
			ids := []string{}
			for _, next := range createdListings {
				for _, old := range listings {
					if listingUnit(next) == listingUnit(old) && sameMarketPrice(next, old) {
						id := store.String(next, "id")
						ids = append(ids, id)
						suppressed[id] = true
						break
					}
				}
			}
			event["suppressListingIds"] = ids
		}
		event["kind"] = kind
		event["id"] = kind + ":" + hash + ":" + store.String(offer, "id")
		add(event)
	}
	for _, listing := range listings {
		add(listingEvent(listing, store.String(listing, "postedAt")))
		if store.MarketOrderDocument(listing) != nil {
			add(aggregateSpendEvent(hash, stamp, listing, proofs[store.String(listing, "id")], false))
			continue
		}
		unit := listingUnit(listing)
		if proof := proofs[store.String(listing, "id")]; proof.Action == "offer-source" && proof.Unit == unit {
			// The paired offer owns the one acceptance and gross-price record.
			// Consuming its source ask is not another sale at the old ask price.
			continue
		}
		var successor store.Document
		for _, next := range createdListings {
			if listingUnit(next) == unit {
				successor = next
				break
			}
		}
		base := store.Document{"venue": listing["venue"], "chain": "cardano", "at": stamp, "policyId": listing["collectionPolicyId"], "unit": unit, "name": listing["name"], "image": listing["image"], "amountLovelace": listing["priceLovelace"], "txHash": hash}
		if successor != nil && successor["recoveryOnly"] != true && !sameMarketPrice(successor, listing) && (positiveAmount(successor["priceLovelace"]) || successor["nativePrice"] != nil || hasNativeConsideration(successor["priceAssets"])) {
			id := store.String(successor, "id")
			suppressed[id] = true
			base["id"] = "price:" + hash + ":" + unit
			base["kind"] = "update-price"
			base["venue"] = successor["venue"]
			if store.String(base, "name") == "" {
				base["name"] = successor["name"]
			}
			if store.String(successor, "image") != "" {
				base["image"] = successor["image"]
			}
			base["amountLovelace"] = successor["priceLovelace"]
			if successor["priceAssets"] != nil {
				base["amountAssets"] = successor["priceAssets"]
			}
			if successor["nativePrice"] != nil {
				base["nativePrice"] = successor["nativePrice"]
			}
			if listing["nativePrice"] == nil && !hasNativeConsideration(listing["priceAssets"]) {
				base["previousAmountLovelace"] = listing["priceLovelace"]
			}
			base["suppressListingIds"] = []string{id}
			add(base)
			continue
		}
		if successor != nil && sameMarketPrice(successor, listing) {
			if successor["venue"] == listing["venue"] {
				suppressed[store.String(successor, "id")] = true
			}
			continue
		}
		for _, out := range outputs {
			has := false
			for _, u := range out.Units {
				if u == unit {
					has = true
					break
				}
			}
			if !has {
				continue
			}
			if !watching[out.Address] {
				kind := "unlist"
				proof := proofs[store.String(listing, "id")]
				if proof.Action == "buy" && proof.Unit == unit && proofConsideration(proof, listing["priceLovelace"]) && !SameWallet(out.Address, store.String(listing, "seller")) {
					kind = "sale"
					if positiveAmount(proof.PriceLovelace) || proof.PriceLovelace == "0" && validNativeConsideration(proof.PriceAssets) {
						base["amountLovelace"] = proof.PriceLovelace
					}
					if validNativeConsideration(proof.PriceAssets) {
						base["amountAssets"] = proof.PriceAssets
					}
				}
				base["id"] = kind + ":" + hash + ":" + unit
				base["kind"] = kind
				add(base)
			}
			break
		}
	}
	for _, listing := range createdListings {
		if suppressed[store.String(listing, "id")] {
			continue
		}
		old := false
		for _, d := range listings {
			if store.MarketOrderDocument(d) == nil && store.MarketOrderDocument(listing) == nil && listingUnit(d) == listingUnit(listing) {
				old = true
			}
		}
		if !old {
			add(listingEvent(listing, stamp))
		}
	}
	for _, offer := range createdOffers {
		old := false
		for _, d := range offers {
			if d["id"] == offer["id"] {
				old = true
			}
		}
		if !old {
			add(bidEvent(offer, stamp))
		}
	}
	return events
}
func (e *Engine) resyncMarket(ctx context.Context, j *queue.Job, w Work) error {
	if !cardano.Policy.MatchString(w.Policy) {
		return errors.New("invalid resync policy")
	}
	tip, err := e.Provider.Tip(ctx)
	if err != nil {
		return err
	}
	target := max(int64(1), tip-StabilitySlots)
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_windows SET body=body||jsonb_build_object('superseded',true,'supersededAt',$3::bigint) WHERE pipeline='market' AND body->>'policy'=$1 AND epoch<$2 AND completed_at IS NULL`, w.Policy, w.Epoch, time.Now().UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$3 WHERE pipeline='market' AND policy_id=$1 AND reason IN ('market_window_parked','spent_hydration_parked') AND COALESCE((body->>'epoch')::bigint,0)<$2`, w.Policy, w.Epoch, time.Now().UnixMilli()); err != nil {
			return err
		}
		initialized := false
		for _, v := range e.Watch() {
			body := store.Document{"createdSlot": 1, "spentSlot": 1, "epoch": w.Epoch, "targetSlot": target}
			result, err := tx.Exec(ctx, `INSERT INTO market_resync_windows(chain,address,policy_id,body) VALUES('cardano',$1,$2,$3::jsonb) ON CONFLICT(chain,address,policy_id) DO UPDATE SET body=EXCLUDED.body WHERE COALESCE((market_resync_windows.body->>'epoch')::bigint,-1)<$4`, v.Address, w.Policy, store.JSON(body), w.Epoch)
			if err != nil {
				return err
			}
			if result.RowsAffected() == 0 {
				continue
			}
			initialized = true
			_, err = queue.Enqueue(ctx, tx, "market-indexer", Work{Kind: "market-window", Policy: w.Policy, Epoch: w.Epoch, Address: v.Address, Venue: v.Venue, Stream: "created"}, fmt.Sprintf("market-policy:%s:%s:%d", w.Policy, v.Address, w.Epoch), 0)
			if err != nil {
				return err
			}
		}
		if !initialized {
			return nil
		}
		_, err := tx.Exec(ctx, `UPDATE collections SET body=body||'{"marketSyncStatus":"processing"}'::jsonb WHERE chain='cardano' AND policy_id=$1`, w.Policy)
		return err
	})
}
