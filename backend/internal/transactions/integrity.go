package transactions

import (
	"errors"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/fxamacker/cbor/v2"
)

// Script evaluation alone does not validate the body's script integrity hash.
// Bind it independently to the exact witness preimages and current language
// views. Re-encoding a datum would change the hash of valid historical orders.
func checkScriptDataIntegrity(tx *cardano.Transaction, p provider.Protocol, rows []cardano.UTxO) error {
	var witnesses map[uint64]cbor.RawMessage
	if err := cardano.Decode(tx.Witness, &witnesses); err != nil {
		return err
	}
	hasRedeemers := false
	for range tx.Ledger.Witnesses().Redeemers().Iter() {
		hasRedeemers = true
		break
	}
	hasDatums := len(tx.Ledger.Witnesses().PlutusData()) > 0
	declared := tx.Ledger.ScriptDataHash()
	if !hasRedeemers && !hasDatums {
		if declared != nil {
			return common.ExtraneousScriptDataHashError{Provided: *declared}
		}
		return nil
	}
	if declared == nil {
		return common.MissingScriptDataHashError{}
	}
	byRef := make(map[string]common.Utxo, len(rows))
	for _, row := range rows {
		address, err := common.NewAddress(row.Address)
		if err != nil {
			return err
		}
		output := &babbage.BabbageTransactionOutput{OutputAddress: address}
		if row.ReferenceScript != nil {
			raw, err := cardano.Bytes(row.ReferenceScript.CBOR)
			if err != nil {
				return err
			}
			var reference common.Script
			switch row.ReferenceScript.Language {
			case "PlutusV1":
				reference = common.PlutusV1Script(raw)
			case "PlutusV2":
				reference = common.PlutusV2Script(raw)
			case "PlutusV3":
				reference = common.PlutusV3Script(raw)
			case "Native":
				var native common.NativeScript
				if err := cardano.Decode(raw, &native); err != nil {
					return err
				}
				reference = native
			default:
				return errors.New("unsupported script integrity language")
			}
			output.TxOutScriptRef = &common.ScriptRef{Script: reference}
		}
		byRef[row.Ref.String()] = common.Utxo{Id: shelley.NewShelleyTransactionInput(row.TxHash, int(row.Index)), Output: output}
	}
	view := script.TxScriptView{}
	for index, inputs := range [][]common.TransactionInput{tx.Ledger.Inputs(), tx.Ledger.ReferenceInputs()} {
		for _, input := range inputs {
			resolved, ok := byRef[input.String()]
			if !ok {
				return errors.New("script integrity input is unresolved")
			}
			if index == 0 {
				view.ResolvedInputs = append(view.ResolvedInputs, resolved)
			} else {
				view.ResolvedReferenceInputs = append(view.ResolvedReferenceInputs, resolved)
			}
		}
	}
	available := script.AvailablePlutusScripts(tx.Ledger, view.AllResolvedInputs())
	view = view.WithAvailableScripts(tx.Ledger, available)
	versions := view.UsedPlutusVersions()
	models := make(map[uint][]int64, len(versions))
	for version := range versions {
		name := "PlutusV" + strconv.FormatUint(uint64(version+1), 10)
		model := p.CostModels[name]
		if len(model) == 0 {
			return common.MissingCostModelError{Version: version}
		}
		params := make([]int64, len(model))
		for index := range params {
			value, ok := model[strconv.Itoa(index)]
			if !ok {
				return errors.New("noncontiguous script integrity cost model")
			}
			params[index] = value
		}
		models[version] = params
	}
	languages, err := common.EncodeLangViews(versions, models)
	if err != nil {
		return err
	}
	// Empty redeemers in Conway use an empty map. Nonempty fields retain
	// their original array/map/set headers, constructor lists and map order.
	redeemers := witnesses[5]
	if len(redeemers) == 0 {
		redeemers = []byte{0xa0}
	}
	preimage := append([]byte(nil), redeemers...)
	if hasDatums {
		preimage = append(preimage, witnesses[4]...)
	}
	preimage = append(preimage, languages...)
	computed := common.Blake2b256Hash(preimage)
	if computed != *declared {
		return common.ScriptDataHashMismatchError{Declared: *declared, Computed: computed}
	}
	return nil
}
