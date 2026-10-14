package provider

import (
	"context"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOgmiosHandshakeStatusIsUsefulAndSecretSafe(t *testing.T) {
	for _, status := range []int{400, 401, 403, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, "private upstream response with secret")
			}))
			defer server.Close()
			c := New(config.Config{OgmiosURL: server.URL + "/credential?key=secret", OgmiosKey: "secret"})
			session, err := c.Connect(WithPublicBudget(context.Background()))
			var got HTTPError
			if session != nil || !errors.As(err, &got) || got.Status != status {
				t.Fatal(session, err)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), server.URL) || c.publicBudget.active.Load() != 0 {
				t.Fatal("unsafe handshake diagnostic or leaked admission", err)
			}
		})
	}
}
