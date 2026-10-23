package cardano

// Independently implemented TokenRiot/token-riot-contracts ABI and math at
// 9b10c035bd9f672d8a171c3a15b66aecdb6cea84. Interval/address helpers are pinned by
// its cabal.project to useful-funcs 728851d70938b712817c6b93ee544e54e0703171.
// This module does not grant transaction capability or create foreign orders.

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

const TokenRiotMarketHash = "387756888f0016dbcdf5a1d77816aca87e666002075cf2221a612cbf"
const TokenRiotConfigHash = "15b6269723881b5ab53ffaccbd142dbec125cde76abf7fc0ba70f534"
const TokenRiotConfigPolicy = "c1ed161e1c4259b24231e972a84a93a73c44009e5088af3b3f1d8c28"
const TokenRiotConfigName = "546f6b656e52696f742e696f"
const TokenRiotConfigUnit = TokenRiotConfigPolicy + TokenRiotConfigName

type TokenRiotPayTo struct{ Payment, Stake string }
type TokenRiotPayment struct {
	PolicyID, AssetName string
	Amount, AnyToken    *big.Int
}
type TokenRiotTime struct{ Start, End *big.Int }

// Ledger validity is [From, Until), in milliseconds, with finite bounds.
type TokenRiotValidity struct{ From, Until *big.Int }
type TokenRiotRoyalty struct {
	Recipient TokenRiotPayTo
	Lovelace  *big.Int
}
type TokenRiotDatum struct {
	RecoveryTerms bool   `json:"-"` // Typed unused commercial fields do not authorize a purchase.
	Kind          string // ask (Swappable) or offer (Offering); auctions/bids fail closed.
	Owner         TokenRiotPayTo
	Payment       TokenRiotPayment
	Time          *TokenRiotTime
	Royalties     []TokenRiotRoyalty
	Target        *Ref
	Flag          *big.Int
}
type TokenRiotConfig struct {
	Cashier                                     TokenRiotPayTo
	ServiceDivisor, ServiceFee, CancellationFee *big.Int
	Signers                                     []string
	Threshold                                   *big.Int
	HotKey, PoolID                              string
	Reward                                      TokenRiotPayTo
}
type TokenRiotAuthenticatedOrder struct {
	Input                UTxO
	Datum                *TokenRiotDatum
	DatumCBOR, DatumHash string
}
type TokenRiotAuthenticatedConfig struct {
	Input                UTxO
	Config               *TokenRiotConfig
	DatumCBOR, DatumHash string
}
type TokenRiotOutput struct {
	Address, Label string
	Lovelace       *big.Int
	Assets         []Asset
	ExactLovelace  bool // ADA seller price uses equality; no minUTxO topup is allowed.
}
type TokenRiotSpend struct {
	Ref      Ref
	Redeemer any
}
type TokenRiotPlan struct {
	Kind, RequiredSigner                                     string
	Outputs                                                  []TokenRiotOutput
	Spends                                                   []TokenRiotSpend
	ConfigurationRef                                         *Ref
	Price, RoyaltyLovelace, VenueFeeLovelace, EscrowLovelace *big.Int
}
type TokenRiotRedeemer struct {
	Kind          string
	Buyer         *TokenRiotPayTo
	Offer         *Ref
	SpecificToken string
}

