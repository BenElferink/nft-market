package media

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// TestIPFSLivePublicGateway is an explicit operator check. Normal unit and CI
// runs never contact IPFS.
func TestIPFSLivePublicGateway(t *testing.T) {
	if os.Getenv("IPFS_LIVE_TEST") != "true" {
		t.Skip("set IPFS_LIVE_TEST=true to verify the live public gateway")
	}
	var hosts []string
	proxy := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		// Record the fixed public upstream hostname.
		hosts = append(hosts, r.URL.Hostname())
		return http.DefaultTransport.RoundTrip(r)
	})}
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, ipfsRequest(http.MethodGet, ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("live media status = %d; upstream hosts = %v", recorder.Code, hosts)
	}
	if recorder.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("live fixture did not return PNG media; upstream hosts = %v", hosts)
	}
	if recorder.Body.Len() != 27405 {
		t.Fatalf("live PNG bytes = %d, expected 27405; upstream hosts = %v", recorder.Body.Len(), hosts)
	}
	if !bytes.HasPrefix(recorder.Body.Bytes(), []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}) {
		t.Fatal("live fixture lacks a PNG signature")
	}
	if len(hosts) != 1 || hosts[0] != "gateway.pinata.cloud" {
		t.Fatalf("public gateway did not serve the fixture directly; upstream hosts = %v", hosts)
	}
}
