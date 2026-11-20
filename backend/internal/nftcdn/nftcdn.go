// Package nftcdn builds HMAC-signed nftcdn.io image URLs for the API's
// server-side image proxy. A signed URL is a credential: callers must never
// return it, log it or include it in an error.
package nftcdn

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/btcsuite/btcd/btcutil/bech32"
	"golang.org/x/crypto/blake2b"
)

// preprodPublicSampleKey is nftcdn's PUBLISHED sample key for the preprod network
// (nftcdn_hmac.js). It is public by design and protects nothing.
const preprodPublicSampleKey = "7FoxfBgV2k+RSz6UUts3/fG1edG7oIGXxdtIVCdalaI="

// KeyLength is the decoded HMAC key size.
const KeyLength = 32

const redacted = "[redacted]"

// secretBytes never prints, formats or marshals its contents.
type secretBytes []byte

// Key is key material that redacts itself in every textual form.
type Key = secretBytes

func (secretBytes) String() string               { return redacted }
func (secretBytes) GoString() string             { return redacted }
func (secretBytes) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (secretBytes) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }
func (secretBytes) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (secretBytes) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte(redacted)) }

// DecodeKey strictly decodes a standard-base64 32-byte key. The error is
// constant and never includes the value.
func DecodeKey(raw string) (Key, error) {
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) != KeyLength || base64.StdEncoding.EncodeToString(b) != raw {
		return nil, errInvalidKey
	}
	return secretBytes(b), nil
}

type constError string

func (e constError) Error() string { return string(e) }

const errInvalidKey = constError("NFTCDN_KEY is invalid")

// Signer produces upstream URLs for one network.
type Signer struct {
	suffix string // e.g. "aggro.nftcdn.io"
	key    *keyBox
}

// keyBox keeps the key behind a pointer, so reflection-based printing of a
// Signer value (which cannot call methods on unexported fields) shows only an address.
type keyBox struct{ b secretBytes }

// Value receivers cover Signer values, pointers and embedding structs.
func (Signer) String() string               { return "nftcdn.Signer" }
func (Signer) GoString() string             { return "nftcdn.Signer" }
func (Signer) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte("nftcdn.Signer")) }
func (Signer) LogValue() slog.Value         { return slog.StringValue("nftcdn.Signer") }
func (Signer) MarshalJSON() ([]byte, error) { return json.Marshal("nftcdn.Signer") }
func (keyBox) String() string               { return redacted }
func (keyBox) GoString() string             { return redacted }
func (keyBox) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte(redacted)) }

// ForNetwork derives the signer from the network: mainnet needs the account
// key (nil Signer when absent, meaning the feature is off), preprod uses the
// public sample key, preview is unsigned.
func ForNetwork(network string, mainnetKey Key) *Signer {
	switch network {
	case "mainnet":
		if len(mainnetKey) != KeyLength {
			return nil
		}
		return newSigner("aggro.nftcdn.io", mainnetKey)
	case "preprod":
		key, err := DecodeKey(preprodPublicSampleKey)
		if err != nil {
			return nil
		}
		return newSigner("preprod.nftcdn.io", key)
	case "preview":
		return newSigner("preview.nftcdn.io", nil)
	}
	return nil
}

func newSigner(suffix string, key secretBytes) *Signer {
	s := &Signer{suffix: suffix}
	if key != nil {
		s.key = &keyBox{b: key}
	}
	return s
}

// Variant names exposed by the API route.
var variantSize = map[string]string{"thumb256": "256", "thumb512": "512", "large": "1024", "original": ""}

// ValidVariant reports whether variant is a served variant name.
func ValidVariant(variant string) bool { _, ok := variantSize[variant]; return ok }

// AssetURL returns the signed upstream URL for a unit and variant. GIF assets
// use the preview endpoint for the sized variants; original is always /image.
func (s *Signer) AssetURL(unit, variant string, gif bool) (string, bool) {
	size, ok := variantSize[variant]
	if !ok {
		return "", false
	}
	fp, ok := Fingerprint(unit)
	if !ok {
		return "", false
	}
	path, query := "/image", ""
	if size != "" {
		if gif {
			path = "/preview"
		}
		query = "size=" + size + "&"
	}
	return s.sign(fp, path, query), true
}

// sign mirrors nftcdn's reference signer: the MAC covers the full URL with an
// empty tk, in final parameter order. query is "" or ends in "&".
func (s *Signer) sign(fingerprint, path, query string) string {
	base := "https://" + fingerprint + "." + s.suffix + path
	if s.key == nil {
		if query == "" {
			return base
		}
		return base + "?" + strings.TrimSuffix(query, "&")
	}
	unsigned := base + "?" + query + "tk="
	mac := hmac.New(sha256.New, s.key.b)
	mac.Write([]byte(unsigned))
	return unsigned + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Fingerprint is the CIP-14 asset fingerprint of a policy+name hex unit.
// CIP-68 reference tokens (000643b0) are rejected: nftcdn serves the user token.
func Fingerprint(unit string) (string, bool) {
	if len(unit) < 56 || len(unit) > 120 || len(unit)%2 != 0 {
		return "", false
	}
	raw, err := hex.DecodeString(unit)
	if err != nil || strings.HasPrefix(strings.ToLower(unit[56:]), "000643b0") {
		return "", false
	}
	h, err := blake2b.New(20, nil)
	if err != nil {
		return "", false
	}
	h.Write(raw)
	words, err := bech32.ConvertBits(h.Sum(nil), 8, 5, true)
	if err != nil {
		return "", false
	}
	fp, err := bech32.Encode("asset", words)
	return fp, err == nil
}
