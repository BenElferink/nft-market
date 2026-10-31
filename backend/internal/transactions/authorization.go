package transactions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	ledgercbor "github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// A receipt policy is identified from the body, including during consumed-input
// recovery. Removing its witness or changing client intent cannot disable final
// verification. Only the earlier live validation can approve this mint mode.
func hasLegacyFeeAuthorization(tx *cardano.Transaction, key string) (bool, error) {
	policy, err := cardano.LegacyFeeReceiptPolicy(key)
	if err != nil || tx == nil || tx.Ledger == nil {
		return false, errors.New("invalid fee authorization context")
	}
	if minted := tx.Ledger.AssetMint(); minted != nil {
		for _, candidate := range minted.Policies() {
			if candidate.String() == policy {
				return true, nil
			}
		}
	}
	return false, nil
}

// exactFeeWitnessKeys compares actual wallet witnesses with the independently
// validated funding/holder/collateral/payer keys. Before KMS, missingKey is the
// fee key: it must be absent rather than standing in for a wallet role.
func exactFeeWitnessKeys(tx *cardano.Transaction, required []string, missingKey string) error {
	if tx == nil || tx.Ledger == nil || len(required) == 0 {
		return errors.New("validated fee witness roles are unavailable")
	}
	expected := map[string]bool{}
	missingFound := missingKey == ""
	for _, key := range required {
		if !cardano.Policy.MatchString(key) {
			return errors.New("invalid validated fee witness role")
		}
		key = strings.ToLower(key)
		if key == missingKey {
			missingFound = true
			continue
		}
		expected[key] = true
	}
	if !missingFound {
		return errors.New("pinned fee key is absent from validated witness roles")
	}
	if len(expected) == 0 {
		return errors.New("wallet fee witness roles are unavailable")
	}
	seen := map[string]bool{}
	for _, witness := range tx.Ledger.Witnesses().Vkey() {
		key := cardano.KeyHash(witness.Vkey)
		if !expected[key] || seen[key] {
			return errors.New("unexpected or duplicated fee transaction key witness")
		}
		seen[key] = true
	}
	if len(seen) != len(expected) {
		return errors.New("required fee transaction key witness is missing")
	}
	return nil
}

// Every authorized artifact needs the real pinned signature. RequiredSigners
// alone cannot establish this when a native receipt carries the authorization.
// Modern transactions retain their existing surplus-wallet-witness policy.
func verifyFinalFeeAuthorization(tx *cardano.Transaction, key string, required []string) error {
	legacy, err := hasLegacyFeeAuthorization(tx, key)
	if err != nil {
		return err
	}
	if len(tx.Ledger.Witnesses().Bootstrap()) != 0 || common.ValidateVKeyWitnesses(tx.Ledger) != nil {
		return errors.New("fee authorization witness does not sign the exact body")
	}
	if err = common.ValidateRequiredVKeyWitnesses(tx.Ledger); err != nil {
		return errors.New("required wallet signature is missing from authorized body")
	}
	present := 0
	for _, witness := range tx.Ledger.Witnesses().Vkey() {
		if cardano.KeyHash(witness.Vkey) == strings.ToLower(key) {
			present++
		}
	}
	if present != 1 {
		return errors.New("pinned fee authorization witness is missing or duplicated")
	}
	if legacy {
		if err = cardano.VerifyLegacyFeeAuthorization(tx, key); err != nil {
			return err
		}
		return exactFeeWitnessKeys(tx, required, "")
	}
	return nil
}

