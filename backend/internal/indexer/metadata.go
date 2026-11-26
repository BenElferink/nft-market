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

// ipfsRefPrefix is the stored form of IPFS media: a content reference
// (CID, optional path and ?filename=), never a gateway URL.
const ipfsRefPrefix = "ipfs://"

// MediaURL normalizes one metadata media value. IPFS content (ipfs:// values,
// bare CIDs and known gateway URLs) is stored as an ipfs:// content reference;
// the delivery host is chosen at read time, not persisted.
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
		return ipfsRefPrefix + strings.TrimLeft(content, "/")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return ""
	}
	known := map[string]bool{"ipfs.io": true, "dweb.link": true, "nftstorage.link": true, "cloudflare-ipfs.com": true, "w3s.link": true, "gateway.pinata.cloud": true, "moccasin-impressive-constrictor-229.mypinata.cloud": true}
	if strings.EqualFold(u.Hostname(), "moccasin-impressive-constrictor-229.mypinata.cloud") && !safeDedicatedMediaURL(raw, u) {
		return ""
	}
	if known[strings.ToLower(u.Hostname())] {
		// EscapedPath preserves encoded filenames and separators from metadata.
		path := u.EscapedPath()
		if i := strings.Index(strings.ToLower(path), "/ipfs/"); i >= 0 {
			content = path[i+6:]
			if u.RawQuery != "" {
				content += "?" + u.RawQuery
			}
			return ipfsRefPrefix + strings.TrimLeft(content, "/")
		}
	}
	return raw
}

// legacyPinataPrefix is the gateway form MediaURL wrote before #251: this
// prefix followed by the raw content, byte for byte.
const legacyPinataPrefix = "https://gateway.pinata.cloud/ipfs/"

// CanonicalMediaRef maps a stored media string to the ipfs:// form. A row written
// before #251 is the literal legacy prefix plus the raw content, so it is
// converted by swapping the prefix, losslessly (MediaURL would re-parse and
// re-escape the path). Anything else goes through MediaURL; a value MediaURL
// rejects is returned unchanged. The result is for display and comparison keys
// only: the #252 backfill uses the literal prefix swap, not this function.
func CanonicalMediaRef(s string) string {
	if rest, ok := strings.CutPrefix(s, legacyPinataPrefix); ok && rest != "" {
		return ipfsRefPrefix + rest
	}
	if c := MediaURL(s); c != "" {
		return c
	}
	return s
}

// canonicalizeAssetMedia rewrites the display media of an asset document to the
// ipfs:// reference form: image and every files[].src. Reprojection re-derives
// catalogue rows from chain_history_assets.metadata, which can hold the gateway
// form an indexer wrote before #251, so the stored form is converted on the way
// out. The raw metadata subtree is left untouched.
func canonicalizeAssetMedia(d store.Document) {
	if s, ok := d["image"].(string); ok {
		d["image"] = CanonicalMediaRef(s)
	}
	canon := func(row any) {
		if m, ok := row.(map[string]any); ok {
			if s, ok := m["src"].(string); ok {
				m["src"] = CanonicalMediaRef(s)
			}
		}
	}
	switch files := d["files"].(type) {
	case []any:
		for _, row := range files {
			canon(row)
		}
	case []store.Document:
		for _, row := range files {
			canon(row)
		}
	}
}

// MediaKey is the comparison key of a stored media string: for IPFS media the
// CID, the percent-decoded path (tolerant: an invalid escape keeps its raw
// text) and the raw query, as hex of the bytes; anything else keeps its value.
// url.Parse is deliberately not used, since it drops "#..." and re-escapes.
func MediaKey(s string) string {
	c := CanonicalMediaRef(s)
	rest, ok := strings.CutPrefix(c, ipfsRefPrefix)
	if !ok {
		return "raw:" + c
	}
	path, query, hasQuery := strings.Cut(rest, "?")
	b := []byte(path)
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '%' && i+2 < len(b) && isHex(b[i+1]) && isHex(b[i+2]) {
			v, _ := hex.DecodeString(string(b[i+1 : i+3]))
			out = append(out, v[0])
			i += 2
			continue
		}
		out = append(out, b[i])
	}
	key := "ipfs:" + hex.EncodeToString(out)
	if hasQuery {
		key += "?" + hex.EncodeToString([]byte(query))
	}
	return key
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// SameMedia reports whether two stored media strings reference the same media
// regardless of the stored IPFS form.
func SameMedia(a, b string) bool {
	return a == b || MediaKey(a) == MediaKey(b)
}

// Unsafe retired-gateway references are discarded; safe stored references
// normalize to public delivery without contacting the retired host.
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
	return metadataSafeText(JoinText(v))
}

// MetadataFileSources returns the normalized source of every entry of the
// stored raw metadata tree's files array, index-aligned with that array ("" for
// an entry Metadata would skip). It applies the same rule Metadata uses to build
// the display files list, so a display file's src can be matched back to the
// index nftcdn's /files endpoint addresses.
func MetadataFileSources(tree any) []string {
	rows, _ := mapOf(tree)["files"].([]any)
	out := make([]string, len(rows))
	for i, row := range rows {
		src := MediaURL(row)
		if m := mapOf(row); m != nil {
			src = MediaURL(first(m, "src", "image"))
		}
		out[i] = src
	}
	return out
}