func tokenRiotConstr(index uint64, fields ...any) cbor.Tag {
	if fields == nil {
		fields = []any{}
	}
	tag := uint64(121) + index
	if index >= 7 {
		tag = 1280 + index - 7
	}
	return cbor.Tag{Number: tag, Content: fields}
}
func tokenRiotFields(v any, index uint64, length int) ([]any, bool) {
	i, f, ok := Constr(v)
	return f, ok && i == index && len(f) == length
}
func tokenRiotInteger(v any, positive bool) *big.Int {
	n := integer(v)
	if n == nil || !n.IsUint64() || (positive && n.Sign() == 0) {
		return nil
	}
	return n
}
func tokenRiotBytes(v any, minimum, maximum int) (string, bool) {
	b, ok := v.([]byte)
	return hex.EncodeToString(b), ok && len(b) >= minimum && len(b) <= maximum
}
func tokenRiotPayTo(v any) (TokenRiotPayTo, bool) {
	f, ok := tokenRiotFields(v, 0, 2)
	if !ok {
		return TokenRiotPayTo{}, false
	}
	p, validP := tokenRiotBytes(f[0], 28, 28)
	s, validS := tokenRiotBytes(f[1], 0, 28)
	return TokenRiotPayTo{Payment: p, Stake: s}, validP && validS && (s == "" || len(s) == 56)
}
func tokenRiotPayment(v any) (TokenRiotPayment, bool) {
	f, ok := tokenRiotFields(v, 0, 4)
	if !ok {
		return TokenRiotPayment{}, false
	}
	p, validP := tokenRiotBytes(f[0], 0, 28)
	n, validN := tokenRiotBytes(f[1], 0, 32)
	a, anyToken := tokenRiotInteger(f[2], false), tokenRiotInteger(f[3], false)
	return TokenRiotPayment{PolicyID: p, AssetName: n, Amount: a, AnyToken: anyToken}, validP && (p == "" || len(p) == 56) && validN && (p != "" || n == "") && a != nil && anyToken != nil
}
func tokenRiotTime(v any) (*TokenRiotTime, bool) {
	f, ok := tokenRiotFields(v, 0, 2)
	if !ok {
		return nil, false
	}
	s, e := tokenRiotInteger(f[0], false), tokenRiotInteger(f[1], false)
	if s == nil || e == nil || s.Cmp(e) > 0 {
		return nil, false
	}
	return &TokenRiotTime{Start: s, End: e}, true
}
func tokenRiotRef(v any) (*Ref, bool) {
	f, ok := tokenRiotFields(v, 0, 2)
	if !ok {
		return nil, false
	}
	hash, valid := tokenRiotBytes(f[0], 32, 32)
	i := tokenRiotInteger(f[1], false)
	if !valid || i == nil || i.BitLen() > 32 {
		return nil, false
	}
	return &Ref{TxHash: hash, Index: uint32(i.Uint64())}, true
}
func tokenRiotRaw(raw any, network string) (any, error) {
	if network != "mainnet" {
		return nil, errors.New("Token Riot deployment is verified only for mainnet")
	}
	if s, ok := raw.(string); ok && (len(s) == 0 || len(s) > 65536) {
		return nil, errors.New("invalid Token Riot datum size")
	}
	return Datum(raw)
}
func ParseTokenRiotDatum(raw any, network string) (*TokenRiotDatum, error) {
	v, err := tokenRiotRaw(raw, network)
	if err != nil {
		return nil, err
	}
	i, f, ok := Constr(v)
	if !ok || (i != 0 && i != 2) || len(f) != 4 {
		return nil, errors.New("unsupported Token Riot order datum")
	}
	owner, ok := tokenRiotPayTo(f[0])
	if !ok {
		return nil, errors.New("invalid Token Riot owner payment/stake keys")
	}
	d := &TokenRiotDatum{Owner: owner}
	if i == 2 {
		target, validTarget := tokenRiotRef(f[1])
		flagFields, validFlag := tokenRiotFields(f[2], 0, 1)
		payment, validPayment := tokenRiotPayment(f[3])
		if !validTarget || !validFlag || !validPayment {
			return nil, errors.New("invalid Token Riot offer datum")
		}
		flag := tokenRiotInteger(flagFields[0], false)
		if flag == nil {
			return nil, errors.New("invalid Token Riot offer flag")
		}
		d.Kind, d.Target, d.Flag, d.Payment = "offer", target, flag, payment
		return d, nil
	}
	payment, validPayment := tokenRiotPayment(f[1])
	td, validTime := tokenRiotTime(f[2])
	royalty, validRoyalty := tokenRiotFields(f[3], 0, 2)
	if !validPayment || !validTime || !validRoyalty {
		return nil, errors.New("invalid Token Riot Swappable datum")
	}
	recipients, okP := royalty[0].([]any)
	amounts, okA := royalty[1].([]any)
	if !okP || !okA || len(recipients) != len(amounts) || len(recipients) > 32 {
		return nil, errors.New("invalid Token Riot royalty lists")
	}
	seen := map[TokenRiotPayTo]bool{}
	for j, p := range recipients {
		recipient, valid := tokenRiotPayTo(p)
		amount := tokenRiotInteger(amounts[j], true)
		if !valid || amount == nil || seen[recipient] {
			return nil, errors.New("invalid or duplicate Token Riot royalty payout")
		}
		seen[recipient] = true
		d.Royalties = append(d.Royalties, TokenRiotRoyalty{Recipient: recipient, Lovelace: amount})
	}
	d.Kind, d.Payment, d.Time = "ask", payment, td
	return d, nil
}
func ParseTokenRiotConfig(raw any, network string) (*TokenRiotConfig, error) {
	v, err := tokenRiotRaw(raw, network)
	if err != nil {
		return nil, err
	}
	f, ok := tokenRiotFields(v, 0, 4)
	if !ok {
		return nil, errors.New("invalid Token Riot configuration")
	}
	cashier, validCashier := tokenRiotPayTo(f[0])
	fee, validFee := tokenRiotFields(f[1], 0, 3)
	signing, validSigning := tokenRiotFields(f[2], 0, 3)
	pool, validPool := tokenRiotFields(f[3], 0, 3)
	if !validCashier || !validFee || !validSigning || !validPool {
		return nil, errors.New("invalid Token Riot configuration fields")
	}
	divisor, flat, cancel := tokenRiotInteger(fee[0], true), tokenRiotInteger(fee[1], false), tokenRiotInteger(fee[2], false)
	keys, validKeys := signing[0].([]any)
	threshold := tokenRiotInteger(signing[1], true)
	hotKey, validHot := tokenRiotBytes(signing[2], 28, 28)
	poolID, validPoolID := tokenRiotBytes(pool[0], 28, 28)
	rewardP, validRewardP := tokenRiotBytes(pool[1], 28, 28)
	rewardS, validRewardS := tokenRiotBytes(pool[2], 0, 28)
	if divisor == nil || flat == nil || cancel == nil || !validKeys || len(keys) > 32 || threshold == nil || threshold.Cmp(big.NewInt(int64(len(keys)))) > 0 || !validHot || !validPoolID || !validRewardP || !validRewardS || (rewardS != "" && len(rewardS) != 56) {
		return nil, errors.New("invalid Token Riot configuration fee, signing or pool data")
	}
	config := &TokenRiotConfig{Cashier: cashier, ServiceDivisor: divisor, ServiceFee: flat, CancellationFee: cancel, Threshold: threshold, HotKey: hotKey, PoolID: poolID, Reward: TokenRiotPayTo{Payment: rewardP, Stake: rewardS}}
	seen := map[string]bool{}
	for _, k := range keys {
		key, valid := tokenRiotBytes(k, 28, 28)
		if !valid || seen[key] {
			return nil, errors.New("invalid Token Riot configuration signer")
		}
		seen[key] = true
		config.Signers = append(config.Signers, key)
	}
	return config, nil
}

