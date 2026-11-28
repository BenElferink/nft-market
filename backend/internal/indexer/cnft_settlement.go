package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/jackc/pgx/v5"
)

type cnftHistoryEvidence struct {
	Inputs        []cardano.UTxO
	Scripts       map[int]string
	Refs          []string
	Source        cardano.UTxO
	Actor         string
	Mints         map[string]*big.Int
	MintRedeemers map[int]string
	Validity      historyValidityInterval
	Outputs       []cardano.UTxO
	Slot          int64
}

func cnftSameOutput(a, b provider.Match) bool {
	x, y := a.UTxO(), b.UTxO()
	if x.Ref != y.Ref || x.Address != y.Address || x.Lovelace != y.Lovelace || x.DatumType != y.DatumType || x.DatumHash != y.DatumHash || a.Created == nil || b.Created == nil || *a.Created != *b.Created || len(x.Assets) != len(y.Assets) {
		return false
	}
	for _, asset := range x.Assets {
		if y.Quantity(asset.Unit).String() != asset.Quantity {
			return false
		}
	}
	if a.Datum != nil && b.Datum != nil {
		return string(store.JSON(a.Datum)) == string(store.JSON(b.Datum))
	}
	return true
}

// Read one canonical snapshot. Live UTxOs, aggregate supply and today's clock
// cannot complete missing historical mint, actor, source or deadline evidence.
func (e *Engine) cnftHistoricalEvidence(ctx context.Context, m provider.Match, produced []provider.Match, fullInputs ...bool) (*cnftHistoryEvidence, error) {
	if !e.historyEnabled() || e.DB == nil || m.Spent == nil || m.Created == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return nil, nil
	}
	releaseArchive, pinErr := e.PinHistoryDatums(ctx, m.Spent.TxHash, m.DatumHash)
	if pinErr != nil {
		return nil, pinErr
	}
	defer releaseArchive()
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return nil, err
	}
	var source provider.Match
	var slot, created int64
	var ordinal, createdOrdinal, spentOrdinal *int32
	var successful bool
	var actorsJSON, referencesJSON, refsJSON, redeemersJSON, mintJSON, mintRedeemersJSON, validityJSON, outputsJSON json.RawMessage
	var original *string
	err = tx.QueryRow(ctx, `SELECT t.slot,t.transaction_index,t.spends_inputs,t.required_extra_signatories,t.reference_inputs,t.spending_inputs,t.spending_redeemers,t.transaction_mint,t.minting_redeemers,t.validity_interval,t.outputs,o.created_slot,o.created_tx_index,o.spent_tx_index,o.body,d.cbor
 FROM chain_history_transactions t JOIN chain_history_outputs o ON o.outref=$2 AND o.spend_tx=t.transaction_id AND o.spent_slot=t.slot AND o.spent_tx_index=t.transaction_index
 LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash' WHERE t.transaction_id=$1`, m.Spent.TxHash, m.UTxO().Ref.String()).Scan(&slot, &ordinal, &successful, &actorsJSON, &referencesJSON, &refsJSON, &redeemersJSON, &mintJSON, &mintRedeemersJSON, &validityJSON, &outputsJSON, &created, &createdOrdinal, &spentOrdinal, &source, &original)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !successful || ordinal == nil || createdOrdinal == nil || spentOrdinal == nil || *ordinal != *spentOrdinal || slot != m.Spent.Slot || source.Created == nil || source.Created.Slot != created || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || !cnftSameOutput(source, m) || source.Spent == nil || source.Spent.TxHash != m.Spent.TxHash || source.Spent.Slot != slot || source.Spent.Hash != m.Spent.Hash || source.Spent.Redeemer != m.Spent.Redeemer || source.Spent.InputIndex == nil || original == nil {
		return nil, nil
	}
	refs, ok := canonicalSpendingRefs(refsJSON, m.UTxO().Ref)
	if !ok {
		return nil, nil
	}
	index := -1
	for i, ref := range refs {
		if ref == m.UTxO().Ref.String() {
			index = i
			break
		}
	}
	if index < 0 || index >= len(refs) || refs[index] != m.UTxO().Ref.String() || *source.Spent.InputIndex != uint32(index) {
		return nil, nil
	}
	var actors []string
	var references []cardano.Ref
	maximumScripts := 1
	if len(fullInputs) > 0 && fullInputs[0] {
		maximumScripts = 17
		if m.Address == cnftScriptAddressForIndexer(cardano.CNFTExchangerHash) {
			maximumScripts = 33
		}
	}
	scripts, scriptOK := cnftIndexedRedeemers(redeemersJSON, len(refs), maximumScripts)
	if len(actorsJSON) > 128 || json.Unmarshal(actorsJSON, &actors) != nil || len(actors) > 1 || len(actors) == 0 && len(fullInputs) > 0 && fullInputs[0] || len(actors) == 1 && (!cardano.Policy.MatchString(actors[0]) || actors[0] != strings.ToLower(actors[0])) || json.Unmarshal(referencesJSON, &references) != nil || references == nil || len(references) != 0 || !scriptOK || len(scripts) < 1 || len(scripts) > maximumScripts || scripts[index] != source.Spent.Redeemer {
		return nil, nil
	}
	var minted map[string]string
	interval, intervalOK := cnftHistoricalInterval(validityJSON)
	mintRedeemers, mintOK := cnftIndexedRedeemers(mintRedeemersJSON, 128, 128)
	if len(mintJSON) == 0 || len(mintJSON) > 65536 || json.Unmarshal(mintJSON, &minted) != nil || minted == nil || len(minted) > 128 || len(mintRedeemersJSON) == 0 || len(mintRedeemersJSON) > 65536 || !mintOK || mintRedeemers == nil || len(mintRedeemers) > 128 || !intervalOK {
		return nil, nil
	}
	if slot < 0 || interval.InvalidBefore != nil && uint64(slot) < *interval.InvalidBefore || interval.InvalidAfter != nil && uint64(slot) >= *interval.InvalidAfter {
		return nil, nil
	}
	mints := map[string]*big.Int{}
	for unit, value := range minted {
		q, ok := new(big.Int).SetString(value, 10)
		if !ok || !q.IsInt64() || q.Sign() == 0 || q.String() != value || !cardano.Unit.MatchString(unit) || unit != strings.ToLower(unit) {
			return nil, nil
		}
		mints[unit] = q
	}
	if m.Datum != nil {
		if _, err = cardano.AuthenticatedDatum(m.UTxO()); err != nil {
			return nil, nil
		}
	}
	for index := range mintRedeemers {
		if index >= len(historyMintPolicyOrder(mints)) {
			return nil, nil
		}
	}
	source.Datum = *original
	input := source.UTxO()
	if _, err = cardano.AuthenticatedDatum(input); err != nil {
		return nil, nil
	}
	if len(outputsJSON) > HistoryPullBytes {
		return nil, provider.ErrMatchOverflow
	}
	var outputs []provider.Match
	if json.Unmarshal(outputsJSON, &outputs) != nil || len(outputs) == 0 || len(outputs) > 4096 || len(outputs) != len(produced) {
		return nil, nil
	}
	observed := make(map[uint32]provider.Match, len(produced))
	for _, out := range produced {
		if _, duplicate := observed[out.Index]; duplicate || out.TxHash != m.Spent.TxHash {
			return nil, nil
		}
		observed[out.Index] = out
	}
	actual := make([]cardano.UTxO, len(outputs))
	hashes := []string{}
	for i, out := range outputs {
		seen, ok := observed[uint32(i)]
		if !ok || out.Index != uint32(i) || out.TxHash != m.Spent.TxHash || out.Created == nil || out.Created.Slot != slot || out.Created.Hash != m.Spent.Hash {
			return nil, nil
		}
		if !cnftSameOutput(out, seen) {
			return nil, nil
		}
		actual[i] = out.UTxO()
		if actual[i].DatumType == "hash" && actual[i].DatumHash != "" {
			hashes = append(hashes, actual[i].DatumHash)
		}
	}
	if len(hashes) > 0 {
		rows, err := tx.Query(ctx, `SELECT hash,cbor FROM chain_history_datums WHERE hash=ANY($1::text[])`, hashes)
		if err != nil {
			return nil, err
		}
		preimages := map[string]string{}
		for rows.Next() {
			var hash, raw string
			if err = rows.Scan(&hash, &raw); err != nil {
				rows.Close()
				return nil, err
			}
			preimages[hash] = raw
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		for i := range actual {
			if raw, ok := preimages[actual[i].DatumHash]; ok {
				actual[i].Datum = raw
			}
		}
	}
	inputs := []cardano.UTxO{input}
	if len(fullInputs) > 0 && fullInputs[0] {
		var complete bool
		inputs, complete, err = cnftRetainedInputs(ctx, tx, refs, scripts, source, slot, *ordinal)
		if err != nil || !complete {
			return nil, err
		}
	}
	// Legacy buys need no required signer; only that path accepts an empty actor.
	actor := ""
	if len(actors) == 1 {
		actor = actors[0]
	}
	return &cnftHistoryEvidence{Inputs: inputs, Scripts: scripts, Refs: refs, Source: input, Actor: actor, Mints: mints, MintRedeemers: mintRedeemers, Validity: interval, Outputs: actual, Slot: slot}, nil
}
func cnftSlotMilliseconds(slot *uint64) *big.Int {
	if slot == nil {
		return nil
	}
	if *slot < 4492800 {
		return new(big.Int).Mul(big.NewInt(1506203091+int64(*slot)*20), big.NewInt(1000))
	}
	return new(big.Int).Mul(new(big.Int).Add(new(big.Int).SetUint64(*slot-4492800), big.NewInt(1596059091)), big.NewInt(1000))
}
func cnftSameData(a, b any) bool {
	x, e := cardano.Encode(a)
	y, f := cardano.Encode(b)
	return e == nil && f == nil && string(x) == string(y)
}
func cnftKey(address string) string {
	enterprise := cardano.Enterprise(address)
	if enterprise == "" {
		return ""
	}
	a, e := cardano.Address(enterprise, "mainnet", true)
	if e != nil {
		return ""
	}
	return a.PaymentKeyHash().String()
}
func cnftAddValue(into cardano.CNFTValue, value cardano.CNFTValue) {
	for unit, q := range value {
		if into[unit] == nil {
			into[unit] = new(big.Int)
		}
		into[unit].Add(into[unit], q)
	}
}
func cnftCoversValue(actual, wanted cardano.CNFTValue) bool {
	for unit, q := range wanted {
		if q.Sign() > 0 && (actual[unit] == nil || actual[unit].Cmp(q) < 0) {
			return false
		}
	}
	return true
}
func cnftMintAction(h *cnftHistoryEvidence, m cardano.CNFTMint) bool {
	q := h.Mints[m.Policy+m.Name]
	if q == nil || q.Cmp(m.Quantity) != 0 {
		return false
	}
	policies := historyMintPolicyOrder(h.Mints)
	index := sort.SearchStrings(policies, m.Policy)
	raw, ok := h.MintRedeemers[index]
	if !ok || index >= len(policies) || policies[index] != m.Policy {
		return false
	}
	value, e := cardano.Datum(raw)
	return e == nil && cnftSameData(value, m.Redeemer)
}
func cnftPaidPlan(h *cnftHistoryEvidence, order *cardano.CNFTOrder, plan *cardano.CNFTPlan) bool {
	wanted, paid := map[string]cardano.CNFTValue{}, map[string]cardano.CNFTValue{}
	escrows := map[string]*big.Int{}
	unit := order.Policy + order.Name
	moved := false
	// The legacy validator checks payment keys and amounts, not output positions
	// or stake credentials, so each fixed payout may be any distinct output.
	used := map[int]bool{}
	for index, out := range plan.Outputs {
		if out.DatumCBOR != "" {
			d, e := cardano.ParseCNFTExchangerDatum(out.Datum)
			if e != nil || d.Kind != "escrow" || escrows[d.Owner] != nil {
				return false
			}
			escrows[d.Owner] = out.Value[cardano.CNFTActivityPolicy+cardano.CNFTActivityName]
			continue
		}
		key := cnftKey(out.Address)
		if key == "" {
			return false
		}
		if wanted[key] == nil {
			wanted[key] = cardano.CNFTValue{}
		}
		cnftAddValue(wanted[key], out.Value)
		if index < plan.ExactPayoutCount {
			found := false
			for position, actual := range h.Outputs {
				if used[position] || order.Legacy == nil && position != index || cnftKey(actual.Address) != key || actual.DatumHash != "" || actual.Datum != nil || len(actual.Assets) != 0 || actual.Quantity("lovelace").Cmp(out.Value[""]) != 0 {
					continue
				}
				used[position], found = true, true
				break
			}
			if !found {
				return false
			}
		}
	}
	remaining := len(escrows)
	for _, out := range h.Outputs {
		if q := out.Quantity(unit); q.Sign() != 0 {
			destination := plan.Actor
			if order.Kind != "ask" {
				destination = order.Owner
			}
			if moved || q.Cmp(big.NewInt(1)) != 0 || cnftKey(out.Address) != destination {
				return false
			}
			moved = true
		}
		if out.Address == cnftScriptAddressForIndexer(cardano.CNFTExchangerHash) {
			if out.DatumType != "hash" || out.DatumHash == "" || out.Datum == nil {
				return false
			}
			raw, e := cardano.AuthenticatedDatum(out)
			if e != nil {
				return false
			}
			d, e := cardano.ParseCNFTExchangerDatum(raw)
			if e != nil || d.Kind != "escrow" || escrows[d.Owner] == nil || out.Quantity(cardano.CNFTActivityPolicy+cardano.CNFTActivityName).Cmp(escrows[d.Owner]) != 0 {
				return false
			}
			delete(escrows, d.Owner)
			remaining--
			continue
		}
		key := cnftKey(out.Address)
		if key == "" || out.Datum != nil || out.DatumHash != "" {
			continue
		}
		v, e := cardano.CNFTSourceValue(out)
		if e != nil {
			return false
		}
		if paid[key] == nil {
			paid[key] = cardano.CNFTValue{}
		}
		cnftAddValue(paid[key], v)
	}
	if !moved || remaining != 0 {
		return false
	}
	for key, value := range wanted {
		if !cnftCoversValue(paid[key], value) {
			return false
		}
	}
	return true
}
func cnftScriptAddressForIndexer(hash string) string {
	raw, err := hex.DecodeString(hash)
	if err != nil || len(raw) != 28 {
		return ""
	}
	a, err := common.NewAddressFromParts(common.AddressTypeScriptNone, common.AddressNetworkMainnet, raw, nil)
	if err != nil {
		return ""
	}
	return a.String()
}
func cnftIndexedRedeemers(raw json.RawMessage, maximum, count int) (map[int]string, bool) {
	if len(raw) == 0 || len(raw) > 65536 {
		return nil, false
	}
	var values map[string]string
	if json.Unmarshal(raw, &values) != nil || values == nil || len(values) > count {
		return nil, false
	}
	out := map[int]string{}
	for key, value := range values {
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 || index >= maximum || strconv.Itoa(index) != key {
			return nil, false
		}
		if _, err = cardano.Bytes(value); err != nil {
			return nil, false
		}
		out[index] = value
	}
	return out, true
}
func (e *Engine) cnftSaleEvidence(ctx context.Context, m provider.Match, produced []provider.Match) (SpendEvidence, error) {
	none := SpendEvidence{}
	if proof, handled, err := e.cnftExchangeHistoricalEvidence(ctx, m, produced); handled || err != nil {
		return proof, err
	}
	if proof, handled, err := e.cnftAuctionHistoricalEvidence(ctx, m, produced); handled || err != nil {
		return proof, err
	}
	if proof, handled, err := e.cnftLegacyBuyEvidence(ctx, m, produced); handled || err != nil {
		return proof, err
	}
	if proof, handled, err := e.cnftValueHistoricalEvidence(ctx, m, produced); handled || err != nil {
		return proof, err
	}
	h, err := e.cnftHistoricalEvidence(ctx, m, produced)
	if err != nil || h == nil {
		return none, err
	}
	profile, err := cardano.MarketProfileForAddress(h.Source.Address, e.Provider.Config.Public.Network)
	if err != nil || !cardano.CNFTProfile(profile.ID) {
		return none, nil
	}
	order, err := cardano.DecodeCNFTOrder(h.Source, profile.ID, e.Provider.Config.Public.Network)
	if err != nil || order.RecoveryOnly || order.Owner == h.Actor {
		return none, nil
	}
	raw, err := cardano.Datum(m.Spent.Redeemer)
	branch, fields, ok := cardano.Constr(raw)
	if err != nil || !ok || branch != 1 {
		return none, nil
	}
	actor, _ := cardano.FromKeys(h.Actor, "", "mainnet")
	unit := order.Policy + order.Name
	if q := h.Mints[unit]; q != nil && q.Sign() != 0 {
		return none, nil
	}
	var plan *cardano.CNFTPlan
	switch {
	case order.Legacy != nil:
		if len(fields) != 0 {
			return none, nil
		}
		plan, err = cardano.PlanCNFTLegacySpend(h.Source, profile.ID, "mainnet", actor, "buy", unit)
	case order.Direct != nil:
		if len(fields) != 1 {
			return none, nil
		}
		action := "buy"
		if order.Kind != "ask" {
			action = "accept"
		}
		plan, err = cardano.PlanCNFTDirectSpend(h.Source, "mainnet", actor, action, unit, cnftSlotMilliseconds(h.Validity.InvalidBefore), cnftSlotMilliseconds(h.Validity.InvalidAfter))
	default:
		return none, nil
	}
	if err != nil || plan == nil || !cnftSameData(raw, plan.Redeemer) {
		return none, nil
	}
	for _, mint := range plan.Mint {
		if !cnftMintAction(h, mint) {
			return none, nil
		}
	}
	if !cnftPaidPlan(h, order, plan) {
		return none, nil
	}
	action := "buy"
	if order.Kind != "ask" {
		action = "accept"
	}
	return SpendEvidence{Action: action, Unit: unit, PriceLovelace: order.Price.String(), PriceAssets: append([]cardano.Asset(nil), order.PriceAssets...)}, nil
}

