package cardano

import (
	"encoding/hex"
	"errors"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"math/big"
	"sort"
)

// ValidateCNFTMintRequirements is an exact operation-scoped whitelist. Its
// caller derives requirements from an authenticated source, never request JSON.
func ValidateCNFTMintRequirements(tx *Transaction, expected []CNFTMint, receipt *LegacyFeeReceipt) error {
	want := map[string]*big.Int{}
	for _, m := range expected {
		verified, e := CNFTMintRequirement(m.Policy, m.Name, m.Quantity)
		if e != nil || verified.CBOR != m.CBOR || m.Language != "PlutusV1" {
			return errors.New("CNFT mint identity differs")
		}
		u := m.Policy + m.Name
		if want[u] != nil {
			return errors.New("duplicate CNFT mint requirement")
		}
		want[u] = new(big.Int).Set(m.Quantity)
	}
	if receipt != nil {
		if want[receipt.Unit] != nil {
			return errors.New("CNFT mint aliases fee receipt")
		}
		want[receipt.Unit] = big.NewInt(1)
	}
	minted := map[string]*big.Int{}
	if m := tx.Ledger.AssetMint(); m != nil {
		for _, p := range m.Policies() {
			for _, n := range m.Assets(p) {
				minted[p.String()+hex.EncodeToString(n)] = new(big.Int).Set(m.Asset(p, n))
			}
		}
	}
	if len(minted) != len(want) {
		return errors.New("CNFT transaction mint differs from exact plan")
	}
	for u, q := range want {
		if minted[u] == nil || minted[u].Cmp(q) != 0 {
			return errors.New("CNFT mint unit or amount differs")
		}
	}
	policies := []string{}
	for u := range want {
		p := u[:56]
		if len(policies) == 0 || policies[len(policies)-1] != p {
			found := false
			for _, old := range policies {
				found = found || old == p
			}
			if !found {
				policies = append(policies, p)
			}
		}
	}
	sort.Strings(policies)
	available := script.AvailablePlutusScripts(tx.Ledger, nil)
	mintRedeemers := map[uint32]any{}
	for k, v := range tx.Ledger.Witnesses().Redeemers().Iter() {
		if k.Tag != common.RedeemerTagMint {
			continue
		}
		raw, e := v.Data.MarshalCBOR()
		if e != nil {
			return e
		}
		d, e := Datum(hex.EncodeToString(raw))
		if e != nil {
			return e
		}
		mintRedeemers[k.Index] = d
	}
	if len(mintRedeemers) != len(expected) {
		return errors.New("CNFT has missing or extra mint redeemers")
	}
	for _, m := range expected {
		index := -1
		for j, p := range policies {
			if p == m.Policy {
				index = j
			}
		}
		raw, e := Encode(mintRedeemers[uint32(index)])
		if e != nil {
			return e
		}
		expectedRaw, e := Encode(m.Redeemer)
		if e != nil {
			return e
		}
		if string(raw) != string(expectedRaw) {
			return errors.New("CNFT mint redeemer differs")
		}
		var hash common.Blake2b224
		copy(hash[:], cnftBytes(m.Policy))
		program, ok := available[hash].(common.PlutusV1Script)
		if !ok || hex.EncodeToString(program) != m.CBOR {
			return errors.New("CNFT requires its exact V1 mint program witness")
		}
	}
	return nil
}

// Final fee-signature verification can identify only this immutable companion
// policy. Source/amount binding is checked before any private authorization.
func CNFTFeeCompanionMints(tx *Transaction) ([]CNFTMint, error) {
	out := []CNFTMint{}
	mint := tx.Ledger.AssetMint()
	if mint == nil {
		return out, nil
	}
	for _, p := range mint.Policies() {
		if p.String() != CNFTActivityPolicy {
			continue
		}
		names := mint.Assets(p)
		if len(names) != 1 || hex.EncodeToString(names[0]) != CNFTActivityName || mint.Asset(p, names[0]).Sign() <= 0 {
			return nil, errors.New("invalid CNFT fee companion mint")
		}
		m, e := CNFTMintRequirement(p.String(), CNFTActivityName, mint.Asset(p, names[0]))
		if e != nil {
			return nil, e
		}
		out = append(out, m)
	}
	return out, nil
}