func TokenRiotPayToData(value TokenRiotPayTo) (any, error) {
	p, err := hex.DecodeString(value.Payment)
	if err != nil || len(p) != 28 || hex.EncodeToString(p) != value.Payment {
		return nil, errors.New("invalid Token Riot payment key")
	}
	s, err := hex.DecodeString(value.Stake)
	if err != nil || (len(s) != 0 && len(s) != 28) || hex.EncodeToString(s) != value.Stake {
		return nil, errors.New("invalid Token Riot stake key")
	}
	return tokenRiotConstr(0, p, s), nil
}
func TokenRiotPayToAddress(value TokenRiotPayTo, network string) (string, error) {
	if network != "mainnet" {
		return "", errors.New("Token Riot deployment is verified only for mainnet")
	}
	if _, err := TokenRiotPayToData(value); err != nil {
		return "", err
	}
	return FromKeys(value.Payment, value.Stake, network)
}
func TokenRiotPayToFromAddress(raw string) (TokenRiotPayTo, error) {
	address, err := Address(raw, "mainnet", true)
	if err != nil {
		return TokenRiotPayTo{}, err
	}
	b, err := address.Bytes()
	if err != nil || len(b) == 0 {
		return TokenRiotPayTo{}, errors.New("invalid Token Riot PayTo address")
	}
	kind := b[0] >> 4
	if (kind != 0 && kind != 6) || (kind == 0 && len(b) != 57) || (kind == 6 && len(b) != 29) {
		return TokenRiotPayTo{}, errors.New("Token Riot PayTo requires optional key stake")
	}
	result := TokenRiotPayTo{Payment: hex.EncodeToString(b[1:29])}
	if kind == 0 {
		result.Stake = hex.EncodeToString(b[29:])
	}
	return result, nil
}
func TokenRiotAddressMatches(raw, scriptHash, network string) bool {
	if network != "mainnet" {
		return false
	}
	address, err := Address(raw, network, false)
	if err != nil {
		return false
	}
	b, err := address.Bytes()
	if err != nil || len(b) == 0 {
		return false
	}
	kind := b[0] >> 4
	return (kind == 1 || kind == 3 || kind == 7) && ((kind == 7 && len(b) == 29) || (kind != 7 && len(b) == 57)) && hex.EncodeToString(b[1:29]) == scriptHash
}
func tokenRiotCoin(raw string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(raw, 10)
	if !Decimal.MatchString(raw) || !ok || !n.IsUint64() || n.String() != raw {
		return nil, errors.New("invalid Token Riot value quantity")
	}
	return n, nil
}
func tokenRiotAuthenticateInput(u UTxO, scriptHash, network string) (any, string, string, error) {
	if !Hash.MatchString(u.TxHash) || strings.ToLower(u.TxHash) != u.TxHash || !TokenRiotAddressMatches(u.Address, scriptHash, network) || u.DatumType != "inline" {
		return nil, "", "", errors.New("invalid Token Riot deployment, reference or inline datum input")
	}
	if _, err := tokenRiotCoin(u.Lovelace); err != nil {
		return nil, "", "", err
	}
	seen := map[string]bool{}
	for _, a := range u.Assets {
		q, err := tokenRiotCoin(a.Quantity)
		if !Unit.MatchString(a.Unit) || strings.ToLower(a.Unit) != a.Unit || err != nil || q.Sign() == 0 || seen[a.Unit] {
			return nil, "", "", errors.New("invalid or duplicate Token Riot input asset")
		}
		seen[a.Unit] = true
	}
	raw, ok := u.Datum.(string)
	if !ok || len(raw) == 0 || len(raw) > 65536 {
		return nil, "", "", errors.New("raw Token Riot datum CBOR is required")
	}
	b, err := Bytes(raw)
	if err != nil {
		return nil, "", "", err
	}
	sum := blake2b.Sum256(b)
	hash := hex.EncodeToString(sum[:])
	if u.DatumHash != "" && u.DatumHash != hash {
		return nil, "", "", errors.New("Token Riot datum hash mismatch")
	}
	v, err := Datum(raw)
	return v, raw, hash, err
}
func AuthenticateTokenRiotOrder(u UTxO, network string) (*TokenRiotAuthenticatedOrder, error) {
	v, raw, hash, err := tokenRiotAuthenticateInput(u, TokenRiotMarketHash, network)
	if err != nil {
		return nil, err
	}
	datum, err := ParseTokenRiotDatum(v, network)
	if err != nil {
		return nil, err
	}
	return &TokenRiotAuthenticatedOrder{Input: u, Datum: datum, DatumCBOR: raw, DatumHash: hash}, nil
}

