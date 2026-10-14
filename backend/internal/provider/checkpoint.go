package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

var ErrCheckpointChanged = errors.New("Kupo checkpoint changed during live-set read")

var ErrIndexBehind = errors.New("Kupo indexed checkpoint is behind the requested range")

// IndexedTip is deliberately fresh: the cached network identity proof is not a
// freshness guarantee. Only a checkpoint authenticated against Ogmios may bound
// a durable cursor. Old venue outputs prove identity, not indexed progress.
func (c *Client) IndexedTip(ctx context.Context, addresses []string) (int64, error) {
	point, err := c.IndexedPoint(ctx, addresses)
	return point.Slot, err
}

func (c *Client) IndexedPoint(ctx context.Context, addresses []string) (Point, error) {
	var points []Point
	err := c.Request(ctx, "GET", HTTPURL(c.Config.KupoURL)+"/checkpoints", c.Config.KupoKey, nil, &points, 128000)
	if err == nil && len(points) > 0 {
		point := points[0]
		for _, p := range points {
			if p.Slot > point.Slot {
				point = p
			}
		}
		if err = c.authenticatePoint(ctx, point); err != nil {
			return Point{}, err
		}
		return point, nil
	}
	var he HTTPError
	if err != nil && (!errors.As(err, &he) || he.Status != 404) {
		return Point{}, err
	}
	tip, err := c.Tip(ctx)
	if err != nil {
		return Point{}, err
	}
	for _, address := range addresses[:min(3, len(addresses))] {
		var headers http.Header
		_, err = c.matches(ctx, address, url.Values{"created_after": {strconv.FormatInt(max(1, tip-1), 10)}, "created_before": {strconv.FormatInt(tip, 10)}}, &headers)
		if err != nil {
			return Point{}, err
		}
		if point, ok := matchCheckpoint(headers); ok {
			if err = c.authenticatePoint(ctx, point); err != nil {
				return Point{}, err
			}
			return point, nil
		}
	}
	return Point{}, errors.New("fresh Kupo checkpoint unavailable")
}

// MatchesThrough checks the checkpoint of the actual response, closing the gap
// between choosing a window and reading it if Kupo restarts or rolls back.
func (c *Client) MatchesThrough(ctx context.Context, pattern string, query url.Values, through int64) ([]Match, error) {
	var headers http.Header
	rows, err := c.matches(ctx, pattern, query, &headers)
	if err != nil {
		return nil, err
	}
	point, ok := matchCheckpoint(headers)
	if !ok || point.Slot < through {
		return nil, ErrIndexBehind
	}
	if err = c.authenticatePoint(ctx, point); err != nil {
		return nil, err
	}
	return rows, nil
}

// MatchesAt requires a single consistent live-set snapshot. A newer checkpoint
// is unsafe for an unspent query partitioned by the old creation-slot ceiling.
func (c *Client) MatchesAt(ctx context.Context, pattern string, query url.Values, expected Point) ([]Match, error) {
	var headers http.Header
	rows, err := c.matches(ctx, pattern, query, &headers)
	if err != nil {
		return nil, err
	}
	point, ok := matchCheckpoint(headers)
	if !ok || point.Slot != expected.Slot || !strings.EqualFold(point.Hash, expected.Hash) {
		return nil, ErrCheckpointChanged
	}
	if err = c.authenticatePoint(ctx, point); err != nil {
		return nil, err
	}
	return rows, nil
}

func (c *Client) authenticatePoint(ctx context.Context, point Point) error {
	if point.Slot <= 0 || !cardano.Hash.MatchString(point.Hash) {
		return errors.New("invalid Kupo checkpoint")
	}
	s, err := c.Connect(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	r, err := s.Call(ctx, "findIntersection", map[string]any{"points": []any{map[string]any{"slot": point.Slot, "id": point.Hash}}})
	if err != nil {
		return err
	}
	p, ok := r["intersection"].(map[string]any)
	if !ok || store.Number(p, "slot") != point.Slot || store.String(p, "id") != point.Hash {
		return fmt.Errorf("Kupo checkpoint does not intersect the configured network")
	}
	return nil
}

func matchCheckpoint(headers http.Header) (Point, bool) {
	slots, tags := headers.Values("X-Most-Recent-Checkpoint"), headers.Values("ETag")
	if len(slots) != 1 || len(tags) != 1 || len(slots[0]) == 0 || len(slots[0]) > 16 {
		return Point{}, false
	}
	for _, digit := range slots[0] {
		if digit < '0' || digit > '9' {
			return Point{}, false
		}
	}
	slot, err := strconv.ParseInt(slots[0], 10, 64)
	if err != nil || slot <= 0 {
		return Point{}, false
	}
	hash := tags[0]
	if len(hash) == 66 && hash[0] == '"' && hash[65] == '"' {
		hash = hash[1:65]
	}
	if !cardano.Hash.MatchString(hash) {
		return Point{}, false
	}
	return Point{Slot: slot, Hash: strings.ToLower(hash)}, true
}
