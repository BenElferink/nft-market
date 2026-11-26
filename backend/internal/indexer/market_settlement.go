package indexer

import (
	"context"
	"encoding/hex"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// Only confirmed branch and settlement evidence may populate sales/volume.
// Historical provider rows without a redeemer still reconcile the book.
type SpendEvidence struct {
	TargetSourceOrder *cardano.MarketOrderManifest
	OrderID           string          // Canonical source order identity; never a projected asset identity.
	Members           []cardano.Asset // Complete traded raw quantities; target aggregates may span outputs. Maker refunds/protocol transfers are excluded.
	Action            string
	Unit              string
	PriceLovelace     string          // Proven settlement price when a contract branch waives its normal fee.
	PriceAssets       []cardano.Asset // Raw authenticated native consideration, without an ADA conversion.
}

func (e *Engine) spendEvidence(ctx context.Context, m provider.Match, venue string, produced []provider.Match) (SpendEvidence, error) {
	proof, err := e.marketSpendEvidence(ctx, m, venue, produced)
	for _, member := range proof.Members {
		if len(member.Unit) < 56 || e.isFeeReceiptPolicy(member.Unit[:56]) {
			return SpendEvidence{}, nil
		}
	}
	if err == nil && len(proof.Unit) >= 56 && e.isFeeReceiptPolicy(proof.Unit[:56]) {
		return SpendEvidence{}, nil
	}
	return proof, err
}

func (e *Engine) marketSpendEvidence(ctx context.Context, m provider.Match, venue string, produced []provider.Match) (SpendEvidence, error) {
	none := SpendEvidence{}
	if m.Spent == nil || m.Spent.Redeemer == "" {
		return none, nil
	}
	data, err := cardano.Datum(m.Spent.Redeemer)
	if err != nil {
		return none, nil
	}
	branch, fields, ok := cardano.Constr(data)
	if !ok {
		if _, err := cardano.LegacyMarketProfileForAddress(m.Address, e.Provider.Config.Public.Network); err == nil {
			branch, ok = cardano.LegacyMarketRedeemerIndex(data)
			fields = nil
		}
	}
	if !ok {
		return none, nil
	}
	u := m.UTxO()
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = e.historyDatum(ctx, u.DatumHash)
		if err != nil {
			return none, err
		}
	}
	if venue != "aggro" {
		outputs := append([]provider.Match(nil), produced...)
		for i, row := range outputs {
			if row.DatumType != "inline" || row.Datum != nil || row.DatumHash == "" || (row.Address != cardano.JPGMarketplaceAddress && row.Address != cardano.WayupFeeAddress && !cardano.JabTreasuryAddressIsValid(row.Address)) {
				continue
			}
			outputs[i].Datum, err = e.historyDatum(ctx, row.DatumHash)
			if err != nil {
				return none, err
			}
		}
		if venue == "tokenriot" {
			return e.tokenRiotSaleEvidence(ctx, m, outputs)
		}
		if venue == "spacebudz" {
			return e.spaceBudzSaleEvidence(ctx, m, u, branch, len(fields), outputs)
		}
		if venue == "cnftio" {
			return e.cnftSaleEvidence(ctx, m, outputs)
		}
		if venue == "flipr" {
			if _, nativeErr := cardano.AuthenticateFliprNativeOrder(u, e.Provider.Config.Public.Network); nativeErr == nil {
				if len(u.Assets) > 1 {
					return e.fliprNativeValueHistoricalEvidence(ctx, m, branch, len(fields), outputs)
				}
				if !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
					return none, nil
				}
				outputMap, valid := externalOutputMap(m, outputs)
				if !valid {
					return none, nil
				}
				return e.fliprNativeAskSaleEvidence(u, branch, len(fields), outputMap), nil
			}
		}
		if profile, profileErr := cardano.MarketProfileForAddress(u.Address, e.Provider.Config.Public.Network); profileErr == nil && profile.ID == "jpg-v2-swap" {
			if proof, handled, err := e.jpgOwnerCancelBatchHistoricalEvidence(ctx, m, branch, len(fields), outputs); handled || err != nil {
				return proof, err
			}
			if proof, handled, err := e.jpgGeneralBatchHistoricalEvidence(ctx, m, branch, len(fields), outputs); handled || err != nil {
				return proof, err
			}
			if proof, handled, err := e.jpgPairedValueHistoricalEvidence(ctx, m, branch, len(fields), outputs); handled || err != nil {
				return proof, err
			}
			order, decodeErr := cardano.DecodeForeignOrder(u, e.Provider.Config.Public.Network)
			if decodeErr != nil {
				return none, nil
			}
			if order.JPGValueAsk != nil {
				return e.jpgValueAskHistoricalEvidence(ctx, m, branch, len(fields), outputs)
			}
			if order.JPGGeneralValue != nil {
				return e.jpgGeneralHistoricalEvidence(ctx, m, branch, len(fields), outputs)
			}
			if order.JPGValueOffer != nil {
				return e.jpgValueOfferHistoricalEvidence(ctx, m, branch, len(fields), outputs)
			}
			// Strict singleton decoders also advertise the authenticated source
			// manifest. Their runtime specialization does not change historical
			// delivery: require complete retained Values and canonical order
			// identity, just as for the general Value forms above. Never lend an
			// older gross-balance proof the manifest's members after the fact.
			if len(u.Assets) > 0 {
				return e.jpgGeneralHistoricalEvidence(ctx, m, branch, len(fields), outputs)
			}
			return e.jpgValueOfferHistoricalEvidence(ctx, m, branch, len(fields), outputs)
		}
		if profile, profileErr := cardano.MarketProfileForAddress(u.Address, e.Provider.Config.Public.Network); profileErr == nil && profile.ID == "jpg-v3-ask" {
			if order, decodeErr := cardano.DecodeForeignOrder(u, e.Provider.Config.Public.Network); decodeErr == nil && order.JPGV3Basket != nil {
				return e.jpgV3BasketHistoricalEvidence(ctx, m, branch, fields, outputs)
			}
		}
		if order, decodeErr := cardano.DecodeForeignOrder(u, e.Provider.Config.Public.Network); decodeErr == nil && order.VenueValue != nil {
			return e.venueValueHistoricalEvidence(ctx, m, order, branch, fields, outputs)
		}
		if profile, profileErr := cardano.MarketProfileForAddress(u.Address, e.Provider.Config.Public.Network); profileErr == nil && profile.ID == "jpg-legacy-offers" {
			if order, decodeErr := cardano.DecodeForeignOrder(u, e.Provider.Config.Public.Network); decodeErr == nil && order.LegacyJPGValue != nil {
				return e.legacyJPGValueHistoricalEvidence(ctx, m, branch, len(fields), outputs)
			}
		}
		if profile, err := cardano.MarketProfileForAddress(u.Address, e.Provider.Config.Public.Network); err == nil && profile.ID == "jab-legacy" {
			return e.jabLegacyHistoricalEvidence(ctx, m, branch, len(fields), outputs)
		}
		if order, e2 := cardano.DecodeForeignOrder(u, e.Provider.Config.Public.Network); e2 == nil && order.LegacyNamedValue != nil {
			return e.legacyNamedHistoricalEvidence(ctx, m, branch, len(fields), outputs)
		}
		actor := ""
		if order, decodeErr := cardano.ParseLegacyJPGOrder(u, e.Provider.Config.Public.Network); branch == 1 && len(fields) == 0 && decodeErr == nil && order.Kind != "ask" {
			actor, err = e.legacyFillActor(ctx, m)
			if err != nil {
				return none, err
			}
		}
		return e.externalSaleEvidence(m, venue, u, branch, fields, outputs, actor), nil
	}
	release := e.Provider.Config.Public.Release
	if release == nil || release.Network != e.Provider.Config.Public.Network {
		return none, nil
	}
	if err = cardano.VerifyRelease(release); err != nil {
		return none, err
	}
	if branch != 2 || (m.Address != release.Scripts["ask"].Address && m.Address != release.Scripts["bid"].Address) {
		return none, nil
	}
	tagged := map[int64]cardano.UTxO{}
	royaltyCount := 0
	var service cardano.UTxO
	hasService := false
	for _, row := range produced {
		out := row.UTxO()
		if out.DatumType != "inline" {
			continue
		}
		if out.Datum == nil && out.DatumHash != "" {
			out.Datum, err = e.historyDatum(ctx, out.DatumHash)
			if err != nil {
				return none, err
			}
		}
		raw, datumErr := cardano.Datum(out.Datum)
		if datumErr == nil {
			constructor, markerFields, isConstructor := cardano.Constr(raw)
			if isConstructor && constructor == 2 && len(markerFields) == 0 {
				if hasService {
					return none, nil
				}
				service, hasService = out, true
				continue
			}
		}
		tag, err := cardano.DecodePayTag(out.Datum)
		if err != nil || tag.Ref != u.Ref {
			continue
		}
		paymentRole := int64(0)
		if m.Address == release.Scripts["bid"].Address {
			paymentRole = 4
		}
		if tag.Role != paymentRole && tag.Role != 1 && tag.Role != 3 {
			continue
		}
		if tag.Role == 1 {
			royaltyCount++
			if royaltyCount > 1 {
				continue
			}
		}
		if _, duplicate := tagged[tag.Role]; duplicate {
			return none, nil
		}
		tagged[tag.Role] = out
	}
	nft, hasNFT := tagged[3]
	if !hasNFT {
		return none, nil
	}
	// Successful execution of the pinned holder-v1 spending script authenticates
	// its zero/one waiver on chain. Legacy scripts still require their 2 ADA floor.
	minimum := int64(2000000)
	if release.ServiceFeeVersion == "holder-v1" && cardano.Policy.MatchString(release.FeeAuthorizationKeyHash) {
		minimum = 1000000
	} else if !hasService {
		return none, nil
	}
	if hasService && (cardano.Enterprise(service.Address) == "" || cardano.Enterprise(service.Address) != cardano.Enterprise(release.ServiceAddress) || coins(service).Cmp(big.NewInt(minimum)) < 0) {
		return none, nil
	}
	if m.Address == release.Scripts["ask"].Address {
		ask, err := cardano.DecodeAsk(u.Datum)
		if err != nil || len(fields) != 2 {
			return none, nil
		}
		key, ok := fields[0].([]byte)
		if !ok || len(key) != 28 {
			return none, nil
		}
		stake := ""
		option, values, ok := cardano.Constr(fields[1])
		if !ok || (option != 0 && option != 1) || (option == 1 && len(values) != 0) || (option == 0 && len(values) != 1) {
			return none, nil
		}
		if option == 0 {
			b, ok := values[0].([]byte)
			if !ok || len(b) != 28 {
				return none, nil
			}
			stake = hex.EncodeToString(b)
		}
		buyer, err := cardano.FromKeys(hex.EncodeToString(key), stake, release.Network)
		if err != nil {
			return none, nil
		}
		seller, _ := cardano.FromKeys(ask.Seller, ask.Stake, release.Network)
		paid, hasPaid := tagged[0]
		unit := ask.Policy + ask.Name
		// The confirmed Buy branch enforces the historical royalty record and
		// split. Check observable tagged minima without consulting today's
		// registry, whose owner/BPS may have changed since this transaction.
		minimum := new(big.Int).Add(ask.Price, coins(u))
		total := new(big.Int).Add(coins(paid), coins(tagged[1]))
		if !hasPaid || paid.Address != seller || nft.Address != buyer || u.Quantity(unit).Sign() <= 0 || nft.Quantity(unit).Cmp(u.Quantity(unit)) != 0 || coins(paid).Cmp(coins(u)) <= 0 || total.Cmp(minimum) < 0 || (coins(paid).Cmp(minimum) < 0 && royaltyCount > 1) {
			return none, nil
		}
		return SpendEvidence{Action: "buy", Unit: unit}, nil
	}
	bid, err := cardano.DecodeBid(u.Datum)
	if err != nil || len(fields) != 0 {
		return none, nil
	}
	buyer, _ := cardano.FromKeys(bid.Offeror, bid.Stake, release.Network)
	owner, hasOwner := tagged[4]
	if _, err = cardano.Address(owner.Address, release.Network, true); err != nil || !hasOwner || nft.Address != buyer || coins(owner).Sign() <= 0 || new(big.Int).Add(coins(owner), coins(tagged[1])).Cmp(bid.Amount) < 0 || (coins(owner).Cmp(bid.Amount) < 0 && royaltyCount > 1) {
		return none, nil
	}
	unit := ""
	for _, asset := range nft.Assets {
		if asset.Quantity != "1" || len(asset.Unit) < 56 || asset.Unit[:56] != bid.Policy || (bid.Kind == "asset" && asset.Unit != bid.Policy+bid.Name) {
			continue
		}
		if unit != "" {
			return none, nil
		}
		unit = asset.Unit
	}
	if unit == "" {
		return none, nil
	}
	return SpendEvidence{Action: "accept", Unit: unit}, nil
}

