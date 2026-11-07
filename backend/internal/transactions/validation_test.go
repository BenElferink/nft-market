package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

type privateProvider struct {
	rows                     []cardano.UTxO
	tip                      int64
	protocol                 provider.Protocol
	evaluations, submissions int
	submitted                string
	evaluationError          error
	submitError              error
	submitHash               string
}

func (p *privateProvider) Resolve(_ context.Context, refs []cardano.Ref) ([]cardano.UTxO, error) {
	out := []cardano.UTxO{}
	for _, r := range refs {
		for _, u := range p.rows {
			if u.Ref == r {
				out = append(out, u)
			}
		}
	}
	return out, nil
}
func (p *privateProvider) ByUnit(_ context.Context, unit string) ([]cardano.UTxO, error) {
	out := []cardano.UTxO{}
	for _, u := range p.rows {
		if u.Quantity(unit).Sign() > 0 {
			out = append(out, u)
		}
	}
	return out, nil
}
func (p *privateProvider) Datum(context.Context, string) (string, error) {
	return "", errors.New("fixture datum unavailable")
}
func (p *privateProvider) Protocol(context.Context) (provider.Protocol, error) {
	return p.protocol, nil
}
func (p *privateProvider) Tip(context.Context) (int64, error) { return p.tip, nil }
func (p *privateProvider) Evaluate(_ context.Context, wire string) ([]provider.Evaluation, error) {
	p.evaluations++
	if p.evaluationError != nil {
		return nil, p.evaluationError
	}
	tx, err := cardano.ParseTransaction(wire)
	if err != nil {
		return nil, err
	}
	// This private unit fixture is a declared-budget stub. The browser compiled-
	// script integration independently measures the deployed programs.
	results := []provider.Evaluation{}
	for key, value := range tx.Ledger.Witnesses().Redeemers().Iter() {
		tag, err := executionTag(key.Tag)
		if err != nil {
			return nil, err
		}
		results = append(results, provider.Evaluation{Tag: tag, Index: int64(key.Index), Memory: strconv.FormatInt(value.ExUnits.Memory, 10), CPU: strconv.FormatInt(value.ExUnits.Steps, 10)})
	}
	return results, nil
}
func (p *privateProvider) Submit(_ context.Context, wire string) (string, error) {
	p.submissions++
	p.submitted = wire
	if p.submitError != nil {
		return "", p.submitError
	}
	if p.submitHash != "" {
		return p.submitHash, nil
	}
	tx, e := cardano.ParseTransaction(wire)
	if e != nil {
		return "", e
	}
	return tx.Hash, nil
}
func enc(t *testing.T, v any) []byte {
	t.Helper()
	b, e := cardano.Encode(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, e := hex.DecodeString(s)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func addressBytes(t *testing.T, s string) []byte {
	t.Helper()
	a, e := common.NewAddress(s)
	if e != nil {
		t.Fatal(e)
	}
	b, e := a.Bytes()
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func constr(i uint64, fields ...any) cbor.Tag {
	if fields == nil {
		fields = []any{}
	}
	return cbor.Tag{Number: 121 + i, Content: fields}
}
func output(t *testing.T, address string, coins uint64, unit string, quantity uint64, datum any) map[uint64]any {
	t.Helper()
	var value any = coins
	if unit != "" {
		value = []any{coins, map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, unit[:56]))): map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, unit[56:]))): quantity}}}
	}
	out := map[uint64]any{0: addressBytes(t, address), 1: value}
	if datum != nil {
		out[2] = []any{uint64(1), cbor.Tag{Number: 24, Content: enc(t, datum)}}
	}
	return out
}
func txInput(t *testing.T, r cardano.Ref) []any { return []any{decodeHex(t, r.TxHash), r.Index} }
func payTag(t *testing.T, r cardano.Ref, role uint64) cbor.Tag {
	if role == 5 {
		return constr(2)
	}
	return constr(0, constr(0, decodeHex(t, r.TxHash), uint64(r.Index)), constr(role))
}