func (s Service) authorizeBody(ctx context.Context, r Request, operation *RegistryOperation, walletCBOR string, tx *cardano.Transaction, p provider.Protocol, requiredKeys []string) (signed string, err error) {
	if err := s.Activation.RequireLive(); err != nil {
		return "", err
	}
	if s.Release == nil {
		return "", errors.New("release-pinned fee signer unavailable")
	}
	key := s.Release.FeeAuthorizationKeyHash
	if s.Signer == nil || s.Signer.KeyHash() != key || !cardano.Policy.MatchString(key) {
		return "", errors.New("release-pinned fee signer unavailable")
	}
	wallet, err := cardano.ParseTransaction(walletCBOR)
	if err != nil || tx == nil || wallet.Hash != tx.Hash {
		return "", errors.New("wallet authorization body differs from validation")
	}
	if len(wallet.Ledger.Witnesses().Bootstrap()) != 0 || common.ValidateVKeyWitnesses(wallet.Ledger) != nil {
		return "", errors.New("wallet witness does not sign the authorization body")
	}
	legacy, err := hasLegacyFeeAuthorization(wallet, key)
	if err != nil {
		return "", err
	}
	if legacy {
		if err = common.ValidateRequiredVKeyWitnesses(wallet.Ledger); err != nil {
			return "", errors.New("required wallet signature is missing before fee authorization")
		}
		if err = exactFeeWitnessKeys(wallet, requiredKeys, key); err != nil {
			return "", err
		}
	}
	// Attribution is already durable. Claim authorization without holding a pool
	// connection during KMS IO; identical retries recover the stored final bytes.
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	lease := hex.EncodeToString(nonce)
	var state, stored, witness string
	err = s.Loyalty.DB.Pool.QueryRow(ctx, `INSERT INTO fee_authorizations(network,body_hash,quote_id,state,wallet_cbor,lease_token,lease_until) VALUES($1,$2,$3,'pending',$4,$5,clock_timestamp()+interval '35 seconds') ON CONFLICT(network,body_hash) DO UPDATE SET lease_token=EXCLUDED.lease_token,lease_until=EXCLUDED.lease_until,updated_at=clock_timestamp() WHERE fee_authorizations.quote_id=EXCLUDED.quote_id AND fee_authorizations.state='pending' AND (fee_authorizations.lease_until IS NULL OR fee_authorizations.lease_until<clock_timestamp()) RETURNING state,COALESCE(signed_cbor,''),COALESCE(authorization_witness,'')`, s.Network, tx.Hash, r.FeeQuoteID, walletCBOR, lease).Scan(&state, &stored, &witness)
	if errors.Is(err, pgx.ErrNoRows) {
		err = s.Loyalty.DB.Pool.QueryRow(ctx, `SELECT state,COALESCE(signed_cbor,''),COALESCE(authorization_witness,'') FROM fee_authorizations WHERE network=$1 AND body_hash=$2 AND quote_id=$3`, s.Network, tx.Hash, r.FeeQuoteID).Scan(&state, &stored, &witness)
		if err != nil {
			return "", err
		}
		if (state != "authorized" && state != "submitted") || stored == "" || witness == "" {
			return "", errors.New("authorization in progress; retry the same body")
		}
		final, e := cardano.ParseTransaction(stored)
		if e != nil || final.Hash != tx.Hash {
			return "", errors.New("invalid durable authorization")
		}
		// Re-verify every signature on recovered bytes; storage is not a signature.
		checked, checkedTx, e := cardano.MergeWitnesses(stored, witness)
		if e != nil {
			return "", e
		}
		if e = verifyFinalFeeAuthorization(checkedTx, key, requiredKeys); e != nil {
			return "", e
		}
		if e = s.checkSignedFee(ctx, checkedTx, checked, p); e != nil {
			return "", e
		}
		return checked, nil
	}
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_, _ = s.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp() WHERE network=$1 AND body_hash=$2 AND lease_token=$3 AND state='pending'`, s.Network, tx.Hash, lease)
		}
	}()
	// A waiting claim must not reuse an earlier ownership or expiry check.
	if _, err = s.feeQuote(ctx, r, operation, tx.Hash, tx.Ledger.TTL()); err != nil {
		return "", err
	}
	reserved, err := cardano.WithReservedAuthorization(walletCBOR, key)
	if err != nil {
		return "", err
	}
	if err = s.checkSignedFee(ctx, tx, reserved, p); err != nil {
		return "", err
	}
	hash, _ := hex.DecodeString(tx.Hash)
	pub, sig, err := s.Signer.Sign(ctx, hash)
	if err != nil {
		return "", err
	}
	if cardano.KeyHash(pub) != key {
		return "", errors.New("fee signer identity changed")
	}
	raw, err := cardano.Encode(map[uint64]any{0: cbor.Tag{Number: 258, Content: [][][]byte{{pub, sig}}}})
	if err != nil {
		return "", err
	}
	witness = hex.EncodeToString(raw)
	signed, final, err := cardano.MergeWitnesses(walletCBOR, witness)
	if err != nil {
		return "", err
	}
	if final.Hash != tx.Hash {
		return "", errors.New("authorized body mutated")
	}
	if err = verifyFinalFeeAuthorization(final, key, requiredKeys); err != nil {
		return "", err
	}
	if err = s.checkSignedFee(ctx, final, signed, p); err != nil {
		return "", err
	}
	tag, err := s.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET state='authorized',signed_cbor=$4,authorization_witness=$5,lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp() WHERE network=$1 AND body_hash=$2 AND quote_id=$3 AND state='pending' AND lease_token=$6`, s.Network, tx.Hash, r.FeeQuoteID, signed, witness, lease)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", errors.New("authorization claim changed; recover the same body")
	}
	// The signed artifact cannot be revoked; this final live check only controls
	// dispatch. The body's pinned five-minute validity bounds outstanding authority.
	if _, err = s.feeQuote(ctx, r, operation, tx.Hash, tx.Ledger.TTL()); err != nil {
		return "", err
	}
	return signed, nil
}

