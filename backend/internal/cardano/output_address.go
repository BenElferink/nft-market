package cardano

import (
	"errors"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/fxamacker/cbor/v2"
)

// PaymentAddressBytes validates a Shelley payment address and returns its
// original bytes. Address.Bytes normalizes valid padded stake pointers.
func PaymentAddressBytes(raw string) ([]byte, error) {
	a, err := common.NewAddress(raw)
	if err != nil || a.Type() > common.AddressTypeScriptNone || common.CheckAddressFullyConsumed(a) != nil || common.CheckAddressPointerInRange(a) != nil {
		return nil, errors.New("invalid payment address")
	}
	_, words, err := bech32.DecodeNoLimit(raw)
	if err != nil {
		return nil, err
	}
	return bech32.ConvertBits(words, 5, 8, false)
}

func paymentAddressString(raw []byte) (string, error) {
	a, err := common.NewAddressFromBytes(raw)
	if err != nil || a.Type() > common.AddressTypeScriptNone || common.CheckAddressFullyConsumed(a) != nil || common.CheckAddressPointerInRange(a) != nil {
		return "", errors.New("invalid output payment address")
	}
	words, err := bech32.ConvertBits(raw, 8, 5, true)
	if err != nil {
		return "", err
	}
	prefix := "addr_test"
	if a.NetworkId() == common.AddressNetworkMainnet {
		prefix = "addr"
	}
	return bech32.Encode(prefix, words)
}

// OutputAddress encodes the exact original output-address bytes as bech32.
// Malformed original CBOR rejects; only constructed outputs without original
// CBOR use their typed address's bytes.
func OutputAddress(out common.TransactionOutput) (string, error) {
	if out == nil {
		return "", errors.New("missing transaction output")
	}
	var raw []byte
	if wire := out.Cbor(); len(wire) > 0 {
		var address cbor.RawMessage
		switch wire[0] >> 5 {
		case 4:
			var fields []cbor.RawMessage
			if err := Decode(wire, &fields); err != nil || len(fields) < 2 || len(fields) > 3 {
				return "", errors.New("invalid array output CBOR")
			}
			address = fields[0]
		case 5:
			var fields map[uint64]cbor.RawMessage
			if err := Decode(wire, &fields); err != nil || len(fields[0]) == 0 || len(fields[1]) == 0 {
				return "", errors.New("invalid map output CBOR")
			}
			address = fields[0]
		default:
			return "", errors.New("invalid output CBOR envelope")
		}
		if err := Decode(address, &raw); err != nil {
			return "", errors.New("invalid output address CBOR")
		}
	} else {
		var err error
		raw, err = out.Address().Bytes()
		if err != nil {
			return "", err
		}
	}
	return paymentAddressString(raw)
}
