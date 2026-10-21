package transactions

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"math/big"
	"strings"
)

var twoADA = big.NewInt(2000000)

func serviceFee(count int) *big.Int {
	if count > 1 {
		return big.NewInt(25000000)
	}
	return big.NewInt(5000000)
}

func (c *check) transactionService(fallback *big.Int) error {
	fee := fallback
	if c.serviceAmount != nil {
		fee = c.serviceAmount
	}
	if fee.Sign() == 0 {
		for _, out := range c.tx.Ledger.Outputs() {
			ref, role, ok := c.serviceTag(out)
			if ok && ref == "transaction-service" && role == 5 {
				return errors.New("zero service fee must omit service output")
			}
		}
		c.summary.Service.SetInt64(0)
		return nil
	}
	c.summary.Service.Set(fee)
	return c.expectedOutput(c.s.Release.ServiceAddress, fee, map[string]*big.Int{}, func(out common.TransactionOutput) bool {
		ref, role, ok := c.serviceTag(out)
		return ok && ref == "transaction-service" && role == 5
	})
}
func (c *check) registry(policy string) (*cardano.Registry, error) {
	var hit *cardano.Registry
	for _, u := range c.reference {
		if u.Address != c.s.Release.Scripts["registry"].Address || u.Quantity(c.s.Release.Scripts["registry"].Hash+policy).String() != "1" {
			continue
		}
		if u.DatumType != "inline" {
			return nil, errors.New("registry requires a current inline datum")
		}
		r, err := cardano.DecodeRegistry(u.Datum)
		if err != nil || r.Policy != policy {
			return nil, errors.New("invalid authenticated royalty record")
		}
		if hit != nil {
			return nil, errors.New("duplicate royalty record")
		}
		c.usedReferences[u.Ref.String()] = true
		hit = r
	}
	if hit == nil {
		return nil, errors.New("required royalty record is missing")
	}
	return hit, nil
}

