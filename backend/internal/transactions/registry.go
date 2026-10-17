package transactions

import (
	"context"
	"encoding/hex"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"math/big"
	"strings"
)

const registryRootName = "414747524f5f5245474953545259"

type RegistryOperation struct {
	Action      string       `json:"action"`
	Policy      string       `json:"policyId,omitempty"`
	Royalty     string       `json:"royaltyBps,omitempty"`
	Metadata    string       `json:"metadataHash,omitempty"`
	NewOwner    string       `json:"newOwnerAddress,omitempty"`
	Predecessor *cardano.Ref `json:"predecessor,omitempty"`
}
type RegistryRequest struct {
	FeeQuoteID string            `json:"feeQuoteId,omitempty"`
	CBOR       string            `json:"cbor"`
	BodyHash   string            `json:"bodyHash,omitempty"`
	Witnesses  string            `json:"witnesses,omitempty"`
	Wallet     Wallet            `json:"wallet"`
	Operation  RegistryOperation `json:"operation"`
}

func (r RegistryRequest) transaction() Request {
	return Request{FeeQuoteID: r.FeeQuoteID, CBOR: r.CBOR, BodyHash: r.BodyHash, Witnesses: r.Witnesses, Wallet: r.Wallet}
}
func (s Service) ValidateRegistry(ctx context.Context, r RegistryRequest) (Validation, error) {
	return s.validate(ctx, r.transaction(), &r.Operation)
}
func (s Service) SubmitRegistry(ctx context.Context, r RegistryRequest) (string, error) {
	return s.submit(ctx, r.transaction(), &r.Operation)
}

