package indexer

import (
	"encoding/json"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

// metadataSemanticTree is a SQL-safe semantic view, not a replacement for the
// original CBOR. Match the shared CBOR limits, including for provider JSON and
// already decoded datums which have not crossed that decoder.
func metadataSemanticTree(raw any) (store.Document, bool) {
	budget := 100000
	value, ok := metadataSemanticValue(raw, 0, &budget)
	if !ok {
		return nil, false
	}
	tree := mapOf(value)
	encoded, err := json.Marshal(tree)
	return tree, tree != nil && err == nil && len(encoded) <= 100000
}

func metadataSafeText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "\uFFFD")
}

func metadataSemanticValue(raw any, depth int, budget *int) (any, bool) {
	*budget--
	if *budget < 0 || depth > 32 {
		return nil, false
	}
	if typed, ok := raw.(historyMetadataMap); ok {
		raw = typed.Values
	}
	if number, fields, ok := cardano.Constr(raw); ok {
		// Preserve nested constructor meaning instead of silently taking field zero.
		raw = store.Document{"constructor": number, "fields": fields}
	}
	switch v := raw.(type) {
	case nil, bool:
		return v, true
	case string:
		if len(v) > *budget {
			return nil, false
		}
		*budget -= len(v)
		return metadataSafeText(v), *budget >= 0
	case []byte:
		if len(v) > *budget {
			return nil, false
		}
		return metadataSemanticValue(plutusJSON(v), depth, budget)
	case cbor.ByteString:
		if len(v) > *budget {
			return nil, false
		}
		return metadataSemanticValue([]byte(v), depth, budget)
	case map[any]any:
		if depth >= 32 || len(v) > 4096 {
			return nil, false
		}
		out := store.Document{}
		for key, child := range v {
			var name string
			switch k := key.(type) {
			case string:
				if len(k) > *budget {
					return nil, false
				}
				name = metadataSafeText(k)
			case cbor.ByteString:
				converted, ok := metadataSemanticValue([]byte(k), depth+1, budget)
				if !ok {
					return nil, false
				}
				name = converted.(string)
			default:
				n, ok := historyMetadataInteger(key)
				if !ok {
					return nil, false
				}
				name = n.String()
			}
			if _, exists := out[name]; exists {
				return nil, false
			}
			*budget -= len(name)
			value, ok := metadataSemanticValue(child, depth+1, budget)
			if !ok {
				return nil, false
			}
			out[name] = value
		}
		return out, *budget >= 0
	case map[string]any:
		if depth >= 32 || len(v) > 4096 {
			return nil, false
		}
		out := store.Document{}
		for key, child := range v {
			if len(key) > *budget {
				return nil, false
			}
			name := metadataSafeText(key)
			if _, exists := out[name]; exists {
				return nil, false
			}
			*budget -= len(name)
			value, ok := metadataSemanticValue(child, depth+1, budget)
			if !ok {
				return nil, false
			}
			out[name] = value
		}
		return out, *budget >= 0
	case []any:
		if depth >= 32 || len(v) > 4096 {
			return nil, false
		}
		out := make([]any, len(v))
		for i, child := range v {
			value, ok := metadataSemanticValue(child, depth+1, budget)
			if !ok {
				return nil, false
			}
			out[i] = value
		}
		return out, true
	case json.Number:
		if len(v.String()) > *budget {
			return nil, false
		}
		// Marshal validates the JSON grammar without a float conversion.
		if !metadataJSONNumber(v) {
			return nil, false
		}
		*budget -= len(v.String())
		return v, *budget >= 0
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		return metadataSemanticValue(json.Number(strconv.FormatFloat(v, 'g', -1, 64)), depth, budget)
	case float32:
		return metadataSemanticValue(float64(v), depth, budget)
	case big.Int:
		if v.BitLen() > 332200 {
			return nil, false
		}
		return metadataSemanticValue(json.Number(v.String()), depth, budget)
	case *big.Int:
		if v == nil || v.BitLen() > 332200 {
			return nil, false
		}
		return metadataSemanticValue(json.Number(v.String()), depth, budget)
	case int, int64, uint64:
		n, ok := historyMetadataInteger(v)
		if !ok {
			return nil, false
		}
		return metadataSemanticValue(json.Number(n.String()), depth, budget)
	default:
		return nil, false
	}
}

