package cardano

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// JPGV2PairSellerFloor is a versioned settlement output floor, not a sale price.
// The caller must reject a current protocol minimum that exceeds this floor.
const JPGV2PairSellerFloor int64 = 2_000_000

// JPGV2PairProceedsTag binds the low-residual seller output to both exact
// consumed orders. A plain wallet change output cannot authenticate this role.
func JPGV2PairProceedsTag(ask, offer Ref) ([]byte, error) {
	if ask == offer {
		return nil, errors.New("JPG pair requires distinct source orders")
	}
	payload := []byte("aggro:jpg-v2-pair-proceeds:v1\x00")
	for _, ref := range []Ref{ask, offer} {
		if !Hash.MatchString(ref.TxHash) || ref.TxHash != strings.ToLower(ref.TxHash) || ref.Index > 65535 {
			return nil, errors.New("invalid JPG pair source reference")
		}
		hash, _ := hex.DecodeString(ref.TxHash)
		payload = append(payload, hash...)
		payload = binary.BigEndian.AppendUint16(payload, uint16(ref.Index))
	}
	tag := blake2b.Sum256(payload)
	return tag[:], nil
}
