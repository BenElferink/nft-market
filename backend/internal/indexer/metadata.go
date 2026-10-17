package indexer

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func JoinText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var s strings.Builder
		for _, p := range x {
			s.WriteString(JoinText(p))
		}
		return s.String()
	case json.Number:
		return string(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}
func MediaURL(v any) string {
	raw := strings.TrimSpace(JoinText(v))
	if strings.ContainsRune(raw, 0) {
		return ""
	}
	lower := strings.ToLower(raw)
	content := ""
	switch {
	case strings.HasPrefix(lower, "ipfs://ipfs/"):
		content = raw[len("ipfs://ipfs/"):]
	case strings.HasPrefix(lower, "ipfs://"):
		content = raw[len("ipfs://"):]
	case strings.HasPrefix(lower, "ipfs/"):
		content = raw[len("ipfs/"):]
	case strings.HasPrefix(lower, "ar://"):
		return "https://arweave.net/" + raw[len("ar://"):]
	case regexp.MustCompile(`(?i)^(Qm[1-9A-HJ-NP-Za-km-z]{44,}|bafy[a-z0-9]{50,}|bafk[a-z0-9]{50,})`).MatchString(raw):
		content = raw
	}
	if content != "" {
		return "https://gateway.pinata.cloud/ipfs/" + strings.TrimLeft(content, "/")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return ""
	}
	known := map[string]bool{"ipfs.io": true, "dweb.link": true, "nftstorage.link": true, "cloudflare-ipfs.com": true, "w3s.link": true, "gateway.pinata.cloud": true, "moccasin-impressive-constrictor-229.mypinata.cloud": true}
	if strings.EqualFold(u.Hostname(), "moccasin-impressive-constrictor-229.mypinata.cloud") && !safeDedicatedMediaURL(raw, u) {
		return raw
	}
	if known[strings.ToLower(u.Hostname())] {
		// EscapedPath preserves encoded filenames and separators from metadata.
		path := u.EscapedPath()
		if i := strings.Index(strings.ToLower(path), "/ipfs/"); i >= 0 {
			content = path[i+6:]
			if u.RawQuery != "" {
				content += "?" + u.RawQuery
			}
			return "https://gateway.pinata.cloud/ipfs/" + strings.TrimLeft(content, "/")
		}
	}
	return raw
}

// Dedicated references retain their original URL when unsafe: normalization
// must not erase a rejected path's provenance before browser candidate checks.
// Existing public-gateway compatibility normalization remains permissive.
func safeDedicatedMediaURL(raw string, u *url.URL) bool {
	path := u.EscapedPath()
	if len(raw) > 4096 || !strings.EqualFold(u.Host, u.Hostname()) || strings.Contains(raw, "#") || !strings.HasPrefix(path, "/ipfs/") || len(path) > 2048 {
		return false
	}
	for _, r := range raw {
		if r <= 32 || r == 127 || r == '\\' {
			return false
		}
	}
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/ipfs/"), "/") {
		decoded := segment
		valid := false
		for i := 0; i < 5; i++ {
			if decoded == "" || decoded == "." || decoded == ".." || strings.ContainsAny(decoded, "/\\") || strings.ContainsFunc(decoded, unicode.IsControl) {
				return false
			}
			if !strings.Contains(decoded, "%") {
				valid = true
				break
			}
			next, err := url.PathUnescape(decoded)
			if err != nil || !utf8.ValidString(next) {
				return false
			}
			decoded = next
		}
		if !valid {
			return false
		}
	}
	return true
}

func mapOf(v any) store.Document {
	if m, ok := v.(historyMetadataMap); ok {
		return m.Values
	}
	if r, ok := v.(cardano.Ref); ok {
		return store.Document{"txHash": r.TxHash, "index": int64(r.Index)}
	}
	d, _ := v.(map[string]any)
	return d
}
func first(d store.Document, keys ...string) any {
	for _, k := range keys {
		if v := d[k]; v != nil {
			return v
		}
	}
	return nil
}

// PostgreSQL cannot store U+0000 in text/JSONB. Only display fields are
// normalized; ledger identities, quantities and retained CBOR remain exact.
func displayText(v any) string {
	return strings.ReplaceAll(JoinText(v), "\x00", "\uFFFD")
}

