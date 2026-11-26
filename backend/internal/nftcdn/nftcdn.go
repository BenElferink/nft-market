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
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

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

// Variant names exposed by the API route. "still" is the 1024 px variant that
// never animates (banners and other hero art on listing pages); "large" is the
// one sized variant that keeps a GIF animated (the asset page).
var variantSize = map[string]string{"thumb256": "256", "thumb512": "512", "large": "1024", "still": "1024", "original": ""}

// ValidVariant reports whether variant is a served variant name.
func ValidVariant(variant string) bool { _, ok := variantSize[variant]; return ok }

// AssetURL returns the signed upstream URL for a unit and variant. /image?size=N
// is always a still first frame, so thumbnails and "still" use it for every
// asset. Only "large" of a GIF asset uses /preview, which keeps it animated;
// original is always /image.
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
		if gif && variant == "large" {
			path = "/preview"
		}
		query = "size=" + size + "&"
	}
	return s.sign(fp, path, query), true
}

// MaxFileIndex bounds the metadata files index a request may name.
const MaxFileIndex = 255

// ParseFileIndex strictly parses the {k} segment: decimal digits, no sign, no
// leading zeros, at most MaxFileIndex.
func ParseFileIndex(raw string) (int, bool) {
	if raw == "" || len(raw) > 3 || (len(raw) > 1 && raw[0] == '0') {
		return 0, false
	}
	n := 0
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, n <= MaxFileIndex
}

const maxFilePath = 1024

// ValidFilePath validates the escaped remainder after /files/{k}: empty, "/", or
// "/seg/seg[/]". Segments are non-empty, use only URL-safe characters (so the
// signed string is exactly what nftcdn receives), never decode to "." or "..",
// never carry an encoded separator or control character, and never an encoded
// percent (%25), so no second decoder can see a different path.
func ValidFilePath(path string) bool {
	if path == "" {
		return true
	}
	if len(path) > maxFilePath || path[0] != '/' {
		return false
	}
	segments := strings.Split(path[1:], "/")
	for i, segment := range segments {
		if segment == "" {
			if i == len(segments)-1 { // trailing slash
				continue
			}
			return false
		}
		for j := 0; j < len(segment); j++ {
			c := segment[j]
			if c == '%' {
				if j+2 >= len(segment) || !isHex(segment[j+1]) || !isHex(segment[j+2]) {
					return false
				}
				j += 2
				continue
			}
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~!$&'()*+,;=:@", c) >= 0) {
				return false
			}
		}
		// An encoded percent (%25) would let a second decoder see a different
		// path, so it is refused outright; the single decode below is then the
		// full decode.
		if strings.Contains(segment, "%25") {
			return false
		}
		decoded, err := url.PathUnescape(segment)
		if err != nil || decoded == "." || decoded == ".." || !utf8.ValidString(decoded) {
			return false
		}
		for _, c := range decoded {
			if c < 32 || c == 127 || c == '/' || c == '\\' {
				return false
			}
		}
	}
	return true
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// FileURL returns the signed upstream URL for /files/{index}{path}. path must
// satisfy ValidFilePath; the whole sub-path is part of the signed string.
func (s *Signer) FileURL(unit string, index int, path string) (string, bool) {
	fp, ok := Fingerprint(unit)
	if !ok || index < 0 || index > MaxFileIndex || !ValidFilePath(path) {
		return "", false
	}
	return s.sign(fp, "/files/"+strconv.Itoa(index)+path, ""), true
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
