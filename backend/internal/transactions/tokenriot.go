package transactions

import (
	"context"
	"errors"
	"math"
	"math/big"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// Mainnet's Shelley era anchor matches the provider's authoritative clock.
// Bounds are translated from the final ledger slots, rather than trusting a
// client timestamp or the interval that was used for preparation.
func tokenRiotBodyValidity(from, until uint64) (cardano.TokenRiotValidity, error) {
	const epoch uint64 = 1591566291
	if from < 4492800 || until <= from || until > uint64(math.MaxInt64/1000)-epoch {
		return cardano.TokenRiotValidity{}, errors.New("invalid Token Riot mainnet validity")
	}
	return cardano.TokenRiotValidity{From: big.NewInt(int64(from+epoch) * 1000), Until: big.NewInt(int64(until+epoch) * 1000)}, nil
}
func tokenRiotPreparationValidity(ctx context.Context, s Service) (cardano.TokenRiotValidity, error) {
	var slot int64
	if clock, ok := s.Provider.(interface {
		ChainContext(context.Context) (provider.ChainContext, error)
	}); ok {
		current, err := clock.ChainContext(ctx)
		if err != nil {
			return cardano.TokenRiotValidity{}, err
		}
		if current.Network != "mainnet" {
			return cardano.TokenRiotValidity{}, errors.New("Token Riot clock network differs")
		}
		slot, err = strconv.ParseInt(current.Slot, 10, 64)
		if err != nil || slot < 0 {
			return cardano.TokenRiotValidity{}, errors.New("invalid Token Riot clock")
		}
	} else {
		var err error
		slot, err = s.Provider.Tip(ctx)
		if err != nil {
			return cardano.TokenRiotValidity{}, err
		}
	}
	if slot < 4492800 || slot > math.MaxInt64-300 {
		return cardano.TokenRiotValidity{}, errors.New("unsupported Token Riot clock")
	}
	return tokenRiotBodyValidity(uint64(slot), uint64(slot+300))
}

// The index locates a candidate; a fresh node resolution proves the singleton
// configuration's current identity, quantity, exact script address and datum.
func resolveTokenRiotConfiguration(ctx context.Context, s Service) (*cardano.TokenRiotAuthenticatedConfig, error) {
	candidates, err := s.Provider.ByUnit(ctx, cardano.TokenRiotConfigUnit)
	if err != nil {
		return nil, err
	}
	if len(candidates) != 1 || candidates[0].Quantity(cardano.TokenRiotConfigUnit).Cmp(big.NewInt(1)) != 0 {
		return nil, errors.New("Token Riot configuration singleton is unavailable or ambiguous")
	}
	rows, err := s.Provider.Resolve(ctx, []cardano.Ref{candidates[0].Ref})
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 || rows[0].Ref != candidates[0].Ref {
		return nil, errors.New("Token Riot configuration is spent")
	}
	return cardano.AuthenticateTokenRiotConfig(rows[0], s.Network)
}
func tokenRiotLivePlan(ctx context.Context, s Service, u cardano.UTxO, action, wallet string, validity cardano.TokenRiotValidity) (*cardano.TokenRiotPlan, error) {
	switch action {
	case "buy":
		config, err := resolveTokenRiotConfiguration(ctx, s)
		if err != nil {
			return nil, err
		}
		return cardano.TokenRiotPlanBuy(u, config.Input, wallet, validity, s.Network)
	case "unlist":
		return cardano.TokenRiotPlanRemove(u, wallet, validity, s.Network)
	default:
		return nil, errors.New("Token Riot paired actions require their exact operation planner")
	}
}
func planForeignTokenRiot(u cardano.UTxO, order *cardano.ForeignOrder, action string, p provider.Protocol) (*foreignPlan, error) {
	source := order.TokenRiotPlan
	if source == nil || (action != "buy" && action != "unlist" && action != "accept-offer" && action != "cancel-offer") {
		return nil, errors.New("Token Riot live settlement plan is missing")
	}
	plan := &foreignPlan{UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: u.Lovelace, Escrow: source.EscrowLovelace.String(), NFTDeposit: "0"}, NFTDeposit: new(big.Int), Refund: new(big.Int)}
	nftLabel := "ADA with your NFT"
	if action == "accept-offer" {
		nftLabel = "ADA with the offeror's NFT"
	}
	for _, output := range source.Outputs {
		value := map[string]*big.Int{}
		for _, asset := range output.Assets {
			value[asset.Unit] = mustAmount(asset.Quantity)
		}
		normalized, err := outputMinimum(output.Address, output.Lovelace, value, nil, p.CoinsPerUtxoByte)
		if err != nil {
			return nil, err
		}
		if output.ExactLovelace && normalized.Cmp(output.Lovelace) != 0 {
			return nil, errors.New("Token Riot's exact seller price is below the protocol minimum UTxO")
		}
		label := output.Label
		if label == "NFT delivery" {
			label = nftLabel
			plan.NFTDeposit.Set(normalized)
		}
		if label == "Order returned" {
			label = "Returned to you"
			plan.Refund.Set(normalized)
			plan.Terms.Deposit = normalized.String()
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: output.Address, Coins: normalized, Assets: value, Label: label})
		switch label {
		case "Seller":
			plan.Terms.Seller = normalized.String()
		case "Venue fee":
			plan.Terms.VenueFee = normalized.String()
		case "Collection royalties":
			plan.Terms.Royalty = new(big.Int).Add(mustAmount(plan.Terms.Royalty), normalized).String()
		}
	}
	// Reviewable ordering matches the browser: ADA payouts, then NFT delivery.
	ordered := make([]foreignOutput, 0, len(plan.Outputs))
	for _, out := range plan.Outputs {
		if out.Label != nftLabel {
			ordered = append(ordered, out)
		}
	}
	for _, out := range plan.Outputs {
		if out.Label == nftLabel {
			ordered = append(ordered, out)
		}
	}
	plan.Outputs = ordered
	for _, out := range plan.Outputs {
		if out.Label == "Seller" || out.Label == "Venue fee" || out.Label == "Collection royalties" {
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: out.Address, Lovelace: out.Coins.String(), Label: out.Label, Assets: tokenRiotAssets(out.Assets)})
		}
	}
	plan.Terms.NFTDeposit = plan.NFTDeposit.String()
	return plan, nil
}