func Metadata(v any) store.Document {
	d := mapOf(v)
	out := store.Document{}
	if d == nil {
		return out
	}
	name := displayText(first(d, "name", "Name", "assetName"))
	if name != "" {
		out["name"] = name
	}
	description := displayText(first(d, "description", "Description", "assetDescription"))
	if description != "" {
		out["description"] = description
	}
	image := MediaURL(first(d, "image", "Image", "src", "logo"))
	if image == "" {
		if ar := displayText(first(d, "ArweaveID", "arweaveId")); ar != "" {
			image = MediaURL("ar://" + ar)
		}
	}
	files := []store.Document{}
	if image != "" {
		f := store.Document{"src": image}
		if mime := displayText(d["mediaType"]); mime != "" {
			f["mime"] = mime
		}
		files = append(files, f)
	}
	if rows, ok := d["files"].([]any); ok {
		for _, row := range rows {
			m := mapOf(row)
			src := MediaURL(row)
			if m != nil {
				src = MediaURL(first(m, "src", "image"))
			}
			if src == "" {
				continue
			}
			exists := false
			for _, f := range files {
				if store.String(f, "src") == src {
					exists = true
				}
			}
			if exists {
				continue
			}
			f := store.Document{"src": src}
			if m != nil {
				if mime := displayText(first(m, "mediaType", "mime")); mime != "" {
					f["mime"] = mime
				}
				if name := displayText(m["name"]); name != "" {
					f["name"] = name
				}
			}
			files = append(files, f)
		}
	}
	if image == "" && len(files) > 0 {
		image = store.String(files[0], "src")
	}
	if image != "" {
		out["image"] = image
	}
	if len(files) > 0 {
		out["files"] = files
	}
	traits := []store.Document{}
	traitValue := first(d, "attributes", "traits")
	if typed, ok := traitValue.(historyMetadataMap); ok {
		traitValue = typed.Values
	}
	switch rows := traitValue.(type) {
	case []any:
		for _, row := range rows {
			m := mapOf(row)
			trait, value := displayText(first(m, "trait_type", "trait", "key")), displayText(m["value"])
			if trait != "" && value != "" {
				traits = append(traits, store.Document{"trait": displayText(trait), "value": value})
			}
		}
	case map[string]any:
		for trait, v := range rows {
			if value := displayText(v); value != "" {
				traits = append(traits, store.Document{"trait": displayText(trait), "value": value})
			}
		}
	}
	if len(traits) > 0 {
		out["traits"] = traits
	}
	if raw := displayText(d["decimals"]); raw != "" {
		n, e := strconv.Atoi(raw)
		if e == nil && n >= 0 && n <= 255 {
			out["decimals"] = n
		}
	}
	return out
}
func lookupAsset(raw any, name string) any {
	assets := mapOf(raw)
	_, byteKeyed := raw.(historyMetadataMap)
	if typed, ok := raw.(historyMetadataMap); ok {
		if typed.ByteKeys[name] {
			return assets[name]
		}
		// Byte keys only identify exact token bytes; textual compatibility
		// heuristics are restricted to the actual text keys of a mixed map.
		assets = store.Document{}
		for k, v := range typed.Values {
			if !typed.ByteKeys[k] {
				assets[k] = v
			}
		}
		if len(assets) == 0 {
			return nil
		}
	}
	wanted := []string{cardano.DisplayName(name, ""), name, strings.ToLower(name)}
	for _, key := range wanted {
		if v := assets[key]; v != nil {
			return v
		}
	}
	compact := strings.ToLower(strings.ReplaceAll(wanted[0], "#", ""))
	count := 0
	var only any
	for k, v := range assets {
		if strings.EqualFold(k, "version") {
			continue
		}
		count++
		only = v
		if strings.ToLower(strings.ReplaceAll(k, "#", "")) == compact {
			return v
		}
	}
	if count == 1 && !byteKeyed {
		return only
	}
	return nil
}
func cnftSource(d store.Document) string {
	if src := JoinText(first(d, "image", "src")); src != "" {
		return src
	}
	if ipfs := JoinText(d["ipfs"]); ipfs != "" {
		return "ipfs://" + strings.TrimLeft(ipfs, "/")
	}
	if ar := JoinText(first(d, "ArweaveID", "arweaveId")); ar != "" {
		return "ar://" + ar
	}
	return ""
}
func fromLabel(label store.Document, unit string) store.Document {
	if label == nil {
		return store.Document{}
	}
	nested := Metadata(lookupAsset(label[unit[:56]], unit[56:]))
	if store.String(nested, "image") != "" {
		return nested
	}
	declared := strings.ToLower(JoinText(label["policyId"]))
	if declared != "" && declared != unit[:56] {
		return nested
	}
	asset := mapOf(label["asset"])
	if asset == nil {
		return nested
	}
	tokenName := JoinText(lookupAsset(label["tokens"], unit[56:]))
	if declared == "" && tokenName == "" {
		return nested
	}
	name := tokenName
	if name == "" {
		name = JoinText(first(asset, "assetName", "name"))
	}
	files := []any{}
	if gallery, ok := asset["gallery"].([]any); ok {
		for _, entry := range gallery {
			row := mapOf(entry)
			if row == nil {
				files = append(files, JoinText(entry))
				continue
			}
			src := cnftSource(row)
			if src != "" {
				f := store.Document{"src": src}
				if mime := JoinText(first(row, "mimeType", "mediaType")); mime != "" {
					f["mediaType"] = mime
				}
				if n := JoinText(row["name"]); n != "" {
					f["name"] = n
				}
				files = append(files, f)
			}
		}
	}
	incoming := Metadata(store.Document{"name": name, "image": cnftSource(asset), "mediaType": first(asset, "mimeType", "mediaType"), "description": first(asset, "longDescription", "assetDescription", "description"), "files": files, "attributes": asset["attributes"]})
	return MergeMetadata(nested, incoming)
}
func CIP25(root any, unit string) store.Document {
	if len(unit) < 56 {
		return store.Document{}
	}
	d := mapOf(root)
	current := fromLabel(mapOf(d["721"]), unit)
	if store.String(current, "image") != "" {
		return current
	}
	return MergeMetadata(current, fromLabel(mapOf(d["0"]), unit))
}