type fixture struct {
	service  Service
	request  Request
	provider *privateProvider
	key      ed25519.PrivateKey
	body     map[uint64]any
	outputs  []any
	unit     string
	wallet   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	vkh := cardano.KeyHash(key.Public().(ed25519.PublicKey))
	wallet, e := cardano.FromKeys(vkh, "", "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	serviceAddress, e := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	release := &config.Release{ID: "private-fixture", Network: "mainnet", Seed: strings.Repeat("ff", 32) + "#0", ServiceAddress: serviceAddress, Scripts: map[string]config.Script{}}
	for i, name := range []string{"registry", "ask", "bid"} {
		wire := []byte{0x41, byte(i)}
		hash := common.PlutusV3Script(wire).Hash()
		a, e := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, hash[:], nil)
		if e != nil {
			t.Fatal(e)
		}
		release.Scripts[name] = config.Script{CBOR: hex.EncodeToString(wire), Hash: hash.String(), Address: a.String(), Language: "PlutusV3"}
	}
	unit := strings.Repeat("aa", 28) + "41"
	input := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("ab", 32), Index: 0}, Address: wallet, Lovelace: "20000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}}
	p := &privateProvider{rows: []cardano.UTxO{input}, tip: 100, protocol: provider.Protocol{MaxTxSize: 16384, CoinsPerUtxoByte: "4310", MaxCollateralInputs: 3, CollateralPercentage: 150}}
	record := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("ef", 32)}, Address: release.Scripts["registry"].Address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: release.Scripts["registry"].Hash + unit[:56], Quantity: "1"}}, DatumType: "inline", Datum: hex.EncodeToString(enc(t, registryData(t, unit[:56], vkh, 0, strings.Repeat("99", 32), "", "")))}
	p.rows = append(p.rows, record)

	ask := constr(0, decodeHex(t, vkh), decodeHex(t, unit[:56]), decodeHex(t, unit[56:]), uint64(50000000), constr(1), constr(1), uint64(0))
	outputs := []any{output(t, release.Scripts["ask"].Address, 2000000, unit, 1, ask), output(t, serviceAddress, 5000000, "", 0, constr(2)), output(t, wallet, 12800000, "", 0, nil)}
	body := map[uint64]any{0: cbor.Tag{Number: 258, Content: []any{txInput(t, input.Ref)}}, 1: outputs, 2: uint64(200000), 3: uint64(400), 8: uint64(100), 14: cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, vkh)}}}
	request := Request{Intent: Intent{Kind: "list", Venue: "aggro", Chain: "cardano", AggroService: true, Payouts: []Payout{{Address: serviceAddress, Lovelace: "5000000", Label: "Aggro service fee"}, {Address: wallet, Lovelace: "50000000", Label: "Ask"}}, Build: &Build{Action: "list", Items: []Item{{Unit: unit, Price: "50000000", Quantity: "1"}}}}, Wallet: Wallet{ChangeAddress: wallet}}
	f := &fixture{service: Service{Activation: config.Activation{MarketIsLive: true}, Provider: p, Release: release, Network: "mainnet"}, request: request, provider: p, key: key, body: body, outputs: outputs, unit: unit, wallet: wallet}
	f.refresh(t)
	return f
}
func (f *fixture) refresh(t *testing.T) {
	f.body[1] = f.outputs
	f.request.CBOR = hex.EncodeToString(enc(t, []any{f.body, map[uint64]any{}, true, nil}))
	f.request.BodyHash = ""
	f.request.Witnesses = ""
}
func (f *fixture) sign(t *testing.T, key ed25519.PrivateKey) {
	t.Helper()
	tx, e := cardano.ParseTransaction(f.request.CBOR)
	if e != nil {
		t.Fatal(e)
	}
	f.request.BodyHash = tx.Hash
	f.request.Witnesses = hex.EncodeToString(enc(t, map[uint64]any{0: cbor.Tag{Number: 258, Content: []any{[]any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, decodeHex(t, tx.Hash))}}}}))
}
func TestValidateAndSubmitPrivateListingFixture(t *testing.T) {
	f := newFixture(t)
	validation, e := f.service.Validate(context.Background(), f.request)
	if e != nil {
		t.Fatal(e)
	}
	if validation.Confirmation.Service != "5000000" || validation.Confirmation.Ask != "50000000" || validation.ExpiresAtSlot != "400" || len(validation.RequiredKeys) != 1 {
		t.Fatalf("wrong confirmation: %#v", validation)
	}
	f.sign(t, f.key)
	hash, e := f.service.Submit(context.Background(), f.request)
	if e != nil {
		t.Fatal(e)
	}
	if hash != validation.BodyHash || f.provider.submissions != 1 {
		t.Fatal("incorrect submission")
	}
	signed, e := cardano.ParseTransaction(f.provider.submitted)
	if e != nil {
		t.Fatal(e)
	}
	if signed.Hash != validation.BodyHash || len(signed.Ledger.Witnesses().Vkey()) != 1 {
		t.Fatal("submission body or witness changed")
	}
}
func TestValidateRejectsTamperedListing(t *testing.T) {
	cases := map[string]func(*fixture){
		"body hash":               func(f *fixture) { f.request.BodyHash = strings.Repeat("00", 32) },
		"stale price":             func(f *fixture) { f.request.Intent.Build.Items[0].Price = "60000000" },
		"quantity":                func(f *fixture) { f.request.Intent.Build.Items[0].Quantity = "2" },
		"wrong service recipient": func(f *fixture) { f.outputs[1].(map[uint64]any)[0] = addressBytes(t, f.wallet); f.refresh(t) },
		"service fee": func(f *fixture) {
			f.outputs[1].(map[uint64]any)[1] = uint64(1000000)
			f.outputs[2].(map[uint64]any)[1] = uint64(16800000)
			f.refresh(t)
		},
		"missing fee tag":  func(f *fixture) { delete(f.outputs[1].(map[uint64]any), 2); f.refresh(t) },
		"expired":          func(f *fixture) { f.body[3] = uint64(100); f.refresh(t) },
		"unbounded expiry": func(f *fixture) { f.body[3] = uint64(900); f.refresh(t) },
		"wrong wallet network": func(f *fixture) {
			a, _ := cardano.FromKeys(cardano.KeyHash(f.key.Public().(ed25519.PublicKey)), "", "preview")
			f.request.Wallet.ChangeAddress = a
		},
		"unexpected transfer": func(f *fixture) {
			f.outputs[2].(map[uint64]any)[0] = addressBytes(t, f.service.Release.ServiceAddress)
			f.refresh(t)
		},
		"conservation": func(f *fixture) { f.outputs[2].(map[uint64]any)[1] = uint64(15000000); f.refresh(t) },
		"unknown output datum": func(f *fixture) {
			f.outputs[2].(map[uint64]any)[2] = []any{uint64(1), cbor.Tag{Number: 24, Content: enc(t, uint64(1))}}
			f.refresh(t)
		},
		"below min UTxO": func(f *fixture) {
			f.outputs[0].(map[uint64]any)[1] = []any{uint64(1), map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, f.unit[:56]))): map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, f.unit[56:]))): uint64(1)}}}
			f.refresh(t)
		},
		"confirmation fee": func(f *fixture) { f.request.Intent.Payouts[0].Lovelace = "1" },
		"unrelated mint": func(f *fixture) {
			f.body[9] = map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, f.unit[:56]))): map[cbor.ByteString]any{cbor.ByteString("A"): int64(1)}}
			f.refresh(t)
		},
		"spent input": func(f *fixture) { f.provider.rows = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			mutate(f)
			if _, e := f.service.Validate(context.Background(), f.request); e == nil {
				t.Fatal("tampered market transaction accepted")
			}
			if f.provider.submissions != 0 {
				t.Fatal("validation unexpectedly submitted transaction")
			}
		})
	}
}
func TestSubmitRejectsSignatureTamperingAndRechecksAvailability(t *testing.T) {
	for _, scenario := range []string{"wrong key", "wrong body", "spent after validation", "expired after validation", "provider hash mismatch", "evaluation failure"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t)
			if _, e := f.service.Validate(context.Background(), f.request); e != nil {
				t.Fatal(e)
			}
			f.sign(t, f.key)
			switch scenario {
			case "wrong key":
				f.sign(t, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x55}, 32)))
			case "wrong body":
				f.body[2] = uint64(200001)
				witness := f.request.Witnesses
				hash := f.request.BodyHash
				f.refresh(t)
				f.request.Witnesses = witness
				f.request.BodyHash = hash
			case "spent after validation":
				f.provider.rows = nil
			case "expired after validation":
				f.provider.tip = 400
			case "provider hash mismatch":
				f.provider.submitHash = strings.Repeat("cd", 32)
			case "evaluation failure":
				f.provider.evaluationError = errors.New("private evaluator rejected")
			}
			if _, e := f.service.Submit(context.Background(), f.request); e == nil {
				t.Fatal("unsafe submission accepted")
			}
			if scenario != "provider hash mismatch" && f.provider.submissions != 0 {
				t.Fatal("invalid transaction reached upstream submission")
			}
		})
	}
}

func newBuyFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.provider.rows = f.provider.rows[:1]
	sellerKey := strings.Repeat("22", 28)
	seller, e := cardano.FromKeys(sellerKey, "", "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	f.provider.rows[0].Lovelace = "90000000"
	f.provider.rows[0].Assets = nil
	ask := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cd", 32), Index: 0}, Address: f.service.Release.Scripts["ask"].Address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: f.unit, Quantity: "1"}}, DatumType: "inline", Datum: hex.EncodeToString(enc(t, constr(0, decodeHex(t, sellerKey), decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:]), uint64(50000000), constr(1), constr(1), uint64(2500))))}
	registry := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("ef", 32), Index: 0}, Address: f.service.Release.Scripts["registry"].Address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: f.service.Release.Scripts["registry"].Hash + f.unit[:56], Quantity: "1"}}, DatumType: "inline", Datum: hex.EncodeToString(enc(t, constr(0, decodeHex(t, f.unit[:56]), decodeHex(t, sellerKey), uint64(0), bytes.Repeat([]byte{0xff}, 32), constr(1), constr(1))))}
	collateral := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("77", 32), Index: 0}, Address: f.wallet, Lovelace: "5000000"}
	f.provider.rows = append(f.provider.rows, ask, registry, collateral)
	f.outputs = []any{output(t, seller, 52000000, "", 0, payTag(t, ask.Ref, 0)), output(t, f.wallet, 2000000, f.unit, 1, payTag(t, ask.Ref, 3)), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, payTag(t, ask.Ref, 5)), output(t, f.wallet, 32800000, "", 0, nil)}
	f.body[0] = cbor.Tag{Number: 258, Content: []any{txInput(t, f.provider.rows[0].Ref), txInput(t, ask.Ref)}}
	f.body[18] = cbor.Tag{Number: 258, Content: []any{txInput(t, registry.Ref)}}
	f.body[13] = cbor.Tag{Number: 258, Content: []any{txInput(t, collateral.Ref)}}
	f.body[17] = uint64(5000000)
	listing := Listing{Venue: "aggro", Chain: "cardano", UTxO: ask.Ref, Asset: Asset{PolicyID: f.unit[:56], Name: f.unit[56:], Unit: f.unit, Quantity: "1"}, Price: "50000000", PolicyID: f.unit[:56], Seller: seller}
	f.request.Intent = Intent{Kind: "buy", Venue: "aggro", Chain: "cardano", AggroService: true, Payouts: []Payout{{Address: f.service.Release.ServiceAddress, Lovelace: "5000000", Label: "Aggro service fee"}, {Address: seller, Lovelace: "50000000", Label: "Seller"}, {Address: f.wallet, Lovelace: "2000000", Label: "ADA with your NFT"}}, Build: &Build{Action: "buy", Listings: []Listing{listing}}}
	f.refresh(t)
	return f
}
func TestValidateBuyFromLiveAskAndRegistry(t *testing.T) {
	f := newBuyFixture(t)
	v, e := f.service.Validate(context.Background(), f.request)
	if e != nil {
		t.Fatal(e)
	}
	if v.Confirmation.Seller != "50000000" || v.Confirmation.Service != "5000000" || v.Confirmation.NFTDeposit != "2000000" || v.Confirmation.Royalty != "0" {
		t.Fatalf("incorrect sale summary: %#v", v)
	}
	f.sign(t, f.key)
	if _, e = f.service.Submit(context.Background(), f.request); e != nil {
		t.Fatal(e)
	}
}
func TestBuyRejectsLiveDataAndCollateralTampering(t *testing.T) {
	cases := map[string]func(*fixture){
		"stale price":        func(f *fixture) { f.request.Intent.Build.Listings[0].Price = "40000000" },
		"stale quantity":     func(f *fixture) { f.request.Intent.Build.Listings[0].Asset.Quantity = "2" },
		"foreign venue":      func(f *fixture) { f.request.Intent.Build.Listings[0].Venue = "jpg-v3" },
		"missing registry":   func(f *fixture) { delete(f.body, 18); f.refresh(t) },
		"fake royalty token": func(f *fixture) { f.provider.rows[2].Assets[0].Quantity = "2" },
		"seller payout": func(f *fixture) {
			f.outputs[0].(map[uint64]any)[1] = uint64(51000000)
			f.outputs[3].(map[uint64]any)[1] = uint64(36800000)
			f.refresh(t)
		},
		"missing signer":          func(f *fixture) { delete(f.body, 14); f.refresh(t) },
		"missing collateral":      func(f *fixture) { delete(f.body, 13); f.refresh(t) },
		"other wallet collateral": func(f *fixture) { f.provider.rows[3].Address = f.service.Release.ServiceAddress },
		"token collateral":        func(f *fixture) { f.provider.rows[3].Assets = []cardano.Asset{{Unit: f.unit, Quantity: "1"}} },
		"insufficient collateral": func(f *fixture) { f.provider.rows[3].Lovelace = "1" },
		"duplicate collateral": func(f *fixture) {
			f.body[13] = cbor.Tag{Number: 258, Content: []any{txInput(t, f.provider.rows[3].Ref), txInput(t, f.provider.rows[3].Ref)}}
			f.refresh(t)
		},
		"wrong change network": func(f *fixture) {
			a, _ := cardano.FromKeys(cardano.KeyHash(f.key.Public().(ed25519.PublicKey)), "", "preview")
			f.outputs[3].(map[uint64]any)[0] = addressBytes(t, a)
			f.refresh(t)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newBuyFixture(t)
			mutate(f)
			if _, e := f.service.Validate(context.Background(), f.request); e == nil {
				t.Fatal("unsafe sale accepted")
			}
			if f.provider.submissions != 0 {
				t.Fatal("validation submitted sale")
			}
		})
	}
}
func TestValidateRejectsBodyNetworkMismatch(t *testing.T) {
	f := newFixture(t)
	f.body[15] = uint64(0)
	f.refresh(t)
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("mainnet transaction accepted explicit testnet network id")
	}
}