// Caller must resolve this unspent singleton NFT afresh; a historical ref is not fee authority.
func AuthenticateTokenRiotConfig(u UTxO, network string) (*TokenRiotAuthenticatedConfig, error) {
	v, raw, hash, err := tokenRiotAuthenticateInput(u, TokenRiotConfigHash, network)
	if err != nil {
		return nil, err
	}
	if len(u.Assets) != 1 || u.Assets[0].Unit != TokenRiotConfigUnit || u.Assets[0].Quantity != "1" {
		return nil, errors.New("Token Riot configuration requires its unique deployed NFT")
	}
	config, err := ParseTokenRiotConfig(v, network)
	if err != nil {
		return nil, err
	}
	return &TokenRiotAuthenticatedConfig{Input: u, Config: config, DatumCBOR: raw, DatumHash: hash}, nil
}
func TokenRiotOutsideTimeLock(lock TokenRiotTime, validity TokenRiotValidity) (bool, error) {
	if lock.Start == nil || lock.End == nil || !lock.Start.IsUint64() || !lock.End.IsUint64() || lock.Start.Cmp(lock.End) > 0 || validity.From == nil || validity.Until == nil || !validity.From.IsUint64() || !validity.Until.IsUint64() || validity.From.Cmp(validity.Until) >= 0 {
		return false, errors.New("invalid Token Riot time or finite validity range")
	}
	return validity.Until.Cmp(lock.Start) <= 0 || validity.From.Cmp(lock.End) > 0, nil
}

