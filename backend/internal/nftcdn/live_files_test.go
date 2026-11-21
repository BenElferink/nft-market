package nftcdn_test

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
)

// Opt-in network check of the files path through the proxy against public
// preprod test tokens (an audio and a video NFT), signed with the published
// sample key. Never touches mainnet or a real key.
//
//	NFTCDN_LIVE=1 go test ./internal/nftcdn -run LiveFiles -v
func TestLiveFilesThroughProxy(t *testing.T) {
	if os.Getenv("NFTCDN_LIVE") != "1" {
		t.Skip("NFTCDN_LIVE=1 not set")
	}
	signer := nftcdn.ForNetwork("preprod", nil)
	for _, token := range []struct{ name, fingerprint, mime string }{
		{"audio", "asset1fzg8rk7pmgqaypl8kfmwzc9gpqyvl53ludgv2w", "audio/mpeg"},
		{"video", "asset1a2u7q5czpfp4hltxm334z03u9f4t4vdnqsa8xp", "video/mp4"},
	} {
		t.Run(token.name, func(t *testing.T) {
			upstream := signer.SignFingerprint(token.fingerprint, "/files/0", "")
			proxy := &media.AssetProxy{}

			req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/x/files/0", nil)
			req.Header.Set("Range", "bytes=1000-1999")
			w := httptest.NewRecorder()
			proxy.ServeFile(w, req, upstream)
			t.Logf("range: status=%d type=%q range=%q accept=%q len=%d cache=%q csp=%.30q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Content-Range"), w.Header().Get("Accept-Ranges"), w.Body.Len(), w.Header().Get("Cache-Control"), w.Header().Get("Content-Security-Policy"))
			if w.Code != 206 || w.Header().Get("Content-Type") != token.mime || !strings.HasPrefix(w.Header().Get("Content-Range"), "bytes 1000-1999/") || w.Body.Len() != 1000 {
				t.Fatalf("unexpected ranged response %d %v", w.Code, w.Header())
			}

			head := httptest.NewRecorder()
			proxy.ServeFile(head, httptest.NewRequest("HEAD", "https://api.aggro.pro/ipfs/asset/x/files/0", nil), upstream)
			t.Logf("head: status=%d type=%q length=%q accept=%q", head.Code, head.Header().Get("Content-Type"), head.Header().Get("Content-Length"), head.Header().Get("Accept-Ranges"))
			if head.Code != 200 || head.Header().Get("Accept-Ranges") != "bytes" || head.Body.Len() != 0 {
				t.Fatalf("unexpected HEAD %d %v", head.Code, head.Header())
			}
			for _, res := range []*httptest.ResponseRecorder{w, head} {
				for k, v := range res.Header() {
					if blob := strings.ToLower(k + strings.Join(v, ",")); strings.Contains(blob, "nftcdn") || strings.Contains(blob, "tk=") || strings.Contains(blob, "ipfs-path") {
						t.Fatalf("header leak %s", k)
					}
				}
			}
		})
	}
}