func priceRatio(v float64) (*big.Rat, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil, errors.New("invalid protocol price")
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'f', -1, 64))
	if !ok {
		return nil, errors.New("invalid protocol price")
	}
	return r, nil
}

// minimumSignedFee includes every reserved/final key witness, script execution
// budget and consumed reference-script byte. It never pads the service amount.
func minimumSignedFee(tx *cardano.Transaction, signed string, p provider.Protocol, referenceBytes uint64) (*big.Int, error) {
	if p.MinFeeA < 0 || p.MinFeeB < 0 || p.MaxTxSize <= 0 || len(signed)/2 > int(p.MaxTxSize) {
		return nil, errors.New("signed transaction exceeds protocol limits")
	}
	mem, e := priceRatio(p.PriceMem)
	if e != nil {
		return nil, e
	}
	cpu, e := priceRatio(p.PriceStep)
	if e != nil {
		return nil, e
	}
	execution := new(big.Rat)
	for _, r := range tx.Ledger.Witnesses().Redeemers().Iter() {
		if r.ExUnits.Memory < 0 || r.ExUnits.Steps < 0 {
			return nil, errors.New("invalid execution budget")
		}
		execution.Add(execution, new(big.Rat).Mul(new(big.Rat).SetInt64(r.ExUnits.Memory), mem))
		execution.Add(execution, new(big.Rat).Mul(new(big.Rat).SetInt64(r.ExUnits.Steps), cpu))
	}
	scriptFee := new(big.Int).Quo(execution.Num(), execution.Denom())
	if new(big.Int).Mod(execution.Num(), execution.Denom()).Sign() != 0 {
		scriptFee.Add(scriptFee, big.NewInt(1))
	}
	refPrice, e := priceRatio(p.MinFeeRefScriptCostPerByte)
	if e != nil {
		return nil, e
	}
	refFee, e := conway.CalculateRefScriptFee(referenceBytes, &ledgercbor.Rat{Rat: refPrice}, conway.RefScriptCostStride, &ledgercbor.Rat{Rat: big.NewRat(6, 5)})
	if e != nil {
		return nil, e
	}
	minimum := new(big.Int).Mul(big.NewInt(p.MinFeeA), big.NewInt(int64(len(signed)/2)))
	minimum.Add(minimum, big.NewInt(p.MinFeeB))
	minimum.Add(minimum, scriptFee)
	minimum.Add(minimum, new(big.Int).SetUint64(refFee))
	return minimum, nil
}
func (s Service) checkSignedFee(ctx context.Context, tx *cardano.Transaction, signed string, p provider.Protocol) error {
	refs := []cardano.Ref{}
	seen := map[string]bool{}
	for _, batch := range [][]cardano.Ref{transactionRefs(tx, false), transactionRefs(tx, true)} {
		for _, r := range batch {
			if !seen[r.String()] {
				seen[r.String()] = true
				refs = append(refs, r)
			}
		}
	}
	var bytes uint64
	if len(refs) > 0 {
		rows, e := s.Provider.Resolve(ctx, refs)
		if e != nil {
			return e
		}
		if len(rows) != len(refs) {
			return errors.New("inputs changed before dispatch")
		}
		for _, u := range rows {
			if u.ReferenceScript != nil {
				raw, e := cardano.Bytes(u.ReferenceScript.CBOR)
				if e != nil {
					return e
				}
				bytes += uint64(len(raw))
			}
		}
	}
	minimum, e := minimumSignedFee(tx, signed, p, bytes)
	if e != nil {
		return e
	}
	if tx.Ledger.Fee().Cmp(minimum) < 0 {
		return errors.New("final signed network fee is below protocol minimum; rebuild and review")
	}
	return nil
}
func transactionRefs(tx *cardano.Transaction, reference bool) []cardano.Ref {
	inputs := tx.Ledger.Inputs()
	if reference {
		inputs = tx.Ledger.ReferenceInputs()
	}
	out := make([]cardano.Ref, len(inputs))
	for i, in := range inputs {
		out[i] = ref(in)
	}
	return out
}