// The deployed nInputs counts every inline datum, including wallet inputs.
func CheckTokenRiotInputComposition(inputs []UTxO, address string, count int) error {
	if !TokenRiotAddressMatches(address, TokenRiotMarketHash, "mainnet") || (count != 1 && count != 2) {
		return errors.New("invalid Token Riot composition")
	}
	actual := 0
	for _, input := range inputs {
		if input.DatumType != "inline" {
			continue
		}
		actual++
		if input.Address != address {
			return errors.New("Token Riot inline inputs require the same full script address")
		}
	}
	if actual != count {
		return errors.New("Token Riot inline input count mismatch")
	}
	return nil
}
func TokenRiotRemoveRedeemer() any        { return tokenRiotConstr(0) }
func TokenRiotCompleteOfferRedeemer() any { return tokenRiotConstr(4) }
func TokenRiotBuyRedeemer(buyer TokenRiotPayTo, specificToken string) (any, error) {
	p, err := TokenRiotPayToData(buyer)
	if err != nil {
		return nil, err
	}
	token, err := hex.DecodeString(specificToken)
	if err != nil || len(token) > 32 || hex.EncodeToString(token) != specificToken {
		return nil, errors.New("invalid Token Riot payment token name")
	}
	return tokenRiotConstr(6, p, tokenRiotConstr(0, token)), nil
}
func TokenRiotAcceptOfferRedeemer(offer Ref) (any, error) {
	if !Hash.MatchString(offer.TxHash) {
		return nil, errors.New("invalid Token Riot offer reference")
	}
	hash, _ := Bytes(offer.TxHash)
	return tokenRiotConstr(7, tokenRiotConstr(0, hash, uint64(offer.Index))), nil
}
func ParseTokenRiotRedeemer(raw any) (*TokenRiotRedeemer, error) {
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	if _, ok := tokenRiotFields(v, 0, 0); ok {
		return &TokenRiotRedeemer{Kind: "remove"}, nil
	}
	if _, ok := tokenRiotFields(v, 4, 0); ok {
		return &TokenRiotRedeemer{Kind: "completeOffer"}, nil
	}
	if f, ok := tokenRiotFields(v, 7, 1); ok {
		ref, valid := tokenRiotRef(f[0])
		if !valid {
			return nil, errors.New("invalid Token Riot offer reference")
		}
		return &TokenRiotRedeemer{Kind: "acceptOffer", Offer: ref}, nil
	}
	if f, ok := tokenRiotFields(v, 6, 2); ok {
		buyer, validBuyer := tokenRiotPayTo(f[0])
		specific, validSpecific := tokenRiotFields(f[1], 0, 1)
		if validBuyer && validSpecific {
			token, valid := tokenRiotBytes(specific[0], 0, 32)
			if valid {
				return &TokenRiotRedeemer{Kind: "buy", Buyer: &buyer, SpecificToken: token}, nil
			}
		}
	}
	return nil, errors.New("unsupported Token Riot redeemer")
}

