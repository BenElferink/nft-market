package broker

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

func (f *fixtureProvider) OwnerSnapshot(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	f.observe(ctx)
	return f.rows, f.err
}
func TestOwnerSnapshotNamedOperationIsAPIOnlyAndBounded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		role   serviceauth.Role
		body   string
		status int
		calls  int
	}{{"api", serviceauth.API, `{"unit":"` + strings.Repeat("a", 56) + `01"}`, 200, 1}, {"authorizer", serviceauth.Authorizer, `{"unit":"` + strings.Repeat("a", 56) + `01"}`, 403, 0}, {"invalid", serviceauth.API, `{"unit":"invalid"}`, 400, 0}, {"arbitrary", serviceauth.API, `{"unit":"` + strings.Repeat("a", 56) + `01","url":"https://unapproved.invalid"}`, 400, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fixtureProvider{}
			s := &Server{Provider: p, Network: "mainnet"}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, request(tc.role, "owner-snapshot", tc.body))
			if w.Code != tc.status || p.calls != tc.calls {
				t.Fatal(w.Code, p.calls)
			}
		})
	}
}
