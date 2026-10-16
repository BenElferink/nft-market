// Package loyalty owns durable, network-scoped identity proofs, fee quotes and
// stable-chain accounting. Ledger validation remains the transactions boundary.
package loyalty

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/jackc/pgx/v5"
)

var ErrUnavailable = errors.New("loyalty program unavailable")
var ErrInvalid = errors.New("invalid or expired loyalty proof or quote")

type Service struct{ DB *store.DB }
type Wallet struct {
	ChangeAddress string   `json:"changeAddress"`
	Addresses     []string `json:"addresses,omitempty"`
	StakeAddress  *string  `json:"stakeAddress,omitempty"`
}
type Challenge struct {
	ChallengeID string    `json:"challengeId"`
	Message     string    `json:"message"`
	Address     string    `json:"address"`
	ExpiresAt   time.Time `json:"expiresAt"`
}
type Session struct {
	SessionToken string    `json:"sessionToken"`
	ExpiresAt    time.Time `json:"expiresAt"`
}
type Quote struct {
	ID               string    `json:"id"`
	ProgramID        string    `json:"programId"`
	Network          string    `json:"network"`
	ReleaseID        string    `json:"releaseId"`
	ChangeAddress    string    `json:"changeAddress"`
	Action           string    `json:"action"`
	AssetCount       int       `json:"assetCount"`
	ConfirmedCount   int64     `json:"confirmedCount"`
	Tier             int       `json:"tier"`
	ServiceLovelace  string    `json:"serviceLovelace"`
	ExpiresAt        time.Time `json:"expiresAt"`
	ExpiresAtSlot    string    `json:"expiresAtSlot"`
	IdentityVerified bool      `json:"identityVerified"`
}
type ValidatedQuote struct {
	QuoteID, ProgramID, Network, Actor, Action, ServiceLovelace string
	IdentityVerified                                            bool
}
type Summary struct {
	Network                 string  `json:"network"`
	ProgramID               string  `json:"programId"`
	IdentityVerified        bool    `json:"identityVerified"`
	ConfirmedCount          int64   `json:"confirmedCount"`
	PendingCount            int64   `json:"pendingCount"`
	Tier                    int     `json:"tier"`
	CurrentFeeLovelace      string  `json:"currentFeeLovelace"`
	CurrentBatchFeeLovelace string  `json:"currentBatchFeeLovelace"`
	NextTier                *int    `json:"nextTier"`
	NextFeeLovelace         *string `json:"nextFeeLovelace"`
	NextBatchFeeLovelace    *string `json:"nextBatchFeeLovelace"`
	RemainingToNextTier     int64   `json:"remainingToNextTier"`
	Health                  string  `json:"health"`
	StableThroughSlot       string  `json:"stableThroughSlot"`
	StableThroughHash       string  `json:"stableThroughHash"`
}
type program struct {
	ID, Health, Hash     string
	Slot, ActivationSlot int64
	Fresh                bool
}

