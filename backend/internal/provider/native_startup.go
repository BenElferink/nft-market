package provider

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

// SQL admission waiting is separate from the granted transport lifetime. The
// lease still caps dialing and proof together at SessionHold; the outer bound
// also allows one QueueWait and always remains subject to the caller deadline.
func (c *Client) nativeProofTimeout() (time.Duration, error) {
	if c.Admission == nil {
		return 8 * time.Second, nil
	}
	p := c.Config.ProviderAdmission.Defaults()
	if p.QueueWait <= 0 || p.QueueWait > 15*time.Second || p.SessionHold < 100*time.Millisecond || p.SessionHold > 8*time.Second {
		return 0, ErrAdmissionUnavailable
	}
	return p.QueueWait + p.SessionHold, nil
}

// VerifyNativeStartup proves only the configured Ogmios network for a qualified
// local Adder pipeline. It does not verify Kupo, construct a native source, or
// populate Verify's generic identity cache. Every durable pull still requires
// its independent original-byte and stability proofs, and every native open its
// checkpoint proof except the immutable discovery reuse in docs/adder-source.md.
func (c *Client) VerifyNativeStartup(ctx context.Context) error {
	if c.Remote != nil || c.Config.HistorySource != "adder" {
		return errors.New("native startup requires a local Adder provider")
	}
	if err := config.ValidateChainSource(&c.Config); err != nil {
		return err
	}
	budget, err := c.nativeProofTimeout()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(WithAdmissionClass(ctx, AdmissionStartup), budget)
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