func plutusJSON(v any) any {
	if _, f, ok := cardano.Constr(v); ok {
		if len(f) > 0 {
			return plutusJSON(f[0])
		}
		return nil
	}
	switch n := v.(type) {
	case []byte:
		if utf8.Valid(n) {
			text := string(n)
			valid := true
			for _, r := range text {
				if r < 32 && r != '\n' && r != '\r' && r != '\t' {
					valid = false
				}
			}
			if valid {
				return text
			}
		}
		return hex.EncodeToString(n)
	case cbor.ByteString:
		return string(n)
	case map[any]any:
		d := store.Document{}
		for k, v := range n {
			key := fmt.Sprint(plutusJSON(k))
			if key != "" {
				d[key] = plutusJSON(v)
			}
		}
		return d
	case []any:
		out := []any{}
		for _, x := range n {
			out = append(out, plutusJSON(x))
		}
		return out
	case uint64:
		return strconv.FormatUint(n, 10)
	case int64:
		return strconv.FormatInt(n, 10)
	}
	return v
}
func CIP68(raw any) store.Document {
	d, e := cardano.Datum(raw)
	if e != nil {
		return store.Document{}
	}
	return Metadata(plutusJSON(d))
}
func MergeMetadata(current, incoming store.Document) store.Document {
	out := store.Document{}
	for k, v := range incoming {
		out[k] = v
	}
	for k, v := range current {
		if v != nil && v != "" {
			out[k] = v
		}
	}
	return out
}
func PolicyCanMint(v any, slot int64) *bool {
	d := mapOf(v)
	var result bool
	switch store.String(d, "type") {
	case "sig":
		result = true
	case "before":
		n, ok := nativeSlot(d["slot"])
		if !ok {
			return nil
		}
		result = slot < n
	case "after":
		n, ok := nativeSlot(d["slot"])
		if !ok {
			return nil
		}
		result = slot >= n
	case "all", "any", "atLeast":
		rows, ok := d["scripts"].([]any)
		if !ok || len(rows) == 0 {
			return nil
		}
		count := 0
		for _, v := range rows {
			r := PolicyCanMint(v, slot)
			if r == nil {
				return nil
			}
			if *r {
				count++
			}
		}
		switch store.String(d, "type") {
		case "all":
			result = count == len(rows)
		case "any":
			result = count > 0
		case "atLeast":
			required, valid := nativeSlot(d["required"])
			if !valid || required > int64(len(rows)) {
				return nil
			}
			result = int64(count) >= required
		}
	default:
		return nil
	}
	return &result
}

func nativeSlot(value any) (int64, bool) {
	switch n := value.(type) {
	case int:
		return int64(n), n >= 0
	case int64:
		return n, n >= 0
	case float64:
		if n >= 0 && n <= 9007199254740991 && n == math.Trunc(n) {
			return int64(n), true
		}
	case json.Number:
		i, err := n.Int64()
		return i, err == nil && i >= 0
	}
	return 0, false
}
