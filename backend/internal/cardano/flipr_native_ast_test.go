package cardano

import (
	"math/big"
	"testing"

	"github.com/blinklabs-io/plutigo/builtin"
	"github.com/blinklabs-io/plutigo/syn"
)

// Named test-only AST keeps lexical binder identities, independent of compiler
// pretty-printer names. This inspects the complete decoded deployed program.
type fliprNativeTerm struct {
	kind     string
	name     int
	function builtin.DefaultFunction
	integer  *big.Int
	children []*fliprNativeTerm
}

func fliprNativeNamed(t *testing.T, term syn.Term[syn.DeBruijn], scope []int, next *int) *fliprNativeTerm {
	t.Helper()
	node := &fliprNativeTerm{}
	switch v := term.(type) {
	case *syn.Var[syn.DeBruijn]:
		node.kind = "var"
		index := int(v.Name)
		if index < 1 || index > len(scope) {
			t.Fatal("open deployed program")
		}
		node.name = scope[len(scope)-index]
	case *syn.Lambda[syn.DeBruijn]:
		node.kind = "lambda"
		node.name = *next
		*next++
		node.children = []*fliprNativeTerm{fliprNativeNamed(t, v.Body, append(append([]int{}, scope...), node.name), next)}
	case *syn.Apply[syn.DeBruijn]:
		node.kind = "apply"
		node.children = []*fliprNativeTerm{fliprNativeNamed(t, v.Function, scope, next), fliprNativeNamed(t, v.Argument, scope, next)}
	case *syn.Delay[syn.DeBruijn]:
		node.kind = "delay"
		node.children = []*fliprNativeTerm{fliprNativeNamed(t, v.Term, scope, next)}
	case *syn.Force[syn.DeBruijn]:
		node.kind = "force"
		node.children = []*fliprNativeTerm{fliprNativeNamed(t, v.Term, scope, next)}
	case *syn.Builtin:
		node.kind = "builtin"
		node.function = v.DefaultFunction
	case *syn.Constant:
		node.kind = "constant"
		if i, ok := v.Con.(*syn.Integer); ok {
			node.integer = i.Inner
		}
	case *syn.Error:
		node.kind = "error"
	default:
		t.Fatalf("unexpected V1 term %T", term)
	}
	return node
}
func fliprNativeWalk(node *fliprNativeTerm, visit func(*fliprNativeTerm)) {
	visit(node)
	for _, child := range node.children {
		fliprNativeWalk(child, visit)
	}
}
func fliprNativeUnapply(node *fliprNativeTerm) (*fliprNativeTerm, []*fliprNativeTerm) {
	args := []*fliprNativeTerm{}
	for node.kind == "apply" {
		args = append([]*fliprNativeTerm{node.children[1]}, args...)
		node = node.children[0]
	}
	return node, args
}
func fliprNativeResolve(node *fliprNativeTerm, bindings map[int]*fliprNativeTerm) *fliprNativeTerm {
	for range 2048 {
		if node.kind == "force" || node.kind == "delay" {
			node = node.children[0]
			continue
		}
		if node.kind == "var" && bindings[node.name] != nil {
			node = bindings[node.name]
			continue
		}
		return node
	}
	return &fliprNativeTerm{kind: "cycle"}
}
func fliprNativeRawForce(node *fliprNativeTerm) *fliprNativeTerm {
	for node.kind == "force" {
		node = node.children[0]
	}
	return node
}

