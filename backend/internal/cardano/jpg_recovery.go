package cardano

// Eager typed decoding remains part of JPG cancellation. Economic signs and
// minima are irrelevant to this branch, but malformed payout structures are
// not advertised as spendable owner recovery.
func typedJPGRecoveryPayouts(raw any, profile, network string) bool {
	rows, ok := raw.([]any)
	if !ok || len(rows) > 32 {
		return false
	}
	for _, row := range rows {
		i, f, ok := Constr(row)
		if !ok || i != 0 || len(f) != 2 {
			return false
		}
		if _, err := DecodePlutusMarketAddress(f[0], network); err != nil {
			return false
		}
		if profile == "jpg-v3-ask" {
			if integer(f[1]) == nil {
				return false
			}
			continue
		}
		values, ok := dataMap(f[1])
		if !ok || len(values) > 64 {
			return false
		}
		for policy, tuple := range values {
			p, valid := bytesKey(policy)
			i, value, ok := Constr(tuple)
			if !valid || len(p) != 0 && len(p) != 28 || !ok || i != 0 || len(value) != 2 || integer(value[0]) == nil {
				return false
			}
			tokens, ok := dataMap(value[1])
			if !ok || len(tokens) > 64 {
				return false
			}
			for name, q := range tokens {
				n, ok := bytesKey(name)
				if !ok || len(n) > 32 || integer(q) == nil {
					return false
				}
			}
		}
	}
	return true
}
