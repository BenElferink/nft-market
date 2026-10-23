package cardano

import (
	"encoding/hex"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

// LegacyServiceTagHash identifies only the canonical transaction ServiceTag.
// An output datum hash needs no preimage witness and remains V1-compatible.
func LegacyServiceTagHash() string {
	raw, err := PlutusDataCBOR(cbor.Tag{Number: 123, Content: []any{}})
	if err != nil {
		return ""
	}
	hash := blake2b.Sum256(raw)
	return hex.EncodeToString(hash[:])
}
