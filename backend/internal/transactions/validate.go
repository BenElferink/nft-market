package transactions

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

type check struct {
	s                Service
	r                Request
	tx               *cardano.Transaction
	inputs           map[string]cardano.UTxO
	reference        map[string]cardano.UTxO
	usedReferences   map[string]bool
	walletKeys       map[string]bool
	required         map[string]bool
	scriptInputs     map[string]bool
	usedOutputs      map[int]bool
	summary          amounts
	protocol         provider.Protocol
	serviceAmount    *big.Int
	legacySettlement *legacySettlementContext
	cnftSettlement   *cnftSettlementContext
	cnftAuction      *cnftAuctionContext
}

func paymentKey(raw, network string) (string, error) {
	a, err := cardano.Address(raw, network, true)
	if err != nil {
		return "", err
	}
	return a.PaymentKeyHash().String(), nil
}
func amount(raw string) (*big.Int, error) {
	if !cardano.Decimal.MatchString(raw) || len(raw) > 80 {
		return nil, errors.New("invalid decimal amount")
	}
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		return nil, errors.New("invalid decimal amount")
	}
	return n, nil
}
func positive(raw string) (*big.Int, error) {
	n, err := amount(raw)
	if err != nil || n.Sign() <= 0 {
		return nil, errors.New("amount must be positive")
	}
	return n, nil
}
func ref(in common.TransactionInput) cardano.Ref {
	return cardano.Ref{TxHash: in.Id().String(), Index: in.Index()}
}
func assets(out common.TransactionOutput) map[string]*big.Int {
	result := map[string]*big.Int{}
	if a := out.Assets(); a != nil {
		for _, p := range a.Policies() {
			for _, name := range a.Assets(p) {
				result[p.String()+hex.EncodeToString(name)] = new(big.Int).Set(a.Asset(p, name))
			}
		}
	}
	return result
}
func inputAssets(u cardano.UTxO) map[string]*big.Int {
	out := map[string]*big.Int{}
	for _, a := range u.Assets {
		n, _ := amount(a.Quantity)
		if n != nil && n.Sign() > 0 {
			out[a.Unit] = n
		}
	}
	return out
}
func equalAssets(a, b map[string]*big.Int) bool {
	if len(a) != len(b) {
		return false
	}
	for unit, n := range a {
		if b[unit] == nil || n.Cmp(b[unit]) != 0 {
			return false
		}
	}
	return true
}
func outputDatum(out common.TransactionOutput) any {
	if d := out.Datum(); d != nil {
		v, err := cardano.Datum(hex.EncodeToString(d.Cbor()))
		if err == nil {
			return v
		}
	}
	return nil
}
func tag(out common.TransactionOutput) (string, int64, bool) {
	v := outputDatum(out)
	i, f, ok := cardano.Constr(v)
	if !ok {
		return "", 0, false
	}
	if i == 2 && len(f) == 0 {
		return "transaction-service", 5, true
	}
	parsed, err := cardano.DecodePayTag(v)
	if err != nil {
		return "", 0, false
	}
	return parsed.Ref.String(), parsed.Role, true
}
func (c *check) expectedOutput(address string, coins *big.Int, value map[string]*big.Int, match func(common.TransactionOutput) bool) error {
	found := -1
	for i, out := range c.tx.Ledger.Outputs() {
		if match(out) {
			if found >= 0 {
				return errors.New("duplicate settlement output")
			}
			found = i
			recipient, err := cardano.OutputAddress(out)
			if err != nil {
				return err
			}
			if recipient != address || coins != nil && out.Amount().Cmp(coins) != 0 || !equalAssets(assets(out), value) {
				return errors.New("settlement output differs from the confirmed amount, assets or recipient")
			}
		}
	}
	if found < 0 || c.usedOutputs[found] {
		return errors.New("required settlement output is missing or reused")
	}
	c.usedOutputs[found] = true
	return nil
}
func (c *check) tagged(u cardano.UTxO, role int64, address string, coins *big.Int, value map[string]*big.Int) error {
	return c.expectedOutput(address, coins, value, func(out common.TransactionOutput) bool {
		r, k, ok := tag(out)
		return ok && r == u.Ref.String() && k == role
	})
}

