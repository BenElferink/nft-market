package feeauthorizer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"golang.org/x/oauth2/google"
)

// KMSSigner pins both immutable key version and public identity. EC_SIGN_ED25519
// signs the raw Cardano body hash via data, never digest or Ed25519ph.
type KMSSigner struct {
	resource string
	public   ed25519.PublicKey
	client   *http.Client
}

var kmsVersion = regexp.MustCompile(`^projects/[a-z][a-z0-9-]{4,62}/locations/[a-z0-9-]+/keyRings/[A-Za-z0-9_-]+/cryptoKeys/[A-Za-z0-9_-]+/cryptoKeyVersions/[1-9][0-9]*$`)

func NewKMSSigner(ctx context.Context, resource, pinnedHash string) (*KMSSigner, error) {
	if !kmsVersion.MatchString(resource) || !cardano.Policy.MatchString(pinnedHash) {
		return nil, errors.New("immutable KMS key version and release authorization key are required")
	}
	c, e := google.DefaultClient(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if e != nil {
		return nil, e
	}
	c.Timeout = 20 * time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	k := &KMSSigner{resource: resource, client: c}
	r, e := http.NewRequestWithContext(ctx, "GET", "https://cloudkms.googleapis.com/v1/"+resource+"/publicKey", nil)
	if e != nil {
		return nil, e
	}
	raw, e := k.request(r)
	if e != nil {
		return nil, e
	}
	var reply struct {
		PEM       string `json:"pem"`
		Algorithm string `json:"algorithm"`
		Name      string `json:"name"`
		CRC       string `json:"pemCrc32c"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Algorithm != "EC_SIGN_ED25519" || reply.Name != resource {
		return nil, errors.New("KMS algorithm/version differs from pinned PureEd25519 identity")
	}
	checksum, e := strconv.ParseUint(reply.CRC, 10, 32)
	if e != nil || uint32(checksum) != crc32.Checksum([]byte(reply.PEM), crc32.MakeTable(crc32.Castagnoli)) {
		return nil, errors.New("KMS public key integrity failure")
	}
	block, rest := pem.Decode([]byte(reply.PEM))
	if block == nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("invalid KMS public key encoding")
	}
	parsed, e := x509.ParsePKIXPublicKey(block.Bytes)
	if e != nil {
		return nil, e
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok || cardano.KeyHash(pub) != pinnedHash {
		return nil, errors.New("KMS public key differs from release authorizer")
	}
	k.public = pub
	return k, nil
}
func (k *KMSSigner) KeyHash() string { return cardano.KeyHash(k.public) }
func (k *KMSSigner) request(r *http.Request) ([]byte, error) {
	response, e := k.client.Do(r)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(response.Body, 32769))
	if e != nil || len(raw) > 32768 {
		return nil, errors.New("invalid KMS response")
	}
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("KMS request failed (%d)", response.StatusCode)
	}
	return raw, nil
}
func (k *KMSSigner) Sign(ctx context.Context, bodyHash []byte) ([]byte, []byte, error) {
	if len(bodyHash) != 32 || len(k.public) != 32 {
		return nil, nil, errors.New("invalid Cardano body hash")
	}
	crc := crc32.Checksum(bodyHash, crc32.MakeTable(crc32.Castagnoli))
	payload, _ := json.Marshal(map[string]any{"data": base64.StdEncoding.EncodeToString(bodyHash), "dataCrc32c": strconv.FormatUint(uint64(crc), 10)})
	r, e := http.NewRequestWithContext(ctx, "POST", "https://cloudkms.googleapis.com/v1/"+k.resource+":asymmetricSign", bytes.NewReader(payload))
	if e != nil {
		return nil, nil, e
	}
	r.Header.Set("Content-Type", "application/json")
	raw, e := k.request(r)
	if e != nil {
		return nil, nil, e
	}
	var reply struct {
		Name      string `json:"name"`
		Signature string `json:"signature"`
		CRC       string `json:"signatureCrc32c"`
		Verified  bool   `json:"verifiedDataCrc32c"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Name != k.resource || !reply.Verified {
		return nil, nil, errors.New("KMS did not verify raw body hash integrity")
	}
	sig, e := base64.StdEncoding.DecodeString(reply.Signature)
	if e != nil {
		return nil, nil, e
	}
	checksum, e := strconv.ParseUint(reply.CRC, 10, 32)
	if e != nil || uint32(checksum) != crc32.Checksum(sig, crc32.MakeTable(crc32.Castagnoli)) || !ed25519.Verify(k.public, bodyHash, sig) {
		return nil, nil, errors.New("KMS signature integrity/identity verification failed for body " + hex.EncodeToString(bodyHash))
	}
	return append([]byte(nil), k.public...), sig, nil
}
