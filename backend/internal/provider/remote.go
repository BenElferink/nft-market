package provider

import (
	"context"
	"errors"
	"net/http"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Remote is the fixed broker capability surface for API and authorizer roles.
// It intentionally excludes URL requests, arbitrary RPCs and upstream sessions.
type Remote interface {
	LedgerQueries
	AddressQueries
	DatumReader
	Evaluator
	Submitter
	Verify(context.Context, []string) error
	ChainContext(context.Context) (ChainContext, error)
	UTxOs(context.Context, string, string) ([]cardano.UTxO, error)
	RawUTxOs(context.Context, string, string) ([]cardano.UTxO, error)
	ByRef(context.Context, []cardano.Ref) ([]cardano.UTxO, error)
	ByUnit(context.Context, string) ([]cardano.UTxO, error)
	RawByUnit(context.Context, string) ([]cardano.UTxO, error)
	OwnerSnapshot(context.Context, string) ([]cardano.UTxO, error)
	Script(context.Context, string) (*cardano.Script, error)
	HolderSnapshot(context.Context, []cardano.Ref, ...Point) ([]cardano.UTxO, Point, error)
	ExpiredUnspent(context.Context, *cardano.Transaction) (bool, error)
	TransactionMatches(context.Context, string) ([]Match, error)
	CanonicalPoint(context.Context, Point) (bool, error)
}

var ErrRemoteOperation = errors.New("operation unavailable outside private broker")

func remoteFiatRead(method, endpoint, key string, body any, bound int64) bool {
	return method == http.MethodGet && key == "" && body == nil && bound > 0 && bound <= 10000 &&
		(endpoint == "https://api.coingecko.com/api/v3/simple/price?ids=cardano&vs_currencies=usd" ||
			endpoint == "https://api.coinbase.com/v2/exchange-rates?currency=ADA")
}

func (c *Client) TransactionMatches(ctx context.Context, hash string) ([]Match, error) {
	if c.Remote != nil {
		return c.Remote.TransactionMatches(ctx, hash)
	}
	if !cardano.Hash.MatchString(hash) {
		return nil, errors.New("invalid transaction hash")
	}
	return c.Matches(ctx, "*@"+hash, nil)
}

// CanonicalPoint distinguishes a proven noncanonical point from unavailable
// provider evidence, so callers never suspend accounting on a transport failure.
func (c *Client) CanonicalPoint(ctx context.Context, point Point) (bool, error) {
	if c.Remote != nil {
		return c.Remote.CanonicalPoint(ctx, point)
	}
	if point.Slot <= 0 || !cardano.Hash.MatchString(point.Hash) {
		return false, errors.New("invalid chain point")
	}
	s, err := c.Connect(ctx)
	if err != nil {
		return false, err
	}
	defer s.Close()
	r, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{store.Document{"slot": point.Slot, "id": point.Hash}}})
	if err != nil {
		return false, err
	}
	intersection, _ := r["intersection"].(map[string]any)
	return store.Number(intersection, "slot") == point.Slot && store.String(intersection, "id") == point.Hash, nil
}

// RemoteAdmissionClass carries the caller's bounded priority, never a provider
// identity or credential. The broker validates it against the authenticated role.
func RemoteAdmissionClass(ctx context.Context) AdmissionClass { return admissionClass(ctx) }

var _ Remote = (*Client)(nil)
