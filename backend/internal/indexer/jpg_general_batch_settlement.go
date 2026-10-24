package indexer

import (
	"context"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/jackc/pgx/v5"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

type jpgGeneralBatchHistory struct {
	Inputs  []cardano.UTxO
	Sources map[cardano.Ref]provider.Match
	Signers map[string]bool
}

// A two-source group must retain every exact canonical source, original datum,
// redeemer/input position, ordinary funding Value, successful block point and
// authenticated empty mint. C0 and C1 groups remain separate.
func (e *Engine) jpgGeneralBatchHistoricalInputs(ctx context.Context, match provider.Match, branch uint64, includeADAOffers ...bool) (jpgGeneralBatchHistory, bool, bool, error) {
	none := jpgGeneralBatchHistory{}
	if !e.historyEnabled() || e.DB == nil || match.Spent == nil || !cardano.Hash.MatchString(match.Spent.TxHash) || match.Spent.Slot <= 0 {
		return none, false, false, nil
	}
	releaseArchive, pinErr := e.PinHistoryDatums(ctx, match.Spent.TxHash, match.DatumHash)
	if pinErr != nil {
		return none, false, false, pinErr
	}
	defer releaseArchive()
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return none, false, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return none, false, false, err
	}
	var slot int64
	var ordinal *int32
	var success bool
	var rawRefs, rawScripts, rawMint, rawSigners json.RawMessage
	err = tx.QueryRow(ctx, `SELECT slot,transaction_index,spends_inputs,spending_inputs,spending_redeemers,transaction_mint,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, match.Spent.TxHash).Scan(&slot, &ordinal, &success, &rawRefs, &rawScripts, &rawMint, &rawSigners)
	if err == pgx.ErrNoRows {
		return none, false, false, nil
	}
	if err != nil {
		return none, false, false, err
	}
	var scripts map[string]string
	if len(rawScripts) > 40000 || json.Unmarshal(rawScripts, &scripts) != nil || len(scripts) != 2 {
		return none, false, false, nil
	}
	handled := true
	refs, valid := canonicalSpendingRefs(rawRefs, match.UTxO().Ref)
	var mint map[string]string
	var signers []string
	if !valid || !success || ordinal == nil || slot != match.Spent.Slot || len(scripts) != 2 || len(rawMint) > 40000 || json.Unmarshal(rawMint, &mint) != nil || mint == nil || len(mint) != 0 || len(rawSigners) > 40000 || json.Unmarshal(rawSigners, &signers) != nil || signers == nil {
		return none, handled, false, nil
	}
	seenSigners := map[string]bool{}
	for _, key := range signers {
		if !cardano.Policy.MatchString(key) || key != strings.ToLower(key) || seenSigners[key] {
			return none, handled, false, nil
		}
		seenSigners[key] = true
	}
	indexes := map[string]uint32{}
	scriptRefs := map[string]string{}
	for i, ref := range refs {
		indexes[ref] = uint32(i)
	}
	for key, redeemer := range scripts {
		i, err := strconv.Atoi(key)
		if err != nil || strconv.Itoa(i) != key || i < 0 || i >= len(refs) {
			return none, handled, false, nil
		}
		scriptRefs[refs[i]] = redeemer
	}
	if scriptRefs[match.UTxO().Ref.String()] != match.Spent.Redeemer {
		return none, handled, false, nil
	}
	rows, err := tx.Query(ctx, `SELECT o.outref,o.body,o.created_slot,o.created_tx_index,o.spent_tx_index,d.cbor FROM chain_history_outputs o LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash' WHERE o.outref=ANY($1::text[]) ORDER BY o.outref LIMIT 257`, refs)
	if err != nil {
		return none, handled, false, err
	}
	defer rows.Close()
	result := jpgGeneralBatchHistory{Sources: map[cardano.Ref]provider.Match{}, Signers: seenSigners}
	seen := map[string]bool{}
	size := 0
	found := false
	identities := []registry.MarketOrderIdentity{}
	for rows.Next() {
		var ref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		var datum *string
		if err = rows.Scan(&ref, &row, &created, &createdOrdinal, &spentOrdinal, &datum); err != nil {
			return none, handled, false, err
		}
		size += len(store.JSON(row))
		if size > 8000000 {
			return none, handled, false, provider.ErrMatchOverflow
		}
		index, known := indexes[ref]
		if !known || seen[ref] || ref != row.UTxO().Ref.String() || row.Created == nil || row.Created.Slot != created || createdOrdinal == nil || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || spentOrdinal == nil || *spentOrdinal != *ordinal || row.Spent == nil || row.Spent.TxHash != match.Spent.TxHash || row.Spent.Slot != slot || row.Spent.Hash != match.Spent.Hash || row.Spent.InputIndex == nil || *row.Spent.InputIndex != index {
			return none, handled, false, nil
		}
		seen[ref] = true
		if ref == match.UTxO().Ref.String() {
			found = string(store.JSON(row)) == string(store.JSON(match))
			if !found {
				return none, handled, false, nil
			}
		}
		in := row.UTxO()
		if in.Datum == nil && datum != nil {
			in.Datum = *datum
		}
		if redeemer, script := scriptRefs[ref]; script {
			if row.Spent.Redeemer != redeemer {
				return none, handled, false, nil
			}
			p, profileErr := cardano.MarketProfileForAddress(in.Address, e.Provider.Config.Public.Network)
			if profileErr != nil || p.ID != "jpg-v2-swap" {
				return none, handled, false, nil
			}
			if len(in.Assets) == 0 && !(branch == 0 && len(includeADAOffers) > 0 && includeADAOffers[0]) {
				return none, false, false, nil
			}
			data, decodeErr := cardano.Datum(redeemer)
			r, fields, ok := cardano.Constr(data)
			if decodeErr != nil || !ok || r != branch || len(fields) != 0 {
				return none, handled, false, nil
			}
			profile, venue := p.ID, p.Venue
			identity := registry.MarketOrderIdentity{Venue: venue, Profile: profile}
			if venue == "aggro" {
				identity.Profile = ""
			}
			identities = append(identities, identity)
			row.Datum = in.Datum
			result.Sources[in.Ref] = row
		} else if _, err := cardano.Address(in.Address, "mainnet", true); err != nil || !ordinaryValueOutput(in) {
			return none, handled, false, nil
		}
		result.Inputs = append(result.Inputs, in)
	}
	if err = rows.Err(); err != nil {
		return none, handled, false, err
	}
	rows.Close()
	if !found || len(result.Sources) != len(scripts) || registry.MarketComposition(identities, map[bool]string{true: "buy", false: "unlist"}[branch == 1]) != nil {
		return none, handled, false, nil
	}
	result.Inputs, valid, err = appendRetainedFunding(ctx, tx, refs, result.Inputs, slot, *ordinal, e.Provider.Config.Public.Network)
	if err != nil || !valid {
		return none, handled, false, err
	}
	for _, in := range result.Inputs {
		if !fliprNativeValidOutputValue(in) {
			return none, handled, false, nil
		}
		if _, source := result.Sources[in.Ref]; !source {
			if _, err := cardano.Address(in.Address, "mainnet", true); err != nil || !ordinaryValueOutput(in) {
				return none, handled, false, nil
			}
		}
	}
	return result, handled, true, nil
}

func (e *Engine) jpgGeneralBatchHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, bool, error) {
	if branch > 1 || fields != 0 {
		return SpendEvidence{}, false, nil
	}
	history, handled, complete, err := e.jpgGeneralBatchHistoricalInputs(ctx, match, branch)
	if err != nil || !handled || !complete {
		return SpendEvidence{}, handled, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, true, nil
	}
	var fee *big.Int
	if branch == 0 {
		fee, err = e.marketHistoricalFee(ctx, match)
		if err != nil || fee == nil {
			return SpendEvidence{}, true, err
		}
	}
	proofs, valid := e.jpgGeneralBatchSaleEvidence(history, branch, outputs, fee)
	if !valid {
		return SpendEvidence{}, true, nil
	}
	return proofs[match.UTxO().Ref], true, nil
}