func newOwnerAskFixture(t *testing.T, action string) *fixture {
	f := newBuyFixture(t)
	f.provider.rows[0].Lovelace = "20000000"
	sellerKey := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	a := &f.provider.rows[1]
	a.Datum = hex.EncodeToString(enc(t, constr(0, decodeHex(t, sellerKey), decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:]), uint64(50000000), constr(1), constr(1), uint64(0))))
	delete(f.body, 18)
	f.request.Intent.Build.Listings[0].Seller = f.wallet
	f.request.Intent.Kind = action
	f.request.Intent.Build.Action = action
	f.request.Intent.Payouts = []Payout{{Address: f.service.Release.ServiceAddress, Lovelace: "5000000", Label: "Aggro service fee"}, {Address: f.wallet, Lovelace: "50000000", Label: "Ask"}}
	if action == "unlist" {
		f.outputs = []any{output(t, f.wallet, 2000000, f.unit, 1, nil), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, payTag(t, a.Ref, 5)), output(t, f.wallet, 14800000, "", 0, nil)}
	} else {
		f.request.Intent.Build.Listing = &f.request.Intent.Build.Listings[0]
		f.request.Intent.Build.Listings = nil
		f.request.Intent.Build.NewPrice = "75000000"
		f.request.Intent.Payouts[1].Lovelace = "75000000"
		f.request.Intent.Payouts[1].Label = "New ask"
		datum := constr(0, decodeHex(t, sellerKey), decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:]), uint64(75000000), constr(1), constr(0, constr(0, decodeHex(t, a.TxHash), uint64(a.Index))), uint64(0))
		f.outputs = []any{output(t, a.Address, 2000000, f.unit, 1, datum), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, payTag(t, a.Ref, 5)), output(t, f.wallet, 14800000, "", 0, nil)}
	}
	f.refresh(t)
	return f
}
func newOfferFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.provider.rows[0].Assets = nil
	key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	bid := constr(0, decodeHex(t, key), uint64(10000000), constr(1, decodeHex(t, f.unit[:56])), constr(1))
	f.outputs = []any{output(t, f.service.Release.Scripts["bid"].Address, 10000000, "", 0, bid), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, constr(2)), output(t, f.wallet, 4800000, "", 0, nil)}
	f.request.Intent = Intent{Kind: "offer", Venue: "aggro", Chain: "cardano", AggroService: true, Payouts: []Payout{{Address: f.service.Release.ServiceAddress, Lovelace: "5000000", Label: "Aggro service fee"}, {Address: f.wallet, Lovelace: "10000000", Label: "Seller"}}, Build: &Build{Action: "offer", Target: &Target{Kind: "collection", PolicyID: f.unit[:56]}, Amount: "10000000"}}
	f.refresh(t)
	return f
}
func newCancelOfferFixture(t *testing.T) *fixture {
	f := newBuyFixture(t)
	f.provider.rows[0].Lovelace = "20000000"
	key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	bid := &f.provider.rows[1]
	bid.Address = f.service.Release.Scripts["bid"].Address
	bid.Assets = nil
	bid.Lovelace = "10000000"
	bid.Datum = hex.EncodeToString(enc(t, constr(0, decodeHex(t, key), uint64(10000000), constr(1, decodeHex(t, f.unit[:56])), constr(1))))
	delete(f.body, 18)
	f.outputs = []any{output(t, f.wallet, 10000000, "", 0, payTag(t, bid.Ref, 2)), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, payTag(t, bid.Ref, 5)), output(t, f.wallet, 14800000, "", 0, nil)}
	f.request.Intent = Intent{Kind: "cancel-offer", Venue: "aggro", Chain: "cardano", AggroService: true, Payouts: []Payout{{Address: f.service.Release.ServiceAddress, Lovelace: "5000000", Label: "Aggro service fee"}, {Address: f.wallet, Lovelace: "10000000", Label: "Returned to you"}}, Build: &Build{Action: "cancel-offer", Offer: &Offer{Venue: "aggro", Chain: "cardano", UTxO: bid.Ref, Kind: "collection", PolicyID: f.unit[:56], Amount: "10000000", Offeror: f.wallet}}}
	f.refresh(t)
	return f
}
func newBidSettlementFixture(t *testing.T, action string) *fixture {
	f := newBuyFixture(t)
	f.provider.rows[0].Lovelace = "20000000"
	f.provider.rows[0].Assets = []cardano.Asset{{Unit: f.unit, Quantity: "1"}}
	offerorKey := strings.Repeat("22", 28)
	offeror, e := cardano.FromKeys(offerorKey, "", "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	bid := &f.provider.rows[1]
	bid.Address = f.service.Release.Scripts["bid"].Address
	bid.Lovelace = "50000000"
	bid.Assets = nil
	bid.Datum = hex.EncodeToString(enc(t, constr(0, decodeHex(t, offerorKey), uint64(50000000), constr(0, decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:])), constr(1))))
	offer := &Offer{Venue: "aggro", Chain: "cardano", UTxO: bid.Ref, Kind: "asset", PolicyID: f.unit[:56], Name: f.unit[56:], Amount: "50000000", Offeror: offeror}
	payouts := []Payout{{Address: f.service.Release.ServiceAddress, Lovelace: "5000000", Label: "Aggro service fee"}}
	if action == "accept-offer" {
		f.outputs = []any{output(t, f.wallet, 50000000, "", 0, payTag(t, bid.Ref, 4)), output(t, offeror, 2000000, f.unit, 1, payTag(t, bid.Ref, 3)), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, payTag(t, bid.Ref, 5)), output(t, f.wallet, 12800000, "", 0, nil)}
		payouts = append(payouts, Payout{Address: f.wallet, Lovelace: "50000000", Label: "Seller"})
		payouts = append(payouts, Payout{Address: offeror, Lovelace: "2000000", Label: "ADA with the offeror's NFT"})
	} else {
		delete(f.body, 18)
		f.outputs = []any{output(t, offeror, 50000000, "", 0, payTag(t, bid.Ref, 2)), output(t, f.service.Release.ServiceAddress, 5000000, "", 0, payTag(t, bid.Ref, 5)), output(t, f.wallet, 14800000, f.unit, 1, nil)}
		payouts = append(payouts, Payout{Address: offeror, Lovelace: "50000000", Label: "Returned to offeror"})
	}
	f.request.Intent = Intent{Kind: action, Venue: "aggro", Chain: "cardano", AggroService: true, Payouts: payouts, Build: &Build{Action: action, Offer: offer}}
	f.refresh(t)
	return f
}
func TestPrivateFixturesForEveryMarketAction(t *testing.T) {
	for _, action := range []string{"unlist", "update-price", "offer", "cancel-offer", "accept-offer", "reject-offer"} {
		t.Run(action, func(t *testing.T) {
			var f *fixture
			switch action {
			case "unlist", "update-price":
				f = newOwnerAskFixture(t, action)
			case "offer":
				f = newOfferFixture(t)
			case "cancel-offer":
				f = newCancelOfferFixture(t)
			default:
				f = newBidSettlementFixture(t, action)
			}
			if _, e := f.service.Validate(context.Background(), f.request); e != nil {
				t.Fatal(e)
			}
			f.sign(t, f.key)
			if _, e := f.service.Submit(context.Background(), f.request); e != nil {
				t.Fatal(e)
			}
			if f.provider.submissions != 1 {
				t.Fatal("fixture was not submitted exactly once")
			}
		})
	}
}

