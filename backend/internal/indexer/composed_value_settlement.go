package indexer

import (
	"context"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/jackc/pgx/v5"
)

type composedValueHistory struct {
	Inputs  []cardano.UTxO
	Sources map[cardano.Ref]provider.Match
}

// Only the existing V3/Wayup/Aggro composition matrix is admitted. Every
// original spending ref, source/redeemer position, block point and ordinary
// funding Value must be retained; unknown mint or missing inputs stays unknown.
func (e *Engine) composedValueHistoricalInputs(ctx context.Context, match provider.Match) (composedValueHistory, bool, bool, error) {
	none := composedValueHistory{}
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
	if len(rawScripts) > 40000 || json.Unmarshal(rawScripts, &scripts) != nil || len(scripts) < 2 {
		return none, false, false, nil
	}
	handled := true
	refs, valid := canonicalSpendingRefs(rawRefs, match.UTxO().Ref)
	var mint map[string]string
	var signers []string
	if !valid || !success || ordinal == nil || slot != match.Spent.Slot || len(scripts) > 10 || len(rawMint) > 40000 || json.Unmarshal(rawMint, &mint) != nil || mint == nil || len(mint) != 0 || len(rawSigners) > 40000 || json.Unmarshal(rawSigners, &signers) != nil || signers == nil {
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
	result := composedValueHistory{Sources: map[cardano.Ref]provider.Match{}}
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
			profile := ""
			venue := ""
			if p, err := cardano.MarketProfileForAddress(in.Address, e.Provider.Config.Public.Network); err == nil && (p.ID == "jpg-v3-ask" || p.ID == "wayup-ask") {
				profile, venue = p.ID, p.Venue
			} else if r := e.Provider.Config.Public.Release; r != nil && in.Address == r.Scripts["ask"].Address && cardano.VerifyRelease(r) == nil {
				profile, venue = "aggro", "aggro"
			}
			if profile == "" {
				return none, handled, false, nil
			}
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
	for _, identity := range identities {
		if identity.Profile == "jpg-v3-ask" && (seenSigners["15df89fe62968415bac4de9d8576da39c34db4717f46332572aca3eb"] || seenSigners["53391ebae9fa352a1108e2769df9baf0d3efcab0f49404bd6ac56bd4"]) {
			return none, handled, false, nil
		}
	}
	if !found || len(result.Sources) != len(scripts) || registry.MarketComposition(identities, "buy") != nil {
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

func (e *Engine) composedValueHistoricalEvidence(ctx context.Context, match provider.Match, produced []provider.Match) (SpendEvidence, bool, error) {
	history, handled, complete, err := e.composedValueHistoricalInputs(ctx, match)
	if err != nil || !handled || !complete {
		return SpendEvidence{}, handled, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, true, nil
	}
	if len(outputs) > 256 {
		return SpendEvidence{}, true, nil
	}
	for index, out := range outputs {
		if out.DatumType != "inline" {
			continue
		}
		if out.Datum == nil && out.DatumHash != "" {
			out.Datum, err = e.historyDatum(ctx, out.DatumHash)
			if err != nil {
				return SpendEvidence{}, true, err
			}
		}
		if _, err := cardano.AuthenticatedDatum(out); err != nil {
			return SpendEvidence{}, true, nil
		}
		outputs[index] = out
	}
	proofs, _, err := e.composedValueSaleEvidence(ctx, history, outputs, produced)
	return proofs[match.UTxO().Ref], true, err
}

// Each source keeps one economic price. Across the complete body, source ADA
// refunds and repeated native units are summed before proving delivery, so one
// output cannot fund two refunds or reuse an existing fungible holding.
func (e *Engine) composedValueSaleEvidence(ctx context.Context, history composedValueHistory, outputs map[uint32]cardano.UTxO, produced []provider.Match) (map[cardano.Ref]SpendEvidence, bool, error) {
	proofs := map[cardano.Ref]SpendEvidence{}
	none := func() (map[cardano.Ref]SpendEvidence, bool, error) { return nil, false, nil }
	if len(history.Sources) < 2 || len(history.Sources) > 10 {
		return none()
	}
	offered := map[string]*big.Int{}
	refunds := map[string]*big.Int{}
	excluded := map[string]bool{}
	allowedTaggedBuyer := map[uint32]bool{}
	positions := map[uint32]bool{}
	add := func(total map[string]*big.Int, key string, q *big.Int) {
		if total[key] == nil {
			total[key] = new(big.Int)
		}
		total[key].Add(total[key], q)
	}
	for _, source := range history.Inputs {
		match, isSource := history.Sources[source.Ref]
		if !isSource {
			continue
		}
		if match.Spent == nil {
			return none()
		}
		data, err := cardano.Datum(match.Spent.Redeemer)
		if err != nil {
			return none()
		}
		branch, fields, ok := cardano.Constr(data)
		if !ok {
			return none()
		}
		if r := e.Provider.Config.Public.Release; r != nil && source.Address == r.Scripts["ask"].Address {
			ask, err := cardano.DecodeAsk(source.Datum)
			if err != nil || branch != 2 || len(fields) != 2 {
				return none()
			}
			proof, err := e.marketSpendEvidence(ctx, match, "aggro", produced)
			if err != nil {
				return nil, false, err
			}
			if proof.Action != "buy" || proof.Unit != ask.Policy+ask.Name {
				return none()
			}
			proof.PriceLovelace = ask.Price.String()
			proofs[source.Ref] = proof
			add(offered, proof.Unit, source.Quantity(proof.Unit))
			excluded[ask.Seller] = true
			for index, out := range outputs {
				tag, err := cardano.DecodePayTag(out.Datum)
				if err == nil && tag.Ref == source.Ref && tag.Role == 3 {
					allowedTaggedBuyer[index] = true
				}
			}
			continue
		}
		if branch != 0 || len(fields) != 1 {
			return none()
		}
		offset, ok := fields[0].(uint64)
		if !ok || offset > 255 {
			return none()
		}
		var order *cardano.ForeignOrder
		var payouts []cardano.ForeignPayout
		var tag []byte
		var manifest cardano.MarketOrderManifest
		full := false
		if p, err := cardano.MarketProfileForAddress(source.Address, "mainnet"); err == nil && p.ID == "jpg-v3-ask" {
			order, err = cardano.ForeignJPGV3Basket(source, "mainnet")
			if err != nil {
				return none()
			}
			payouts = order.Payouts
			tag, err = cardano.JPGV3PaymentTag(source.Ref)
			if err != nil {
				return none()
			}
			manifest = order.JPGV3Basket.Manifest
			if decoded, err := cardano.DecodeForeignOrder(source, "mainnet"); err == nil {
				full = decoded.JPGV3Basket != nil
			}
		} else {
			order, err = cardano.ForeignVenueValueOrder(source, "mainnet")
			if err != nil || order.Profile.ID != "wayup-ask" {
				return none()
			}
			manifest = order.VenueValue.Manifest
			for _, out := range outputs {
				if _, err := cardano.WayupCancellationAuthority(order.VenueValue.Wayup, out.Address); err == nil {
					if address, err := cardano.Address(out.Address, "mainnet", true); err == nil {
						excluded[address.PaymentKeyHash().String()] = true
					}
				}
			}
			for _, p := range order.VenueValue.Payments {
				payouts = append(payouts, cardano.ForeignPayout{Address: p.Address, Lovelace: p.Lovelace, Label: p.Label})
			}
			tag, err = cardano.WayupPayoutTag(source.TxHash, source.Index)
			if err != nil {
				return none()
			}
			if decoded, err := cardano.DecodeForeignOrder(source, "mainnet"); err == nil {
				full = decoded.VenueValue != nil
			}
		}
		if !orderedExternalPayouts(outputs, uint32(offset), payouts, tag) {
			return none()
		}
		for i := range payouts {
			position := uint32(offset) + uint32(i)
			if positions[position] {
				return none()
			}
			positions[position] = true
		}
		excluded[manifest.MakerAuthority] = true
		add(refunds, manifest.RefundAddress, source.Quantity("lovelace"))
		for i, p := range payouts {
			if a, err := cardano.Address(p.Address, "mainnet", true); err == nil {
				excluded[a.PaymentKeyHash().String()] = true
			}
			if i > 0 {
				add(refunds, p.Address, p.Lovelace)
			}
		}
		for _, asset := range manifest.Offered {
			if e.isFeeReceiptPolicy(asset.Unit[:56]) {
				return none()
			}
			add(offered, asset.Unit, mustMarketQuantity(asset.Quantity))
		}
		proof := SpendEvidence{Action: "buy", Unit: manifest.Offered[0].Unit, PriceLovelace: order.Price.String()}
		if full {
			proof.OrderID = manifest.OrderID
			proof.Members = append([]cardano.Asset{}, manifest.Offered...)
		}
		proofs[source.Ref] = proof
	}
	paid := map[string]*big.Int{}
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return none()
		}
		if ordinaryValueOutput(out) {
			add(paid, out.Address, out.Quantity("lovelace"))
		}
	}
	for address, q := range refunds {
		if paid[address] == nil || paid[address].Cmp(q) < 0 {
			return none()
		}
	}
	if len(proofs) != len(history.Sources) {
		return none()
	}
	if _, valid := composedValueNetBuyer(history, outputs, offered, excluded, allowedTaggedBuyer); !valid {
		return none()
	}
	return proofs, true, nil
}

func composedValueNetBuyer(history composedValueHistory, outputs map[uint32]cardano.UTxO, offered map[string]*big.Int, excluded map[string]bool, tagged map[uint32]bool) (string, bool) {
	if len(offered) == 0 || len(offered) > 256 || len(history.Inputs) == 0 || len(history.Inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 {
		return "", false
	}
	inTotal, outTotal := map[string]*big.Int{}, map[string]*big.Int{}
	incoming, outgoing := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	funders := map[string]bool{}
	seen := map[cardano.Ref]bool{}
	add := func(m map[string]*big.Int, u string, q *big.Int) {
		if m[u] == nil {
			m[u] = new(big.Int)
		}
		m[u].Add(m[u], q)
	}
	walletAdd := func(m map[string]map[string]*big.Int, k, u string, q *big.Int) {
		if m[k] == nil {
			m[k] = map[string]*big.Int{}
		}
		add(m[k], u, q)
	}
	for _, in := range history.Inputs {
		if seen[in.Ref] || !fliprNativeValidOutputValue(in) {
			return "", false
		}
		seen[in.Ref] = true
		for _, a := range in.Assets {
			add(inTotal, a.Unit, in.Quantity(a.Unit))
		}
		if _, source := history.Sources[in.Ref]; source {
			continue
		}
		a, err := cardano.Address(in.Address, "mainnet", true)
		if err != nil || !ordinaryValueOutput(in) {
			return "", false
		}
		key := a.PaymentKeyHash().String()
		funders[key] = true
		for _, asset := range in.Assets {
			walletAdd(incoming, key, asset.Unit, in.Quantity(asset.Unit))
		}
	}
	for index, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return "", false
		}
		for _, a := range out.Assets {
			add(outTotal, a.Unit, out.Quantity(a.Unit))
		}
		if !ordinaryValueOutput(out) && !tagged[index] {
			continue
		}
		a, err := cardano.Address(out.Address, "mainnet", true)
		if err != nil || excluded[a.PaymentKeyHash().String()] {
			continue
		}
		for _, asset := range out.Assets {
			walletAdd(outgoing, a.PaymentKeyHash().String(), asset.Unit, out.Quantity(asset.Unit))
		}
	}
	if len(inTotal) != len(outTotal) {
		return "", false
	}
	for unit, q := range inTotal {
		if outTotal[unit] == nil || outTotal[unit].Cmp(q) != 0 {
			return "", false
		}
	}
	buyer := ""
	for key, value := range outgoing {
		valid := true
		for unit, q := range offered {
			if q == nil || q.Sign() <= 0 || q.Cmp(maxNativeEconomicQuantity) > 0 {
				return "", false
			}
			if value[unit] == nil || value[unit].Cmp(q) < 0 {
				valid = false
				break
			}
			net := new(big.Int).Set(value[unit])
			if incoming[key][unit] != nil {
				net.Sub(net, incoming[key][unit])
			}
			if net.Cmp(q) < 0 {
				valid = false
				break
			}
		}
		if valid {
			if buyer != "" {
				return "", false
			}
			buyer = key
		}
	}
	if buyer == "" || len(funders) != 1 || !funders[buyer] {
		return "", false
	}
	return buyer, true
}
