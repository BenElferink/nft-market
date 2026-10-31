package provider

import (
	"context"
	"errors"
	"strconv"
	"time"
)

type ChainContext struct {
	Network    string `json:"network"`
	Slot       string `json:"slot"`
	BlockSlot  string `json:"blockSlot"`
	UnixTimeMS string `json:"unixTimeMs"`
}

// CurrentSlot uses the verified network's era anchor and the backend clock.
// A block's slot can lag the ledger clock during ordinary empty slot gaps.
func CurrentSlot(network string, now time.Time) (int64, error) {
	var zeroTime, zeroSlot int64
	switch network {
	case "mainnet":
		zeroTime, zeroSlot = 1596059091, 4492800
	case "preprod":
		zeroTime, zeroSlot = 1655769600, 86400
	case "preview":
		zeroTime, zeroSlot = 1666656000, 0
	default:
		return 0, errors.New("unknown chain clock network")
	}
	if now.Unix() < zeroTime {
		return 0, errors.New("chain clock predates supported era")
	}
	return zeroSlot + now.Unix() - zeroTime, nil
}

func (c *Client) ChainContext(ctx context.Context) (ChainContext, error) {
	if c.Remote != nil {
		return c.Remote.ChainContext(ctx)
	}
	tip, err := c.Tip(ctx)
	if err != nil {
		return ChainContext{}, err
	}
	now := time.Now()
	slot, err := CurrentSlot(c.Config.Public.Network, now)
	if err != nil {
		return ChainContext{}, err
	}
	if tip > slot+30 || slot-tip > 900 {
		return ChainContext{}, errors.New("provider tip and backend chain clock disagree")
	}
	return ChainContext{c.Config.Public.Network, strconv.FormatInt(slot, 10), strconv.FormatInt(tip, 10), strconv.FormatInt(now.UnixMilli(), 10)}, nil
}
