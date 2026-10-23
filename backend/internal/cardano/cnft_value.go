package cardano

import (
	"errors"
	"math/big"
)

// Explicit raw units replace an NFT guess only after a caller has reviewed a
// complete source selection. Every unselected unit still refunds the maker.
func cnftSelectedReceives(source CNFTValue, unit string, selections [][]Asset) (CNFTValue, error) {
	if len(selections) == 0 {
		if e := cnftNFT(unit, cnftQuantity(source, unit)); e != nil {
			return nil, e
		}
		return cnftOne(unit, big.NewInt(1)), nil
	}
	if len(selections) != 1 || len(selections[0]) > 64 {
		return nil, errors.New("CNFT explicit receives require one bounded raw asset selection")
	}
	value := CNFTValue{}
	for _, a := range selections[0] {
		q, ok := new(big.Int).SetString(a.Quantity, 10)
		if !Unit.MatchString(a.Unit) || !ok || q.Sign() <= 0 || !q.IsUint64() || q.String() != a.Quantity || value[a.Unit] != nil {
			return nil, errors.New("CNFT receives are malformed, duplicate or overflowing")
		}
		value[a.Unit] = q
	}
	if _, e := cnftSubtract(source, value); e != nil {
		return nil, errors.New("CNFT selected receives exceed complete source Value")
	}
	return value, nil
}