func marketFixture(t *testing.T, action string) *fixture {
	t.Helper()
	switch action {
	case "list":
		return newFixture(t)
	case "buy":
		return newBuyFixture(t)
	case "unlist", "update-price":
		return newOwnerAskFixture(t, action)
	case "offer":
		return newOfferFixture(t)
	case "cancel-offer":
		return newCancelOfferFixture(t)
	default:
		return newBidSettlementFixture(t, action)
	}
}

func TestEveryMarketActionRechecksBeforeSubmission(t *testing.T) {
	for _, action := range []string{"list", "buy", "unlist", "update-price", "offer", "cancel-offer", "accept-offer", "reject-offer"} {
		for _, failure := range []string{"body hash", "spent input", "expired", "wrong signature", "evaluation", "submission"} {
			t.Run(action+"/"+failure, func(t *testing.T) {
				f := marketFixture(t, action)
				if _, err := f.service.Validate(context.Background(), f.request); err != nil {
					t.Fatal(err)
				}
				f.sign(t, f.key)
				switch failure {
				case "body hash":
					f.request.BodyHash = strings.Repeat("00", 32)
				case "spent input":
					f.provider.rows = f.provider.rows[1:]
				case "expired":
					f.provider.tip = 1100
				case "wrong signature":
					f.sign(t, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0xaa}, 32)))
				case "evaluation":
					f.provider.evaluationError = errors.New("private evaluation unavailable")
				case "submission":
					f.provider.submitError = errors.New("private submission unavailable")
				}
				if hash, err := f.service.Submit(context.Background(), f.request); err == nil || hash != "" {
					t.Fatal("failed or stale operation was reported submitted")
				}
				wantCalls := 0
				if failure == "submission" {
					wantCalls = 1
				}
				if f.provider.submissions != wantCalls {
					t.Fatal("unsafe operation reached the provider")
				}
			})
		}
	}
}