func tokenRiotOneNFT(u UTxO) error {
	if len(u.Assets) != 1 || u.Assets[0].Quantity != "1" {
		return errors.New("Token Riot requires exactly one NFT; bundles are unsupported")
	}
	return nil
}
func tokenRiotOrdinaryADA(payment TokenRiotPayment, positive bool) error {
	if payment.PolicyID != "" || payment.AssetName != "" || payment.AnyToken == nil || payment.AnyToken.Sign() != 0 || payment.Amount == nil || (positive && payment.Amount.Sign() == 0) {
		return errors.New("only explicit positive ADA Token Riot asks are supported")
	}
	return nil
}
func tokenRiotOutside(d *TokenRiotDatum, validity TokenRiotValidity) error {
	if d.Time == nil {
		return errors.New("Token Riot ask time is missing")
	}
	ok, err := TokenRiotOutsideTimeLock(*d.Time, validity)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Token Riot order is timelocked for this validity range")
	}
	return nil
}
func tokenRiotOutput(recipient TokenRiotPayTo, lovelace *big.Int, assets []Asset, label string, exact bool) TokenRiotOutput {
	address, _ := TokenRiotPayToAddress(recipient, "mainnet") // All recipients were decoded and authenticated above.
	return TokenRiotOutput{Address: address, Lovelace: new(big.Int).Set(lovelace), Assets: append([]Asset(nil), assets...), Label: label, ExactLovelace: exact}
}
func tokenRiotService(config *TokenRiotConfig, price *big.Int) *big.Int {
	fee := new(big.Int).Set(config.ServiceFee)
	if price != nil {
		percentage := new(big.Int).Quo(price, config.ServiceDivisor)
		if percentage.Cmp(fee) > 0 {
			return percentage
		}
	}
	return fee
}
func TokenRiotPlanBuy(order, configuration UTxO, buyerAddress string, validity TokenRiotValidity, network string) (*TokenRiotPlan, error) {
	return tokenRiotBuySettlement(order, configuration, buyerAddress, &validity, network)
}

// TokenRiotBuySettlement reconstructs payments for a confirmed historical C6
// spend. Its caller must prove the transaction's successful ledger inclusion and
// the configuration reference's identity and lifetime at that transaction. It
// does not authorize construction: live buys must use TokenRiotPlanBuy, which
// additionally checks the finite final validity interval against the lock.
func TokenRiotBuySettlement(order, configuration UTxO, buyerAddress, network string) (*TokenRiotPlan, error) {
	return tokenRiotBuySettlement(order, configuration, buyerAddress, nil, network)
}

func tokenRiotBuySettlement(order, configuration UTxO, buyerAddress string, validity *TokenRiotValidity, network string) (*TokenRiotPlan, error) {
	auth, err := AuthenticateTokenRiotOrder(order, network)
	if err != nil {
		return nil, err
	}
	reference, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	if d.Kind != "ask" {
		return nil, errors.New("Token Riot buy requires a Swappable ask")
	}
	buyer, err := TokenRiotPayToFromAddress(buyerAddress)
	if err != nil {
		return nil, err
	}
	if buyer.Payment == d.Owner.Payment {
		return nil, errors.New("Token Riot owners cannot buy their own listing")
	}
	if err := tokenRiotOrdinaryADA(d.Payment, true); err != nil {
		return nil, err
	}
	if validity != nil {
		if err := tokenRiotOutside(d, *validity); err != nil {
			return nil, err
		}
	}
	if err := tokenRiotOneNFT(order); err != nil {
		return nil, err
	}
	escrow, _ := tokenRiotCoin(order.Lovelace)
	fee := tokenRiotService(reference.Config, d.Payment.Amount)
	royalty := new(big.Int)
	plan := &TokenRiotPlan{Kind: "buy", RequiredSigner: buyer.Payment, ConfigurationRef: &configuration.Ref, Price: new(big.Int).Set(d.Payment.Amount), RoyaltyLovelace: royalty, VenueFeeLovelace: fee, EscrowLovelace: escrow}
	plan.Outputs = []TokenRiotOutput{tokenRiotOutput(d.Owner, d.Payment.Amount, nil, "Seller", true), tokenRiotOutput(buyer, escrow, order.Assets, "NFT delivery", false), tokenRiotOutput(reference.Config.Cashier, fee, nil, "Venue fee", false)}
	for _, r := range d.Royalties {
		royalty.Add(royalty, r.Lovelace)
		plan.Outputs = append(plan.Outputs, tokenRiotOutput(r.Recipient, r.Lovelace, nil, "Collection royalties", false))
	}
	total := new(big.Int).Add(new(big.Int).Add(plan.Price, fee), royalty)
	if !total.IsUint64() {
		return nil, errors.New("Token Riot payments exceed the ledger range")
	}
	redeemer, err := TokenRiotBuyRedeemer(buyer, "")
	if err != nil {
		return nil, err
	}
	plan.Spends = []TokenRiotSpend{{Ref: order.Ref, Redeemer: redeemer}}
	return plan, nil
}
func TokenRiotPlanRemove(order UTxO, walletAddress string, validity TokenRiotValidity, network string) (*TokenRiotPlan, error) {
	auth, err := AuthenticateTokenRiotOrder(order, network)
	if err != nil {
		return nil, err
	}
	wallet, err := TokenRiotPayToFromAddress(walletAddress)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	if wallet.Payment != d.Owner.Payment {
		return nil, errors.New("Token Riot removal requires the datum owner's payment key")
	}
	kind := "cancelOffer"
	if d.Kind == "ask" {
		kind = "unlist"
		if err := tokenRiotOneNFT(order); err != nil {
			return nil, err
		}
		if err := tokenRiotOutside(d, validity); err != nil {
			return nil, err
		}
	} else if len(order.Assets) != 0 {
		return nil, errors.New("Token Riot asset-bearing offers are unsupported")
	}
	escrow, _ := tokenRiotCoin(order.Lovelace)
	return &TokenRiotPlan{Kind: kind, RequiredSigner: d.Owner.Payment, Outputs: []TokenRiotOutput{tokenRiotOutput(d.Owner, escrow, order.Assets, "Order returned", false)}, Spends: []TokenRiotSpend{{Ref: order.Ref, Redeemer: TokenRiotRemoveRedeemer()}}, Price: new(big.Int), RoyaltyLovelace: new(big.Int), VenueFeeLovelace: new(big.Int), EscrowLovelace: escrow}, nil
}