// The fee key has only the authorization role. Its later body signature must
// never fill a wallet funding, collateral, holder or operation-owner role.
func (c *check) walletRole(key string) error {
	if c.s.Release.ServiceFeeVersion == "holder-v1" && key == c.s.Release.FeeAuthorizationKeyHash {
		return errors.New("fee authorization key cannot control a wallet or operation role")
	}
	return nil
}
func (c *check) requireSigner(key string) error {
	if err := c.walletRole(key); err != nil {
		return err
	}
	if !c.walletKeys[key] {
		return errors.New("connected wallet cannot authorize the operation")
	}
	found := false
	for _, required := range c.tx.Ledger.RequiredSigners() {
		if required.String() == key {
			found = true
		}
	}
	if !found {
		return errors.New("required operation signer is absent")
	}
	c.required[key] = true
	return nil
}
func (c *check) input(id cardano.Ref, address string) (cardano.UTxO, error) {
	u, ok := c.inputs[id.String()]
	if !ok || u.Address != address || c.scriptInputs[id.String()] {
		return u, errors.New("required live script input is missing or reused")
	}
	c.scriptInputs[id.String()] = true
	return u, nil
}
func (c *check) ask(l Listing) (cardano.UTxO, *cardano.Ask, error) {
	if l.Venue != "aggro" || l.Chain != "" && l.Chain != "cardano" {
		return cardano.UTxO{}, nil, errors.New("foreign venue spending is disabled")
	}
	u, err := c.input(l.UTxO, c.s.Release.Scripts["ask"].Address)
	if err != nil {
		return u, nil, err
	}
	if u.DatumType != "inline" {
		return u, nil, errors.New("ask requires a current inline datum")
	}
	a, err := cardano.DecodeAsk(u.Datum)
	if err != nil {
		return u, nil, err
	}
	if c.r.Intent.Build != nil && c.r.Intent.Build.Action != "unlist" && c.s.isFeeReceiptPolicy(a.Policy) {
		return u, nil, errors.New("fee authorization receipts cannot be traded")
	}
	if a.Price.String() != l.Price {
		return u, nil, fmt.Errorf("Listing price changed. Live price: %s lovelace.", a.Price)
	}
	unit := a.Policy + a.Name
	if l.Asset.Unit != unit || l.Asset.PolicyID != a.Policy || l.Asset.Name != a.Name || u.Quantity(unit).String() != l.Asset.Quantity || l.PolicyID != a.Policy {
		return u, nil, errors.New("listing asset or quantity differs from its live input")
	}
	return u, a, nil
}
func (c *check) bid(o Offer) (cardano.UTxO, *cardano.Bid, error) {
	if o.Venue != "aggro" || o.Chain != "" && o.Chain != "cardano" {
		return cardano.UTxO{}, nil, errors.New("foreign venue spending is disabled")
	}
	u, err := c.input(o.UTxO, c.s.Release.Scripts["bid"].Address)
	if err != nil {
		return u, nil, err
	}
	if u.DatumType != "inline" {
		return u, nil, errors.New("bid requires a current inline datum")
	}
	b, err := cardano.DecodeBid(u.Datum)
	if err != nil {
		return u, nil, err
	}
	if b.Amount.String() != o.Amount || b.Policy != o.PolicyID || b.Kind != o.Kind || b.Name != o.Name {
		return u, nil, errors.New("offer differs from its live datum")
	}
	return u, b, nil
}
func (s Service) Validate(ctx context.Context, r Request) (Validation, error) {
	return s.validate(ctx, r, nil)
}
func (s Service) validate(ctx context.Context, r Request, registryOperation *RegistryOperation) (Validation, error) {
	var result Validation
	if s.Release == nil || s.Release.Network != s.Network {
		return result, errors.New("Aggro trading is unavailable until a valid contract release is installed")
	}
	if err := cardano.VerifyRelease(s.Release); err != nil {
		return result, err
	}
	needsService, policyErr := serviceRequired(r, registryOperation)
	if policyErr != nil {
		return result, policyErr
	}
	if registryOperation == nil && (r.Intent.Chain != "" && r.Intent.Chain != "cardano" || r.Intent.Build == nil || r.Intent.Kind != r.Intent.Build.Action || r.Intent.AggroService != needsService || len(r.Intent.Payouts) > 512) {
		return result, errors.New("invalid transaction intent")
	}
	tx, err := cardano.ParseTransaction(r.CBOR)
	if err != nil {
		return result, err
	}
	if r.BodyHash != "" && r.BodyHash != tx.Hash {
		return result, errors.New("transaction body hash changed")
	}
	c := &check{s: s, r: r, tx: tx, inputs: map[string]cardano.UTxO{}, reference: map[string]cardano.UTxO{}, usedReferences: map[string]bool{}, walletKeys: map[string]bool{}, required: map[string]bool{}, scriptInputs: map[string]bool{}, usedOutputs: map[int]bool{}, summary: newAmounts()}
	if len(r.Wallet.Addresses) > 200 {
		return result, errors.New("too many wallet addresses")
	}
	for _, a := range append([]string{r.Wallet.ChangeAddress}, r.Wallet.Addresses...) {
		key, err := paymentKey(a, s.Network)
		if err != nil {
			return result, err
		}
		if err = c.walletRole(key); err != nil {
			return result, err
		}
		c.walletKeys[key] = true
	}
	var body map[uint64]cbor.RawMessage
	if err = cardano.Decode(tx.Body, &body); err != nil {
		return result, err
	}
	if raw, ok := body[15]; ok {
		var id uint64
		if cardano.Decode(raw, &id) != nil || id != uint64(cardano.NetworkID(s.Network)) {
			return result, errors.New("transaction body network does not match the deployment")
		}
	}
	t := tx.Ledger
	if len(t.Inputs()) == 0 || len(t.Inputs()) > 100 || len(t.Outputs()) == 0 || len(t.Outputs()) > 256 || len(t.ReferenceInputs()) > 20 || len(t.Collateral()) > 10 {
		return result, errors.New("transaction dimensions exceed the market limits")
	}
	if len(t.Certificates()) > 0 || len(t.Withdrawals()) > 0 || len(t.VotingProcedures()) > 0 || len(t.ProposalProcedures()) > 0 || t.Donation() != nil && t.Donation().Sign() != 0 {
		return result, errors.New("transaction contains unrelated ledger operations")
	}
	var tip int64
	if clock, ok := s.Provider.(interface {
		ChainContext(context.Context) (provider.ChainContext, error)
	}); ok {
		context, err := clock.ChainContext(ctx)
		if err != nil {
			return result, err
		}
		if context.Network != s.Network {
			return result, errors.New("chain clock network mismatch")
		}
		tip, err = strconv.ParseInt(context.Slot, 10, 64)
		if err != nil || tip < 0 {
			return result, errors.New("invalid authoritative chain clock")
		}
	} else {
		tip, err = s.Provider.Tip(ctx)
		if err != nil {
			return result, err
		}
	}
	if t.TTL() <= uint64(tip) || t.TTL() > uint64(tip+420) || t.ValidityIntervalStart() > uint64(tip+30) || t.TTL()-t.ValidityIntervalStart() > 420 {
		return result, errors.New("transaction validity interval is expired or unbounded")
	}
	var holderQuote loyalty.ValidatedQuote
	if !needsService {
		if r.FeeQuoteID != "" {
			return result, errors.New("service-free foreign operations cannot use a fee quote")
		}
		for _, key := range t.RequiredSigners() {
			if key.String() == s.Release.FeeAuthorizationKeyHash {
				return result, errors.New("service-free foreign operations cannot require the fee authorization key")
			}
		}
	}
	if needsService && s.Loyalty != nil {
		quote, err := s.feeQuote(ctx, r, registryOperation, "", t.TTL())
		if err != nil {
			return result, err
		}
		holderQuote = quote
		c.serviceAmount, err = amount(quote.ServiceLovelace)
		if err != nil {
			return result, errors.New("invalid authoritative service quote")
		}
		if s.Release.ServiceFeeVersion == "holder-v1" {
			if quote.FeeAuthorizationKeyHash != s.Release.FeeAuthorizationKeyHash || !cardano.Policy.MatchString(quote.FeeAuthorizationKeyHash) {
				return result, errors.New("quote authorization release differs")
			}
			c.required[quote.FeeAuthorizationKeyHash] = true
		} else if len(quote.HolderEvidence) > 0 || c.serviceAmount.Cmp(twoADA) < 0 {
			return result, errors.New("legacy positions require migration for lower service pricing")
		}
		payer, err := paymentKey(r.Wallet.ChangeAddress, s.Network)
		if err != nil {
			return result, err
		}
		if err = c.requireSigner(payer); err != nil {
			return result, err
		}
	}
	p, err := s.Provider.Protocol(ctx)
	if err != nil {
		return result, err
	}
	c.protocol = p
	if err = checkExecutionLimits(tx, p); err != nil {
		return result, err
	}
	if len(r.CBOR)/2 > int(p.MaxTxSize) {
		return result, errors.New("transaction exceeds protocol size")
	}
	coinsPer, err := positive(p.CoinsPerUtxoByte)
	if err != nil {
		return result, err
	}
	allRefs := []cardano.Ref{}
	seen := map[string]bool{}
	for batchIndex, batch := range [][]common.TransactionInput{t.Inputs(), t.ReferenceInputs(), t.Collateral()} {
		within := map[string]bool{}
		for _, in := range batch {
			id := ref(in)
			key := id.String()
			if within[key] {
				return result, errors.New("duplicate transaction inputs")
			}
			within[key] = true
			// Funding and collateral may overlap: only one branch is consumed.
			// References remain disjoint from both spending and collateral here.
			if seen[key] {
				if batchIndex != 2 || c.reference[key].Address != "" {
					return result, errors.New("overlapping reference inputs")
				}
				continue
			}
			seen[key] = true
			allRefs = append(allRefs, id)
			if batchIndex == 1 {
				c.reference[key] = cardano.UTxO{Address: "reference"}
			}
		}
	}
	resolved, err := s.Provider.Resolve(ctx, allRefs)
	if err != nil {
		return result, err
	}
	if len(resolved) != len(allRefs) {
		return result, errors.New("transaction inputs are spent or unavailable")
	}
	all := map[string]cardano.UTxO{}
	for _, u := range resolved {
		if !seen[u.Ref.String()] || all[u.Ref.String()].Address != "" {
			return result, errors.New("invalid input resolution")
		}
		all[u.Ref.String()] = u
	}
	for _, in := range t.Inputs() {
		c.inputs[ref(in).String()] = all[ref(in).String()]
	}
	for _, in := range t.ReferenceInputs() {
		c.reference[ref(in).String()] = all[ref(in).String()]
	}
	if registryOperation == nil {
		if err = c.bindCNFTAuction(ctx); err != nil {
			return result, err
		}
		if err = c.bindCNFTSettlement(ctx); err != nil {
			return result, err
		}
		if err = c.bindLegacySettlement(ctx); err != nil {
			return result, err
		}
		var receipt *cardano.LegacyFeeReceipt
		if c.legacySettlement != nil {
			receipt = c.legacySettlement.Receipt
		}
		if err = c.validateCNFTMints(receipt); err != nil {
			return result, err
		}
		if t.AssetMint() != nil && c.cnftAuction == nil && c.cnftSettlement == nil && (c.legacySettlement == nil || c.legacySettlement.Receipt == nil) {
			return result, errors.New("market minting requires an authenticated legacy fee receipt purchase")
		}
		var witnesses map[uint64]cbor.RawMessage
		if err = cardano.Decode(tx.Witness, &witnesses); err != nil {
			return result, err
		}
		if _, present := witnesses[1]; present && (c.legacySettlement == nil || c.legacySettlement.Receipt == nil) {
			return result, errors.New("unrelated native policy witnesses are not allowed")
		}
	}
	if needsService && s.Loyalty != nil && s.Release.ServiceFeeVersion == "holder-v1" {
		found := false
		for _, key := range t.RequiredSigners() {
			found = found || key.String() == s.Release.FeeAuthorizationKeyHash
		}
		legacy := c.legacySettlement != nil && c.legacySettlement.Receipt != nil
		if found == legacy {
			return result, errors.New("fee authorization body signer differs from the authenticated operation")
		}
	}
	if err = c.bindHolderInputs(holderQuote); err != nil {
		return result, err
	}
	for _, out := range common.TransactionOutputsAndCollateralReturn(t) {
		if out.ScriptRef() != nil && registryOperation == nil {
			return result, errors.New("market outputs cannot publish reference scripts")
		}
		address, err := cardano.OutputAddress(out)
		if err != nil {
			return result, err
		}
		if _, err := cardano.Address(address, s.Network, false); err != nil {
			return result, err
		}
		size, err := common.TransactionOutputCborSize(out)
		if err != nil {
			return result, err
		}
		min := new(big.Int).Mul(coinsPer, new(big.Int).SetUint64(160+size))
		if out.Amount().Cmp(min) < 0 {
			return result, fmt.Errorf("An exact payout or bid is below the minimum UTxO (%s lovelace). Choose a higher amount; the builder will not increase it after confirmation.", min)
		}
		if a := out.Assets(); a != nil {
			if err = a.ValidateOutputQuantities(); err != nil {
				return result, err
			}
		}
	}
	if registryOperation == nil {
		err = c.settlement(ctx)
	} else {
		err = c.registrySettlement(ctx, *registryOperation)
	}
	if err != nil {
		return result, err
	}
	if hasForeignBuild(r.Intent.Build) {
		if err = checkScriptDataIntegrity(tx, p, resolved); err != nil {
			return result, err
		}
	}
	if err = c.checkHolderRetention(holderQuote); err != nil {
		return result, err
	}
	for _, u := range c.inputs {
		if _, err := paymentKey(u.Address, s.Network); err == nil {
			key, _ := paymentKey(u.Address, s.Network)
			if !c.walletKeys[key] {
				return result, errors.New("transaction consumes another wallet's input")
			}
			if err = c.walletRole(key); err != nil {
				return result, err
			}
			c.required[key] = true
		} else if !c.scriptInputs[u.Ref.String()] {
			return result, errors.New("unexpected script input")
		}
	}
	for i, out := range t.Outputs() {
		if c.usedOutputs[i] {
			continue
		}
		address, err := cardano.OutputAddress(out)
		if err != nil {
			return result, err
		}
		if address != r.Wallet.ChangeAddress || out.Datum() != nil || out.DatumHash() != nil || out.ScriptRef() != nil {
			return result, errors.New("unexpected transfer or change output")
		}
	}
	for _, u := range c.reference {
		if !c.usedReferences[u.Ref.String()] {
			return result, errors.New("unexpected reference input")
		}
	}
	if err = c.conserve(); err != nil {
		return result, err
	}
	if err = c.collateral(all); err != nil {
		return result, err
	}
	if registryOperation == nil {
		if err = c.confirmation(); err != nil {
			return result, err
		}
	}
	evaluated, evaluationErr := s.Provider.Evaluate(ctx, r.CBOR)
	if evaluationErr != nil {
		return result, errors.New("transaction evaluation failed")
	}
	if err = checkEvaluatedBudgets(tx, evaluated); err != nil {
		return result, err
	}
	if _, err = s.feeQuote(ctx, r, registryOperation, tx.Hash, t.TTL()); err != nil {
		return result, err
	}
	keys := []string{}
	for key := range c.required {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return Validation{tx.Hash, c.summary.confirmation(), strconv.FormatUint(t.TTL(), 10), keys}, nil
}
func (c *check) conserve() error {
	inCoins := new(big.Int)
	outCoins := new(big.Int).Set(c.tx.Ledger.Fee())
	inAssets, outAssets := map[string]*big.Int{}, map[string]*big.Int{}
	add := func(to map[string]*big.Int, values map[string]*big.Int) {
		for u, n := range values {
			if to[u] == nil {
				to[u] = new(big.Int)
			}
			to[u].Add(to[u], n)
		}
	}
	for _, u := range c.inputs {
		n, err := amount(u.Lovelace)
		if err != nil {
			return err
		}
		inCoins.Add(inCoins, n)
		add(inAssets, inputAssets(u))
	}
	add(inAssets, mintAssets(c.tx.Ledger))
	// A complete protocol burn removes the unit from the ledger Value. Keep
	// equality strict elsewhere; only normalized input-plus-mint totals may
	// legitimately have an absent zero entry.
	for unit, quantity := range inAssets {
		if quantity.Sign() == 0 {
			delete(inAssets, unit)
		}
	}
	for _, o := range c.tx.Ledger.Outputs() {
		outCoins.Add(outCoins, o.Amount())
		add(outAssets, assets(o))
	}
	if inCoins.Cmp(outCoins) != 0 || !equalAssets(inAssets, outAssets) {
		return errors.New("transaction value is not conserved")
	}
	return nil
}
func (c *check) collateral(all map[string]cardano.UTxO) error {
	t := c.tx.Ledger
	if len(c.scriptInputs) == 0 && t.AssetMint() == nil && len(t.Collateral()) == 0 {
		return nil
	}
	if (len(c.scriptInputs) > 0 || t.AssetMint() != nil) && len(t.Collateral()) == 0 || len(t.Collateral()) > int(c.protocol.MaxCollateralInputs) {
		return errors.New("invalid collateral input count")
	}
	total := new(big.Int)
	returnedAssets := map[string]*big.Int{}
	for _, in := range t.Collateral() {
		u := all[ref(in).String()]
		key, err := paymentKey(u.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] {
			return errors.New("collateral must be wallet-controlled")
		}
		if err = c.walletRole(key); err != nil {
			return err
		}
		for unit, quantity := range inputAssets(u) {
			if returnedAssets[unit] == nil {
				returnedAssets[unit] = new(big.Int)
			}
			returnedAssets[unit].Add(returnedAssets[unit], quantity)
		}
		c.required[key] = true
		n, err := amount(u.Lovelace)
		if err != nil {
			return err
		}
		total.Add(total, n)
	}
	var body map[uint64]cbor.RawMessage
	if err := cardano.Decode(c.tx.Body, &body); err != nil {
		return err
	}
	charged := t.TotalCollateral()
	if _, present := body[17]; !present {
		charged = total
	}
	minimum := new(big.Int).Mul(t.Fee(), big.NewInt(c.protocol.CollateralPercentage))
	minimum.Add(minimum, big.NewInt(99))
	minimum.Div(minimum, big.NewInt(100))
	if charged.Cmp(minimum) < 0 || charged.Cmp(total) > 0 {
		return errors.New("invalid collateral amount")
	}
	if change := t.CollateralReturn(); change != nil {
		if _, present := body[17]; !present {
			return errors.New("collateral return requires an explicit collateral amount")
		}
		expected := new(big.Int).Sub(total, charged)
		address, err := cardano.OutputAddress(change)
		if err != nil {
			return err
		}
		if address != c.r.Wallet.ChangeAddress || change.Amount().Cmp(expected) != 0 || !equalAssets(assets(change), returnedAssets) || change.Datum() != nil || change.DatumHash() != nil || change.ScriptRef() != nil {
			return errors.New("invalid collateral return")
		}
	} else if charged.Cmp(total) != 0 || len(returnedAssets) > 0 {
		return errors.New("missing collateral return")
	}
	return nil
}
func (c *check) confirmation() error {
	totals := map[string]*big.Int{}
	for _, p := range c.r.Intent.Payouts {
		n, err := amount(p.Lovelace)
		if err != nil {
			return err
		}
		if totals[p.Label] == nil {
			totals[p.Label] = new(big.Int)
		}
		totals[p.Label].Add(totals[p.Label], n)
	}
	shown := func(labels ...string) *big.Int {
		sum := new(big.Int)
		for _, label := range labels {
			if n := totals[label]; n != nil {
				sum.Add(sum, n)
			}
		}
		return sum
	}
	if shown("Venue fee", "Venue fees and treasury funding").Cmp(c.summary.VenueFee) != 0 {
		return errors.New("confirmation venue fee differs from settlement")
	}
	if shown("Aggro service fee").Cmp(c.summary.Service) != 0 {
		return errors.New("confirmation service amount differs from settlement")
	}
	action := c.r.Intent.Build.Action
	if action == "buy" || action == "accept-offer" || action == "offer" {
		if shown("Seller", "Sellers").Cmp(c.summary.Seller) != 0 || shown("Collection royalties", "Collections royalties").Cmp(c.summary.Royalty) != 0 {
			return errors.New("confirmation proceeds or royalties changed")
		}
	}
	if action == "buy" && shown("ADA with your NFT", "ADA with received assets").Cmp(c.summary.NFTDeposit) != 0 {
		return errors.New("confirmation NFT deposit changed")
	}
	if action == "accept-offer" && shown("ADA with the offeror's NFT", "ADA with requested assets").Cmp(c.summary.NFTDeposit) != 0 {
		return errors.New("confirmation NFT deposit changed")
	}
	if action == "list" || action == "unlist" || action == "update-price" || action == "migrate" {
		if shown("Ask", "Asks", "New ask").Cmp(c.summary.Ask) != 0 {
			return errors.New("confirmation ask price changed")
		}
	}
	if action == "cancel-offer" || action == "reject-offer" {
		if shown("Returned to you", "Returned to offeror").Cmp(c.summary.Bid) != 0 {
			return errors.New("confirmation refund changed")
		}
	}
	return nil
}
func (s Service) Submit(ctx context.Context, r Request) (string, error) { return s.submit(ctx, r, nil) }
func (s Service) submit(ctx context.Context, r Request, registryOperation *RegistryOperation) (string, error) {
	if err := s.Activation.RequireLive(); err != nil {
		return "", err
	}
	if r.Witnesses == "" || r.BodyHash == "" {
		return "", errors.New("validated body hash and wallet witnesses are required")
	}
	needsService, policyErr := serviceRequired(r, registryOperation)
	if policyErr != nil {
		return "", policyErr
	}
	validation, err := s.validate(ctx, r, registryOperation)
	if err != nil {
		if !needsService {
			return "", err
		}
		recovered, recoveryErr := s.recoverAuthorized(ctx, r)
		if recoveryErr != nil {
			return "", recoveryErr
		}
		if recovered {
			return "", &PendingSubmissionError{Hash: r.BodyHash}
		}
		return "", err
	}
	missingAuth := ""
	if needsService && s.Release.ServiceFeeVersion == "holder-v1" && s.Loyalty != nil {
		missingAuth = s.Release.FeeAuthorizationKeyHash
	}
	var signed string
	var tx *cardano.Transaction
	if missingAuth != "" {
		signed, tx, err = cardano.MergeWitnessesBeforeAuthorization(r.CBOR, r.Witnesses, missingAuth)
	} else {
		signed, tx, err = cardano.MergeWitnesses(r.CBOR, r.Witnesses)
	}
	if err != nil {
		return "", err
	}
	if tx.Hash != validation.BodyHash {
		return "", errors.New("transaction body changed while merging witnesses")
	}
	present := map[string]bool{}
	for _, w := range tx.Ledger.Witnesses().Vkey() {
		present[cardano.KeyHash(w.Vkey)] = true
	}
	for _, key := range validation.RequiredKeys {
		if !present[key] && key != missingAuth {
			return "", errors.New("wallet input or collateral signature is missing")
		}
	}
	protocol, err := s.Provider.Protocol(ctx)
	if err != nil {
		return "", err
	}
	if len(signed)/2 > int(protocol.MaxTxSize) {
		return "", errors.New("signed transaction exceeds the protocol size limit")
	}
	if needsService && s.Loyalty != nil {
		quote, err := s.feeQuote(ctx, r, registryOperation, tx.Hash, tx.Ledger.TTL())
		if err != nil {
			return "", err
		}
		// This durable write follows every signature/body check and precedes the
		// first possible dispatch. A provider timeout never erases attribution.
		if err = s.Loyalty.RecordCandidate(ctx, quote, tx.Hash); err != nil {
			return "", err
		}
	}
	if missingAuth != "" {
		signed, err = s.authorizeBody(ctx, r, registryOperation, signed, tx, protocol, validation.RequiredKeys)
		if err != nil {
			return "", err
		}
	} else if err = s.checkSignedFee(ctx, tx, signed, protocol); err != nil {
		return "", err
	}
	hash, err := s.Provider.Submit(ctx, signed)
	if err != nil {
		// Admission or activation denial proves no submit payload was dispatched.
		// Preserve the same reviewed body/witnesses without reporting them pending.
		// Every error after a possible write remains ambiguous under the body hash.
		var capacity provider.AdmissionError
		if errors.As(err, &capacity) || errors.Is(err, config.ErrMarketInactive) {
			return "", err
		}
		return "", &PendingSubmissionError{Hash: tx.Hash}
	}
	if !strings.EqualFold(hash, tx.Hash) {
		return "", &PendingSubmissionError{Hash: tx.Hash}
	}
	if missingAuth != "" {
		_, _ = s.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET state='submitted',updated_at=clock_timestamp() WHERE network=$1 AND body_hash=$2 AND state='authorized'`, s.Network, tx.Hash)
	}
	return hash, nil
}