func jpgBatchAdd(v map[string]*big.Int, k string, q *big.Int) {
	if v[k] == nil {
		v[k] = new(big.Int)
	}
	v[k].Add(v[k], q)
}
func jpgBatchAssets(v map[string]*big.Int) []cardano.Asset {
	rows := []cardano.Asset{}
	for u, q := range v {
		if q.Sign() > 0 {
			rows = append(rows, cardano.Asset{Unit: u, Quantity: q.String()})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Unit < rows[j].Unit })
	return rows
}

// Obligations and refunds are summed over the whole C1 group before proving
// acquisition. A shared output cannot satisfy two prices or source refunds.
// Per-source wildcard asset names are recorded only when uniquely observable.
func (e *Engine) jpgGeneralBatchSaleEvidence(history jpgGeneralBatchHistory, branch uint64, outputs map[uint32]cardano.UTxO, fee *big.Int) (map[cardano.Ref]SpendEvidence, bool) {
	if branch > 1 || len(history.Sources) != 2 || len(history.Inputs) < 2 || len(history.Inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 {
		return nil, false
	}
	sources := []cardano.UTxO{}
	orders := []*cardano.JPGGeneralValue{}
	sourceRefs := map[cardano.Ref]bool{}
	for _, in := range history.Inputs {
		if _, ok := history.Sources[in.Ref]; ok {
			var g *cardano.JPGGeneralValue
			var err error
			if branch == 0 {
				g, err = cardano.ParseJPGOwnerCancelSource(in, "mainnet")
			} else {
				g, err = cardano.ParseJPGGeneralValue(in, "mainnet")
			}
			if err != nil || sourceRefs[in.Ref] {
				return nil, false
			}
			sourceRefs[in.Ref] = true
			sources = append(sources, in)
			orders = append(orders, g)
		}
	}
	if len(sources) != 2 {
		return nil, false
	}
	inNative, outNative, sourceNative := map[string]*big.Int{}, map[string]*big.Int{}, map[string]*big.Int{}
	incoming, outgoing := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	inputADA, outputADA, sourceADA := new(big.Int), new(big.Int), new(big.Int)
	incomingADA, outgoingADA := map[string]*big.Int{}, map[string]*big.Int{}
	seen := map[cardano.Ref]bool{}
	fundingKey := ""
	for _, in := range history.Inputs {
		if seen[in.Ref] || !fliprNativeValidOutputValue(in) {
			return nil, false
		}
		seen[in.Ref] = true
		inputADA.Add(inputADA, in.Quantity("lovelace"))
		for _, a := range in.Assets {
			jpgBatchAdd(inNative, a.Unit, in.Quantity(a.Unit))
		}
		if sourceRefs[in.Ref] {
			sourceADA.Add(sourceADA, in.Quantity("lovelace"))
			for _, a := range in.Assets {
				jpgBatchAdd(sourceNative, a.Unit, in.Quantity(a.Unit))
			}
			continue
		}
		a, err := cardano.Address(in.Address, "mainnet", true)
		if err != nil || !ordinaryValueOutput(in) {
			return nil, false
		}
		key := a.PaymentKeyHash().String()
		if fundingKey != "" && fundingKey != key {
			return nil, false
		}
		fundingKey = key
		if incoming[key] == nil {
			incoming[key] = map[string]*big.Int{}
		}
		for _, asset := range in.Assets {
			jpgBatchAdd(incoming[key], asset.Unit, in.Quantity(asset.Unit))
		}
		jpgBatchAdd(incomingADA, key, in.Quantity("lovelace"))
	}
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return nil, false
		}
		outputADA.Add(outputADA, out.Quantity("lovelace"))
		for _, a := range out.Assets {
			jpgBatchAdd(outNative, a.Unit, out.Quantity(a.Unit))
		}
		if !ordinaryValueOutput(out) {
			continue
		}
		a, err := cardano.Address(out.Address, "mainnet", true)
		if err != nil {
			continue
		}
		key := a.PaymentKeyHash().String()
		if outgoing[key] == nil {
			outgoing[key] = map[string]*big.Int{}
		}
		for _, asset := range out.Assets {
			jpgBatchAdd(outgoing[key], asset.Unit, out.Quantity(asset.Unit))
		}
		jpgBatchAdd(outgoingADA, key, out.Quantity("lovelace"))
	}
	if len(inNative) != len(outNative) {
		return nil, false
	}
	for u, q := range inNative {
		if outNative[u] == nil || outNative[u].Cmp(q) != 0 {
			return nil, false
		}
	}
	proofs := map[cardano.Ref]SpendEvidence{}
	if branch == 0 {
		owner := orders[0].Manifest.MakerAuthority
		if orders[1].Manifest.MakerAuthority != owner || !history.Signers[owner] || fundingKey != "" && fundingKey != owner || fee == nil || fee.Sign() < 0 || !fee.IsUint64() || new(big.Int).Sub(inputADA, outputADA).Cmp(fee) != 0 {
			return nil, false
		}
		for u, q := range sourceNative {
			net := new(big.Int)
			if outgoing[owner][u] != nil {
				net.Set(outgoing[owner][u])
			}
			if incoming[owner][u] != nil {
				net.Sub(net, incoming[owner][u])
			}
			if net.Cmp(q) < 0 {
				return nil, false
			}
		}
		net := new(big.Int).Set(fee)
		if outgoingADA[owner] != nil {
			net.Add(net, outgoingADA[owner])
		}
		if incomingADA[owner] != nil {
			net.Sub(net, incomingADA[owner])
		}
		if net.Cmp(sourceADA) < 0 {
			return nil, false
		}
		for i, source := range sources {
			m := orders[i].Manifest
			proof := SpendEvidence{Action: "unlist", OrderID: m.OrderID, Members: append([]cardano.Asset{}, m.Offered...), PriceLovelace: "0"}
			if len(m.Offered) > 0 {
				proof.Unit = m.Offered[0].Unit
			} else {
				offer, err := cardano.ParseJPGValueOffer(source, "mainnet")
				if err != nil {
					return nil, false
				}
				proof.Action = "cancel-offer"
				proof.Unit = offer.Policy + offer.Name
			}
			proofs[source.Ref] = proof
		}
		return proofs, true
	}
	wanted, paid := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	wildcards := map[string]map[string]*big.Int{}
	wildSources := map[string]map[string]map[int]*big.Int{}
	prices := []map[string]*big.Int{{}, {}}
	excluded := map[string]bool{}
	addAddress := func(m map[string]map[string]*big.Int, address, unit string, q *big.Int) {
		if m[address] == nil {
			m[address] = map[string]*big.Int{}
		}
		jpgBatchAdd(m[address], unit, q)
	}
	for i, o := range orders {
		m := o.Manifest
		if history.Signers[m.MakerAuthority] {
			return nil, false
		}
		excluded[m.MakerAuthority] = true
		for _, p := range m.Obligations {
			if a, err := cardano.Address(p.Address, "mainnet", true); err == nil {
				excluded[a.PaymentKeyHash().String()] = true
			}
			addAddress(wanted, p.Address, "", mustMarketQuantity(p.Exact.Lovelace))
			for _, a := range p.Exact.Assets {
				if e.isFeeReceiptPolicy(a.Unit[:56]) {
					return nil, false
				}
				q := mustMarketQuantity(a.Quantity)
				addAddress(wanted, p.Address, a.Unit, q)
				jpgBatchAdd(prices[i], a.Unit, q)
			}
			for _, w := range p.Wildcards {
				if e.isFeeReceiptPolicy(w.PolicyID) {
					return nil, false
				}
				q := mustMarketQuantity(w.Quantity)
				addAddress(wildcards, p.Address, w.PolicyID, q)
				if wildSources[p.Address] == nil {
					wildSources[p.Address] = map[string]map[int]*big.Int{}
				}
				if wildSources[p.Address][w.PolicyID] == nil {
					wildSources[p.Address][w.PolicyID] = map[int]*big.Int{}
				}
				if wildSources[p.Address][w.PolicyID][i] == nil {
					wildSources[p.Address][w.PolicyID][i] = new(big.Int)
				}
				wildSources[p.Address][w.PolicyID][i].Add(wildSources[p.Address][w.PolicyID][i], q)
			}
		}
		for _, a := range m.Offered {
			if e.isFeeReceiptPolicy(a.Unit[:56]) {
				return nil, false
			}
		}
		addAddress(wanted, m.RefundAddress, "", sources[i].Quantity("lovelace"))
	}
	for _, out := range outputs {
		if !ordinaryValueOutput(out) || wanted[out.Address] == nil {
			continue
		}
		addAddress(paid, out.Address, "", out.Quantity("lovelace"))
		for _, a := range out.Assets {
			addAddress(paid, out.Address, a.Unit, out.Quantity(a.Unit))
		}
	}
	for address, values := range wanted {
		for u, q := range values {
			if q.Sign() > 0 && (paid[address][u] == nil || paid[address][u].Cmp(q) < 0) {
				return nil, false
			}
		}
		for policy, required := range wildcards[address] {
			residual := map[string]*big.Int{}
			total := new(big.Int)
			for u, q := range paid[address] {
				if len(u) < 56 || u[:56] != policy {
					continue
				}
				r := new(big.Int).Set(q)
				if exact := values[u]; exact != nil {
					r.Sub(r, exact)
				}
				if r.Sign() < 0 {
					return nil, false
				}
				if r.Sign() > 0 {
					residual[u] = r
					total.Add(total, r)
				}
			}
			if total.Cmp(required) != 0 || len(residual) == 0 {
				return nil, false
			}
			owners := wildSources[address][policy]
			if len(owners) > 1 && len(residual) > 1 {
				return nil, false
			}
			if len(residual) == 1 {
				for u := range residual {
					for i, q := range owners {
						jpgBatchAdd(prices[i], u, q)
					}
				}
			} else {
				for i := range owners {
					for u, q := range residual {
						jpgBatchAdd(prices[i], u, q)
					}
				}
			}
		}
	}
	if fundingKey == "" || excluded[fundingKey] || !history.Signers[fundingKey] {
		return nil, false
	}
	consideration := map[string]*big.Int{}
	for _, price := range prices {
		for u, q := range price {
			jpgBatchAdd(consideration, u, q)
		}
	}
	for u, q := range sourceNative {
		net := new(big.Int)
		if outgoing[fundingKey][u] != nil {
			net.Set(outgoing[fundingKey][u])
		}
		if incoming[fundingKey][u] != nil {
			net.Sub(net, incoming[fundingKey][u])
		}
		if consideration[u] != nil {
			net.Add(net, consideration[u])
		}
		if net.Cmp(q) < 0 {
			return nil, false
		}
	}
	for i, source := range sources {
		m := orders[i].Manifest
		assets := jpgBatchAssets(prices[i])
		if orders[i].Price.Sign() == 0 && !validNativeConsideration(assets) {
			return nil, false
		}
		proofs[source.Ref] = SpendEvidence{Action: "buy", Unit: m.Offered[0].Unit, OrderID: m.OrderID, Members: append([]cardano.Asset{}, m.Offered...), PriceLovelace: orders[i].Price.String(), PriceAssets: assets}
	}
	return proofs, true
}