func coins(u cardano.UTxO) *big.Int {
	n, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || n.Sign() < 0 {
		return new(big.Int)
	}
	return n
}

// Foreign settlement recognition is keyed by exact script ABI. Venue names and
// generic redeemer numbers are insufficient evidence of a purchase.
func (e *Engine) externalSaleEvidence(m provider.Match, venue string, input cardano.UTxO, branch uint64, fields []any, produced []provider.Match, legacyActor string) SpendEvidence {
	none := SpendEvidence{}
	if m.Address == cardano.LegacyJPGAddress {
		if venue != "jpg-v2" {
			return none
		}
		return e.legacyJPGSaleEvidence(m, input, branch, len(fields), produced)
	}
	if m.Spent == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return none
	}
	order, err := cardano.DecodeForeignOrder(input, e.Provider.Config.Public.Network)
	if err != nil || order.RecoveryOnly || order.Profile.Venue != venue {
		return none
	}
	outputMap, validOutputs := externalOutputMap(m, produced)
	if !validOutputs {
		return none
	}
	if order.Legacy != nil {
		switch order.Legacy.Profile {
		case "flipr-v1", "flipr-v2":
			return e.fliprAskSaleEvidence(input, branch, len(fields), outputMap)
		case "jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4":
			return e.legacyAskSaleEvidence(input, branch, len(fields), outputMap)
		case "jpg-legacy-offers":
			return e.legacyJPGExpectedSaleEvidence(input, branch, len(fields), outputMap, legacyActor)
		default:
			return none
		}
	}
	if order.Kind != "ask" {
		return e.foreignOfferEvidence(order, input, branch, fields, outputMap)
	}
	unit := order.Policy + order.Name
	outputs := map[uint32]cardano.UTxO{}
	moved := false
	for _, row := range produced {
		out := row.UTxO()
		if out.Ref.TxHash != m.Spent.TxHash {
			return none
		}
		if _, exists := outputs[out.Ref.Index]; exists {
			return none
		}
		outputs[out.Ref.Index] = out
		if out.Quantity(unit).Sign() > 0 {
			if moved || out.Quantity(unit).Cmp(input.Quantity(unit)) != 0 || SameWallet(out.Address, order.Seller) {
				return none
			}
			if order.Wayup != nil {
				if _, err := cardano.WayupCancellationAuthority(order.Wayup, out.Address); err == nil {
					return none // A stake-owner transfer to another payment key is not a sale.
				}
			}
			if _, err := cardano.Address(out.Address, e.Provider.Config.Public.Network, true); err != nil {
				return none
			}
			moved = true
		}
	}
	if !moved {
		return none
	}
	switch order.Profile.ABI {
	case "jpg-v3-ask", "wayup-v2":
		if branch != 0 || len(fields) != 1 {
			return none
		}
		offset, ok := fields[0].(uint64)
		if !ok || offset > 80 {
			return none
		}
		tag, err := cardano.JPGV3PaymentTag(input.Ref)
		if err != nil {
			return none
		}
		if orderedExternalPayouts(outputs, uint32(offset), order.Payouts, tag) {
			break
		}
		// Only the pinned Wayup program has this second branch. A confirmed
		// successful execution authenticates its hardcoded operator signer;
		// the first datum payout carries the outref tag and the separate normal
		// service output is waived. This is recognition only: builders always
		// construct the ordinary fee-paying branch.
		if order.Wayup == nil || !orderedExternalPayouts(outputs, uint32(offset), order.Wayup.Payouts, tag) {
			return none
		}
		price := new(big.Int)
		for _, payout := range order.Wayup.Payouts {
			price.Add(price, payout.Lovelace)
		}
		return SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: price.String()}
	case "jab-v2-ib":
		if branch != 0 || !foreignJabNewTreasuries(fields) || order.JabPlan == nil || !foreignJabProvisionsPaid(order.JabPlan, outputs) {
			return none
		}
		sellerPaid := false
		for _, out := range outputs {
			if out.Address == order.Seller && len(out.Assets) == 0 && out.Datum == nil && out.DatumHash == "" && coins(out).Cmp(order.JabPlan.SellerLovelace) >= 0 {
				sellerPaid = true
			}
		}
		if !sellerPaid {
			return none
		}
	case "jpg-v2-swap":
		if branch != 1 || len(fields) != 0 {
			return none
		}
		required := map[string]*big.Int{}
		paid := map[string]*big.Int{}
		for _, payout := range order.Payouts {
			if required[payout.Address] == nil {
				required[payout.Address] = new(big.Int)
			}
			required[payout.Address].Add(required[payout.Address], payout.Lovelace)
		}
		for _, out := range outputs {
			if required[out.Address] != nil {
				if paid[out.Address] == nil {
					paid[out.Address] = new(big.Int)
				}
				paid[out.Address].Add(paid[out.Address], coins(out))
			}
		}
		for address, minimum := range required {
			if paid[address] == nil || paid[address].Cmp(minimum) < 0 {
				return none
			}
		}
	default:
		return none
	}
	return SpendEvidence{Action: "buy", Unit: unit}
}

func orderedExternalPayouts(outputs map[uint32]cardano.UTxO, offset uint32, payouts []cardano.ForeignPayout, tag []byte) bool {
	if len(payouts) == 0 {
		return false
	}
	for i, payout := range payouts {
		out, exists := outputs[offset+uint32(i)]
		if !exists || out.Address != payout.Address || coins(out).Cmp(payout.Lovelace) < 0 || len(out.Assets) != 0 {
			return false
		}
		if i == 0 {
			if out.DatumType != "inline" {
				return false
			}
			datum, err := cardano.AuthenticatedDatum(out)
			raw, ok := datum.([]byte)
			if err != nil || !ok || hex.EncodeToString(raw) != hex.EncodeToString(tag) {
				return false
			}
		} else if out.Datum != nil || out.DatumHash != "" || (out.DatumType != "" && out.DatumType != "none") {
			return false
		}
	}
	return true
}
