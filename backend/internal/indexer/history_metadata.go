package indexer

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

// Byte keys remain distinguishable at contextual CIP-25 lookup. For example,
// token bytes 0x41 and 0x3431 must not both resolve through display text "41".
type historyMetadataMap struct {
	Values   store.Document
	ByteKeys map[string]bool
}

// historyLabelBytes returns one label's metadatum CBOR. Raw metadatum bytes are
// authoritative. JSON constructors describe the wire representation, not CIP-25
// keys. All forms cross the same bounded CBOR decoder before normalization,
// including the 100 KB, 32 container and 4096 item limits. Absent bytes report
// supported=true with nil; an unrepresentable form reports supported=false.
func historyLabelBytes(label store.Document) ([]byte, bool, error) {
	var encoded []byte
	if raw, present := label["cbor"]; present {
		text, ok := raw.(string)
		if !ok || text == "" {
			return nil, false, nil
		}
		var err error
		encoded, err = cardano.Bytes(text)
		if err != nil {
			return nil, false, err
		}
	} else {
		value, present := label["json"]
		if !present {
			return nil, true, nil
		}
		detailed := false
		if object := mapOf(value); len(object) == 1 {
			for _, key := range []string{"map", "list", "string", "bytes", "int"} {
				if _, exists := object[key]; exists {
					detailed = true
				}
			}
		}
		value, ok := historyJSONMetadatum(value, detailed, 0)
		if !ok {
			return nil, false, nil
		}
		var err error
		encoded, err = cardano.Encode(value)
		if err != nil {
			return nil, false, nil
		}
	}
	return encoded, true, nil
}

func historyLabelMetadata(label store.Document) (any, bool, error) {
	encoded, supported, err := historyLabelBytes(label)
	if err != nil || !supported || encoded == nil {
		return nil, supported, err
	}
	var value any
	if err := cardano.Decode(encoded, &value); err != nil {
		return nil, false, nil
	}
	value, ok := historyMetadataValue(value)
	return value, ok, nil
}

func historyMetadataInteger(value any) (*big.Int, bool) {
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case int:
		text = strconv.Itoa(v)
	case int64:
		text = strconv.FormatInt(v, 10)
	case uint64:
		text = strconv.FormatUint(v, 10)
	case big.Int:
		text = v.String()
	case *big.Int:
		if v == nil {
			return nil, false
		}
		text = v.String()
	default:
		return nil, false
	}
	n, ok := new(big.Int).SetString(text, 10)
	if !ok || n.String() != text {
		return nil, false
	}
	upper := new(big.Int).Lsh(big.NewInt(1), 64)
	lower := new(big.Int).Neg(new(big.Int).Set(upper))
	return n, n.Cmp(lower) >= 0 && n.Cmp(upper) < 0
}
func historyMetadataKey(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case cbor.ByteString:
		return hex.EncodeToString([]byte(v)), true
	default:
		n, ok := historyMetadataInteger(value)
		if !ok {
			return "", false
		}
		return n.String(), true
	}
}
func historyMetadataValue(value any) (any, bool) {
	switch v := value.(type) {
	case map[any]any:
		out := store.Document{}
		byteKeys := map[string]bool{}
		for key, child := range v {
			name, ok := historyMetadataKey(key)
			if !ok {
				return nil, false
			}
			if _, duplicate := out[name]; duplicate {
				return nil, false
			}
			converted, ok := historyMetadataValue(child)
			if !ok {
				return nil, false
			}
			out[name] = converted
			if _, bytes := key.(cbor.ByteString); bytes {
				byteKeys[name] = true
			}
		}
		if len(byteKeys) > 0 {
			return historyMetadataMap{out, byteKeys}, true
		}
		return out, true
	case map[string]any:
		out := store.Document{}
		for key, child := range v {
			converted, ok := historyMetadataValue(child)
			if !ok {
				return nil, false
			}
			out[key] = converted
		}
		return out, true
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			converted, ok := historyMetadataValue(child)
			if !ok {
				return nil, false
			}
			out[i] = converted
		}
		return out, true
	case string:
		return v, true
	case []byte:
		return plutusJSON(v), true
	case cbor.ByteString:
		return plutusJSON([]byte(v)), true
	default:
		n, ok := historyMetadataInteger(value)
		if !ok {
			return nil, false
		}
		return json.Number(n.String()), true
	}
}
func historyMetadataBytes(raw any) ([]byte, bool) {
	text, ok := raw.(string)
	if !ok {
		return nil, false
	}
	// Empty byte strings are valid metadatum, including empty CIP-25 v2 names.
	if text == "" {
		return []byte{}, true
	}
	value, err := cardano.Bytes(text)
	return value, err == nil
}
func historyJSONMetadatum(value any, detailed bool, depth int) (any, bool) {
	if !detailed {
		switch v := value.(type) {
		case string:
			return v, true
		case map[string]any:
			if depth >= 32 || len(v) > 4096 {
				return nil, false
			}
			out := store.Document{}
			for key, child := range v {
				converted, ok := historyJSONMetadatum(child, false, depth+1)
				if !ok {
					return nil, false
				}
				out[key] = converted
			}
			return out, true
		case []any:
			if depth >= 32 || len(v) > 4096 {
				return nil, false
			}
			out := make([]any, len(v))
			for i, child := range v {
				converted, ok := historyJSONMetadatum(child, false, depth+1)
				if !ok {
					return nil, false
				}
				out[i] = converted
			}
			return out, true
		default:
			return historyMetadataInteger(value)
		}
	}
	node := mapOf(value)
	if len(node) != 1 {
		return nil, false
	}
	if raw, present := node["string"]; present {
		text, ok := raw.(string)
		return text, ok
	}
	if raw, present := node["bytes"]; present {
		return historyMetadataBytes(raw)
	}
	if raw, present := node["int"]; present {
		return historyMetadataInteger(raw)
	}
	if depth >= 32 {
		return nil, false
	}
	if raw, present := node["list"]; present {
		list, ok := raw.([]any)
		if !ok || len(list) > 4096 {
			return nil, false
		}
		out := make([]any, len(list))
		for i, child := range list {
			converted, ok := historyJSONMetadatum(child, true, depth+1)
			if !ok {
				return nil, false
			}
			out[i] = converted
		}
		return out, true
	}
	if raw, present := node["map"]; present {
		pairs, ok := raw.([]any)
		if !ok || len(pairs) > 4096 {
			return nil, false
		}
		out := map[any]any{}
		names := map[string]bool{}
		for _, pair := range pairs {
			entry := mapOf(pair)
			if len(entry) != 2 {
				return nil, false
			}
			key, ok := historyJSONMetadatum(entry["k"], true, depth+1)
			if !ok {
				return nil, false
			}
			if bytes, ok := key.([]byte); ok {
				key = cbor.ByteString(string(bytes))
			}
			if integer, ok := key.(*big.Int); ok {
				if integer.IsInt64() {
					key = integer.Int64()
				} else if integer.Sign() >= 0 {
					key = integer.Uint64()
				} else {
					// Match the bounded CBOR decoder: negative keys below int64
					// cannot be represented as comparable map keys.
					return nil, false
				}
			}
			name, ok := historyMetadataKey(key)
			if !ok || names[name] {
				return nil, false
			}
			names[name] = true
			converted, ok := historyJSONMetadatum(entry["v"], true, depth+1)
			if !ok {
				return nil, false
			}
			out[key] = converted
		}
		return out, true
	}
	return nil, false
}
