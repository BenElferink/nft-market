package nftcdn_test

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
)

// Opt-in network check against nftcdn's public preprod sample asset, signed
// with the published sample key. Never touches mainnet or a real key.
//
//	NFTCDN_LIVE=1 go test ./internal/nftcdn -run Live -v
func TestLivePreprodSampleThroughProxy(t *testing.T) {
	if os.Getenv("NFTCDN_LIVE") != "1" {
		t.Skip("NFTCDN_LIVE=1 not set")
	}
	signer := nftcdn.ForNetwork("preprod", nil)
	const sample = "asset1cpfcfxay6s73xez8srvhf0pydtd9yqs8hyfawv"
	req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/x/thumb256", nil)
	w := httptest.NewRecorder()
	(&media.AssetProxy{}).Serve(w, req, signer.SignFingerprint(sample, "/image", "size=256&"))
	body := w.Body.Bytes()
	t.Logf("status=%d content-type=%q length=%d cache=%q", w.Code, w.Header().Get("Content-Type"), len(body), w.Header().Get("Cache-Control"))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || len(body) < 12 || string(body[:4]) != "RIFF" || string(body[8:12]) != "WEBP" {
		t.Fatalf("unexpected response %d %v", w.Code, w.Header())
	}
	for k, v := range w.Header() {
		if blob := strings.ToLower(k + strings.Join(v, ",")); strings.Contains(blob, "nftcdn") || strings.Contains(blob, "tk=") {
			t.Fatalf("header leak %s", k)
		}
	}
}
