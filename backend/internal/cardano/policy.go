package cardano

import (
	"errors"
	"sort"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// NativePolicyExpiry returns the first slot at which minting is permanently
// impossible. Nil means there is no permanent time lock. Key possession is not
// inferred: signature clauses are treated as potentially satisfiable.
//
// Evaluate every time boundary, not just today's slot or the first 'before'
// clause: an 'after' branch can reopen a policy and a signature branch in an
// 'any' can keep it open forever. A completely unsatisfiable script expires at 0.
func NativePolicyExpiry(policy, wire string) (*uint64, error) {
	raw, err := Bytes(wire)
	if err != nil || !Policy.MatchString(policy) {
		return nil, errors.New("invalid native policy evidence")
	}
	var value any
	if err := Decode(raw, &value); err != nil {
		return nil, err
	}
	boundaries := map[uint64]bool{0: true}
	nodes := 0
	n, err := parsePolicyNode(value, boundaries, &nodes)
	if err != nil {
		return nil, err
	}
	// Blink's decoder retains the original encoding when hashing, including
	// valid noncanonical CBOR. Hash the supplied preimage without re-encoding it.
	var script common.NativeScript
	if err := Decode(raw, &script); err != nil || script.Hash().String() != strings.ToLower(policy) {
		return nil, errors.New("native script does not match policy hash")
	}
	points := make([]uint64, 0, len(boundaries))
	for point := range boundaries {
		points = append(points, point)
	}
	sort.Slice(points, func(i, j int) bool { return points[i] < points[j] })
	var expiry uint64
	for i, point := range points {
		if n.possible(point) {
			if i == len(points)-1 {
				return nil, nil
			}
			expiry = points[i+1]
		}
	}
	return &expiry, nil
}

type policyNode struct {
	kind     uint64
	slot     uint64
	required int64
	children []policyNode
}

func parsePolicyNode(value any, boundaries map[uint64]bool, nodes *int) (policyNode, error) {
	*nodes++
	bad := errors.New("unsupported or malformed native policy")
	if *nodes > 512 {
		return policyNode{}, bad
	}
	row, ok := value.([]any)
	if !ok || len(row) < 2 {
		return policyNode{}, bad
	}
	kind, ok := row[0].(uint64)
	if !ok {
		return policyNode{}, bad
	}
	n := policyNode{kind: kind}
	switch kind {
	case 0:
		key, ok := row[1].([]byte)
		if len(row) != 2 || !ok || len(key) != 28 {
			return n, bad
		}
	case 1, 2, 3:
		index := 1
		if kind == 3 {
			if len(row) != 3 {
				return n, bad
			}
			switch v := row[1].(type) {
			case uint64:
				if v > 1<<63-1 {
					return n, bad
				}
				n.required = int64(v)
			case int64:
				n.required = v
			default:
				return n, bad
			}
			index = 2
		} else if len(row) != 2 {
			return n, bad
		}
		children, ok := row[index].([]any)
		if !ok {
			return n, bad
		}
		for _, child := range children {
			c, err := parsePolicyNode(child, boundaries, nodes)
			if err != nil {
				return n, err
			}
			n.children = append(n.children, c)
		}
	case 4, 5:
		if len(row) != 2 {
			return n, bad
		}
		var ok bool
		n.slot, ok = row[1].(uint64)
		if !ok {
			return n, bad
		}
		boundaries[n.slot] = true
	default:
		return n, bad
	}
	return n, nil
}

func (n policyNode) possible(slot uint64) bool {
	switch n.kind {
	case 0:
		return true
	case 4:
		return slot >= n.slot
	case 5:
		return slot < n.slot
	default:
		var count int64
		for _, child := range n.children {
			if child.possible(slot) {
				count++
			}
		}
		switch n.kind {
		case 1:
			return count == int64(len(n.children))
		case 2:
			return count > 0
		default:
			return count >= n.required
		}
	}
}