// A legacy buy of one NFT is proven by its own source, payouts and delivery.
// Buyer wallet inputs are not retained history and the validator needs no
// required signer, so the buyer is the key that receives the NFT. Anything this
// cannot prove is left to the complete-Value path.
func (e *Engine) cnftLegacyBuyEvidence(ctx context.Context, m provider.Match, produced []provider.Match) (SpendEvidence, bool, error) {
	none := SpendEvidence{}
	profile, err := cardano.MarketProfileForAddress(m.Address, e.Provider.Config.Public.Network)
	if err != nil || profile.ID != "cnft-v1" && profile.ID != "cnft-v2" || m.Spent == nil {
		return none, false, nil
	}
	raw, err := cardano.Datum(m.Spent.Redeemer)
	branch, fields, ok := cardano.Constr(raw)
	if err != nil || !ok || branch != 1 || len(fields) != 0 {
		return none, false, nil
	}
	h, err := e.cnftHistoricalEvidence(ctx, m, produced)
	if err != nil || h == nil {
		return none, false, err
	}
	if len(h.Source.Assets) != 1 || h.Source.Assets[0].Quantity != "1" {
		return none, false, nil
	}
	unit := h.Source.Assets[0].Unit
	order, err := cardano.DecodeCNFTOrder(h.Source, profile.ID, e.Provider.Config.Public.Network)
	if err != nil || order.Legacy == nil || order.RecoveryOnly || order.Policy+order.Name != unit || e.isFeeReceiptPolicy(order.Policy) {
		return none, false, nil
	}
	if q := h.Mints[unit]; q != nil && q.Sign() != 0 {
		return none, false, nil
	}
	buyer := ""
	for _, out := range h.Outputs {
		if out.Quantity(unit).Sign() != 0 {
			buyer = cnftKey(out.Address)
			break
		}
	}
	if buyer == "" || buyer == order.Owner || h.Actor != "" && h.Actor != buyer {
		return none, false, nil
	}
	actor, err := cardano.FromKeys(buyer, "", "mainnet")
	if err != nil {
		return none, false, nil
	}
	plan, err := cardano.PlanCNFTLegacySpend(h.Source, profile.ID, "mainnet", actor, "buy", unit)
	// The redeemer is already known to be constructor one without fields, and
	// mainnet encodes that more than one way, so it is not compared as bytes.
	if err != nil || !cnftPaidPlan(h, order, plan) {
		return none, false, nil
	}
	manifest, err := cardano.CNFTValueManifest(h.Source, order, nil, "")
	if err != nil {
		return none, false, nil
	}
	return SpendEvidence{Action: "buy", OrderID: manifest.OrderID, Members: []cardano.Asset{{Unit: unit, Quantity: "1"}}, Unit: unit, PriceLovelace: order.Price.String()}, true, nil
}

// The immutable Exchanger outputs reveal the two Activity escrow preimages.
// Retain this protocol dependency even when it is not a browsable NFT venue.
func cnftHistoricalDependencyOutput(m provider.Match, network string) bool {
	return network == "mainnet" && m.Address == cnftScriptAddressForIndexer(cardano.CNFTExchangerHash)
}