func TestFliprNativeCompleteASTHasExactlyBuyAndOwnerCancelDispatcher(t *testing.T) {
	var fixture struct{ Profiles []struct{ ID, CBOR string } }
	legacyFixture(t, "legacy-deployments.json", &fixture)
	var flat []byte
	for _, p := range fixture.Profiles {
		if p.ID == "flipr-v2" {
			if err := Decode(legacyPurchaseHex(t, p.CBOR), &flat); err != nil {
				t.Fatal(err)
			}
		}
	}
	decoded, err := syn.DecodeDeBruijn(flat)
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	ast := fliprNativeNamed(t, decoded.Term, nil, &next)
	bindings := map[int]*fliprNativeTerm{}
	fliprNativeWalk(ast, func(node *fliprNativeTerm) {
		root, args := fliprNativeUnapply(node)
		for _, arg := range args {
			if root.kind != "lambda" {
				break
			}
			bindings[root.name] = arg
			root = root.children[0]
		}
	})
	strip := func(node *fliprNativeTerm) *fliprNativeTerm {
		for range 2048 {
			root, args := fliprNativeUnapply(node)
			if len(args) == 0 || root.kind != "lambda" {
				return node
			}
			consumed := 0
			for consumed < len(args) && root.kind == "lambda" {
				bindings[root.name] = args[consumed]
				root = root.children[0]
				consumed++
			}
			for _, arg := range args[consumed:] {
				root = &fliprNativeTerm{kind: "apply", children: []*fliprNativeTerm{root, arg}}
			}
			node = root
		}
		t.Fatal("entry let expansion exceeded bound")
		return nil
	}
	core := strip(ast)
	parameters := []int{}
	for range 3 {
		if core.kind != "lambda" {
			t.Fatal("unexpected validator entry", core.kind)
		}
		parameters = append(parameters, core.name)
		core = strip(core.children[0])
	}
	// Unapplied entry parameters are datum, redeemer, ScriptContext; local lets
	// between their lambdas do not change those external argument positions.
	redeemer := parameters[1]
	indexAlias := -1
	redeemerUses := 0
	fliprNativeWalk(ast, func(node *fliprNativeTerm) {
		if node.kind == "var" && node.name == redeemer {
			redeemerUses++
		}
	})
	for name, value := range bindings {
		root, args := fliprNativeUnapply(fliprNativeResolve(value, bindings))
		root = fliprNativeResolve(root, bindings)
		if root.kind != "builtin" || root.function != builtin.FstPair || len(args) != 1 {
			continue
		}
		inner, arguments := fliprNativeUnapply(args[0])
		inner = fliprNativeResolve(inner, bindings)
		if inner.kind == "builtin" && inner.function == builtin.UnConstrData && len(arguments) == 1 && arguments[0].kind == "var" && arguments[0].name == redeemer {
			if indexAlias >= 0 {
				t.Fatal("ambiguous redeemer decoder")
			}
			indexAlias = name
		}
	}
	if redeemerUses != 1 || indexAlias < 0 {
		t.Fatal("redeemer fields acquired an additional semantic use", redeemerUses, indexAlias)
	}
	comparison := func(node *fliprNativeTerm) (int, bool) {
		root, args := fliprNativeUnapply(node)
		root = fliprNativeResolve(root, bindings)
		if root.kind != "builtin" || root.function != builtin.EqualsInteger || len(args) != 2 {
			return 0, false
		}
		left := fliprNativeRawForce(args[0])
		right := args[1]
		if left.kind != "var" || left.name != indexAlias || right.kind != "constant" || right.integer == nil || !right.integer.IsInt64() {
			return 0, false
		}
		return int(right.integer.Int64()), true
	}
	type branch struct{ yes, no *fliprNativeTerm }
	branches := map[int]branch{}
	uses := 0
	comparisons := 0
	fliprNativeWalk(ast, func(node *fliprNativeTerm) {
		if node.kind == "var" && node.name == indexAlias {
			uses++
		}
		if _, ok := comparison(node); ok {
			comparisons++
		}
		root, args := fliprNativeUnapply(node)
		root = fliprNativeResolve(root, bindings)
		if root.kind != "builtin" || root.function != builtin.IfThenElse || len(args) != 3 {
			return
		}
		if index, ok := comparison(args[0]); ok {
			if _, duplicate := branches[index]; duplicate {
				t.Fatal("duplicate redeemer selector")
			}
			branches[index] = branch{yes: args[1], no: args[2]}
		}
	})
	if comparisons != 2 || uses != 2 || len(branches) != 2 || branches[0].yes == nil || branches[1].yes == nil {
		t.Fatal("unexpected additional redeemer branch", comparisons, uses, len(branches))
	}
	booleanRole := func(node *fliprNativeTerm) int {
		if node.kind != "lambda" {
			return -1
		}
		value := fliprNativeResolve(node.children[0], bindings)
		if value.kind != "lambda" || value.children[0].kind != "lambda" {
			return -1
		}
		a, b := value.name, value.children[0].name
		leaf := value.children[0].children[0]
		if leaf.kind != "var" {
			return -1
		}
		if leaf.name == a {
			return 0
		}
		if leaf.name == b {
			return 1
		}
		return -1
	}
	if booleanRole(branches[0].yes) != 0 || booleanRole(branches[1].yes) != 1 {
		t.Fatal("buy/cancel selector changed")
	}
	fallback := branches[0].no
	if fallback.kind != "lambda" {
		t.Fatal("missing exhaustive fallback")
	}
	root, args := fliprNativeUnapply(fallback.children[0])
	root = fliprNativeResolve(root, bindings)
	if root.kind != "lambda" || root.children[0].kind != "error" || len(args) != 1 {
		t.Fatal("alternative constructors no longer unconditionally fail")
	}
	// C1's fallback must contain exactly the C0 comparison. Combined with the
	// only two uses of the redeemer index, no third constructor has a branch.
	zeroComparisons := 0
	fliprNativeWalk(branches[1].no, func(node *fliprNativeTerm) {
		if index, ok := comparison(node); ok && index == 0 {
			zeroComparisons++
		}
	})
	if zeroComparisons != 1 {
		t.Fatal("selector fallback no longer exclusively C0")
	}
}