func token() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// Fingerprint normalizes JSON object ordering while preserving array order.
func Fingerprint(v any) (string, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return "", e
	}
	var normalized any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if e = d.Decode(&normalized); e != nil {
		return "", e
	}
	b, e = json.Marshal(normalized)
	if e != nil {
		return "", e
	}
	return digest(string(b)), nil
}
func identity(w Wallet, network string) (string, string, error) {
	a, addressErr := cardano.Address(w.ChangeAddress, network, true)
	if addressErr != nil {
		return "", "", ErrInvalid
	}
	stake := cardano.Stake(w.ChangeAddress)
	if w.StakeAddress != nil && *w.StakeAddress != "" && *w.StakeAddress != stake {
		return "", "", ErrInvalid
	}
	if stake != "" {
		return "stake:" + stake, stake, nil
	}
	if a.Type() != common.AddressTypeKeyNone {
		return "", "", ErrInvalid
	}
	return "payment:" + cardano.Enterprise(w.ChangeAddress), w.ChangeAddress, nil
}
func (s Service) Challenge(ctx context.Context, network string, w Wallet) (Challenge, error) {
	actor, address, e := identity(w, network)
	if e != nil {
		return Challenge{}, e
	}
	id, e := token()
	if e != nil {
		return Challenge{}, e
	}
	expiry := time.Now().UTC().Add(5 * time.Minute)
	message := fmt.Sprintf("Aggro loyalty verification\nNetwork: %s\nPayment address: %s\nSigning address: %s\nNonce: %s\nExpires: %s", network, w.ChangeAddress, address, id, expiry.Format(time.RFC3339Nano))
	_, e = s.DB.Pool.Exec(ctx, `INSERT INTO loyalty_challenges(id,network,payment_address,signing_address,actor,message,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, network, w.ChangeAddress, address, actor, message, expiry)
	return Challenge{id, message, address, expiry}, e
}
func (s Service) Verify(ctx context.Context, network, id, signature, key string) (Session, error) {
	if len(id) != 64 || len(signature) > 20000 || len(key) > 5000 {
		return Session{}, ErrInvalid
	}
	raw, e := token()
	if e != nil {
		return Session{}, e
	}
	expiry := time.Now().UTC().Add(time.Hour)
	e = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var payment, address, actor, message string
		err := tx.QueryRow(ctx, `SELECT payment_address,signing_address,actor,message FROM loyalty_challenges WHERE id=$1 AND network=$2 AND consumed_at IS NULL AND expires_at>clock_timestamp() FOR UPDATE`, id, network).Scan(&payment, &address, &actor, &message)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		if !cardano.VerifyCOSE(message, signature, key, address) {
			return ErrInvalid
		}
		if _, err = tx.Exec(ctx, `UPDATE loyalty_challenges SET consumed_at=clock_timestamp() WHERE id=$1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO loyalty_sessions(token_hash,network,payment_address,actor,expires_at) VALUES($1,$2,$3,$4,$5)`, digest(raw), network, payment, actor, expiry)
		return err
	})
	return Session{raw, expiry}, e
}
func (s Service) actor(ctx context.Context, network string, w Wallet, session string) (string, bool, error) {
	if session == "" {
		// Base-price trading needs a valid payment context, not a resolvable
		// loyalty credential. Pointer/script stake forms cannot enroll through
		// the key-only proof, but must not acquire a silent payment fallback.
		if _, err := cardano.Address(w.ChangeAddress, network, true); err != nil {
			return "", false, ErrInvalid
		}
		return "", false, nil
	}
	_, _, e := identity(w, network)
	if e != nil {
		return "", false, e
	}
	if len(session) != 64 {
		return "", false, ErrInvalid
	}
	var actor string
	e = s.DB.Pool.QueryRow(ctx, `SELECT actor FROM loyalty_sessions WHERE token_hash=$1 AND network=$2 AND payment_address=$3 AND expires_at>clock_timestamp()`, digest(session), network, w.ChangeAddress).Scan(&actor)
	if errors.Is(e, pgx.ErrNoRows) {
		return "", false, ErrInvalid
	}
	return actor, e == nil, e
}
func loadProgram(ctx context.Context, q store.Querier, network string, lock bool) (program, error) {
	sql := `SELECT id,health,stable_hash,stable_slot,activation_slot,COALESCE(stable_updated_at>clock_timestamp()-interval '5 minutes',false) FROM loyalty_programs WHERE network=$1 AND enabled`
	if lock {
		sql += " FOR SHARE"
	}
	var p program
	e := q.QueryRow(ctx, sql, network).Scan(&p.ID, &p.Health, &p.Hash, &p.Slot, &p.ActivationSlot, &p.Fresh)
	if errors.Is(e, pgx.ErrNoRows) {
		return p, ErrUnavailable
	}
	return p, e
}
func Fee(count int64, assets int) (tier int, amount int64) {
	n := count / 100
	if n < 0 {
		n = 0
	}
	if n > 3 {
		n = 3
	}
	tier = int(n)
	amount = (5 - n) * 1000000
	if assets > 1 {
		amount *= 5
	}
	return
}
func (s Service) Summary(ctx context.Context, network string, w Wallet, session string) (Summary, error) {
	out := Summary{Network: network, Health: "unavailable", Tier: 0, CurrentFeeLovelace: "5000000", CurrentBatchFeeLovelace: "25000000", StableThroughSlot: "0"}
	actor, verified, e := s.actor(ctx, network, w, session)
	if e != nil {
		return out, e
	}
	out.IdentityVerified = verified
	p, e := loadProgram(ctx, s.DB.Pool, network, false)
	if errors.Is(e, ErrUnavailable) {
		return out, nil
	}
	if e != nil {
		return out, e
	}
	out.ProgramID = p.ID
	out.Health = p.Health
	if out.Health == "healthy" && !p.Fresh {
		out.Health = "unavailable"
	}
	out.StableThroughSlot = strconv.FormatInt(p.Slot, 10)
	out.StableThroughHash = p.Hash
	if verified {
		e = s.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM loyalty_credits WHERE program_id=$1 AND actor=$2),(SELECT count(*) FROM loyalty_candidates WHERE program_id=$1 AND actor=$2 AND identity_verified AND status='pending')`, p.ID, actor).Scan(&out.ConfirmedCount, &out.PendingCount)
		if e != nil {
			return out, e
		}
	}
	out.Tier, _ = Fee(out.ConfirmedCount, 1)
	_, single := Fee(out.ConfirmedCount, 1)
	_, batch := Fee(out.ConfirmedCount, 2)
	out.CurrentFeeLovelace = strconv.FormatInt(single, 10)
	out.CurrentBatchFeeLovelace = strconv.FormatInt(batch, 10)
	if out.ConfirmedCount < 300 {
		next := ((out.ConfirmedCount / 100) + 1) * 100
		nextTier, fee := Fee(next, 1)
		_, batchFee := Fee(next, 2)
		feeText := strconv.FormatInt(fee, 10)
		batchText := strconv.FormatInt(batchFee, 10)
		out.NextTier = &nextTier
		out.NextFeeLovelace = &feeText
		out.NextBatchFeeLovelace = &batchText
		out.RemainingToNextTier = next - out.ConfirmedCount
	}
	return out, nil
}
func (s Service) Quote(ctx context.Context, network, release string, w Wallet, session, action, fingerprint string, assets int, tip int64, quotedAt ...time.Time) (Quote, error) {
	if assets < 1 || assets > 10 || tip <= 0 || len(fingerprint) != 64 {
		return Quote{}, ErrInvalid
	}
	instant := time.Now().UTC()
	if len(quotedAt) > 1 {
		return Quote{}, ErrInvalid
	}
	if len(quotedAt) == 1 {
		instant = quotedAt[0].UTC()
		if age := time.Since(instant); age > 30*time.Second || age < -30*time.Second {
			return Quote{}, ErrUnavailable
		}
	}
	actor, verified, e := s.actor(ctx, network, w, session)
	if e != nil {
		return Quote{}, e
	}
	id, e := token()
	if e != nil {
		return Quote{}, e
	}
	q := Quote{ID: id, Network: network, ReleaseID: release, ChangeAddress: w.ChangeAddress, Action: action, AssetCount: assets, ExpiresAt: instant.Add(5 * time.Minute), ExpiresAtSlot: strconv.FormatInt(tip+300, 10), IdentityVerified: verified}
	e = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		p, err := loadProgram(ctx, tx, network, true)
		if err != nil {
			return err
		}
		if p.Health != "healthy" || !p.Fresh || tip < p.Slot || tip-p.Slot > 2460 {
			return ErrUnavailable
		}
		q.ProgramID = p.ID
		if verified {
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM loyalty_credits WHERE program_id=$1 AND actor=$2`, p.ID, actor).Scan(&q.ConfirmedCount); err != nil {
				return err
			}
		}
		var amount int64
		q.Tier, amount = Fee(q.ConfirmedCount, assets)
		q.ServiceLovelace = strconv.FormatInt(amount, 10)
		_, err = tx.Exec(ctx, `INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, q.ID, q.ProgramID, network, release, w.ChangeAddress, actor, verified, action, assets, fingerprint, q.ConfirmedCount, q.Tier, amount, q.ExpiresAt, tip+300)
		return err
	})
	return q, e
}
func (s Service) ValidateQuote(ctx context.Context, quoteID, network, releaseID, changeAddress, operationFingerprint string, assetCount int, bodyHash string, ttl int64) (ValidatedQuote, error) {
	var out ValidatedQuote
	if len(quoteID) != 64 || (bodyHash != "" && !cardano.Hash.MatchString(bodyHash)) || ttl <= 0 {
		return out, ErrInvalid
	}
	e := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		p, err := loadProgram(ctx, tx, network, true)
		if err != nil {
			return err
		}
		if p.Health != "healthy" || !p.Fresh {
			return ErrUnavailable
		}
		var amount int64
		if bodyHash == "" {
			err = tx.QueryRow(ctx, `SELECT id,program_id,network,actor,action,service_lovelace,identity_verified FROM loyalty_quotes WHERE id=$1 AND network=$2 AND release_id=$3 AND payment_address=$4 AND operation_fingerprint=$5 AND asset_count=$6 AND expires_at>clock_timestamp() AND expires_at_slot>=$7 AND program_id=$8`, quoteID, network, releaseID, changeAddress, operationFingerprint, assetCount, ttl, p.ID).Scan(&out.QuoteID, &out.ProgramID, &out.Network, &out.Actor, &out.Action, &amount, &out.IdentityVerified)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInvalid
			}
			out.ServiceLovelace = strconv.FormatInt(amount, 10)
			return err
		}
		err = tx.QueryRow(ctx, `UPDATE loyalty_quotes SET body_hash=$9 WHERE id=$1 AND network=$2 AND release_id=$3 AND payment_address=$4 AND operation_fingerprint=$5 AND asset_count=$6 AND expires_at>clock_timestamp() AND expires_at_slot>=$7 AND program_id=$8 AND (body_hash IS NULL OR body_hash=$9) RETURNING id,program_id,network,actor,action,service_lovelace,identity_verified`, quoteID, network, releaseID, changeAddress, operationFingerprint, assetCount, ttl, p.ID, bodyHash).Scan(&out.QuoteID, &out.ProgramID, &out.Network, &out.Actor, &out.Action, &amount, &out.IdentityVerified)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		out.ServiceLovelace = strconv.FormatInt(amount, 10)
		return err
	})
	return out, e
}

// RecordCandidate runs only after ledger and witness validation, before dispatch.
func (s Service) RecordCandidate(ctx context.Context, q ValidatedQuote, bodyHash string) error {
	if !cardano.Hash.MatchString(bodyHash) {
		return ErrInvalid
	}
	return s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		p, err := loadProgram(ctx, tx, q.Network, true)
		if err != nil {
			return err
		}
		if p.ID != q.ProgramID || p.Health != "healthy" || !p.Fresh {
			return ErrUnavailable
		}
		tag, err := tx.Exec(ctx, `INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot) SELECT network,body_hash,program_id,id,actor,identity_verified,action,expires_at_slot FROM loyalty_quotes WHERE id=$1 AND network=$2 AND body_hash=$3 AND expires_at>clock_timestamp() ON CONFLICT(network,body_hash) DO UPDATE SET quote_id=loyalty_candidates.quote_id WHERE loyalty_candidates.quote_id=EXCLUDED.quote_id`, q.QuoteID, q.Network, bodyHash)
		if err == nil && tag.RowsAffected() != 1 {
			return ErrInvalid
		}
		return err
	})
}
