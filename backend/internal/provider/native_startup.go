package provider

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

// VerifyNativeStartup proves only the configured Ogmios network for a qualified
// local Adder pipeline. It does not verify Kupo, construct a native source, or
// populate Verify's generic identity cache. Every native open and durable pull
// still requires its independent checkpoint, original-byte and stability proofs.
func (c *Client) VerifyNativeStartup(ctx context.Context) error {
	if c.Remote != nil || c.Config.HistorySource != "adder" {
		return errors.New("native startup requires a local Adder provider")
	}
	if err := config.ValidateChainSource(&c.Config); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(WithAdmissionClass(ctx, AdmissionStartup), 8*time.Second)
	defer cancel()
	var genesis struct {
		NetworkMagic *uint32 `json:"networkMagic"`
	}
	if err := c.RPC(ctx, "queryNetwork/genesisConfiguration", map[string]any{"era": "shelley"}, &genesis); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if genesis.NetworkMagic == nil || *genesis.NetworkMagic != c.Config.Public.NetworkMagic {
		return errors.New("native startup provider network magic mismatch")
	}
	return nil
}