func TestCollateralTotalPresenceAndReturn(t *testing.T) {
	t.Run("omitted total charges all collateral", func(t *testing.T) {
		f := newBuyFixture(t)
		delete(f.body, 17)
		f.refresh(t)
		if _, e := f.service.Validate(context.Background(), f.request); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("explicit return preserves wallet ADA", func(t *testing.T) {
		f := newBuyFixture(t)
		f.body[17] = uint64(300000)
		f.body[16] = output(t, f.wallet, 4700000, "", 0, nil)
		f.refresh(t)
		if _, e := f.service.Validate(context.Background(), f.request); e != nil {
			t.Fatal(e)
		}
	})
	for _, scenario := range []string{"return missing", "return wrong recipient", "return wrong amount", "return without explicit total", "return with datum hash"} {
		t.Run(scenario, func(t *testing.T) {
			f := newBuyFixture(t)
			f.body[17] = uint64(300000)
			change := output(t, f.wallet, 4700000, "", 0, nil)
			f.body[16] = change
			switch scenario {
			case "return missing":
				delete(f.body, 16)
			case "return wrong recipient":
				change[0] = addressBytes(t, f.service.Release.ServiceAddress)
			case "return wrong amount":
				change[1] = uint64(4600000)
			case "return without explicit total":
				delete(f.body, 17)
			case "return with datum hash":
				change[2] = []any{uint64(0), bytes.Repeat([]byte{0xdd}, 32)}
			}
			f.refresh(t)
			if _, e := f.service.Validate(context.Background(), f.request); e == nil {
				t.Fatal("invalid collateral return accepted")
			}
		})
	}
}
func TestSignedTransactionProtocolSizeLimit(t *testing.T) {
	f := newFixture(t)
	f.provider.protocol.MaxTxSize = int64(len(f.request.CBOR)/2 + 1)
	f.sign(t, f.key)
	if _, e := f.service.Submit(context.Background(), f.request); e == nil {
		t.Fatal("oversized signed transaction accepted")
	}
	if f.provider.submissions != 0 {
		t.Fatal("oversized signed transaction reached provider")
	}
}

func TestMalformedResolvedCollateralReturnsError(t *testing.T) {
	f := newBuyFixture(t)
	f.provider.rows[3].Lovelace = strings.Repeat("1", 81)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("malformed provider collateral panicked instead of returning validation error: %v", r)
		}
	}()
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("out-of-bound collateral quantity accepted")
	}
}

func TestOfferRejectsUnauthenticatedRoyaltyQuantity(t *testing.T) {
	f := newOfferFixture(t)
	key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	f.provider.rows = append(f.provider.rows, cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("99", 32), Index: 0}, Address: f.service.Release.Scripts["registry"].Address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: f.service.Release.Scripts["registry"].Hash + f.unit[:56], Quantity: "2"}}, DatumType: "inline", Datum: hex.EncodeToString(enc(t, constr(0, decodeHex(t, f.unit[:56]), decodeHex(t, key), uint64(0), bytes.Repeat([]byte{0xff}, 32), constr(1), constr(1))))})
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("offer confirmation trusted non-singleton royalty authentication token")
	}
}

func TestUnlistRejectsUnrequestedReturnDatumOrScript(t *testing.T) {
	for _, scenario := range []string{"datum hash", "reference script"} {
		t.Run(scenario, func(t *testing.T) {
			f := newOwnerAskFixture(t, "unlist")
			out := f.outputs[0].(map[uint64]any)
			if scenario == "datum hash" {
				out[2] = []any{uint64(0), bytes.Repeat([]byte{0xee}, 32)}
			} else {
				out[3] = cbor.Tag{Number: 24, Content: enc(t, []any{uint64(3), []byte{0x41, 0x00}})}
			}
			f.refresh(t)
			if _, e := f.service.Validate(context.Background(), f.request); e == nil {
				t.Fatal("unrequested return output datum/script accepted")
			}
		})
	}
}

func TestLiveScriptInputsRequireAuthoritativeInlineDatum(t *testing.T) {
	for _, kind := range []string{"ask", "bid", "registry"} {
		for _, variant := range []string{"hash with decoded datum", "missing type", "missing inline bytes"} {
			t.Run(kind+"/"+variant, func(t *testing.T) {
				var f *fixture
				var row *cardano.UTxO
				switch kind {
				case "ask":
					f = newBuyFixture(t)
					row = &f.provider.rows[1]
				case "bid":
					f = newCancelOfferFixture(t)
					row = &f.provider.rows[1]
				case "registry":
					f = newBuyFixture(t)
					row = &f.provider.rows[2]
				}
				switch variant {
				case "hash with decoded datum":
					row.DatumType = "hash"
					row.DatumHash = strings.Repeat("ab", 32)
				case "missing type":
					row.DatumType = ""
				case "missing inline bytes":
					row.Datum = nil
				}
				if _, e := f.service.Validate(context.Background(), f.request); e == nil {
					t.Fatal("trusted script data without current authoritative inline datum")
				}
				if f.provider.evaluations != 0 || f.provider.submissions != 0 {
					t.Fatal("invalid inline datum reached evaluation/submission")
				}
			})
		}
	}
}

func TestWalletFundingHashDatumNeedsNoUnpublishedPreimage(t *testing.T) {
	f := newBuyFixture(t)
	f.provider.rows[0].DatumHash = strings.Repeat("ab", 32)
	f.provider.rows[0].DatumType = "hash"
	if _, err := f.service.Validate(context.Background(), f.request); err != nil {
		t.Fatalf("wallet hash datum forced a preimage lookup: %v", err)
	}
}