// recoverAuthorized authenticates an identical retry even after its inputs have
// disappeared from the live UTxO set. It exposes only the original hash and never
// creates a new signature, attribution or replacement transaction.
func (s Service) recoverAuthorized(ctx context.Context, r Request) (bool, error) {
	if s.Loyalty == nil || s.Release == nil || s.Release.ServiceFeeVersion != "holder-v1" {
		return false, nil
	}
	tx, e := cardano.ParseTransaction(r.CBOR)
	if e != nil || tx.Hash != r.BodyHash {
		return false, nil
	}
	_, wallet, e := cardano.MergeWitnessesBeforeAuthorization(r.CBOR, r.Witnesses, s.Release.FeeAuthorizationKeyHash)
	if e != nil {
		return false, nil
	}
	var finalCBOR, quoteID, storedWallet string
	e = s.Loyalty.DB.Pool.QueryRow(ctx, `SELECT signed_cbor,quote_id,wallet_cbor FROM fee_authorizations WHERE network=$1 AND body_hash=$2 AND state IN ('authorized','submitted') AND signed_cbor IS NOT NULL`, s.Network, tx.Hash).Scan(&finalCBOR, &quoteID, &storedWallet)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if quoteID != r.FeeQuoteID {
		return false, nil
	}
	stored, e := cardano.ParseTransaction(finalCBOR)
	if e != nil || stored.Hash != tx.Hash {
		return false, errors.New("invalid durable authorization recovery")
	}
	legacy, e := hasLegacyFeeAuthorization(stored, s.Release.FeeAuthorizationKeyHash)
	if e != nil {
		return false, e
	}
	var expectedKeys []string
	if legacy {
		original, err := cardano.ParseTransaction(storedWallet)
		if err != nil || original.Hash != tx.Hash || common.ValidateVKeyWitnesses(original.Ledger) != nil {
			return false, errors.New("invalid durable wallet authorization")
		}
		expectedKeys = []string{s.Release.FeeAuthorizationKeyHash}
		for _, witness := range original.Ledger.Witnesses().Vkey() {
			expectedKeys = append(expectedKeys, cardano.KeyHash(witness.Vkey))
		}
		if err = exactFeeWitnessKeys(original, expectedKeys, s.Release.FeeAuthorizationKeyHash); err != nil {
			return false, errors.New("invalid durable wallet witness roles")
		}
		if err = exactFeeWitnessKeys(wallet, expectedKeys, s.Release.FeeAuthorizationKeyHash); err != nil {
			return false, nil
		}
	}
	if e = verifyFinalFeeAuthorization(stored, s.Release.FeeAuthorizationKeyHash, expectedKeys); e != nil {
		return false, e
	}
	_, final, e := cardano.MergeWitnesses(finalCBOR, r.Witnesses)
	if e != nil || final.Hash != tx.Hash {
		return false, errors.New("invalid durable authorization recovery")
	}
	if e = verifyFinalFeeAuthorization(final, s.Release.FeeAuthorizationKeyHash, expectedKeys); e != nil {
		return false, e
	}
	present := map[string]bool{}
	for _, w := range wallet.Ledger.Witnesses().Vkey() {
		present[cardano.KeyHash(w.Vkey)] = true
	}
	for _, w := range final.Ledger.Witnesses().Vkey() {
		key := cardano.KeyHash(w.Vkey)
		if key != s.Release.FeeAuthorizationKeyHash && !present[key] {
			return false, nil
		}
	}
	return true, nil
}
