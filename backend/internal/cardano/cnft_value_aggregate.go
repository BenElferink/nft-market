package cardano

import (
	"errors"
	"math/big"
	"strings"
)

// Only recipient totals and wallet funding are aggregate Values. Original datum
// components, each source and each physical output retain their Word64 bounds.
func cnftAggregateAdd(a, b CNFTValue) (CNFTValue, error) {
	result := cnftClone(a)
	for unit, q := range b {
		result[unit] = new(big.Int).Add(cnftQuantity(result, unit), q)
	}
	if len(result) > 257 {
		return nil, errors.New("CNFT aggregate exceeds its asset bound")
	}
	for unit, q := range result {
		if q == nil || q.Sign() < 0 || unit == "" && !q.IsUint64() || unit != "" && (!Unit.MatchString(unit) || unit != strings.ToLower(unit) || q.Cmp(marketOrderMaxAggregate) > 0) {
			return nil, errors.New("CNFT recipient aggregate exceeds its quantity bound")
		}
	}
	return result, nil
}
func cnftPhysicalPayouts(key string, v CNFTValue) ([]CNFTValue, error) {
	address, e := FromKeys(key, "", "mainnet")
	if e != nil {
		return nil, e
	}
	payments, e := SplitMarketOrderPayment(MarketOrderPayment{PayoutIndex: 0, Address: address, Value: cnftAuctionWireValue(v)})
	if e != nil {
		return nil, e
	}
	out := make([]CNFTValue, 0, len(payments))
	for _, p := range payments {
		value := CNFTValue{}
		value[""], _ = new(big.Int).SetString(p.Value.Lovelace, 10)
		for _, a := range p.Value.Assets {
			value[a.Unit], _ = new(big.Int).SetString(a.Quantity, 10)
		}
		out = append(out, value)
	}
	return out, nil
}
