package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestKoiosTokenCoversOperationsAndStaysOffOtherProviders(t *testing.T) {
	for _, token := range []string{"", "private-koios-token"} {
		c := New(config.Config{KoiosURL: "https://koios.fixture/api/v1", KoiosKey: token, KupoURL: "https://kupo.fixture", KupoKey: "private-kupo"})
		var paths []string
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			paths = append(paths, r.URL.Path)
			if r.URL.Host == "koios.fixture" {
				want := ""
				if token != "" {
					want = "Bearer " + token
				}
				if r.Method != "POST" || r.Header.Get("Authorization") != want || r.Header.Get("dmtr-api-key") != "" || r.Header.Get("project_id") != "" {
					t.Fatal("wrong Koios authentication")
				}
			} else if r.Header.Get("Authorization") != "" || r.Header.Get("dmtr-api-key") != "private-kupo" {
				t.Fatal("cross-provider token leak")
			}
			return fixtureHTTP(200, `[]`), nil
		})
		var rows []any
		for _, op := range []string{"datum_info", "asset_info", "script_info"} {
			if err := c.Koios(context.Background(), op, map[string]any{}, &rows, 1024); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Request(context.Background(), "GET", "https://kupo.fixture/datums/hash", c.Config.KupoKey, nil, &rows, 1024); err != nil {
			t.Fatal(err)
		}
		if err := c.Koios(context.Background(), "https://other.example/", nil, &rows, 1024); err == nil || len(paths) != 4 {
			t.Fatal("unsupported destination accepted")
		}
	}
}

func TestKoiosTokenNeverFollowsRedirect(t *testing.T) {
	var escaped atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { escaped.Add(1) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-koios-token" {
			t.Error("token absent at configured source")
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	c := New(config.Config{KoiosURL: source.URL, KoiosKey: "private-koios-token"})
	var rows []any
	if err := c.Koios(context.Background(), "datum_info", map[string]any{}, &rows, 1024); err == nil {
		t.Fatal("redirect accepted")
	}
	if escaped.Load() != 0 {
		t.Fatal("redirect destination contacted")
	}
}

func TestDatumFallbackUsesKoiosTokenAndAuthenticatesPreimage(t *testing.T) {
	hash, datum := datumFixture()
	c := New(config.Config{KupoURL: "https://kupo.fixture", KoiosURL: "https://koios.fixture/api/v1", KoiosKey: "private-koios-token"})
	c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "kupo.fixture" {
			if r.Header.Get("Authorization") != "" {
				t.Fatal("token leaked to Kupo")
			}
			return fixtureHTTP(200, `null`), nil
		}
		if r.Header.Get("Authorization") != "Bearer private-koios-token" {
			t.Fatal("datum fallback unauthenticated")
		}
		return fixtureHTTP(200, `[{"datum_hash":"`+hash+`","bytes":"`+datum+`"}]`), nil
	})
	got, err := c.Datum(context.Background(), hash)
	if err != nil || got != datum {
		t.Fatalf("datum fallback failed: %v", err)
	}
}
