package cardano

import (
	"errors"
	"github.com/fxamacker/cbor/v2"
)

// PlutusDataCBOR matches the browser SDK's minimal Plutus-data wire format:
// nonempty lists/maps use indefinite lengths and empty ones use definite
// lengths. This is for exact output size preparation; datum hash verification
// always uses original authenticated bytes instead.
func PlutusDataCBOR(v any) ([]byte, error) {
	switch value := v.(type) {
	case cbor.Tag:
		raw, err := PlutusDataCBOR(value.Content)
		if err != nil {
			return nil, err
		}
		head, err := Encode(cbor.Tag{Number: value.Number, Content: uint64(0)})
		if err != nil {
			return nil, err
		}
		return append(head[:len(head)-1], raw...), nil
	case []any:
		if len(value) == 0 {
			return []byte{0x80}, nil
		}
		raw := []byte{0x9f}
		for _, item := range value {
			part, err := PlutusDataCBOR(item)
			if err != nil {
				return nil, err
			}
			raw = append(raw, part...)
		}
		return append(raw, 0xff), nil
	case map[any]any:
		if len(value) == 0 {
			return []byte{0xa0}, nil
		}
		raw := []byte{0xbf}
		for key, item := range value {
			if bytes, ok := key.(cbor.ByteString); ok {
				key = []byte(bytes)
			}
			k, err := PlutusDataCBOR(key)
			if err != nil {
				return nil, err
			}
			val, err := PlutusDataCBOR(item)
			if err != nil {
				return nil, err
			}
			raw = append(raw, k...)
			raw = append(raw, val...)
		}
		return append(raw, 0xff), nil
	case []byte:
		if len(value) <= 64 {
			return Encode(value)
		}
		raw := []byte{0x5f}
		for len(value) > 0 {
			size := min(64, len(value))
			part, err := Encode(value[:size])
			if err != nil {
				return nil, err
			}
			raw = append(raw, part...)
			value = value[size:]
		}
		return append(raw, 0xff), nil
	default:
		if integer(v) == nil {
			return nil, errors.New("unsupported Plutus data value")
		}
		return Encode(v)
	}
}
