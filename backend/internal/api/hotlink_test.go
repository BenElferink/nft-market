package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestHotlinkGuardMatrix(t *testing.T) {
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	ipfs := Server{
		Config: config.Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true, "http://localhost:3000": true}},
		IPFS: &media.IPFSProxy{Transport: assetTransport(func(*http.Request) (*http.Response, error) {
			return assetPNG(200, "pixels"), nil
		})},
	}
	routes := map[string]func(map[string]string) *httptest.ResponseRecorder{
		"asset": func(headers map[string]string) *httptest.ResponseRecorder {
			return h.get("/ipfs/asset/"+assetTestUnit+"/original", headers)
		},
		"ipfs": func(headers map[string]string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/"+cid, nil)
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			ipfs.Handler().ServeHTTP(w, req)
			return w
		},
	}
	cases := []struct {
		name    string
		headers map[string]string
		blocked bool
	}{
		{"no fetch metadata (curl, crawler)", nil, false},
		{"no fetch metadata with foreign referer", map[string]string{"Referer": "https://evil.example/page"}, false},
		{"same-origin", map[string]string{"Sec-Fetch-Site": "same-origin"}, false},
		{"same-site", map[string]string{"Sec-Fetch-Site": "same-site", "Referer": "https://evil.example/"}, false},
		{"none (address bar)", map[string]string{"Sec-Fetch-Site": "none"}, false},
		{"cross-site from storefront", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "https://aggro.pro/"}, false},
		{"cross-site from storefront with path", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "https://aggro.pro/asset/x?y=1"}, false},
		{"cross-site from CORS allowlist", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "http://localhost:3000/"}, false},
		{"cross-site from Vercel preview", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "https://nft-market-abc123-yulegent.vercel.app/"}, false},
		{"cross-site foreign referer", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "https://evil.example/"}, true},
		{"cross-site lookalike host", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "https://aggro.pro.evil.example/"}, true},
		{"cross-site userinfo trick", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "https://aggro.pro@evil.example/"}, true},
		{"cross-site http downgrade of storefront", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "http://aggro.pro/"}, true},
		{"cross-site missing referer", map[string]string{"Sec-Fetch-Site": "cross-site"}, true},
		{"cross-site unparseable referer", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "://%zz"}, true},
		{"cross-site relative referer", map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "/page"}, true},
	}
	for route, serve := range routes {
		for _, tc := range cases {
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				w := serve(tc.headers)
				if tc.blocked {
					if w.Code != 403 || w.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("want 403 no-store, got %d %v", w.Code, w.Header())
					}
					return
				}
				if w.Code != 200 || strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
					t.Fatalf("want 200, got %d %v", w.Code, w.Header())
				}
			})
		}
	}
	// A blocked request reaches neither the catalogue nor the upstream.
	before := h.calls.Load()
	routes["asset"](map[string]string{"Sec-Fetch-Site": "cross-site"})
	if h.calls.Load() != before {
		t.Error("blocked request reached the upstream")
	}
}
