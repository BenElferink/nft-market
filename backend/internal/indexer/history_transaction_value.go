package indexer

import (
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// A non-nil empty interval is known unbounded ledger evidence. NULL on older
// retained transactions means unavailable evidence and cannot be backfilled
// from current chain state.
type historyValidityInterval struct {
	InvalidBefore *uint64 `json:"invalidBefore,omitempty"`
	InvalidAfter  *uint64 `json:"invalidAfter,omitempty"`
}

// Ledger slots are Word64. Keep them separate from signed quantities and
// reject imprecise floats rather than rounding authenticated chain evidence.
func historySlot(value any) (uint64, bool) {
	switch n := value.(type) {
	case json.Number:
		s := n.String()
		if len(s) == 0 || len(s) > 20 {
			return 0, false
		}
		for _, digit := range s {
			if digit < '0' || digit > '9' {
				return 0, false
			}
		}
		i, err := strconv.ParseUint(s, 10, 64)
		return i, err == nil
	case uint64:
		return n, true
	default:
		i, ok := strictInteger(value)
		return uint64(i), ok && i >= 0
	}
}

func historyMintStrings(mints map[string]*big.Int) map[string]string {
	out := make(map[string]string, len(mints))
	for unit, q := range mints {
		out[unit] = q.String()
	}
	return out
}
func decodeHistoryValueEvidence(raw store.Document, mints map[string]*big.Int) (map[int]string, *historyValidityInterval, error) {
	bad := errors.New("invalid historical mint or validity evidence")
	if len(mints) > 65535 {
		return nil, nil, bad
	}
	policies := map[string]bool{}
	for unit, q := range mints {
		if !cardano.Unit.MatchString(unit) || q == nil || q.Sign() == 0 || !q.IsInt64() {
			return nil, nil, bad
		}
		policies[unit[:56]] = true
	}
	bounds := &historyValidityInterval{}
	if value, present := raw["validityInterval"]; present {
		interval := mapOf(value)
		if interval == nil || len(interval) > 2 {
			return nil, nil, bad
		}
		for key, value := range interval {
			n, ok := historySlot(value)
			if !ok {
				return nil, nil, bad
			}
			switch key {
			case "invalidBefore":
				bounds.InvalidBefore = &n
			case "invalidAfter":
				bounds.InvalidAfter = &n
			default:
				return nil, nil, bad
			}
		}
		if bounds.InvalidBefore != nil && bounds.InvalidAfter != nil && *bounds.InvalidBefore >= *bounds.InvalidAfter {
			return nil, nil, bad
		}
	}
	redeemers := map[int]string{}
	if value, present := raw["redeemers"]; present {
		values, ok := value.([]any)
		if !ok || len(values) > 65535 {
			return nil, nil, bad
		}
		for _, value := range values {
			row := mapOf(value)
			validator := mapOf(row["validator"])
			if store.String(validator, "purpose") != "mint" {
				continue
			}
			index, ok := strictInteger(validator["index"])
			datum := store.String(row, "redeemer")
			if !ok || index < 0 || index >= int64(len(policies)) || redeemers[int(index)] != "" {
				return nil, nil, bad
			}
			if _, err := cardano.Bytes(datum); err != nil {
				return nil, nil, bad
			}
			redeemers[int(index)] = datum
		}
	}
	return redeemers, bounds, nil
}
func historyMintPolicyOrder(mints map[string]*big.Int) []string {
	unique := map[string]bool{}
	for unit := range mints {
		unique[unit[:56]] = true
	}
	policies := make([]string, 0, len(unique))
	for p := range unique {
		policies = append(policies, p)
	}
	sort.Strings(policies)
	return policies
}

// Database history predating this producer has NULL evidence. Explicit JSON
// null bounds are malformed, whereas an empty object is known unbounded.
func cnftHistoricalInterval(raw json.RawMessage) (historyValidityInterval, bool) {
	out := historyValidityInterval{}
	if len(raw) == 0 || len(raw) > 128 {
		return out, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) > 2 {
		return out, false
	}
	for key, value := range fields {
		var n uint64
		if strings.TrimSpace(string(value)) == "null" || json.Unmarshal(value, &n) != nil {
			return out, false
		}
		switch key {
		case "invalidBefore":
			out.InvalidBefore = &n
		case "invalidAfter":
			out.InvalidAfter = &n
		default:
			return out, false
		}
	}
	if out.InvalidBefore != nil && out.InvalidAfter != nil && *out.InvalidBefore >= *out.InvalidAfter {
		return out, false
	}
	return out, true
}
