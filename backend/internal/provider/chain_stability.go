package provider

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

var ErrChainStabilityUnavailable = errors.New("native candidate stability proof unavailable")
var ErrChainCandidateChanged = errors.New("uncommitted native candidate no longer intersects")

func stabilityUnavailable(cause error) error {
	delay, ok := AdmissionRetryDelay(cause)
	if !ok {
		delay = 30 * time.Second
	}
	// Do not unwrap source-unavailable or arbitrary upstream errors: callers
	// must defer this uncommitted batch, not enter the ingestion fallback path.
	return errors.Join(ErrChainStabilityUnavailable, AdmissionError{RetryAfter: delay})
}

func chainProofPoint(value any) (Point, bool) {
	m, ok := value.(map[string]any)
	if !ok {
		return Point{}, false
	}
	n, ok := m["slot"].(json.Number)
	if !ok {
		return Point{}, false
	}
	slot, err := n.Int64()
	hash, ok := m["id"].(string)
	return Point{Slot: slot, Hash: hash}, err == nil && slot >= 0 && ok && cardano.Hash.MatchString(hash)
}

// VerifyChainStability authenticates one uncommitted ordinary endpoint and the
// independent node head on the same socket. Call only after closing the native
// source; the returned head must never replace a FollowTip action's own Tip.
// SQL queue waiting has a separate budget from the at-most-eight-second granted
// session. Both remain shortened by the caller; unadmitted I/O keeps an
// eight-second total bound.
// Checked admission cleanup has its own existing bounded cleanup contexts.
func (c *Client) VerifyChainStability(ctx context.Context, point Point) (tip Point, err error) {
	if point.Slot < 0 || !cardano.Hash.MatchString(point.Hash) || c.Config.Public.NetworkMagic == 0 {
		return Point{}, ErrChainSourceEvidence
	}
	budget, err := c.nativeProofTimeout()
	if err != nil {
		return Point{}, stabilityUnavailable(err)
	}
	ctx, cancel := context.WithTimeout(WithAdmissionClass(ctx, AdmissionIngestion), budget)
	defer cancel()
	if ctx.Err() != nil {
		return Point{}, stabilityUnavailable(ctx.Err())
	}
	s, err := c.Connect(ctx)
	if err != nil {
		return Point{}, stabilityUnavailable(err)
	}
	defer func() {
		s.Close()
		// Session.Close invokes release, but its historical API has no error
		// return. Close is idempotent; inspect the retained admission result.
		if closeErr := s.lease.Close(); closeErr != nil {
			tip = Point{}
			err = errors.Join(err, stabilityUnavailable(closeErr))
		}
	}()
	genesis, err := s.Call(ctx, "queryNetwork/genesisConfiguration", store.Document{"era": "shelley"})
	if err != nil {
		return Point{}, stabilityUnavailable(err)
	}
	n, ok := genesis["networkMagic"].(json.Number)
	magic, parseErr := n.Int64()
	if !ok || parseErr != nil || magic != int64(c.Config.Public.NetworkMagic) {
		return Point{}, ErrChainSourceEvidence
	}
	r, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{store.Document{"slot": point.Slot, "id": point.Hash}}})
	if err != nil {
		return Point{}, stabilityUnavailable(err)
	}
	intersection, valid := chainProofPoint(r["intersection"])
	if !valid {
		if r["intersection"] == "origin" {
			return Point{}, errors.Join(ErrChainCandidateChanged, AdmissionError{RetryAfter: 30 * time.Second})
		}
		return Point{}, ErrChainSourceEvidence
	}
	if intersection != point {
		return Point{}, errors.Join(ErrChainCandidateChanged, AdmissionError{RetryAfter: 30 * time.Second})
	}
	tip, valid = chainProofPoint(r["tip"])
	if !valid || tip.Slot < point.Slot || (tip.Slot == point.Slot) != (tip.Hash == point.Hash) {
		return Point{}, ErrChainSourceEvidence
	}
	return tip, nil
}