// C7+C4 returns both complete input Values and charges the flat service fee. It
// does not require ask royalties. This compatibility helper is ADA-only; the
// generic Value offer planner and exact-program vectors cover native amounts.
func TokenRiotPlanAcceptOffer(ask, offer, configuration UTxO, walletAddress string, validity TokenRiotValidity, network string) (*TokenRiotPlan, error) {
	listed, err := AuthenticateTokenRiotOrder(ask, network)
	if err != nil {
		return nil, err
	}
	bid, err := AuthenticateTokenRiotOrder(offer, network)
	if err != nil {
		return nil, err
	}
	reference, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	d, b := listed.Datum, bid.Datum
	if d.Kind != "ask" || b.Kind != "offer" || ask.Address != offer.Address || ask.Ref == offer.Ref || b.Target == nil || *b.Target != ask.Ref || b.Flag.Sign() == 0 {
		return nil, errors.New("Token Riot offer must bind this exact live ask and remove to the offeror wallet")
	}
	seller, err := TokenRiotPayToFromAddress(walletAddress)
	if err != nil {
		return nil, err
	}
	if seller.Payment != d.Owner.Payment || seller.Payment == b.Owner.Payment {
		return nil, errors.New("Token Riot offer requires its distinct ask owner's signature")
	}
	if err := tokenRiotOneNFT(ask); err != nil {
		return nil, err
	}
	if err := tokenRiotOrdinaryADA(b.Payment, false); err != nil {
		return nil, err
	}
	if err := tokenRiotOutside(d, validity); err != nil {
		return nil, err
	}
	price, _ := tokenRiotCoin(offer.Lovelace)
	if len(offer.Assets) != 0 || price.Sign() == 0 {
		return nil, errors.New("only positive ADA Token Riot offers are supported")
	}
	escrow, _ := tokenRiotCoin(ask.Lovelace)
	fee := tokenRiotService(reference.Config, nil)
	redeemer, err := TokenRiotAcceptOfferRedeemer(offer.Ref)
	if err != nil {
		return nil, err
	}
	return &TokenRiotPlan{Kind: "acceptOffer", RequiredSigner: seller.Payment, Outputs: []TokenRiotOutput{tokenRiotOutput(d.Owner, price, nil, "Seller", false), tokenRiotOutput(b.Owner, escrow, ask.Assets, "NFT delivery", false), tokenRiotOutput(reference.Config.Cashier, fee, nil, "Venue fee", false)}, Spends: []TokenRiotSpend{{Ref: ask.Ref, Redeemer: redeemer}, {Ref: offer.Ref, Redeemer: TokenRiotCompleteOfferRedeemer()}}, ConfigurationRef: &configuration.Ref, Price: price, RoyaltyLovelace: new(big.Int), VenueFeeLovelace: fee, EscrowLovelace: new(big.Int).Add(escrow, price)}, nil
}
