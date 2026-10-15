package transactions

import (
	"context"
	"errors"
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

func (c *check) liveRegistry(ctx context.Context, policy string) (*cardano.Registry, error) {
	unit := c.s.Release.Scripts["registry"].Hash + policy
	rows, err := c.liveUnit(ctx, unit)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, errors.New("collection needs one live royalty registry before trading")
	}
	u := rows[0]
	if u.Address != c.s.Release.Scripts["registry"].Address || u.DatumType != "inline" || u.Quantity(unit).String() != "1" {
		return nil, errors.New("invalid authenticated royalty record")
	}
	record, err := cardano.DecodeRegistry(u.Datum)
	if err != nil || record.Policy != policy {
		return nil, errors.New("invalid royalty record")
	}
	return record, nil
}

// Use the SDK's indefinite Plutus constructor encoding and the largest legal
// future output index. Creation must not promise a split too small to settle.
func (c *check) minimumTagged(address string, coins *big.Int, role byte) (*big.Int, error) {
	if !coins.IsUint64() {
		return nil, errors.New("payout amount exceeds ledger bounds")
	}
	a, err := common.NewAddress(address)
	if err != nil {
		return nil, err
	}
	raw, err := a.Bytes()
	if err != nil {
		return nil, err
	}
	datum := append([]byte{0xd8, 0x79, 0x9f, 0xd8, 0x79, 0x9f, 0x58, 0x20}, make([]byte, 32)...)
	datum = append(datum, 0x19, 0xff, 0xff, 0xff, 0xd8, 121+role, 0x80, 0xff)
	wire, err := cardano.Encode(map[uint64]any{0: raw, 1: coins.Uint64(), 2: []any{uint64(1), cbor.Tag{Number: 24, Content: datum}}})
	if err != nil {
		return nil, err
	}
	return new(big.Int).Mul(mustAmount(c.protocol.CoinsPerUtxoByte), big.NewInt(int64(160+len(wire)))), nil
}

func (c *check) fillable(price *big.Int, record *cardano.Registry, holder string, deposit *big.Int, role byte) error {
	seller, royalty, err := split(price, record.RoyaltyBPS)
	if err != nil {
		return err
	}
	owner, err := cardano.FromKeys(record.Owner, record.Stake, c.s.Network)
	if err != nil {
		return err
	}
	if holder == "" {
		holder, _ = cardano.FromKeys(strings.Repeat("0", 56), strings.Repeat("0", 56), c.s.Network)
	}
	for _, p := range []struct {
		address string
		coins   *big.Int
		role    byte
	}{{holder, new(big.Int).Add(seller, deposit), role}, {owner, royalty, 1}} {
		if p.coins.Sign() == 0 {
			continue
		}
		minimum, err := c.minimumTagged(p.address, p.coins, p.role)
		if err != nil {
			return err
		}
		if p.coins.Cmp(minimum) < 0 {
			return errors.New("price or royalty is below the settlement minimum UTxO")
		}
	}
	return nil
}
