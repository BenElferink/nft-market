package cardano

import "errors"

// JabPointer is a ledger staking pointer. These bounds deliberately match the
// physical ledger and browser; larger typed integers remain recovery-only.
type JabPointer struct{ Slot, TxIndex, CertIndex uint64 }

func jabPointerData(p *JabPointer) (any, error) {
	if p == nil || p.Slot > 0xffffffff || p.TxIndex > 0xffff || p.CertIndex > 0xffff {
		return nil, errors.New("JOB staking pointer exceeds ledger bounds")
	}
	return jabConstr(1, p.Slot, p.TxIndex, p.CertIndex), nil
}
func jabParsePointer(v any) (*JabPointer, bool) {
	f, ok := jabFields(v, 1, 3)
	if !ok {
		return nil, false
	}
	values := make([]uint64, 3)
	for i, max := range []uint64{0xffffffff, 0xffff, 0xffff} {
		n := integer(f[i])
		if n == nil || !n.IsUint64() || n.Uint64() > max {
			return nil, false
		}
		values[i] = n.Uint64()
	}
	return &JabPointer{values[0], values[1], values[2]}, true
}
func jabPointerFromBytes(raw []byte) (*JabPointer, error) {
	values := make([]uint64, 3)
	offset := 0
	for i, max := range []uint64{0xffffffff, 0xffff, 0xffff} {
		done := false
		for count := 0; count < 10 && offset < len(raw); count++ {
			b := raw[offset]
			offset++
			if values[i] > max>>7 {
				return nil, errors.New("JOB staking pointer exceeds ledger bounds")
			}
			values[i] = values[i]<<7 | uint64(b&127)
			if values[i] > max {
				return nil, errors.New("JOB staking pointer exceeds ledger bounds")
			}
			if b&128 == 0 {
				done = true
				break
			}
		}
		if !done {
			return nil, errors.New("invalid JOB staking pointer bytes")
		}
	}
	if offset != len(raw) {
		return nil, errors.New("trailing JOB staking pointer bytes")
	}
	return &JabPointer{values[0], values[1], values[2]}, nil
}
