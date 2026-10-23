package provider

import (
	"context"
	"encoding/hex"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

// ReadEvidence exposes only the exact datum preimages already authenticated by
// Datum. The existing provider has no original-block/transaction archive API;
// missing originals remain unavailable rather than being assembled from JSON.
func (c *Client) ReadEvidence(ctx context.Context, key evidence.Key) (evidence.Payload, error) {
	if err := key.Validate(); err != nil {
		return evidence.Payload{}, err
	}
	if key.Network != c.Config.Public.Network {
		return evidence.Payload{}, errors.New("evidence network mismatch")
	}
	if key.Kind != evidence.Datum {
		return evidence.Payload{}, evidence.ErrUnavailable
	}
	raw, err := c.Datum(ctx, key.Hash)
	if errors.Is(err, ErrDatumUnavailable) {
		return evidence.Payload{}, evidence.ErrUnavailable
	}
	if err != nil {
		return evidence.Payload{}, err
	}
	b, err := hex.DecodeString(raw)
	if err != nil {
		return evidence.Payload{}, err
	}
	return evidence.Capture(key, b, evidence.Provenance{Source: "validated-datum-provider"})
}
