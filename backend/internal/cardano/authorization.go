package cardano

import (
	"encoding/hex"
	"errors"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

// WithReservedAuthorization estimates the exact extra key-witness envelope.
// These dummy bytes must never be dispatched or treated as a valid signature.
func WithReservedAuthorization(raw, keyHash string) (string, error) {
	if !Policy.MatchString(keyHash) {
		return "", errors.New("invalid authorization key")
	}
	tx, e := ParseTransaction(raw)
	if e != nil {
		return "", e
	}
	for _, w := range tx.Ledger.Witnesses().Vkey() {
		if KeyHash(w.Vkey) == keyHash {
			return raw, nil
		}
	}
	var original map[uint64]cbor.RawMessage
	if e = Decode(tx.Witness, &original); e != nil {
		return "", e
	}
	rows := []cbor.RawMessage{}
	if original[0] != nil {
		rows, e = setElements(original[0])
		if e != nil {
			return "", e
		}
	}
	dummy, e := Encode([][]byte{make([]byte, 32), make([]byte, 64)})
	if e != nil {
		return "", e
	}
	rows = append(rows, dummy)
	original[0], e = witnessEncode.Marshal(cbor.Tag{Number: 258, Content: rows})
	if e != nil {
		return "", e
	}
	witness, e := witnessEncode.Marshal(original)
	if e != nil {
		return "", e
	}
	return hex.EncodeToString(common.ReassembleTransactionCbor(tx.Body, witness, true, tx.Auxiliary)), nil
}
