package transactions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	ledgercbor "github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"math"
	"math/big"
	"strconv"
)

func (s Service) authorizeBody(ctx context.Context, r Request, operation *RegistryOperation, walletCBOR string, tx *cardano.Transaction, p provider.Protocol) (signed string, err error) {
	key := s.Release.FeeAuthorizationKeyHash
	if s.Signer == nil || s.Signer.KeyHash() != key || !cardano.Policy.MatchString(key) {
		return "", errors.New("release-pinned fee signer unavailable")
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
		checked, _, e := cardano.MergeWitnesses(stored, witness)
		if e != nil {
			return "", e
		}
		if e = s.checkSignedFee(ctx, final, checked, p); e != nil {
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
	var finalCBOR, quoteID string
	e = s.Loyalty.DB.Pool.QueryRow(ctx, `SELECT signed_cbor,quote_id FROM fee_authorizations WHERE network=$1 AND body_hash=$2 AND state IN ('authorized','submitted') AND signed_cbor IS NOT NULL`, s.Network, tx.Hash).Scan(&finalCBOR, &quoteID)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if quoteID != r.FeeQuoteID {
		return false, nil
	}
	_, final, e := cardano.MergeWitnesses(finalCBOR, r.Witnesses)
	if e != nil || final.Hash != tx.Hash {
		return false, errors.New("invalid durable authorization recovery")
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
