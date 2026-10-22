package cardano

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"golang.org/x/crypto/blake2b"
)

const tokhunProofHash = "3f44f789aeeabb8059f56cc358f94e2559f81233df464624d865ee3a"
const tokhunProofOperator = "84bf791d7f59cc922e875065ef322ca527a300610d5b9690fac72c96"

type tokhunDeploymentProof struct {
	ID, Network, PaymentHash, Language, CBOR, BytecodeSha256 string
	SerializedBytes                                          int
	StaticProof                                              struct {
		Builtins           []string
		LiteralOperatorKey string
	}
	HistoricalWitness struct {
		TxHash, DatumHash, DatumCBOR, RedeemerCBOR string
		ValidContract                              bool
	}
}

func tokhunExactProgram(t *testing.T) (tokhunDeploymentProof, common.PlutusV1Script) {
	t.Helper()
	var f tokhunDeploymentProof
	legacyFixture(t, "tokhun-deployment.json", &f)
	raw, err := hex.DecodeString(f.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	p := common.PlutusV1Script(raw)
	sha := sha256.Sum256(raw)
	if f.ID != "tokhun-v1" || f.Network != "mainnet" || f.Language != "PlutusV1" || f.PaymentHash != tokhunProofHash || p.Hash().String() != tokhunProofHash || f.SerializedBytes != len(raw) || f.SerializedBytes != 2450 || hex.EncodeToString(sha[:]) != f.BytecodeSha256 {
		t.Fatal("Tokhun exact deployed binary identity differs")
	}
	w := f.HistoricalWitness
	datum, err := hex.DecodeString(w.DatumCBOR)
	if err != nil {
		t.Fatal(err)
	}
	dh := blake2b.Sum256(datum)
	if !w.ValidContract || w.TxHash != "24ca4ecc09f84e80860a6da15f90f5e1a6aff5c1f072485bdc30845c8472b86f" || hex.EncodeToString(dh[:]) != w.DatumHash || w.RedeemerCBOR != "40" {
		t.Fatal("Tokhun historical datum/redeemer provenance differs")
	}
	return f, p
}

// This is a proof of missing protections, not a purchase/recovery acceptance
// test. The synthetic contexts intentionally include missing inputs, outputs,
// and value conservation; no balanced transaction is constructed or submitted.
// An accepted case means the exact deployed validator does NOT enforce that
// protection. Runtime capabilities must remain disabled independently.
func TestTokhunExactDeploymentDoesNotAuthenticateWalletActions(t *testing.T) {
	_, program := tokhunExactProgram(t)
	var f struct {
		ProtocolMajor uint
		ScriptHash    string
		Vectors       []struct {
			Name, DatumCBOR, RedeemerCBOR, ContextCBOR string
			Expected                                   bool
			Aiken                                      struct{ Success bool }
		}
	}
	legacyFixture(t, "tokhun-program-vectors.json", &f)
	if f.ProtocolMajor != 11 || f.ScriptHash != tokhunProofHash || len(f.Vectors) != 27 {
		t.Fatal("Tokhun semantic proof vectors missing")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	if len(model) == 0 {
		t.Fatal("missing V1 cost model")
	}
	params := make([]int64, len(model))
	for i := range params {
		v, ok := model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V1 cost model parameter")
		}
		params[i] = v
	}
	eval, err := common.PooledEvalContext(lang.LanguageVersionV1, f.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	accepted, rejected := 0, 0
	for _, v := range f.Vectors {
		if seen[v.Name] {
			t.Fatal("duplicate proof case", v.Name)
		}
		seen[v.Name] = true
		t.Run(v.Name, func(t *testing.T) {
			decode := func(raw string) data.PlutusData {
				b, err := hex.DecodeString(raw)
				if err != nil {
					t.Fatal(err)
				}
				d, err := data.Decode(b)
				if err != nil {
					t.Fatal(err)
				}
				return d
			}
			units, err := program.Evaluate(decode(v.DatumCBOR), decode(v.RedeemerCBOR), decode(v.ContextCBOR), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, eval)
			if (err == nil) != v.Expected || v.Aiken.Success != v.Expected {
				t.Fatalf("exact deployed program/independent Aiken evidence mismatch: %v", err)
			}
			if units.Memory <= 0 || units.Steps <= 0 {
				t.Fatal("program execution did not consume a budget")
			}
		})
		if v.Expected {
			accepted++
		} else {
			rejected++
		}
	}
	if accepted != 22 || rejected != 5 {
		t.Fatal("missing acceptance or malformed-decoder control evidence")
	}
	for _, name := range []string{"historical-structure-no-signers", "historical-structure-unrelated-signer", "historical-structure-operator-signer", "no-inputs-no-outputs-no-signers", "arbitrary-datum-bytes", "constructor-redeemer", "all-outputs-removed", "all-inputs-removed", "all-output-addresses-replaced", "all-output-assets-removed-and-amounts-one", "unrelated-spending-purpose-reference", "source-datum-hash-replaced", "malformed-context-not-a-constructor", "malformed-signer-not-bytes"} {
		if !seen[name] {
			t.Fatal("required missing-invariant proof absent", name)
		}
	}
}

// Inspect the actual Flat AST, avoiding an assumption based on the human
// readable decompilation. Its terminal predicate is the root argument:
//
// [ [ (lam ignored [ [ [ (lam true false identity operator datum redeemer context true)
//
//	ScottTrue ] ScottFalse ] Identity ]) Identity ] EmbeddedOperator ]
//
// The seven-argument lambda returns its first argument (De Bruijn index 7).
// Once ScottTrue/ScottFalse/Identity have been applied, the remaining operator,
// datum, redeemer and context binders are all unused. Thus it cannot enforce
// cancellation ownership, payment/asset delivery, an offer target or datum
// commitment. Ledger phase one still authenticates the source datum hash; these
// phase-two mutations cannot bypass that check. The wrapper can still fail
// while decoding malformed context.
func TestTokhunExactFlatPredicateHasNoAuthorityOrCommitmentDependency(t *testing.T) {
	fixture, script := tokhunExactProgram(t)
	var flat []byte
	if err := Decode([]byte(script), &flat); err != nil {
		t.Fatal(err)
	}
	program, err := syn.DecodeDeBruijn(flat)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(n syn.Term[syn.DeBruijn]) *syn.Apply[syn.DeBruijn] {
		t.Helper()
		a, ok := n.(*syn.Apply[syn.DeBruijn])
		if !ok {
			t.Fatalf("expected application, got %T", n)
		}
		return a
	}
	lambda := func(n syn.Term[syn.DeBruijn]) *syn.Lambda[syn.DeBruijn] {
		t.Helper()
		l, ok := n.(*syn.Lambda[syn.DeBruijn])
		if !ok {
			t.Fatalf("expected lambda, got %T", n)
		}
		return l
	}
	variable := func(n syn.Term[syn.DeBruijn], index syn.DeBruijn) {
		t.Helper()
		v, ok := n.(*syn.Var[syn.DeBruijn])
		if !ok || v.Name != index {
			t.Fatalf("expected variable %d, got %#v", index, n)
		}
	}
	identity := func(n syn.Term[syn.DeBruijn]) { t.Helper(); variable(lambda(n).Body, 1) }
	scottBool := func(n syn.Term[syn.DeBruijn], index syn.DeBruijn) {
		t.Helper()
		d, ok := n.(*syn.Delay[syn.DeBruijn])
		if !ok {
			t.Fatalf("expected delayed Scott boolean, got %T", n)
		}
		variable(lambda(lambda(d.Term).Body).Body, index)
	}
	root := apply(program.Term)
	predicate := apply(root.Argument)
	partial := apply(predicate.Function)
	identity(partial.Argument)
	ignored := lambda(partial.Function)
	body := apply(ignored.Body)
	identity(body.Argument)
	second := apply(body.Function)
	scottBool(second.Argument, 1) // Scott False selects its second parameter.
	first := apply(second.Function)
	scottBool(first.Argument, 2) // Scott True selects its first parameter.
	var term syn.Term[syn.DeBruijn] = first.Function
	for range 7 {
		term = lambda(term).Body
	}
	variable(term, 7) // All four remaining authorization/action arguments are unused.

	builtins := map[string]bool{}
	byteConstants := [][]byte{}
	var visit func(syn.Term[syn.DeBruijn])
	visit = func(n syn.Term[syn.DeBruijn]) {
		switch n := n.(type) {
		case *syn.Apply[syn.DeBruijn]:
			visit(n.Function)
			visit(n.Argument)
		case *syn.Lambda[syn.DeBruijn]:
			visit(n.Body)
		case *syn.Delay[syn.DeBruijn]:
			visit(n.Term)
		case *syn.Force[syn.DeBruijn]:
			visit(n.Term)
		case *syn.Builtin:
			builtins[n.DefaultFunction.String()] = true
		case *syn.Constant:
			if b, ok := n.Con.(*syn.ByteString); ok {
				byteConstants = append(byteConstants, b.Inner)
			}
		case *syn.Var[syn.DeBruijn], *syn.Error:
		default:
			t.Fatalf("unexpected node in V1 proof: %T", n)
		}
	}
	visit(program.Term)
	names := make([]string, 0, len(builtins))
	for n := range builtins {
		names = append(names, n)
	}
	slices.Sort(names)
	expected := []string{"chooseList", "equalsInteger", "fstPair", "headList", "ifThenElse", "sndPair", "tailList", "trace", "unBData", "unConstrData", "unIData", "unListData", "unMapData"}
	if !slices.Equal(names, expected) || !slices.Equal(names, fixture.StaticProof.Builtins) {
		t.Fatal("Tokhun builtin census differs", names)
	}
	operator, _ := hex.DecodeString(tokhunProofOperator)
	if len(byteConstants) != 1 || !bytes.Equal(byteConstants[0], operator) || fixture.StaticProof.LiteralOperatorKey != tokhunProofOperator {
		t.Fatal("Tokhun literal-key evidence differs")
	}
	// No hash, signature, byte equality, arithmetic or value-comparison builtin
	// exists anywhere in this exact program. The embedded key is demonstrably
	// passed into an unused predicate parameter; it is not an operator gate.
}