func Metadata(v any) store.Document {
	d := mapOf(v)
	out := store.Document{}
	if d == nil {
		return out
	}
	tree, valid := metadataSemanticTree(d)
	if !valid {
		return store.Document{"complete": false}
	}
	out["metadata"] = tree
	traits, valid := metadataTraits(tree)
	if !valid {
		return store.Document{"metadata": tree, "traits": []store.Document{}, "complete": false}
	}
	out["traits"] = traits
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
	if raw := displayText(d["decimals"]); raw != "" {
		n, e := strconv.Atoi(raw)
		if e == nil && n >= 0 && n <= 255 {
			out["decimals"] = n
		}
	}
	return out
}
func lookupAsset(raw any, name string, legacyHex bool) any {
	assets := mapOf(raw)
	if typed, ok := raw.(historyMetadataMap); ok {
		if legacyHex && typed.ByteKeys[name] {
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
	// Asset identities are case-sensitive bytes. DisplayName strips CIP-67
	// labels and replaces unreadable names, so it must not identify metadata.
	wanted := []string{}
	if decoded, err := hex.DecodeString(name); err == nil && utf8.Valid(decoded) {
		wanted = append(wanted, string(decoded))
	}
	if legacyHex {
		wanted = append(wanted, name)
	}
	for _, key := range wanted {
		if v := assets[key]; v != nil {
			return v
		}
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
func fromLabel(raw any, unit string, legacy bool) store.Document {
	label := mapOf(raw)
	if label == nil {
		return store.Document{}
	}
	assets := label[unit[:56]]
	if !legacy {
		policies, typed := raw.(historyMetadataMap)
		bytePolicy := typed && policies.ByteKeys[unit[:56]]
		// Explicit v2 requires byte identities. Byte-keyed historical metadata
		// without an explicit version is also readable, with no text aliases.
		if JoinText(label["version"]) == "2" || bytePolicy {
			names, namesOK := assets.(historyMetadataMap)
			if !bytePolicy || !namesOK || !names.ByteKeys[unit[56:]] {
				return store.Document{}
			}
			return Metadata(names.Values[unit[56:]])
		}
		return Metadata(lookupAsset(assets, unit[56:], false))
	}
	nested := Metadata(lookupAsset(assets, unit[56:], true))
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
	tokenName := JoinText(lookupAsset(label["tokens"], unit[56:], legacy))
	if declared == "" && tokenName == "" {
		return nested
	}
	semantic := Metadata(asset)
	if semantic["complete"] == false {
		return MergeMetadata(nested, semantic)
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
	// Legacy label-0 display aliases still use their historical interpretation,
	// while retaining the complete selected asset object, including custom keys.
	incoming["metadata"], incoming["traits"] = semantic["metadata"], semantic["traits"]
	return MergeMetadata(nested, incoming)
}
func CIP25(root any, unit string) store.Document {
	if len(unit) < 56 {
		return store.Document{}
	}
	d := mapOf(root)
	current := fromLabel(d["721"], unit, false)
	if store.String(current, "image") != "" {
		return current
	}
	return MergeMetadata(current, fromLabel(d["0"], unit, true))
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

// cip68Metadata selects a nested v4 path before converting any bytes to display
// text. Policy IDs and unlabelled names must match the actual ledger identity.
// Legacy direct maps and two-field constructor-0 datums remain readable.
func cip68Metadata(raw any, unit string) (store.Document, bool) {
	d, err := cardano.Datum(raw)
	if err != nil || d == nil {
		return nil, false
	}
	version := int64(0)
	if constructor, fields, ok := cardano.Constr(d); ok {
		if constructor != 0 || len(fields) < 2 || len(fields) > 3 {
			return nil, false
		}
		n, valid := historyMetadataInteger(fields[1])
		if !valid || !n.IsInt64() || n.Int64() < 1 || n.Int64() > 4 {
			return nil, false
		}
		version = n.Int64()
		if version == 4 && len(fields) != 3 {
			return nil, false
		}
		d = fields[0]
	}
	if nested, ok := cip68ByteMapValue(d, []byte("721")); ok {
		if version != 4 || !cardano.Unit.MatchString(unit) || len(unit) < 64 {
			return nil, false
		}
		policy, _ := hex.DecodeString(unit[:56])
		name, _ := hex.DecodeString(unit[64:])
		policies, found := cip68ByteMapValue(nested, policy)
		if !found {
			return nil, false
		}
		d, found = cip68ByteMapValue(policies, name)
		if !found {
			return nil, false
		}
	} else if version == 4 {
		return nil, false
	}
	// Validate the selected payload before semantic conversion. Nested values
	// cannot turn a wrapped payload or selected v4 leaf into a valid map.
	switch d.(type) {
	case map[any]any, map[string]any:
	default:
		return nil, false
	}
	interpreted, valid := metadataSemanticTree(d)
	if !valid {
		return nil, false
	}
	result := Metadata(interpreted)
	return result, result["complete"] != false
}

func cip68ByteMapValue(raw any, key []byte) (any, bool) {
	m, ok := raw.(map[any]any)
	if !ok {
		return nil, false
	}
	v, found := m[cbor.ByteString(string(key))]
	return v, found
}

func CIP68(raw any, units ...string) store.Document {
	unit := ""
	if len(units) > 0 {
		unit = units[0]
	}
	metadata, _ := cip68Metadata(raw, unit)
	if metadata == nil {
		return store.Document{}
	}
	return metadata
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
	if currentTree, incomingTree := mapOf(current["metadata"]), mapOf(incoming["metadata"]); currentTree != nil || incomingTree != nil {
		tree, valid := metadataSemanticTree(mergeMetadataTrees(currentTree, incomingTree))
		if !valid {
			out["complete"] = false
			delete(out, "metadata")
		} else {
			out["metadata"] = tree
			if currentTree != nil || current["traits"] == nil {
				traits, valid := metadataTraits(tree)
				if !valid {
					out["complete"] = false
					traits = []store.Document{}
				}
				out["traits"] = traits
			}
		}
	}
	return out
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