func TestAcceptOfferMustDiscloseNFTDeposit(t *testing.T) {
	f := newBidSettlementFixture(t, "accept-offer")
	f.request.Intent.Payouts = f.request.Intent.Payouts[:len(f.request.Intent.Payouts)-1]
	if _, err := f.service.Validate(context.Background(), f.request); err == nil || !strings.Contains(err.Error(), "NFT deposit") {
		t.Fatalf("hidden NFT deposit accepted: %v", err)
	}
}

func TestListingRejectsExcessUnconfirmedDeposit(t *testing.T) {
	f := newFixture(t)
	out := f.outputs[0].(map[uint64]any)
	value := out[1].([]any)
	value[0] = uint64(10000000)
	f.outputs[2].(map[uint64]any)[1] = uint64(7800000)
	f.refresh(t)
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("accepted excess ADA locked beyond the builder/default minimum")
	}
}
func TestBulkListingRequiresMinimumBatchServiceFee(t *testing.T) {
	f := newFixture(t)
	f.provider.rows[0].Lovelace = "40000000"
	otherUnit := f.unit[:56] + "42"
	f.provider.rows[0].Assets = append(f.provider.rows[0].Assets, cardano.Asset{Unit: otherUnit, Quantity: "1"})
	key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	datum := constr(0, decodeHex(t, key), decodeHex(t, otherUnit[:56]), decodeHex(t, otherUnit[56:]), uint64(60000000), constr(1), constr(1), uint64(0))
	f.outputs = []any{f.outputs[0], output(t, f.service.Release.Scripts["ask"].Address, 2000000, otherUnit, 1, datum), output(t, f.service.Release.ServiceAddress, 25000000, "", 0, constr(2)), output(t, f.wallet, 10800000, "", 0, nil)}
	f.request.Intent.Build.Items = append(f.request.Intent.Build.Items, Item{Unit: otherUnit, Price: "60000000", Quantity: "1"})
	f.request.Intent.Payouts[0].Lovelace = "25000000"
	f.request.Intent.Payouts[1].Lovelace = "110000000"
	f.request.Intent.Payouts[1].Label = "Asks"
	f.refresh(t)
	v, e := f.service.Validate(context.Background(), f.request)
	if e != nil {
		t.Fatal(e)
	}
	if v.Confirmation.Service != "25000000" || v.Confirmation.Ask != "110000000" {
		t.Fatalf("bulk confirmation differs: %#v", v.Confirmation)
	}
	f.outputs[2].(map[uint64]any)[1] = uint64(4000000)
	f.outputs[3].(map[uint64]any)[1] = uint64(31800000)
	f.request.Intent.Payouts[0].Lovelace = "4000000"
	f.refresh(t)
	if _, e = f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("bulk listing accepted service fee below minimum batch")
	}
}

func TestWalletFundingMayAlsoProvideCollateral(t *testing.T) {
	f := newBuyFixture(t)
	f.body[13] = cbor.Tag{Number: 258, Content: []any{txInput(t, f.provider.rows[0].Ref)}}
	f.body[17] = uint64(5000000)
	f.body[16] = output(t, f.wallet, 85000000, "", 0, nil)
	f.refresh(t)
	if _, e := f.service.Validate(context.Background(), f.request); e != nil {
		t.Fatalf("legal funding/collateral overlap rejected: %v", e)
	}
	f.sign(t, f.key)
	if _, e := f.service.Submit(context.Background(), f.request); e != nil {
		t.Fatal(e)
	}
}

type staleUnitProvider struct {
	*privateProvider
	stale map[string][]cardano.UTxO
}

func (p *staleUnitProvider) ByUnit(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	if rows, ok := p.stale[unit]; ok {
		return rows, nil
	}
	return p.privateProvider.ByUnit(ctx, unit)
}
func assetOfferFixture(t *testing.T) *fixture {
	f := newOfferFixture(t)
	key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	f.request.Intent.Build.Target = &Target{Kind: "asset", PolicyID: f.unit[:56], Name: f.unit[56:]}
	f.outputs[0] = output(t, f.service.Release.Scripts["bid"].Address, 10000000, "", 0, constr(0, decodeHex(t, key), uint64(10000000), constr(0, decodeHex(t, f.unit[:56]), decodeHex(t, f.unit[56:])), constr(1)))
	f.refresh(t)
	return f
}
func TestOfferRejectsStaleIndexedNFTAvailability(t *testing.T) {
	f := assetOfferFixture(t)
	owner, _ := cardano.FromKeys(strings.Repeat("55", 28), "", "mainnet")
	stale := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("66", 32), Index: 0}, Address: owner, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: f.unit, Quantity: "1"}}}
	f.service.Provider = &staleUnitProvider{privateProvider: f.provider, stale: map[string][]cardano.UTxO{f.unit: {stale}}}
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("offer validation accepted indexed NFT ref missing from the current node ledger")
	}
}
func TestOfferRejectsStaleIndexedRoyaltyRecord(t *testing.T) {
	f := newOfferFixture(t)
	unit := f.service.Release.Scripts["registry"].Hash + f.unit[:56]
	key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
	stale := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("77", 32), Index: 0}, Address: f.service.Release.Scripts["registry"].Address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}, DatumType: "inline", Datum: hex.EncodeToString(enc(t, registryData(t, f.unit[:56], key, 0, strings.Repeat("99", 32), "", "")))}
	f.service.Provider = &staleUnitProvider{privateProvider: f.provider, stale: map[string][]cardano.UTxO{unit: {stale}}}
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("offer confirmation trusted indexed royalty ref missing from the current node ledger")
	}
}
func TestBuyRejectsUnusedRegistryReference(t *testing.T) {
	f := newBuyFixture(t)
	otherPolicy := strings.Repeat("99", 28)
	u := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("11", 32), Index: 0}, Address: f.service.Release.Scripts["registry"].Address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: f.service.Release.Scripts["registry"].Hash + otherPolicy, Quantity: "1"}}, DatumType: "inline", Datum: hex.EncodeToString(enc(t, registryData(t, otherPolicy, strings.Repeat("22", 28), 0, strings.Repeat("99", 32), "", "")))}
	f.provider.rows = append(f.provider.rows, u)
	f.body[18] = cbor.Tag{Number: 258, Content: []any{txInput(t, f.provider.rows[2].Ref), txInput(t, u.Ref)}}
	f.refresh(t)
	if _, e := f.service.Validate(context.Background(), f.request); e == nil {
		t.Fatal("unrelated registry reference was accepted in a single-policy purchase")
	}
}