func rootNext(raw any) (string, error) {
	if !cardano.ValidRegistryThread(raw) {
		return "", errors.New("invalid registry root datum")
	}
	data, _ := cardano.Datum(raw)
	_, fields, _ := cardano.Constr(data)
	index, link, _ := cardano.Constr(fields[0])
	if index == 1 {
		return "", nil
	}
	return hex.EncodeToString(link[0].([]byte)), nil
}
func sameRegistry(a, b *cardano.Registry) bool { return *a == *b }
func mintAssets(t common.Transaction) map[string]*big.Int {
	out := map[string]*big.Int{}
	if minted := t.AssetMint(); minted != nil {
		for _, policy := range minted.Policies() {
			for _, name := range minted.Assets(policy) {
				out[policy.String()+hex.EncodeToString(name)] = new(big.Int).Set(minted.Asset(policy, name))
			}
		}
	}
	return out
}
func sameReferenceScript(output common.TransactionOutput, input cardano.UTxO) bool {
	ref := output.ScriptRef()
	if input.ReferenceScript == nil {
		return ref == nil
	}
	if ref == nil {
		return false
	}
	expected, err := cardano.ScriptHash(input.ReferenceScript)
	return err == nil && ref.Hash().String() == expected
}
func (c *check) registrySettlement(ctx context.Context, op RegistryOperation) error {
	release := c.s.Release
	address := release.Scripts["registry"].Address
	policy := release.Scripts["registry"].Hash
	serviceKey, err := paymentKey(release.ServiceAddress, c.s.Network)
	if err != nil {
		return err
	}
	action := op.Action
	if action != "initialize" && action != "publish" && action != "update" && action != "transfer" && action != "claim" {
		return errors.New("unsupported registry action")
	}
	if action != "initialize" && !cardano.Policy.MatchString(op.Policy) {
		return errors.New("invalid collection policy")
	}
	for id := range c.reference {
		if !c.usedReferences[id] {
			return errors.New("registry actions cannot add unrelated reference inputs")
		}
	}
	expectedMint := map[string]*big.Int{}
	mintedName := ""
	var created *cardano.Registry
	var input cardano.UTxO
	if action == "initialize" {
		if op.Policy != "" || op.Royalty != "" || op.Metadata != "" || op.NewOwner != "" || op.Predecessor != nil {
			return errors.New("unexpected initialization parameters")
		}
		parts := strings.Split(release.Seed, "#")
		if len(parts) != 2 {
			return errors.New("invalid operator seed")
		}
		for id, u := range c.inputs {
			if id == release.Seed {
				input = u
				break
			}
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || key != serviceKey {
			return errors.New("initialization must consume the live service-owned release seed")
		}
		if err = c.requireSigner(serviceKey); err != nil {
			return err
		}
		mintedName = registryRootName
	} else {
		if action == "publish" {
			if op.Predecessor == nil || !cardano.Hash.MatchString(op.Predecessor.TxHash) || op.Predecessor.Index > 65535 {
				return errors.New("a live registry predecessor is required")
			}
			input, err = c.input(*op.Predecessor, address)
			if err != nil {
				return err
			}
		} else {
			for _, candidate := range c.inputs {
				if candidate.Address == address && candidate.Quantity(policy+op.Policy).String() == "1" {
					if input.Address != "" {
						return errors.New("ambiguous collection registry input")
					}
					input = candidate
				}
			}
			if input.Address == "" {
				return errors.New("current collection registry record is missing")
			}
			c.scriptInputs[input.Ref.String()] = true
		}
		if input.DatumType != "inline" {
			return errors.New("registry input must have a current inline datum")
		}
		if action == "publish" {
			bps, err := amount(op.Royalty)
			if err != nil || !bps.IsInt64() || bps.Int64() > 2500 || !cardano.Hash.MatchString(op.Metadata) || op.NewOwner != "" {
				return errors.New("invalid published royalty or metadata")
			}
			next := ""
			if input.Quantity(policy+registryRootName).String() == "1" {
				next, err = rootNext(input.Datum)
			} else {
				current, decodeErr := cardano.DecodeRegistry(input.Datum)
				err = decodeErr
				if err == nil {
					if input.Quantity(policy+current.Policy).String() != "1" || current.Policy >= op.Policy {
						return errors.New("invalid sorted registry predecessor")
					}
					next = current.Next
				}
			}
			if err != nil || next != "" && op.Policy >= next {
				return errors.New("registry publication does not fit its live sorted predecessor")
			}
			created = &cardano.Registry{Policy: op.Policy, Owner: serviceKey, Stake: stakeCredential(release.ServiceAddress), RoyaltyBPS: bps.Int64(), MetadataHash: op.Metadata, Next: next}
			mintedName = op.Policy
			if err = c.requireSigner(serviceKey); err != nil {
				return err
			}
			err = c.registryContinuation(input, func(out common.TransactionOutput) bool {
				if input.Quantity(policy+registryRootName).String() == "1" {
					n, e := rootNext(outputDatum(out))
					return e == nil && n == op.Policy
				}
				old, e := cardano.DecodeRegistry(input.Datum)
				if e != nil {
					return false
				}
				old.Next = op.Policy
				record, e := cardano.DecodeRegistry(outputDatum(out))
				return e == nil && sameRegistry(old, record)
			})
		} else {
			if op.Predecessor != nil {
				return errors.New("unexpected registry predecessor")
			}
			current, err := cardano.DecodeRegistry(input.Datum)
			if err != nil || current.Policy != op.Policy {
				return errors.New("invalid authenticated collection record")
			}
			next := *current
			signer := current.Owner
			if action == "update" {
				bps, err := amount(op.Royalty)
				if err != nil || !bps.IsInt64() || bps.Int64() > 2500 || !cardano.Hash.MatchString(op.Metadata) || op.NewOwner != "" {
					return errors.New("invalid updated royalty or metadata")
				}
				next.RoyaltyBPS = bps.Int64()
				next.MetadataHash = op.Metadata
			} else {
				if op.Royalty != "" || op.Metadata != "" {
					return errors.New("unexpected transfer parameters")
				}
				owner, err := paymentKey(op.NewOwner, c.s.Network)
				if err != nil || owner == current.Owner {
					return errors.New("transfer must name a different payment key on this network")
				}
				if err = c.walletRole(owner); err != nil {
					return err
				}
				if action == "claim" {
					if current.Owner != serviceKey {
						return errors.New("collection is no longer service-owned")
					}
					signer = serviceKey
				}
				next.Owner = owner
				next.Stake = stakeCredential(op.NewOwner)
			}
			if err = c.requireSigner(signer); err != nil {
				return err
			}
			err = c.registryContinuation(input, func(out common.TransactionOutput) bool {
				record, e := cardano.DecodeRegistry(outputDatum(out))
				return e == nil && sameRegistry(&next, record)
			})
		}
		if err != nil {
			return err
		}
		if err = c.transactionService(serviceFee(1)); err != nil {
			return err
		}
	}
	if mintedName != "" {
		expectedMint[policy+mintedName] = big.NewInt(1)
		if err = c.expectedOutput(address, nil, expectedMint, func(out common.TransactionOutput) bool {
			return assets(out)[policy+mintedName] != nil && (action != "initialize" || cardano.ValidRegistryThread(outputDatum(out)))
		}); err != nil {
			return err
		}
		for i, out := range c.tx.Ledger.Outputs() {
			if !c.usedOutputs[i] || out.Address().String() != address || assets(out)[policy+mintedName] == nil {
				continue
			}
			if out.ScriptRef() != nil {
				return errors.New("new registry record cannot publish a reference script")
			}
			if action == "initialize" {
				next, e := rootNext(outputDatum(out))
				if e != nil || next != "" {
					return errors.New("initial registry root must be empty")
				}
			} else {
				record, e := cardano.DecodeRegistry(outputDatum(out))
				if e != nil || !sameRegistry(created, record) {
					return errors.New("new registry record differs from operator confirmation")
				}
			}
			base := int64(2000000)
			if action == "initialize" {
				base = 3000000
			}
			size, e := common.TransactionOutputCborSize(out)
			if e != nil {
				return e
			}
			min := new(big.Int).Mul(mustAmount(c.protocol.CoinsPerUtxoByte), new(big.Int).SetUint64(160+size))
			deposit := big.NewInt(base)
			if min.Cmp(deposit) > 0 {
				deposit = min
			}
			if out.Amount().Cmp(deposit) != 0 {
				return errors.New("registry record deposit differs from the builder minimum")
			}
		}
	}
	if !equalAssets(mintAssets(c.tx.Ledger), expectedMint) {
		return errors.New("registry mint differs from the one authorized token")
	}
	return nil
}
func stakeCredential(address string) string {
	stake := cardano.Stake(address)
	if stake == "" {
		return ""
	}
	raw, err := common.NewAddress(stake)
	if err != nil {
		return ""
	}
	bytes, err := raw.Bytes()
	if err != nil || len(bytes) != 29 || bytes[0]>>4 != 14 {
		return ""
	}
	return hex.EncodeToString(bytes[1:])
}
func (c *check) registryContinuation(input cardano.UTxO, match func(common.TransactionOutput) bool) error {
	return c.expectedOutput(input.Address, mustAmount(input.Lovelace), inputAssets(input), func(out common.TransactionOutput) bool {
		return out.Address().String() == input.Address && match(out) && sameReferenceScript(out, input)
	})
}
