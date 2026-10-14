package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
)

type registryFixture struct {
	f  *fixture
	op RegistryOperation
}

func registryData(t *testing.T, policy, owner string, bps uint64, metadata, stake, next string) cbor.Tag {
	option := func(raw string) cbor.Tag {
		if raw == "" {
			return constr(1)
		}
		return constr(0, decodeHex(t, raw))
	}
	return constr(0, decodeHex(t, policy), decodeHex(t, owner), bps, decodeHex(t, metadata), option(stake), option(next))
}
func registryThread(next string) cbor.Tag {
	if next == "" {
		return constr(0, constr(1))
	}
	raw, _ := hex.DecodeString(next)
	return constr(0, constr(0, raw))
}
func mintOne(t *testing.T, policy, name string, quantity int64) map[cbor.ByteString]any {
	return map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, policy))): map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, name))): quantity}}
}

func newRegistryFixture(t *testing.T, action string) *registryFixture {
	f := newFixture(t)
	f.provider.rows = f.provider.rows[:1]
	f.service.Release.ServiceAddress = f.wallet
	f.provider.rows[0].Assets = nil
	funding := f.provider.rows[0]
	f.service.Release.Seed = funding.Ref.String()
	owner := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	policy := f.unit[:56]
	metadata := strings.Repeat("99", 32)
	registryAddress := f.service.Release.Scripts["registry"].Address
	registryPolicy := f.service.Release.Scripts["registry"].Hash
	newOwner, e := cardano.FromKeys(strings.Repeat("55", 28), strings.Repeat("66", 28), "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	collateral := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("77", 32), Index: 0}, Address: f.wallet, Lovelace: "5000000"}
	f.provider.rows = append(f.provider.rows, collateral)
	f.body[13] = cbor.Tag{Number: 258, Content: []any{txInput(t, collateral.Ref)}}
	f.body[17] = uint64(5000000)
	op := RegistryOperation{Action: action, Policy: policy}
	if action == "initialize" {
		op.Policy = ""
		f.body[9] = mintOne(t, registryPolicy, registryRootName, 1)
		f.outputs = []any{output(t, registryAddress, 3000000, registryPolicy+registryRootName, 1, registryThread("")), output(t, f.wallet, 16800000, "", 0, nil)}
	} else {
		name := policy
		coins := uint64(2000000)
		datum := registryData(t, policy, owner, 500, metadata, "", strings.Repeat("bb", 28))
		if action == "publish" {
			name = registryRootName
			coins = 3000000
			datum = registryThread(strings.Repeat("bb", 28))
		}
		record := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cd", 32), Index: 0}, Address: registryAddress, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: registryPolicy + name, Quantity: "1"}}, Datum: hex.EncodeToString(enc(t, datum)), DatumType: "inline"}
		if action == "publish" {
			record.Lovelace = "3000000"
		}
		f.provider.rows = append(f.provider.rows, record)
		f.body[0] = cbor.Tag{Number: 258, Content: []any{txInput(t, funding.Ref), txInput(t, record.Ref)}}
		nextDatum := datum
		switch action {
		case "publish":
			op.Predecessor = &record.Ref
			op.Royalty = "500"
			op.Metadata = metadata
			nextDatum = registryThread(policy)
			f.body[9] = mintOne(t, registryPolicy, policy, 1)
		case "update":
			op.Royalty = "750"
			op.Metadata = strings.Repeat("88", 32)
			nextDatum = registryData(t, policy, owner, 750, op.Metadata, "", strings.Repeat("bb", 28))
		case "transfer", "claim":
			op.NewOwner = newOwner
			nextDatum = registryData(t, policy, strings.Repeat("55", 28), 500, metadata, strings.Repeat("66", 28), strings.Repeat("bb", 28))
		}
		f.outputs = []any{output(t, registryAddress, coins, registryPolicy+name, 1, nextDatum), output(t, f.wallet, 2000000, "", 0, payTag(t, record.Ref, 5)), output(t, f.wallet, 17800000, "", 0, nil)}
		if action == "publish" {
			created := registryData(t, policy, owner, 500, metadata, "", strings.Repeat("bb", 28))
			f.outputs = append(f.outputs, output(t, registryAddress, 2000000, registryPolicy+policy, 1, created))
			f.outputs[2].(map[uint64]any)[1] = uint64(15800000)
		}
	}
	f.refresh(t)
	return &registryFixture{f: f, op: op}
}
func (r *registryFixture) request() RegistryRequest {
	return RegistryRequest{CBOR: r.f.request.CBOR, BodyHash: r.f.request.BodyHash, Witnesses: r.f.request.Witnesses, Wallet: r.f.request.Wallet, Operation: r.op}
}
func TestRegistryPrivateFixturesForAllOperatorActions(t *testing.T) {
	for _, action := range []string{"initialize", "publish", "update", "transfer", "claim"} {
		t.Run(action, func(t *testing.T) {
			r := newRegistryFixture(t, action)
			v, e := r.f.service.ValidateRegistry(context.Background(), r.request())
			if e != nil {
				t.Fatal(e)
			}
			expectedFee := "2000000"
			if action == "initialize" {
				expectedFee = "0"
			}
			if v.Confirmation.Service != expectedFee {
				t.Fatalf("wrong operator fee: %#v", v)
			}
			r.f.sign(t, r.f.key)
			hash, e := r.f.service.SubmitRegistry(context.Background(), r.request())
			if e != nil {
				t.Fatal(e)
			}
			if hash != v.BodyHash || r.f.provider.submissions != 1 {
				t.Fatal("operator submission changed body or was not singular")
			}
		})
	}
}

func TestEveryRegistryActionRechecksBeforeSubmission(t *testing.T) {
	for _, action := range []string{"initialize", "publish", "update", "transfer", "claim"} {
		for _, failure := range []string{"body hash", "spent input", "expired", "wrong signature", "evaluation", "submission"} {
			t.Run(action+"/"+failure, func(t *testing.T) {
				r := newRegistryFixture(t, action)
				if _, err := r.f.service.ValidateRegistry(context.Background(), r.request()); err != nil {
					t.Fatal(err)
				}
				r.f.sign(t, r.f.key)
				switch failure {
				case "body hash":
					r.f.request.BodyHash = strings.Repeat("00", 32)
				case "spent input":
					r.f.provider.rows = r.f.provider.rows[1:]
				case "expired":
					r.f.provider.tip = 1100
				case "wrong signature":
					r.f.sign(t, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0xaa}, 32)))
				case "evaluation":
					r.f.provider.evaluationError = errors.New("private evaluation unavailable")
				case "submission":
					r.f.provider.submitError = errors.New("private submission unavailable")
				}
				if hash, err := r.f.service.SubmitRegistry(context.Background(), r.request()); err == nil || hash != "" {
					t.Fatal("failed or stale operator operation was reported submitted")
				}
				wantCalls := 0
				if failure == "submission" {
					wantCalls = 1
				}
				if r.f.provider.submissions != wantCalls {
					t.Fatal("unsafe operator operation reached the provider")
				}
			})
		}
	}
}
func TestRegistryRejectsInitializationAndPublicationTampering(t *testing.T) {
	cases := map[string]struct {
		action string
		mutate func(*registryFixture)
	}{
		"wrong seed": {"initialize", func(r *registryFixture) { r.f.service.Release.Seed = strings.Repeat("ff", 32) + "#0" }},
		"seed owner": {"initialize", func(r *registryFixture) { r.f.provider.rows[0].Address = r.f.service.Release.Scripts["ask"].Address }},
		"mint quantity": {"initialize", func(r *registryFixture) {
			r.f.body[9] = mintOne(t, r.f.service.Release.Scripts["registry"].Hash, registryRootName, 2)
			r.f.refresh(t)
		}},
		"nonempty root": {"initialize", func(r *registryFixture) {
			r.f.outputs[0] = output(t, r.f.service.Release.Scripts["registry"].Address, 3000000, r.f.service.Release.Scripts["registry"].Hash+registryRootName, 1, registryThread(r.f.unit[:56]))
			r.f.refresh(t)
		}},
		"unconfirmed root ADA": {"initialize", func(r *registryFixture) {
			r.f.outputs[0].(map[uint64]any)[1] = []any{uint64(4000000), mintOne(t, r.f.service.Release.Scripts["registry"].Hash, registryRootName, 1)}
			r.f.outputs[1].(map[uint64]any)[1] = uint64(15800000)
			r.f.refresh(t)
		}},
		"missing collateral":      {"initialize", func(r *registryFixture) { delete(r.f.body, 13); delete(r.f.body, 17); r.f.refresh(t) }},
		"predecessor unavailable": {"publish", func(r *registryFixture) { r.op.Predecessor = &cardano.Ref{TxHash: strings.Repeat("ff", 32), Index: 0} }},
		"next link stale": {"publish", func(r *registryFixture) {
			r.f.provider.rows[2].Datum = hex.EncodeToString(enc(t, registryThread(strings.Repeat("99", 28))))
		}},
		"mint extra policy": {"publish", func(r *registryFixture) {
			m := r.f.body[9].(map[cbor.ByteString]any)
			m[cbor.ByteString(string(bytes.Repeat([]byte{0xff}, 28)))] = map[cbor.ByteString]any{cbor.ByteString("A"): int64(1)}
			r.f.refresh(t)
		}},
		"wrong royalty":    {"publish", func(r *registryFixture) { r.op.Royalty = "700" }},
		"wrong metadata":   {"publish", func(r *registryFixture) { r.op.Metadata = strings.Repeat("00", 32) }},
		"royalty too high": {"publish", func(r *registryFixture) { r.op.Royalty = "10001" }},
		"bad metadata":     {"publish", func(r *registryFixture) { r.op.Metadata = "bad" }},
		"fee tampering": {"publish", func(r *registryFixture) {
			r.f.outputs[1].(map[uint64]any)[1] = uint64(1000000)
			r.f.outputs[2].(map[uint64]any)[1] = uint64(16800000)
			r.f.refresh(t)
		}},
		"hash predecessor": {"publish", func(r *registryFixture) { r.f.provider.rows[2].DatumType = "hash" }},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRegistryFixture(t, test.action)
			test.mutate(r)
			if _, e := r.f.service.ValidateRegistry(context.Background(), r.request()); e == nil {
				t.Fatal("tampered operator transaction accepted")
			}
			if r.f.provider.submissions != 0 {
				t.Fatal("invalid operator transaction submitted")
			}
		})
	}
}
func TestRegistryRejectsOwnerAndContinuationTampering(t *testing.T) {
	cases := map[string]func(*registryFixture){
		"current owner": func(r *registryFixture) {
			r.f.provider.rows[2].Datum = hex.EncodeToString(enc(t, registryData(t, r.op.Policy, strings.Repeat("44", 28), 500, strings.Repeat("99", 32), "", strings.Repeat("bb", 28))))
		},
		"auth token quantity":    func(r *registryFixture) { r.f.provider.rows[2].Assets[0].Quantity = "2" },
		"missing signer":         func(r *registryFixture) { delete(r.f.body, 14); r.f.refresh(t) },
		"missing current record": func(r *registryFixture) { r.f.provider.rows = r.f.provider.rows[:2] },
		"hash record":            func(r *registryFixture) { r.f.provider.rows[2].DatumType = "hash" },
		"extra mint": func(r *registryFixture) {
			r.f.body[9] = mintOne(t, r.f.service.Release.Scripts["registry"].Hash, r.op.Policy, 1)
			r.f.refresh(t)
		},
		"changed next link": func(r *registryFixture) {
			r.f.outputs[0] = output(t, r.f.service.Release.Scripts["registry"].Address, 2000000, r.f.service.Release.Scripts["registry"].Hash+r.op.Policy, 1, registryData(t, r.op.Policy, cardano.KeyHash(r.f.key.Public().(ed25519.PublicKey)), 750, strings.Repeat("88", 32), "", strings.Repeat("cc", 28)))
			r.f.refresh(t)
		},
		"changed continuation ADA": func(r *registryFixture) {
			out := r.f.outputs[0].(map[uint64]any)
			out[1].([]any)[0] = uint64(3000000)
			r.f.outputs[2].(map[uint64]any)[1] = uint64(16800000)
			r.f.refresh(t)
		},
		"wrong body network": func(r *registryFixture) { r.f.body[15] = uint64(0); r.f.refresh(t) },
		"unexpected reference": func(r *registryFixture) {
			r.f.body[18] = cbor.Tag{Number: 258, Content: []any{txInput(t, cardano.Ref{TxHash: strings.Repeat("ef", 32), Index: 0})}}
			r.f.refresh(t)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRegistryFixture(t, "update")
			mutate(r)
			if _, e := r.f.service.ValidateRegistry(context.Background(), r.request()); e == nil {
				t.Fatal("unauthorized or changed registry update accepted")
			}
		})
	}
	for _, action := range []string{"transfer", "claim"} {
		for _, variant := range []string{"same owner", "wrong network", "changed destination", "changed metadata"} {
			t.Run(action+"/"+variant, func(t *testing.T) {
				r := newRegistryFixture(t, action)
				switch variant {
				case "same owner":
					r.op.NewOwner = r.f.wallet
				case "wrong network":
					r.op.NewOwner, _ = cardano.FromKeys(strings.Repeat("55", 28), strings.Repeat("66", 28), "preview")
				case "changed destination":
					r.op.NewOwner, _ = cardano.FromKeys(strings.Repeat("77", 28), "", "mainnet")
				case "changed metadata":
					r.op.Metadata = strings.Repeat("11", 32)
				}
				if _, e := r.f.service.ValidateRegistry(context.Background(), r.request()); e == nil {
					t.Fatal("invalid registry transfer/claim accepted")
				}
			})
		}
	}
}

