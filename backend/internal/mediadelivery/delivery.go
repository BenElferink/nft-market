// Package mediadelivery signs bounded IPFS identities for the image edge service.
// It never fetches, pins or stores media, and preserves all original references.
package mediadelivery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Delivery struct {
	Small string `json:"small"`
	Large string `json:"large"`
}

type Signer struct {
	Origin   string
	KeyID    string
	Key      []byte
	Gateways []string
}

type payload struct {
	Version int    `json:"v"`
	KeyID   string `json:"kid"`
	Expires int64  `json:"exp"`
	CID     string `json:"cid"`
	Path    string `json:"path"`
}

func (s Signer) Describe(raw string, now time.Time) *Delivery {
	if s.Origin == "" || s.KeyID == "" || len(s.Key) < 32 {
		return nil
	}
	cid, path, ok := Parse(raw, s.Gateways...)
	if !ok {
		return nil
	}
	p := payload{1, s.KeyID, now.UTC().Truncate(24 * time.Hour).Add(30 * 24 * time.Hour).Unix(), cid, path}
	b, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	mac := hmac.New(sha256.New, s.Key)
	mac.Write(b)
	token := base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	base := s.Origin + "/v1/image?token=" + token + "&preset="
	return &Delivery{base + "small", base + "large"}
}

// Parse accepts only immutable IPFS identities. Gateway URLs must expose an
// unambiguous /ipfs/ path or CID.ipfs host; no URL origin is signed or fetched.
func Parse(raw string, gateways ...string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || strings.ContainsAny(raw, "\\#") {
		return "", "", false
	}
	for _, r := range raw {
		if unicode.IsControl(r) || r == ' ' {
			return "", "", false
		}
	}
	lower := strings.ToLower(raw)
	content := raw
	switch {
	case strings.HasPrefix(lower, "ipfs://ipfs/"):
		content = raw[12:]
	case strings.HasPrefix(lower, "ipfs://"):
		content = raw[7:]
	case strings.HasPrefix(lower, "ipfs/"):
		content = raw[5:]
	case strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://"):
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Hostname() == "" || u.Port() != "" || u.Fragment != "" || u.ForceQuery && u.RawQuery == "" {
			return "", "", false
		}
		authorityEnd := strings.Index(raw, "://") + 3
		pathStart := strings.IndexAny(raw[authorityEnd:], "/?")
		path := ""
		if pathStart >= 0 {
			path = raw[authorityEnd+pathStart:]
			path, _, _ = strings.Cut(path, "?")
		}
		known := map[string]bool{"ipfs.io": true, "dweb.link": true, "nftstorage.link": true, "cloudflare-ipfs.com": true, "w3s.link": true, "gateway.pinata.cloud": true}
		for _, base := range gateways {
			if g, err := url.Parse(base); err == nil {
				known[strings.ToLower(g.Hostname())] = true
			}
		}
		if known[strings.ToLower(u.Hostname())] && strings.HasPrefix(path, "/ipfs/") {
			content = path[6:]
		} else if cid, base, found := strings.Cut(strings.ToLower(u.Hostname()), ".ipfs."); found && known[strings.ToLower(base)] {
			content = cid + path
		} else {
			return "", "", false
		}
		if u.RawQuery != "" {
			content += "?" + u.RawQuery
		}
	}
	if body, query, has := strings.Cut(content, "?"); has {
		values, err := url.ParseQuery(query)
		if err != nil || len(values) != 1 || len(values["filename"]) != 1 || values.Get("filename") == "" || !utf8.ValidString(values.Get("filename")) {
			return "", "", false
		}
		content = body
	}
	cid, tail, found := strings.Cut(content, "/")
	path := ""
	if found {
		path = "/" + tail
	}
	if !ValidCID(cid) || !validPath(path) {
		return "", "", false
	}
	return cid, path, true
}

func validPath(path string) bool {
	if path == "" {
		return true
	}
	if len(path) > 2048 || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#\\") {
		return false
	}
	for _, r := range path {
		if r <= 32 || r > 126 {
			return false
		}
	}
	for _, segment := range strings.Split(path[1:], "/") {
		if segment == "" {
			return false
		}
		decoded := segment
		for round := 0; round < 5; round++ {
			if decoded == "." || decoded == ".." || strings.ContainsAny(decoded, "/\\") || !utf8.ValidString(decoded) {
				return false
			}
			for _, r := range decoded {
				if unicode.IsControl(r) {
					return false
				}
			}
			if !strings.Contains(decoded, "%") {
				break
			}
			next, err := url.PathUnescape(decoded)
			if err != nil || round == 4 {
				return false
			}
			decoded = next
		}
	}
	return true
}

func ValidCID(cid string) bool {
	if len(cid) > 256 {
		return false
	}
	if strings.HasPrefix(cid, "Qm") {
		if len(cid) != 46 {
			return false
		}
		alphabet := "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
		n := new(big.Int)
		for _, r := range cid {
			i := strings.IndexRune(alphabet, r)
			if i < 0 {
				return false
			}
			n.Mul(n, big.NewInt(58))
			n.Add(n, big.NewInt(int64(i)))
		}
		b := n.Bytes()
		return len(b) == 34 && b[0] == 0x12 && b[1] == 0x20
	}
	if !strings.HasPrefix(cid, "b") || cid != strings.ToLower(cid) {
		return false
	}
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(cid[1:]))
	if err != nil || "b"+strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)) != cid {
		return false
	}
	read := func() (uint64, bool) {
		value, n := binary.Uvarint(b)
		if n <= 0 || value > 9007199254740991 || n != binary.PutUvarint(make([]byte, 10), value) {
			return 0, false
		}
		b = b[n:]
		return value, true
	}
	v, ok := read()
	if !ok || v != 1 {
		return false
	}
	codec, ok := read()
	if !ok || codec == 0 {
		return false
	}
	hash, ok := read()
	if !ok || hash == 0 {
		return false
	}
	size, ok := read()
	return ok && size > 0 && size <= 128 && uint64(len(b)) == size
}