// PostgreSQL numeric backs JSONB numbers. Reject valid JSON numbers outside
// that exact range before they can poison an otherwise atomic history commit.
func metadataJSONNumber(n json.Number) bool {
	if n.String() == "" {
		return false
	}
	if _, err := json.Marshal(n); err != nil {
		return false
	}
	text := strings.TrimPrefix(n.String(), "-")
	exponent := 0
	if index := strings.IndexAny(text, "eE"); index >= 0 {
		value, err := strconv.Atoi(text[index+1:])
		if err != nil || value < -16383 || value > 131072 {
			return false
		}
		exponent, text = value, text[:index]
	}
	parts := strings.SplitN(text, ".", 2)
	fraction := 0
	if len(parts) == 2 {
		fraction = len(parts[1])
	}
	return len(parts[0])+exponent <= 131072 && fraction-exponent <= 16383
}

// A dot joins map segments; backslash escapes literal dots, brackets and itself.
// Scalar list values share the path (multi-valued facet). Object list entries
// carry an index so distinct nested properties do not silently collapse.
func metadataTraitSegment(s string) string {
	return strings.NewReplacer("\\", "\\\\", ".", "\\.", "[", "\\[", "]", "\\]").Replace(s)
}

func metadataTraits(tree store.Document) ([]store.Document, bool) {
	budget, valid := 100000, true
	traits := []store.Document{}
	seen := map[[2]string]bool{}
	var visit func(string, any)
	visit = func(path string, raw any) {
		if !valid {
			return
		}
		switch v := raw.(type) {
		case map[string]any:
			for key, value := range v {
				child := metadataTraitSegment(key)
				if path != "" {
					child = path + "." + child
				}
				visit(child, value)
				if !valid {
					return
				}
			}
		case []any:
			for i, value := range v {
				child := path
				if mapOf(value) != nil {
					child += "[" + strconv.Itoa(i) + "]"
				}
				visit(child, value)
				if !valid {
					return
				}
			}
		default:
			var value string
			switch scalar := v.(type) {
			case string:
				value = scalar
			case json.Number:
				value = scalar.String()
			case bool:
				value = strconv.FormatBool(scalar)
			default:
				return
			}
			key := [2]string{path, value}
			if path != "" && value != "" && !seen[key] {
				budget -= len(path) + len(value) + 32
				if budget < 0 || len(traits) >= 4096 {
					valid = false
					return
				}
				seen[key] = true
				traits = append(traits, store.Document{"trait": path, "value": value})
			}
		}
	}
	for key, value := range tree {
		switch key {
		case "name", "Name", "assetName", "description", "Description", "assetDescription", "image", "Image", "src", "logo", "files", "mediaType", "ArweaveID", "arweaveId", "decimals", "longDescription", "gallery", "ipfs", "url":
			continue
		case "traits", "attributes":
			if rows, ok := value.([]any); ok {
				for i, row := range rows {
					m := mapOf(row)
					label, ok := first(m, "trait_type", "trait", "key").(string)
					if ok && label != "" {
						visit(metadataTraitSegment(label), m["value"])
					} else if m != nil {
						visit(key+"["+strconv.Itoa(i)+"]", row)
					} else {
						visit(key, row)
					}
				}
			} else if mapOf(value) != nil {
				visit("", value)
			} else {
				visit(key, value)
			}
		default:
			visit(metadataTraitSegment(key), value)
		}
	}
	sort.Slice(traits, func(i, j int) bool {
		a, b := traits[i], traits[j]
		if a["trait"] == b["trait"] {
			return a["value"].(string) < b["value"].(string)
		}
		return a["trait"].(string) < b["trait"].(string)
	})
	if !valid {
		return nil, false
	}
	encoded, err := json.Marshal(traits)
	return traits, err == nil && len(encoded) <= 100000
}

// Source fallback only: current wins, maps combine, lists and explicit nulls
// remain atomic. A newer temporal mint snapshot must replace its old tree.
func mergeMetadataTrees(current, incoming store.Document) store.Document {
	out := store.Document{}
	for key, value := range incoming {
		out[key] = value
	}
	for key, value := range current {
		if child := mapOf(value); child != nil {
			out[key] = mergeMetadataTrees(child, mapOf(out[key]))
		} else {
			out[key] = value
		}
	}
	return out
}
