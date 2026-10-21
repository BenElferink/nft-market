package cardano

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

// LegacyFeeReceipt makes the private fee signature a native minting authority,
// without adding its key to the Plutus V1 required-signers context. The caller
// must authenticate the legacy buy and source before allowing this mint.
type LegacyFeeReceipt struct {
	Policy string
	Unit   string
	CBOR   string
}

func legacyFeeAuthorizationScript(authorizationKey string) ([]byte, string, error) {
	if !Policy.MatchString(authorizationKey) {
		return nil, "", errors.New("invalid legacy fee authorization key")
	}
	key, _ := hex.DecodeString(authorizationKey)
	raw, err := Encode([]any{uint64(0), key})
	if err != nil {
		return nil, "", err
	}
	// Native script hashes include their language prefix, unlike datum hashes.
	return raw, KeyHash(append([]byte{0}, raw...)), nil
}

// LegacyFeeReceiptPolicy identifies only the canonical requireSig policy for
// this key. Its presence does not establish an approved operation or source.
func LegacyFeeReceiptPolicy(authorizationKey string) (string, error) {
	_, policy, err := legacyFeeAuthorizationScript(authorizationKey)
	return policy, err
}

func NewLegacyFeeReceipt(authorizationKey string, source Ref) (*LegacyFeeReceipt, error) {
	if !Hash.MatchString(source.TxHash) || source.Index > 65535 {
		return nil, errors.New("invalid legacy fee receipt source")
	}
	raw, policy, err := legacyFeeAuthorizationScript(authorizationKey)
	if err != nil {
		return nil, err
	}
	preimage := "aggro-fee-authorization-v1:" + strings.ToLower(source.TxHash) + "#" + strconv.FormatUint(uint64(source.Index), 10)
	name := blake2b.Sum256([]byte(preimage))
	return &LegacyFeeReceipt{Policy: policy, Unit: policy + hex.EncodeToString(name[:]), CBOR: hex.EncodeToString(raw)}, nil
}

// ValidateLegacyFeeReceipt checks the unsigned mint and native witness against
// the receipt derived from the authenticated source. A native policy has no
// Plutus mint redeemer; all existing spending redeemers remain unchanged.
func ValidateLegacyFeeReceipt(tx *Transaction, receipt *LegacyFeeReceipt) error {
	if tx == nil || tx.Ledger == nil || receipt == nil || !Policy.MatchString(receipt.Policy) || !Unit.MatchString(receipt.Unit) || len(receipt.Unit) != 120 || !strings.HasPrefix(receipt.Unit, receipt.Policy) {
		return errors.New("invalid legacy fee receipt")
	}
	raw, err := Bytes(receipt.CBOR)
	if err != nil {
		return errors.New("invalid legacy fee receipt policy")
	}
	var script []any
	if Decode(raw, &script) != nil || len(script) != 2 {
		return errors.New("invalid legacy fee receipt policy")
	}
	kind, kindOK := script[0].(uint64)
	key, keyOK := script[1].([]byte)
	if !kindOK || kind != 0 || !keyOK || len(key) != 28 {
		return errors.New("legacy fee receipt requires its pinned signature policy")
	}
	canonical, policy, err := legacyFeeAuthorizationScript(hex.EncodeToString(key))
	if err != nil || !bytes.Equal(raw, canonical) || receipt.Policy != policy {
		return errors.New("legacy fee receipt policy differs from its canonical script")
	}
	var body, witnesses map[uint64]cbor.RawMessage
	if Decode(tx.Body, &body) != nil || Decode(tx.Witness, &witnesses) != nil {
		return errors.New("malformed legacy fee receipt transaction")
	}
	var minted map[cbor.ByteString]map[cbor.ByteString]*big.Int
	if Decode(body[9], &minted) != nil || len(minted) != 1 {
		return errors.New("legacy buy requires exactly one fee receipt mint")
	}
	policyBytes, _ := hex.DecodeString(receipt.Policy)
	nameBytes, _ := hex.DecodeString(receipt.Unit[56:])
	assets := minted[cbor.ByteString(string(policyBytes))]
	quantity := assets[cbor.ByteString(string(nameBytes))]
	if len(assets) != 1 || quantity == nil || quantity.Cmp(big.NewInt(1)) != 0 {
		return errors.New("legacy buy fee receipt unit or quantity differs")
	}
	native, err := setElements(witnesses[1])
	if err != nil || len(native) != 1 || !bytes.Equal(native[0], canonical) {
		return errors.New("legacy buy requires exactly its canonical native fee policy")
	}
	for purpose := range tx.Ledger.Witnesses().Redeemers().Iter() {
		if purpose.Tag == common.RedeemerTagMint {
			return errors.New("native fee receipt cannot have a mint redeemer")
		}
	}
	return nil
}

// VerifyLegacyFeeAuthorization verifies the final actual fee-key signature and
// native policy satisfaction. Source/name binding is separately established by
// ValidateLegacyFeeReceipt before signing; this check cannot grant capability.
func VerifyLegacyFeeAuthorization(tx *Transaction, authorizationKey string) error {
	if tx == nil || tx.Ledger == nil {
		return errors.New("legacy fee authorization transaction is missing")
	}
	raw, policy, err := legacyFeeAuthorizationScript(authorizationKey)
	if err != nil {
		return err
	}
	minted := tx.Ledger.AssetMint()
	if minted == nil || len(minted.Policies()) != 1 || minted.Policies()[0].String() != policy {
		return errors.New("legacy fee authorization receipt is missing")
	}
	assets := minted.Assets(minted.Policies()[0])
	if len(assets) != 1 {
		return errors.New("legacy fee authorization requires exactly one receipt")
	}
	receipt := &LegacyFeeReceipt{Policy: policy, Unit: policy + hex.EncodeToString(assets[0]), CBOR: hex.EncodeToString(raw)}
	if err = ValidateLegacyFeeReceipt(tx, receipt); err != nil {
		return err
	}
	if len(tx.Ledger.Witnesses().Bootstrap()) != 0 {
		return errors.New("bootstrap fee authorization witnesses are unsupported")
	}
	if err = common.ValidateVKeyWitnesses(tx.Ledger); err != nil {
		return errors.New("legacy fee witness does not sign the exact transaction body")
	}
	count := 0
	for _, witness := range tx.Ledger.Witnesses().Vkey() {
		if KeyHash(witness.Vkey) == strings.ToLower(authorizationKey) {
			count++
		}
	}
	if count != 1 {
		return errors.New("pinned legacy fee authorization witness is missing or duplicated")
	}
	if _, invalid := common.FirstInvalidNativeScript(tx.Ledger, tx.Ledger.ValidityIntervalStart()); invalid {
		return errors.New("legacy fee authorization native policy is not satisfied")
	}
	return nil
}
