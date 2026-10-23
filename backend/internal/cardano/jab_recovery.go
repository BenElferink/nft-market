package cardano

import "errors"

type JabRecoveryDatum struct {
	Owner, Address string
	// A displayable target is derived only from the authenticated offer datum.
	// It never restricts which actual escrow assets cancellation must return.
	TargetKind, Policy, Name string
}

func jabRecoveryTypedCredential(v any) bool {
	index, f, ok := Constr(v)
	if !ok || index > 1 || len(f) != 1 {
		return false
	}
	_, ok = f[0].([]byte)
	return ok
}
func jabRecoveryTypedAddress(v any) bool {
	f, ok := jabFields(v, 0, 2)
	if !ok || !jabRecoveryTypedCredential(f[0]) {
		return false
	}
	if _, ok := jabFields(f[1], 1, 0); ok {
		return true
	}
	some, ok := jabFields(f[1], 0, 1)
	if !ok {
		return false
	}
	if inline, ok := jabFields(some[0], 0, 1); ok {
		return jabRecoveryTypedCredential(inline[0])
	}
	if pointer, ok := jabFields(some[0], 1, 3); ok {
		for _, value := range pointer {
			if integer(value) == nil {
				return false
			}
		}
		return true
	}
	return false
}
func jabRecoveryWithdrawal(v any) bool {
	if address, ok := jabFields(v, 0, 1); ok {
		return jabRecoveryTypedAddress(address[0])
	}
	token, ok := jabFields(v, 1, 1)
	if !ok {
		return false
	}
	pair, ok := jabFields(token[0], 0, 2)
	if !ok {
		return false
	}
	_, bytes := pair[0].([]byte)
	return bytes && integer(pair[1]) != nil
}
func jabRecoveryOption(v any, validate func(any) bool) bool {
	if _, ok := jabFields(v, 1, 0); ok {
		return true
	}
	some, ok := jabFields(v, 0, 1)
	return ok && validate(some[0])
}
func jabRecoveryRoyalty(v any) bool {
	f, ok := jabFields(v, 0, 2)
	return ok && integer(f[0]) != nil && jabRecoveryWithdrawal(f[1])
}
func jabRecoveryWanted(v any) bool {
	if any, ok := jabFields(v, 1, 1); ok {
		_, ok = any[0].([]byte)
		return ok
	}
	specific, ok := jabFields(v, 0, 1)
	if !ok {
		return false
	}
	asset, ok := jabFields(specific[0], 0, 2)
	if !ok {
		return false
	}
	_, p := asset[0].([]byte)
	_, n := asset[1].([]byte)
	return p && n
}

// ParseJabRecoveryDatum enforces the exact typed V2 datum envelope without
// importing buy/fill economics. Original hash authentication, live Value,
// owner authority, refund and exact-program evaluation remain caller duties.
func ParseJabRecoveryDatum(raw any, profile, network string) (*JabRecoveryDatum, error) {
	bad := errors.New("unsupported typed JOB V2 recovery datum")
	if network != "mainnet" || profile != "jab-instant-buy" && profile != "jab-offer" {
		return nil, bad
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	count, last := 5, 4
	if profile == "jab-offer" {
		count, last = 6, 5
	}
	f, ok := jabFields(v, 0, count)
	if !ok || !jabRecoveryTypedAddress(f[0]) || !jabRecoveryWithdrawal(f[1]) || !jabRecoveryOption(f[2], jabRecoveryWithdrawal) || integer(f[3]) == nil || profile == "jab-offer" && !jabRecoveryWanted(f[4]) || !jabRecoveryOption(f[last], jabRecoveryRoyalty) {
		return nil, bad
	}
	ownerFields, _ := jabFields(f[0], 0, 2)
	payment, keyPayment := jabFields(ownerFields[0], 0, 1)
	if !keyPayment || hexField(payment[0], 28) == "" {
		return nil, bad
	}
	owner := hexField(payment[0], 28)
	full := ""
	some, someOK := jabFields(ownerFields[1], 0, 1)
	var pointer []any
	var isPointer bool
	if someOK {
		pointer, isPointer = jabFields(some[0], 1, 3)
	}
	pointerFits := true
	if isPointer {
		for i, maximum := range []uint64{0xffffffff, 0xffff, 0xffff} {
			component := integer(pointer[i])
			if component == nil || !component.IsUint64() || component.Uint64() > maximum {
				pointerFits = false
			}
		}
	}
	if address, ordinary := DecodePlutusMarketAddress(f[0], network); ordinary == nil && pointerFits {
		full = address
	} else {
		if !isPointer {
			return nil, bad
		}
		// Out-of-range pointer staking data does not grant cancellation authority.
		// Match the browser Word32/Word16 limits rather than SDK normalization. Preserve
		// the authenticated payment key in an ordinary enterprise refund.
		full, err = FromKeys(owner, "", network)
	}
	if err != nil {
		return nil, err
	}
	recovery := &JabRecoveryDatum{Owner: owner, Address: full}
	if profile == "jab-offer" {
		if any, ok := jabFields(f[4], 1, 1); ok {
			recovery.Policy = hexField(any[0], 28)
			if recovery.Policy != "" {
				recovery.TargetKind = "collection"
			}
		} else if specific, ok := jabFields(f[4], 0, 1); ok {
			asset, _ := jabFields(specific[0], 0, 2)
			name, nameOK := legacyName(asset[1])
			policy := hexField(asset[0], 28)
			if nameOK && policy != "" {
				recovery.TargetKind, recovery.Policy, recovery.Name = "asset", policy, name
			}
		}
	}
	return recovery, nil
}
