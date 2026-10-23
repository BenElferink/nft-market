package transactions

import (
	"context"
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// Exact-source listings are the second independently reviewed transaction of a
// staged migration. Ordinary listings keep their existing wallet selection.
func constrainedList(build *Build, reviewed bool) (*Item, error) {
	if build == nil || build.Action != "list" {
		return nil, nil
	}
	var constrained *Item
	for i := range build.Items {
		item := &build.Items[i]
		if item.SourceUTxO == nil {
			if item.MaxRoyaltyBPS != "" {
				return nil, errors.New("a reviewed royalty ceiling requires an exact listing source")
			}
			continue
		}
		constrained = item
	}
	if constrained == nil {
		return nil, nil
	}
	if len(build.Items) != 1 || !cardano.Hash.MatchString(constrained.SourceUTxO.TxHash) || constrained.SourceUTxO.TxHash != strings.ToLower(constrained.SourceUTxO.TxHash) || constrained.SourceUTxO.Index > 65535 || !cardano.Unit.MatchString(constrained.Unit) || constrained.Quantity != "1" {
		return nil, errors.New("an exact-source listing requires one NFT and its canonical output reference")
	}
	if _, err := positive(constrained.Price); err != nil {
		return nil, err
	}
	if reviewed {
		ceiling, err := amount(constrained.MaxRoyaltyBPS)
		if err != nil || ceiling.Cmp(big.NewInt(2500)) > 0 {
			return nil, errors.New("refresh the exact-source listing to review its royalty ceiling")
		}
	}
	return constrained, nil
}

func ordinaryListingSource(source cardano.UTxO, item Item, wallet Wallet, network string) error {
	if item.SourceUTxO == nil || source.Ref != *item.SourceUTxO || source.DatumType != "" || source.DatumHash != "" || source.Datum != nil && source.Datum != "" || source.ReferenceScript != nil || source.Quantity(item.Unit).String() != "1" {
		return errors.New("the exact listing source is spent or is not an ordinary wallet NFT output")
	}
	key, err := paymentKey(source.Address, network)
	if err != nil {
		return err
	}
	for _, address := range append([]string{wallet.ChangeAddress}, wallet.Addresses...) {
		controlled, err := paymentKey(address, network)
		if err != nil {
			return err
		}
		if controlled == key {
			return nil
		}
	}
	return errors.New("the connected wallet does not control the exact listing source")
}

func (s Service) prepareConstrainedList(ctx context.Context, request PrepareRequest) (Intent, error) {
	intent := request.Intent
	item, err := constrainedList(intent.Build, false)
	if err != nil {
		return intent, err
	}
	if item == nil || intent.Kind != "list" || intent.Venue != "aggro" || hasForeignBuild(intent.Build) || s.isFeeReceiptPolicy(item.Unit[:56]) {
		return intent, errors.New("exact-source preparation requires a single Aggro NFT listing")
	}
	for _, address := range append([]string{request.Wallet.ChangeAddress}, request.Wallet.Addresses...) {
		if _, err := paymentKey(address, s.Network); err != nil {
			return intent, err
		}
	}
	rows, err := s.Provider.Resolve(ctx, []cardano.Ref{*item.SourceUTxO})
	if err != nil {
		return intent, err
	}
	if len(rows) != 1 {
		return intent, errors.New("the exact recovered output is not currently unspent")
	}
	if err = ordinaryListingSource(rows[0], *item, request.Wallet, s.Network); err != nil {
		return intent, err
	}
	c := &check{s: s}
	record, err := c.liveRegistry(ctx, item.Unit[:56])
	if err != nil {
		return intent, err
	}
	protocol, err := s.Provider.Protocol(ctx)
	if err != nil {
		return intent, err
	}
	c.protocol = protocol
	if err = c.fillable(mustAmount(item.Price), record, rows[0].Address, twoADA, 0); err != nil {
		return intent, err
	}
	build := *intent.Build
	build.Items = append([]Item(nil), build.Items...)
	build.Items[0].MaxRoyaltyBPS = strconv.FormatInt(record.RoyaltyBPS, 10)
	intent.Build = &build
	intent.AggroService = true
	return intent, nil
}