func setRegistryReferenceScript(t *testing.T, r *registryFixture, language, wire string) {
	r.f.provider.rows[2].ReferenceScript = &cardano.Script{Language: language, CBOR: wire}
	var script any = decodeHex(t, wire)
	number := uint64(3)
	switch language {
	case "PlutusV1":
		number = 1
	case "PlutusV2":
		number = 2
	case "Native":
		number = 0
		script = cbor.RawMessage(decodeHex(t, wire))
	}
	r.f.outputs[0].(map[uint64]any)[3] = cbor.Tag{Number: 24, Content: enc(t, []any{number, script})}
	r.f.refresh(t)
}
func TestRegistryContinuationPreservesReferenceScripts(t *testing.T) {
	for _, language := range []string{"PlutusV1", "PlutusV2", "PlutusV3", "Native"} {
		t.Run(language, func(t *testing.T) {
			r := newRegistryFixture(t, "update")
			wire := "4100"
			if language == "Native" {
				wire = "8200581c" + strings.Repeat("11", 28)
			}
			setRegistryReferenceScript(t, r, language, wire)
			if _, e := r.f.service.ValidateRegistry(context.Background(), r.request()); e != nil {
				t.Fatalf("exact existing reference script rejected: %v", e)
			}
		})
	}
	for _, variant := range []string{"removed", "added", "changed"} {
		t.Run(variant, func(t *testing.T) {
			r := newRegistryFixture(t, "update")
			setRegistryReferenceScript(t, r, "PlutusV3", "4100")
			switch variant {
			case "removed":
				delete(r.f.outputs[0].(map[uint64]any), 3)
			case "added":
				r.f.provider.rows[2].ReferenceScript = nil
			case "changed":
				r.f.outputs[0].(map[uint64]any)[3] = cbor.Tag{Number: 24, Content: enc(t, []any{uint64(3), []byte{0x41, 0x01}})}
			}
			r.f.refresh(t)
			if _, e := r.f.service.ValidateRegistry(context.Background(), r.request()); e == nil {
				t.Fatal("changed registry reference script accepted")
			}
		})
	}
}
