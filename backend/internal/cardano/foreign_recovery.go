package cardano

import (
	"errors"
	"math/big"
	"sort"
	"strings"
)

// DecodeForeignRecovery reads only cancellation authority. In particular it
// never guesses a sale price from a bundle, token swap, or underfunded order.
// The caller may use this result only for full-Value owner cancellation, and
// must still execute the exact deployed program and verify the final body.
func DecodeForeignRecovery(u UTxO, network string) (*ForeignOrder, error) {
	bad := errors.New("no authenticated owner recovery form")
	p, err := MarketProfileForAddress(u.Address, network)
	if err != nil || network != "mainnet" || !p.Allows("unlist") && !p.Allows("cancelOffer") {
		return nil, bad
	}
	v, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	index, f, ok := Constr(v)
	if !ok || index != 0 {
		return nil, bad
	}
	owner, address := "", ""
	var jabRecovery *JabRecoveryDatum
	var wayupRecovery *WayupDatum
	switch p.ID {
	case "jpg-v2-swap":
		if len(f) != 2 {
			return nil, bad
		}
		if !typedJPGRecoveryPayouts(f[1], p.ID, network) {
			return nil, bad
		}
		owner = hexField(f[0], 28)
	case "jpg-v3-ask":
		if len(f) != 2 {
			return nil, bad
		}
		if !typedJPGRecoveryPayouts(f[0], p.ID, network) {
			return nil, bad
		}
		owner = hexField(f[1], 28)
	case "jab-instant-buy", "jab-offer":
		jabRecovery, err = ParseJabRecoveryDatum(v, p.ID, network)
		if err != nil || !JabOrderAddressMatches(u.Address, map[bool]string{true: "offer", false: "buy"}[p.ID == "jab-offer"]) {
			return nil, bad
		}
		owner, address = jabRecovery.Owner, jabRecovery.Address
	case "wayup-ask":
		if len(f) != 2 || !WayupOrderAddressMatches(u.Address, network) || !typedJPGRecoveryPayouts(f[0], "jpg-v3-ask", network) {
			return nil, bad
		}
		owner = hexField(f[1], 28)
		if owner == "" {
			return nil, bad
		}
		wayupRecovery = &WayupDatum{Owner: owner}
		for _, row := range f[0].([]any) {
			_, payout, _ := Constr(row)
			full, err := DecodePlutusMarketAddress(payout[0], network)
			if err != nil {
				return nil, bad
			}
			wayupRecovery.Payouts = append(wayupRecovery.Payouts, ForeignPayout{Address: full, Lovelace: integer(payout[1])})
			if address != "" {
				continue
			}
			if _, err := WayupCancellationAuthority(wayupRecovery, full); err == nil {
				address = full
				continue
			}
			_, ownerAddress, _ := Constr(payout[0])
			paymentKind, payment, _ := Constr(ownerAddress[0])
			option, someStake, _ := Constr(ownerAddress[1])
			if paymentKind == 0 && hexField(payment[0], 28) == owner && option == 0 {
				stakeKind, _, _ := Constr(someStake[0])
				if stakeKind == 1 {
					// Pointer staking data cannot authorize a stake owner. The
					// exact payment owner can use its same-key enterprise refund.
					address, err = FromKeys(owner, "", network)
					if err != nil {
						return nil, err
					}
				}
			}
		}
		// Owner bytes may identify a stake key. Never guess an enterprise
		// payment refund when no authenticated owner payout is available.
		if address == "" {
			return nil, bad
		}
	default:
		return nil, bad
	}
	if owner == "" {
		return nil, bad
	}
	if address == "" {
		address, err = FromKeys(owner, "", network)
		if err != nil {
			return nil, err
		}
	}
	coins := u.Quantity("lovelace")
	if !Decimal.MatchString(u.Lovelace) || coins.Sign() <= 0 || !coins.IsUint64() || len(u.Assets) > 256 {
		return nil, bad
	}
	assets := append([]Asset{}, u.Assets...)
	seen := map[string]bool{}
	for _, a := range assets {
		// Source/output assets are positive Word64 quantities; mint deltas
		// have separate signed bounds and never pass through this recovery gate.
		q, valid := new(big.Int).SetString(a.Quantity, 10)
		if !Unit.MatchString(a.Unit) || a.Unit != strings.ToLower(a.Unit) || !Decimal.MatchString(a.Quantity) || !valid || q.Sign() <= 0 || !q.IsUint64() || seen[a.Unit] {
			return nil, bad
		}
		seen[a.Unit] = true
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
	o := &ForeignOrder{Profile: p, RecoveryOnly: true, Wayup: wayupRecovery, Owner: owner, Seller: address, Price: new(big.Int), Deposit: new(big.Int).Set(coins), Escrow: new(big.Int).Set(coins), Payouts: []ForeignPayout{}}
	// The authenticated offer target controls its identity even when the
	// refundable escrow contains native tokens or NFTs.
	if p.ID == "jab-offer" {
		if jabRecovery == nil || jabRecovery.TargetKind == "" {
			return nil, bad
		}
		o.Kind, o.Policy, o.Name = jabRecovery.TargetKind, jabRecovery.Policy, jabRecovery.Name
		o.Price.Set(coins)
		return o, nil
	}
	if len(assets) != 0 {
		picked := assets[0]
		for _, a := range assets {
			if IsNFT(a.Unit, a.Quantity) {
				picked = a
				break
			}
		}
		o.Kind, o.Policy, o.Name = "ask", picked.Unit[:56], picked.Unit[56:]
		return o, nil
	}
	return nil, bad
}
