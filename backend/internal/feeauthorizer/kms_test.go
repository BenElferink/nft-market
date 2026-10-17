package feeauthorizer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestKMSUsesRawBodyHashAndPinnedIdentityIntegrity(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{19}, 32))
	pub := key.Public().(ed25519.PublicKey)
	hash := bytes.Repeat([]byte{42}, 32)
	resource := "projects/aggro-test/locations/global/keyRings/fees/cryptoKeys/authorizer/cryptoKeyVersions/1"
	for _, mode := range []string{"valid", "wrong-name", "wrong-crc", "unverified-data", "wrong-signature", "mutated-hash"} {
		t.Run(mode, func(t *testing.T) {
			signer := &KMSSigner{resource: resource, public: pub, client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://cloudkms.googleapis.com/v1/"+resource+":asymmetricSign" {
					t.Fatalf("wrong endpoint %s", r.URL)
				}
				var b map[string]any
				json.NewDecoder(r.Body).Decode(&b)
				if _, ok := b["digest"]; ok {
					t.Fatal("prehashed KMS signing is forbidden")
				}
				raw, _ := base64.StdEncoding.DecodeString(b["data"].(string))
				if !bytes.Equal(raw, hash) {
					t.Fatal("not raw 32-byte Cardano hash")
				}
				if b["dataCrc32c"] != strconv.FormatUint(uint64(crc32.Checksum(hash, crc32.MakeTable(crc32.Castagnoli))), 10) {
					t.Fatal("incorrect raw data checksum")
				}
				signedHash := raw
				if mode == "mutated-hash" {
					signedHash = bytes.Repeat([]byte{43}, 32)
				}
				sig := ed25519.Sign(key, signedHash)
				if mode == "wrong-signature" {
					sig[0] ^= 1
				}
				name := resource
				if mode == "wrong-name" {
					name += "2"
				}
				checksum := crc32.Checksum(sig, crc32.MakeTable(crc32.Castagnoli))
				if mode == "wrong-crc" {
					checksum++
				}
				response, _ := json.Marshal(map[string]any{"name": name, "signature": base64.StdEncoding.EncodeToString(sig), "signatureCrc32c": strconv.FormatUint(uint64(checksum), 10), "verifiedDataCrc32c": mode != "unverified-data"})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(response)), Header: http.Header{}}, nil
			})}}
			got, signature, e := signer.Sign(context.Background(), hash)
			if mode == "valid" {
				if e != nil || cardano.KeyHash(got) != signer.KeyHash() || !ed25519.Verify(pub, hash, signature) {
					t.Fatalf("invalid authorization %v", e)
				}
			} else if e == nil {
				t.Fatal("unsafe KMS response accepted")
			}
		})
	}
}
func TestPrivateAuthorizerRejectsUnauthenticatedAndArbitrarySigning(t *testing.T) {
	s := &Server{}
	h := s.Handler()
	for _, path := range []string{"/loyalty/challenge", "/loyalty/quote", "/loyalty/holder/verify", "/transactions/submit", "/registry/submit"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{}`)))
		if w.Code != 403 {
			t.Fatalf("%s status %d", path, w.Code)
		}
	}
	for _, path := range []string{"/sign", "/sign-hash", "/kms/sign", "/authorize"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{"hash":"anything"}`)))
		if w.Code != 404 {
			t.Fatalf("arbitrary signing endpoint exists %s", path)
		}
	}
}
func TestClientAllowlistAndBoundedResponses(t *testing.T) {
	calls := 0
	c := &Client{origin: "https://private.example", http: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"quote"}`)), Header: http.Header{}}, nil
	})}}
	if _, e := c.Call(context.Background(), "/sign-hash", map[string]string{"hash": "x"}); e == nil || calls != 0 {
		t.Fatal("private arbitrary path forwarded")
	}
	if _, e := c.Call(context.Background(), "/loyalty/quote", map[string]string{"operation": "list"}); e != nil || calls != 1 {
		t.Fatalf("named request failed %v", e)
	}
}