func TestSubmissionOutcomeRetainsOriginalHashAfterProviderCall(t *testing.T) {
	for _, wrongHash := range []bool{false, true} {
		f := newFixture(t)
		f.sign(t, f.key)
		if wrongHash {
			f.provider.submitHash = strings.Repeat("ff", 32)
		} else {
			f.provider.submitError = errors.New("response lost")
		}
		_, err := f.service.Submit(context.Background(), f.request)
		var pending *PendingSubmissionError
		if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash || f.provider.submissions != 1 {
			t.Fatalf("outcome is not safely pending: %v", err)
		}
	}
}

type authoritativeClockProvider struct {
	*privateProvider
	clock    provider.ChainContext
	tipCalls int
}

func (p *authoritativeClockProvider) ChainContext(context.Context) (provider.ChainContext, error) {
	return p.clock, nil
}
func (p *authoritativeClockProvider) Tip(ctx context.Context) (int64, error) {
	p.tipCalls++
	return p.privateProvider.Tip(ctx)
}
func TestValidationUsesAuthoritativeCurrentSlotDuringBlockGaps(t *testing.T) {
	for _, scenario := range []string{"valid clock", "expired clock", "network mismatch", "malformed clock"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t)
			p := &authoritativeClockProvider{privateProvider: f.provider, clock: provider.ChainContext{Network: "mainnet", Slot: "200", BlockSlot: "100", UnixTimeMS: "1"}}
			switch scenario {
			case "expired clock":
				p.clock.Slot = "400"
			case "network mismatch":
				p.clock.Network = "preview"
			case "malformed clock":
				p.clock.Slot = "invalid"
			}
			f.service.Provider = p
			_, err := f.service.Validate(context.Background(), f.request)
			if (err == nil) != (scenario == "valid clock") {
				t.Fatalf("clock accepted incorrectly: %v", err)
			}
			if p.tipCalls != 0 {
				t.Fatalf("redundant tip lookup: %d", p.tipCalls)
			}
		})
	}
}

func TestTokenCollateralRequiresItsCompleteExactReturn(t *testing.T) {
	for _, scenario := range []string{"valid", "missing token", "wrong quantity", "missing return"} {
		t.Run(scenario, func(t *testing.T) {
			f := newBuyFixture(t)
			extra := strings.Repeat("89", 28) + "41"
			f.provider.rows[3].Assets = []cardano.Asset{{Unit: extra, Quantity: "2"}}
			f.body[17] = uint64(3000000)
			f.body[16] = output(t, f.wallet, 2000000, extra, 2, nil)
			switch scenario {
			case "missing token":
				f.body[16] = output(t, f.wallet, 2000000, "", 0, nil)
			case "wrong quantity":
				f.body[16] = output(t, f.wallet, 2000000, extra, 1, nil)
			case "missing return":
				delete(f.body, 16)
				f.body[17] = uint64(5000000)
			}
			f.refresh(t)
			_, err := f.service.Validate(context.Background(), f.request)
			if (err == nil) != (scenario == "valid") {
				t.Fatalf("collateral return accepted incorrectly: %v", err)
			}
		})
	}
}

func TestPriceUpdateRequiresFillableLiveRoyalty(t *testing.T) {
	for _, price := range []uint64{1000000, 100000000} {
		f := newOwnerAskFixture(t, "update-price")
		a := &f.provider.rows[1]
		data, err := cardano.Datum(a.Datum)
		if err != nil {
			t.Fatal(err)
		}
		_, fields, _ := cardano.Constr(data)
		fields[6] = uint64(500)
		a.Datum = hex.EncodeToString(enc(t, constr(0, fields...)))
		r := &f.provider.rows[2]
		data, err = cardano.Datum(r.Datum)
		if err != nil {
			t.Fatal(err)
		}
		_, registry, _ := cardano.Constr(data)
		registry[2] = uint64(500)
		r.Datum = hex.EncodeToString(enc(t, constr(0, registry...)))
		fields[3] = price
		fields[5] = constr(0, constr(0, decodeHex(t, a.TxHash), uint64(a.Index)))
		f.outputs[0] = output(t, a.Address, 2000000, f.unit, 1, constr(0, fields...))
		f.request.Intent.Build.NewPrice = strconv.FormatUint(price, 10)
		f.request.Intent.Payouts[1].Lovelace = strconv.FormatUint(price, 10)
		f.refresh(t)
		_, err = f.service.Validate(context.Background(), f.request)
		if (err == nil) != (price == 100000000) {
			t.Fatalf("price %d accepted incorrectly: %v", price, err)
		}
	}
}