// Kupo locates candidates, but only current node outputs can authorize a
// transaction or establish the amounts displayed before signing.
func (c *check) liveUnit(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	indexed, err := c.s.Provider.ByUnit(ctx, unit)
	if err != nil || len(indexed) == 0 {
		return indexed, err
	}
	if len(indexed) > 200 {
		return nil, errors.New("too many asset candidates")
	}
	refs := make([]cardano.Ref, len(indexed))
	wanted := map[string]bool{}
	for i, row := range indexed {
		refs[i] = row.Ref
		wanted[row.Ref.String()] = true
	}
	live, err := c.s.Provider.Resolve(ctx, refs)
	if err != nil {
		return nil, err
	}
	if len(live) != len(indexed) {
		return nil, errors.New("indexed asset availability changed; refresh and retry")
	}
	seen := map[string]bool{}
	for _, row := range live {
		if !wanted[row.Ref.String()] || seen[row.Ref.String()] || row.Quantity(unit).Sign() <= 0 {
			return nil, errors.New("current asset output differs from its indexed candidate")
		}
		seen[row.Ref.String()] = true
	}
	return live, nil
}
func split(price *big.Int, bps int64) (*big.Int, *big.Int, error) {
	royalty := new(big.Int).Mul(price, big.NewInt(bps))
	royalty.Div(royalty, big.NewInt(10000))
	seller := new(big.Int).Sub(price, royalty)
	if seller.Sign() <= 0 {
		return nil, nil, errors.New("royalties exhaust the price")
	}
	return seller, royalty, nil
}
func (c *check) payRoyalties(u cardano.UTxO, price *big.Int, policy, holder string, role int64, deposit *big.Int, extra map[string]*big.Int) error {
	record, err := c.registry(policy)
	if err != nil {
		return err
	}
	seller, royalty, err := split(price, record.RoyaltyBPS)
	if err != nil {
		return err
	}
	c.summary.Seller.Add(c.summary.Seller, seller)
	c.summary.Royalty.Add(c.summary.Royalty, royalty)
	paid := new(big.Int).Add(seller, deposit)
	if err = c.tagged(u, role, holder, paid, extra); err != nil {
		return err
	}
	if royalty.Sign() > 0 {
		address, err := cardano.FromKeys(record.Owner, record.Stake, c.s.Network)
		if err != nil {
			return err
		}
		return c.tagged(u, 1, address, royalty, map[string]*big.Int{})
	}
	return nil
}
func (c *check) continuation(u cardano.UTxO, a *cardano.Ask, price *big.Int) error {
	return c.expectedOutput(u.Address, mustAmount(u.Lovelace), inputAssets(u), func(out common.TransactionOutput) bool {
		if out.Address().String() != u.Address {
			return false
		}
		next, err := cardano.DecodeAsk(outputDatum(out))
		return err == nil && next.MaxRoyaltyBPS.Cmp(a.MaxRoyaltyBPS) == 0 && next.Seller == a.Seller && next.Stake == a.Stake && next.Policy == a.Policy && next.Name == a.Name && next.Price.Cmp(price) == 0 && next.Continuation != nil && *next.Continuation == u.Ref
	})
}
func mustAmount(raw string) *big.Int {
	n, _ := amount(raw)
	if n == nil {
		return new(big.Int)
	}
	return n
}
func (c *check) walletNFT(unit string) (cardano.UTxO, error) {
	if !cardano.Unit.MatchString(unit) || c.s.isFeeReceiptPolicy(unit[:56]) || strings.HasPrefix(unit[56:], "000643b0") || strings.HasPrefix(unit[56:], "0014df10") || strings.HasPrefix(unit[56:], "001bc280") {
		return cardano.UTxO{}, errors.New("bid settlement requires an NFT")
	}
	var hit *cardano.UTxO
	for _, u := range c.inputs {
		key, err := paymentKey(u.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || u.Quantity(unit).String() != "1" {
			continue
		}
		if err = solePolicyNFT(u, unit); err != nil {
			continue
		}
		if hit != nil {
			return u, errors.New("ambiguous NFT authorization")
		}
		copy := u
		hit = &copy
	}
	if hit == nil {
		return cardano.UTxO{}, errors.New("wallet does not hold the authorizing NFT input")
	}
	return *hit, nil
}
func solePolicyNFT(u cardano.UTxO, unit string) error {
	count := 0
	for _, a := range u.Assets {
		if strings.HasPrefix(a.Unit, unit[:56]) {
			if a.Unit != unit || a.Quantity != "1" {
				return errors.New("authorizing input has multiple assets under the bid policy")
			}
			count++
		}
	}
	if count != 1 {
		return errors.New("authorizing NFT is missing")
	}
	return nil
}
func (c *check) settlement(ctx context.Context) error {
	if hasForeignBuild(c.r.Intent.Build) {
		return c.foreignSettlement(ctx)
	}
	spec := c.r.Intent.Build
	fee := new(big.Int)
	switch spec.Action {
	case "list":
		if len(spec.Items) < 1 || len(spec.Items) > 10 {
			return errors.New("list requires one to ten assets")
		}
		constrained, err := constrainedList(spec, true)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, item := range spec.Items {
			if !cardano.Unit.MatchString(item.Unit) || c.s.isFeeReceiptPolicy(item.Unit[:56]) || seen[item.Unit] {
				return errors.New("invalid or repeated listing unit")
			}
			seen[item.Unit] = true
			price, err := positive(item.Price)
			if err != nil {
				return err
			}
			qty, err := positive(item.Quantity)
			if err != nil {
				return err
			}
			holder := ""
			for _, u := range c.inputs {
				if constrained != nil && u.Ref != *item.SourceUTxO {
					continue
				}
				if u.Quantity(item.Unit).Cmp(qty) >= 0 {
					key, err := paymentKey(u.Address, c.s.Network)
					if err == nil && c.walletKeys[key] {
						if constrained != nil {
							if err = ordinaryListingSource(u, item, c.r.Wallet, c.s.Network); err != nil {
								return err
							}
						}
						holder = u.Address
						break
					}
				}
			}
			if holder == "" {
				return errors.New("wallet does not hold the listed quantity")
			}
			key, _ := paymentKey(holder, c.s.Network)
			stake := cardano.Stake(holder)
			record, err := c.liveRegistry(ctx, item.Unit[:56])
			if err != nil {
				return err
			}
			if constrained != nil && mustAmount(item.MaxRoyaltyBPS).Cmp(big.NewInt(record.RoyaltyBPS)) != 0 {
				return errors.New("the royalty registry changed; review the exact-source listing again")
			}
			if err = c.fillable(price, record, holder, twoADA, 0); err != nil {
				return err
			}
			c.summary.Ask.Add(c.summary.Ask, price)
			found := -1
			for i, out := range c.tx.Ledger.Outputs() {
				if out.Address().String() != c.s.Release.Scripts["ask"].Address {
					continue
				}
				ask, err := cardano.DecodeAsk(outputDatum(out))
				if err != nil {
					continue
				}
				address, _ := cardano.FromKeys(ask.Seller, ask.Stake, c.s.Network)
				if ask.Policy+ask.Name != item.Unit {
					continue
				}
				if ask.MaxRoyaltyBPS.Cmp(big.NewInt(record.RoyaltyBPS)) != 0 || ask.Seller != key || cardano.Stake(address) != stake || ask.Price.Cmp(price) != 0 || ask.Continuation != nil || !equalAssets(assets(out), map[string]*big.Int{item.Unit: qty}) || found >= 0 {
					return errors.New("new ask differs from the confirmed listing")
				}
				size, err := common.TransactionOutputCborSize(out)
				if err != nil {
					return err
				}
				minimum := new(big.Int).Mul(mustAmount(c.protocol.CoinsPerUtxoByte), new(big.Int).SetUint64(160+size))
				deposit := new(big.Int).Set(twoADA)
				if minimum.Cmp(deposit) > 0 {
					deposit = minimum
				}
				if out.Amount().Cmp(deposit) != 0 {
					return errors.New("listing deposit differs from the builder minimum")
				}
				found = i
			}
			if found < 0 {
				return errors.New("new ask output is missing")
			}
			c.usedOutputs[found] = true
		}
		fee = serviceFee(len(spec.Items))
	case "buy", "unlist":
		if len(spec.Listings) < 1 || len(spec.Listings) > 10 {
			return errors.New("listing batch requires one to ten items")
		}
		seenUnits := map[string]bool{}
		for _, l := range spec.Listings {
			u, a, err := c.ask(l)
			if err != nil {
				return err
			}
			unit := a.Policy + a.Name
			if seenUnits[unit] && spec.Action == "buy" {
				return errors.New("duplicate purchased unit")
			}
			seenUnits[unit] = true
			c.summary.Ask.Add(c.summary.Ask, a.Price)
			seller, err := cardano.FromKeys(a.Seller, a.Stake, c.s.Network)
			if err != nil {
				return err
			}
			if spec.Action == "unlist" {
				if err = c.requireSigner(a.Seller); err != nil {
					return err
				}
				found := -1
				for i, out := range c.tx.Ledger.Outputs() {
					if !c.usedOutputs[i] && out.Address().String() == c.r.Wallet.ChangeAddress && out.Datum() == nil && out.DatumHash() == nil && out.ScriptRef() == nil && equalAssets(assets(out), inputAssets(u)) && out.Amount().Cmp(mustAmount(u.Lovelace)) >= 0 {
						found = i
						break
					}
				}
				if found < 0 {
					return errors.New("unlist does not return the entire script value")
				}
				c.usedOutputs[found] = true
				continue
			}
			buyerKey, _ := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
			if err = c.requireSigner(buyerKey); err != nil {
				return err
			}
			if a.Seller == buyerKey {
				return errors.New("seller cannot buy their own listing")
			}
			extra := inputAssets(u)
			record, err := c.registry(a.Policy)
			if err != nil {
				return err
			}
			if big.NewInt(record.RoyaltyBPS).Cmp(a.MaxRoyaltyBPS) > 0 {
				return errors.New("royalty exceeds the seller-authorized ceiling")
			}
			delete(extra, unit)
			if err = c.payRoyalties(u, a.Price, a.Policy, seller, 0, mustAmount(u.Lovelace), extra); err != nil {
				return err
			}
			if err = c.tagged(u, 3, c.r.Wallet.ChangeAddress, twoADA, map[string]*big.Int{unit: u.Quantity(unit)}); err != nil {
				return err
			}
			c.summary.NFTDeposit.Add(c.summary.NFTDeposit, twoADA)
		}
		fee = serviceFee(len(spec.Listings))
	case "update-price":
		if spec.Listing == nil {
			return errors.New("listing is required")
		}
		u, a, err := c.ask(*spec.Listing)
		if err != nil {
			return err
		}
		next, err := positive(spec.NewPrice)
		if err != nil {
			return err
		}
		if err = c.requireSigner(a.Seller); err != nil {
			return err
		}
		record, err := c.liveRegistry(ctx, a.Policy)
		if err != nil {
			return err
		}
		if big.NewInt(record.RoyaltyBPS).Cmp(a.MaxRoyaltyBPS) > 0 {
			return errors.New("royalty exceeds the seller-authorized ceiling")
		}
		holder, err := cardano.FromKeys(a.Seller, a.Stake, c.s.Network)
		if err != nil {
			return err
		}
		if err = c.fillable(next, record, holder, mustAmount(u.Lovelace), 0); err != nil {
			return err
		}
		if err = c.continuation(u, a, next); err != nil {
			return err
		}
		c.summary.Ask.Set(next)
		fee.Set(serviceFee(1))
	case "offer":
		if spec.Target == nil || !cardano.Policy.MatchString(spec.Target.PolicyID) || c.s.isFeeReceiptPolicy(spec.Target.PolicyID) || (spec.Target.Kind != "asset" && spec.Target.Kind != "collection") {
			return errors.New("invalid offer target")
		}
		target := spec.Target
		bid, err := positive(spec.Amount)
		if err != nil {
			return err
		}
		if target.Kind == "asset" {
			unit := target.PolicyID + target.Name
			if !cardano.Unit.MatchString(unit) || strings.HasPrefix(target.Name, "000643b0") || strings.HasPrefix(target.Name, "0014df10") || strings.HasPrefix(target.Name, "001bc280") {
				return errors.New("invalid NFT offer target")
			}
			rows, err := c.liveUnit(ctx, unit)
			if err != nil {
				return err
			}
			if len(rows) != 1 || rows[0].Quantity(unit).String() != "1" {
				return errors.New("offer target is unavailable or is not a unique NFT")
			}
			owner := rows[0].Address
			if owner == c.s.Release.Scripts["ask"].Address {
				ask, err := cardano.DecodeAsk(rows[0].Datum)
				if err != nil {
					return err
				}
				owner, err = cardano.FromKeys(ask.Seller, ask.Stake, c.s.Network)
				if err != nil {
					return err
				}
			}
			if sameOwner(owner, c.r.Wallet.ChangeAddress) {
				return errors.New("owner cannot offer on their own NFT")
			}
		}
		found := -1
		key, _ := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
		for i, out := range c.tx.Ledger.Outputs() {
			if out.Address().String() != c.s.Release.Scripts["bid"].Address {
				continue
			}
			b, err := cardano.DecodeBid(outputDatum(out))
			if err != nil {
				continue
			}
			offeror, _ := cardano.FromKeys(b.Offeror, b.Stake, c.s.Network)
			if b.Kind != target.Kind || b.Policy != target.PolicyID || b.Name != target.Name || b.Offeror != key || offeror != c.r.Wallet.ChangeAddress || b.Amount.Cmp(bid) != 0 || out.Amount().Cmp(bid) != 0 || len(assets(out)) > 0 || found >= 0 {
				return errors.New("new bid differs from confirmation")
			}
			found = i
		}
		if found < 0 {
			return errors.New("new bid output is missing")
		}
		c.usedOutputs[found] = true
		c.summary.Bid.Set(bid)
		fee.Set(serviceFee(1))
		record, err := c.liveRegistry(ctx, target.PolicyID)
		if err != nil {
			return err
		}
		if err = c.fillable(bid, record, "", new(big.Int), 4); err != nil {
			return err
		}
		bps := record.RoyaltyBPS
		seller, royalty, err := split(bid, bps)
		if err != nil {
			return err
		}
		c.summary.Seller.Set(seller)
		c.summary.Royalty.Set(royalty)
	case "cancel-offer", "accept-offer", "reject-offer":
		if spec.Offer == nil {
			return errors.New("offer is required")
		}
		bidUtxo, b, err := c.bid(*spec.Offer)
		if err != nil {
			return err
		}
		c.summary.Bid.Set(b.Amount)
		offeror, err := cardano.FromKeys(b.Offeror, b.Stake, c.s.Network)
		if err != nil {
			return err
		}
		if spec.Action == "cancel-offer" {
			if err = c.requireSigner(b.Offeror); err != nil {
				return err
			}
			if err = c.tagged(bidUtxo, 2, offeror, mustAmount(bidUtxo.Lovelace), inputAssets(bidUtxo)); err != nil {
				return err
			}
			fee.Set(serviceFee(1))
			break
		}
		if spec.Action == "reject-offer" && b.Kind == "collection" {
			return errors.New("collection bids cannot be rejected")
		}
		unit := spec.AssetUnit
		if b.Kind == "asset" {
			unit = b.Policy + b.Name
		}
		var nft cardano.UTxO
		holder := ""
		var ask *cardano.Ask
		if spec.Listing != nil {
			nft, ask, err = c.ask(*spec.Listing)
			if err != nil {
				return err
			}
			unit = ask.Policy + ask.Name
			holder, err = cardano.FromKeys(ask.Seller, ask.Stake, c.s.Network)
			if err != nil {
				return err
			}
			if err = c.requireSigner(ask.Seller); err != nil {
				return err
			}
		} else {
			nft, err = c.walletNFT(unit)
			if err != nil {
				return err
			}
			holder = nft.Address
			key, _ := paymentKey(holder, c.s.Network)
			if err = c.requireSigner(key); err != nil {
				return err
			}
		}
		if !strings.HasPrefix(unit, b.Policy) || b.Kind == "asset" && unit != b.Policy+b.Name || solePolicyNFT(nft, unit) != nil {
			return errors.New("authorizing NFT does not match the bid")
		}
		if spec.Action == "reject-offer" {
			if ask != nil {
				if err = c.continuation(nft, ask, ask.Price); err != nil {
					return err
				}
			}
			if err = c.tagged(bidUtxo, 2, offeror, mustAmount(bidUtxo.Lovelace), inputAssets(bidUtxo)); err != nil {
				return err
			}
		} else {
			if sameOwner(holder, offeror) {
				return errors.New("offeror cannot accept their own bid")
			}
			if bidUtxo.Lovelace != b.Amount.String() || len(inputAssets(bidUtxo)) > 0 {
				return errors.New("bid value differs from its datum")
			}
			if err = c.payRoyalties(bidUtxo, b.Amount, b.Policy, holder, 4, new(big.Int), map[string]*big.Int{}); err != nil {
				return err
			}
			if err = c.tagged(bidUtxo, 3, offeror, twoADA, map[string]*big.Int{unit: big.NewInt(1)}); err != nil {
				return err
			}
			c.summary.NFTDeposit.Set(twoADA)
		}
		fee.Set(serviceFee(1))
	default:
		return errors.New("unsupported market operation")
	}
	return c.transactionService(fee)
}
func sameOwner(a, b string) bool {
	if a == b {
		return true
	}
	if sa, sb := cardano.Stake(a), cardano.Stake(b); sa != "" && sa == sb {
		return true
	}
	ea, eb := cardano.Enterprise(a), cardano.Enterprise(b)
	return ea != "" && ea == eb
}
