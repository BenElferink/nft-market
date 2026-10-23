package indexer

import (
	"context"
	"encoding/json"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Native maps have no wire order. Authenticate their complete sorted raw
// quantities while retaining every other original UTxO field verbatim.
func tokenRiotSameHistoricalSource(a, b cardano.UTxO) bool {
	a.Assets = append([]cardano.Asset{}, a.Assets...)
	b.Assets = append([]cardano.Asset{}, b.Assets...)
	sort.Slice(a.Assets, func(i, j int) bool { return a.Assets[i].Unit < a.Assets[j].Unit })
	sort.Slice(b.Assets, func(i, j int) bool { return b.Assets[i].Unit < b.Assets[j].Unit })
	return string(store.JSON(a)) == string(store.JSON(b))
}
func tokenRiotNeedsCompleteSource(source cardano.UTxO) bool {
	if len(source.Assets) != 1 || source.Assets[0].Quantity != "1" {
		return true
	}
	order, err := cardano.ParseForeignTokenRiot(source, "mainnet")
	return err == nil && order.TokenRiotValue != nil
}

// Retain every ordinary funding preimage as well as both coupled script inputs.
// Existing gross fungible holdings cannot substitute for a source acquisition.
func (e *Engine) tokenRiotCompleteHistoricalInputs(ctx context.Context, match provider.Match, sources []cardano.UTxO) ([]cardano.UTxO, []string, bool, error) {
	if !e.historyEnabled() || e.DB == nil || match.Spent == nil || len(sources) < 1 || len(sources) > 2 {
		return nil, nil, false, nil
	}
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return nil, nil, false, err
	}
	var slot int64
	var ordinal *int32
	var success bool
	var refsRaw, redsRaw, mintRaw, signersRaw json.RawMessage
	err = tx.QueryRow(ctx, `SELECT slot,transaction_index,spends_inputs,spending_inputs,spending_redeemers,transaction_mint,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, match.Spent.TxHash).Scan(&slot, &ordinal, &success, &refsRaw, &redsRaw, &mintRaw, &signersRaw)
	if err == pgx.ErrNoRows {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	refs, valid := canonicalSpendingRefs(refsRaw, match.UTxO().Ref)
	var reds map[string]string
	var mint map[string]string
	var signers []string
	if !valid || !success || ordinal == nil || slot != match.Spent.Slot || len(redsRaw) > 16384 || json.Unmarshal(redsRaw, &reds) != nil || len(reds) != len(sources) || json.Unmarshal(mintRaw, &mint) != nil || mint == nil || len(mint) != 0 || len(signersRaw) > 40000 || json.Unmarshal(signersRaw, &signers) != nil || signers == nil {
		return nil, nil, false, nil
	}
	seenSigners := map[string]bool{}
	for _, key := range signers {
		if !cardano.Policy.MatchString(key) || key != strings.ToLower(key) || seenSigners[key] {
			return nil, nil, false, nil
		}
		seenSigners[key] = true
	}
	expected := map[string]cardano.UTxO{}
	for _, source := range sources {
		expected[source.Ref.String()] = source
	}
	if len(expected) != len(sources) {
		return nil, nil, false, nil
	}
	indexes := map[string]uint32{}
	for i, ref := range refs {
		indexes[ref] = uint32(i)
	}
	for index, raw := range reds {
		n, er := strconv.Atoi(index)
		if er != nil || strconv.Itoa(n) != index || n < 0 || n >= len(refs) || expected[refs[n]].Address == "" {
			return nil, nil, false, nil
		}
		if _, er = cardano.ParseTokenRiotRedeemer(raw); er != nil {
			return nil, nil, false, nil
		}
	}
	rows, err := tx.Query(ctx, `SELECT outref,body,created_slot,created_tx_index,spent_tx_index FROM chain_history_outputs WHERE outref=ANY($1::text[]) ORDER BY outref LIMIT 257`, refs)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()
	inputs := []cardano.UTxO{}
	seen := map[string]bool{}
	found := map[string]bool{}
	size := 0
	for rows.Next() {
		var ref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		if err = rows.Scan(&ref, &row, &created, &createdOrdinal, &spentOrdinal); err != nil {
			return nil, nil, false, err
		}
		size += len(store.JSON(row))
		if size > 8000000 {
			return nil, nil, false, provider.ErrMatchOverflow
		}
		index, known := indexes[ref]
		if !known || seen[ref] || row.UTxO().Ref.String() != ref || row.Created == nil || row.Created.Slot != created || createdOrdinal == nil || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || spentOrdinal == nil || *spentOrdinal != *ordinal || row.Spent == nil || row.Spent.TxHash != match.Spent.TxHash || row.Spent.Slot != slot || row.Spent.Hash != match.Spent.Hash || row.Spent.InputIndex == nil || *row.Spent.InputIndex != index {
			return nil, nil, false, nil
		}
		if ref == match.UTxO().Ref.String() && string(store.JSON(row)) != string(store.JSON(match)) {
			return nil, nil, false, nil
		}
		seen[ref] = true
		u := row.UTxO()
		if source, ok := expected[ref]; ok {
			if !tokenRiotSameHistoricalSource(u, source) || row.Spent.Redeemer != reds[strconv.Itoa(int(index))] {
				return nil, nil, false, nil
			}
			if _, er := cardano.AuthenticateTokenRiotCompleteOrder(u, e.Provider.Config.Public.Network); er != nil {
				return nil, nil, false, nil
			}
			found[ref] = true
		} else if !ordinaryValueOutput(u) {
			return nil, nil, false, nil
		}
		inputs = append(inputs, u)
	}
	if err = rows.Err(); err != nil {
		return nil, nil, false, err
	}
	rows.Close()
	inputs, full, err := appendRetainedFunding(ctx, tx, refs, inputs, slot, *ordinal, e.Provider.Config.Public.Network)
	return inputs, signers, full && len(found) == len(expected), err
}

func (e *Engine) tokenRiotCompleteHistoricalEvidence(ctx context.Context, source provider.Match, configuration cardano.UTxO, produced []provider.Match) (SpendEvidence, bool, error) {
	none := SpendEvidence{}
	red, err := cardano.ParseTokenRiotRedeemer(source.Spent.Redeemer)
	if err != nil {
		return none, false, nil
	}
	ask := source.UTxO()
	var offer *cardano.UTxO
	var plan *cardano.TokenRiotCompletePlan
	network := e.Provider.Config.Public.Network
	if red.Kind == "acceptOffer" || red.Kind == "completeOffer" {
		a, b, er := e.tokenRiotHistoricalPair(ctx, source)
		if er != nil || a == nil || b == nil {
			return none, tokenRiotNeedsCompleteSource(ask), er
		}
		ask, offer = *a, b
		if !tokenRiotNeedsCompleteSource(ask) {
			return none, false, nil
		}
		auth, er := cardano.AuthenticateTokenRiotCompleteOrder(ask, network)
		if er != nil {
			return none, true, nil
		}
		actor, er := cardano.TokenRiotPayToAddress(auth.Datum.Owner, network)
		if er != nil {
			return none, true, nil
		}
		plan, err = cardano.PlanTokenRiotCompleteOffer(ask, *offer, configuration, actor, nil, network)
	} else {
		if !tokenRiotNeedsCompleteSource(ask) {
			return none, false, nil
		}
		if red.Kind != "buy" || red.Buyer == nil {
			return none, true, nil
		}
		buyer, er := cardano.TokenRiotPayToAddress(*red.Buyer, network)
		if er != nil {
			return none, true, nil
		}
		auth, er := cardano.AuthenticateTokenRiotCompleteOrder(ask, network)
		if er != nil {
			return none, true, nil
		}
		selected := ""
		if auth.Datum.Payment.PolicyID != "" {
			selected = auth.Datum.Payment.PolicyID + red.SpecificToken
		} else if red.SpecificToken != "" {
			return none, true, nil
		}
		plan, err = cardano.PlanTokenRiotCompleteBuy(ask, configuration, buyer, selected, nil, network)
	}
	if err != nil {
		return none, true, nil
	}
	sources := []cardano.UTxO{ask}
	if offer != nil {
		sources = append(sources, *offer)
	}
	inputs, signers, complete, err := e.tokenRiotCompleteHistoricalInputs(ctx, source, sources)
	if err != nil || !complete {
		return none, true, err
	}
	signed := false
	for _, key := range signers {
		signed = signed || key == plan.RequiredSigner
	}
	if !signed {
		return none, true, nil
	}
	outputs, valid := externalOutputMap(source, produced)
	if !valid {
		return none, true, nil
	}
	fee, err := e.marketHistoricalFee(ctx, source)
	if err != nil || fee == nil {
		return none, true, err
	}
	return e.tokenRiotCompleteSaleProof(ask, offer, source.UTxO().Ref, plan, inputs, outputs, fee), true, nil
}

// Contractual full-address outputs and economic net transfers are independent
// checks. All quantities remain raw, and only datum/config amounts become price.
func (e *Engine) tokenRiotCompleteSaleProof(ask cardano.UTxO, offer *cardano.UTxO, primary cardano.Ref, plan *cardano.TokenRiotCompletePlan, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, fee *big.Int) SpendEvidence {
	none := SpendEvidence{}
	if plan == nil || fee == nil || !fee.IsUint64() || len(inputs) < 2 || len(inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 {
		return none
	}
	sources := map[cardano.Ref]cardano.UTxO{ask.Ref: ask}
	if offer != nil {
		sources[offer.Ref] = *offer
	}
	seen := map[cardano.Ref]bool{}
	totalIn, totalOut := map[string]*big.Int{}, map[string]*big.Int{}
	inWallet, outWallet := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	add := func(v map[string]*big.Int, unit string, q *big.Int) {
		if v[unit] == nil {
			v[unit] = new(big.Int)
		}
		v[unit].Add(v[unit], q)
	}
	wallet := func(v map[string]map[string]*big.Int, key, unit string, q *big.Int) {
		if v[key] == nil {
			v[key] = map[string]*big.Int{}
		}
		add(v[key], unit, q)
	}
	all := func(u cardano.UTxO, total map[string]*big.Int) {
		add(total, "lovelace", u.Quantity("lovelace"))
		for _, a := range u.Assets {
			add(total, a.Unit, u.Quantity(a.Unit))
		}
	}
	for _, u := range inputs {
		if seen[u.Ref] || !fliprNativeValidOutputValue(u) {
			return none
		}
		seen[u.Ref] = true
		all(u, totalIn)
		if source, ok := sources[u.Ref]; ok {
			if !tokenRiotSameHistoricalSource(source, u) {
				return none
			}
			continue
		}
		if !ordinaryValueOutput(u) {
			return none
		}
		a, err := cardano.Address(u.Address, "mainnet", true)
		if err != nil {
			return none
		}
		key := a.PaymentKeyHash().String()
		wallet(inWallet, key, "lovelace", u.Quantity("lovelace"))
		for _, asset := range u.Assets {
			wallet(inWallet, key, asset.Unit, u.Quantity(asset.Unit))
		}
	}
	for ref := range sources {
		if !seen[ref] {
			return none
		}
	}
	for _, u := range outputs {
		if !fliprNativeValidOutputValue(u) {
			return none
		}
		all(u, totalOut)
		if !ordinaryValueOutput(u) {
			continue
		}
		a, err := cardano.Address(u.Address, "mainnet", true)
		if err != nil {
			continue
		}
		key := a.PaymentKeyHash().String()
		wallet(outWallet, key, "lovelace", u.Quantity("lovelace"))
		for _, asset := range u.Assets {
			wallet(outWallet, key, asset.Unit, u.Quantity(asset.Unit))
		}
	}
	if len(totalIn) != len(totalOut) {
		return none
	}
	for unit, q := range totalIn {
		difference := new(big.Int).Set(q)
		if totalOut[unit] == nil {
			return none
		}
		difference.Sub(difference, totalOut[unit])
		if unit == "lovelace" {
			if difference.Cmp(fee) != 0 {
				return none
			}
		} else if difference.Sign() != 0 {
			return none
		}
	}
	net := func(key, unit string) *big.Int {
		q := new(big.Int)
		if outWallet[key][unit] != nil {
			q.Set(outWallet[key][unit])
		}
		if inWallet[key][unit] != nil {
			q.Sub(q, inWallet[key][unit])
		}
		return q
	}
	for _, wanted := range plan.Outputs {
		matched := false
		for _, u := range outputs {
			if !ordinaryValueOutput(u) || u.Address != wanted.Address || u.Quantity("lovelace").Cmp(wanted.Lovelace) < 0 || wanted.ExactLovelace && u.Quantity("lovelace").Cmp(wanted.Lovelace) != 0 {
				continue
			}
			valid := true
			for _, a := range wanted.Assets {
				q := u.Quantity(a.Unit)
				want := mustMarketQuantity(a.Quantity)
				if q.Cmp(want) < 0 || wanted.Label == "Seller" && offer == nil && q.Cmp(want) != 0 {
					valid = false
				}
			}
			if valid {
				matched = true
				break
			}
		}
		if !matched {
			return none
		}
	}
	var buyerKey string
	for _, out := range plan.Outputs {
		if out.Label == "NFT delivery" {
			a, err := cardano.Address(out.Address, "mainnet", true)
			if err != nil {
				return none
			}
			buyerKey = a.PaymentKeyHash().String()
		}
	}
	auth, err := cardano.AuthenticateTokenRiotCompleteOrder(ask, "mainnet")
	if err != nil || buyerKey == "" || buyerKey == auth.Datum.Owner.Payment {
		return none
	}
	makerKey := auth.Datum.Owner.Payment
	price := map[string]*big.Int{}
	for _, a := range plan.PriceAssets {
		if e.isFeeReceiptPolicy(a.Unit[:56]) {
			return none
		}
		add(price, a.Unit, mustMarketQuantity(a.Quantity))
	}
	for _, a := range ask.Assets {
		if e.isFeeReceiptPolicy(a.Unit[:56]) {
			return none
		}
		acquired := net(buyerKey, a.Unit)
		if offer == nil && price[a.Unit] != nil {
			acquired.Add(acquired, price[a.Unit])
		}
		if acquired.Cmp(ask.Quantity(a.Unit)) < 0 {
			return none
		}
	}
	for _, a := range plan.PriceAssets {
		if net(makerKey, a.Unit).Cmp(mustMarketQuantity(a.Quantity)) < 0 {
			return none
		}
	}
	receivedADA := net(makerKey, "lovelace")
	if offer != nil {
		receivedADA.Add(receivedADA, fee)
		cfgRecipient := ""
		for _, o := range plan.Outputs {
			if o.Label == "Venue fee" {
				a, er := cardano.Address(o.Address, "mainnet", true)
				if er == nil {
					cfgRecipient = a.PaymentKeyHash().String()
				}
			}
		}
		if cfgRecipient != makerKey {
			receivedADA.Add(receivedADA, plan.VenueFeeLovelace)
		}
	}
	if receivedADA.Cmp(plan.Price) < 0 {
		return none
	}
	if proof, handled := tokenRiotRawPeerEvidence(ask, offer, primary, plan, net); handled {
		return proof
	}
	id := plan.Manifest.OrderID
	if offer != nil && primary == ask.Ref {
		sourceID, _ := cardano.CanonicalMarketOrderID("tokenriot-market", ask.Ref)
		return SpendEvidence{Action: "offer-source", OrderID: sourceID}
	}
	action := "buy"
	if offer != nil {
		action = "accept"
	}
	members := plan.Manifest.Offered
	if plan.TargetManifest != nil {
		members = plan.TargetManifest.Offered
	}
	return SpendEvidence{Action: action, OrderID: id, Unit: members[0].Unit, Members: append([]cardano.Asset{}, members...), PriceLovelace: plan.Price.String(), PriceAssets: append([]cardano.Asset(nil), plan.PriceAssets...)}
}
