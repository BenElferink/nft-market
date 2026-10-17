package loyalty

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

type HolderHint struct {
	OutRef cardano.Ref `json:"outRef"`
	Unit   string      `json:"unit"`
}
type HolderEvidence struct {
	CategoryID       string      `json:"categoryId"`
	PolicyID         string      `json:"policyId"`
	Unit             string      `json:"unit"`
	OutRef           cardano.Ref `json:"outRef"`
	HolderPaymentKey string      `json:"holderPaymentKey"`
	HolderAddress    string      `json:"holderAddress"`
}
type VerificationPoint struct {
	Slot string `json:"slot"`
	Hash string `json:"hash"`
}
type HolderPricing struct {
	HolderDiscountLovelace string             `json:"holderDiscountLovelace"`
	HolderCategories       []string           `json:"holderCategories"`
	HolderEvidence         []HolderEvidence   `json:"holderEvidence"`
	BenefitsConfigVersion  string             `json:"benefitsConfigVersion"`
	VerificationPoint      *VerificationPoint `json:"verificationPoint"`
	HolderEligibility      string             `json:"holderEligibility"`
	ActiveChangeControl    bool               `json:"-"`
	SessionHash            string             `json:"-"`
	// Receipts are part of the private immutable snapshot, never the public quote.
	ReceiptIDs []string `json:"-"`
}
type privateSnapshot struct {
	Quote               Quote    `json:"quote"`
	SessionHash         string   `json:"sessionHash"`
	ReceiptIDs          []string `json:"receiptIds"`
	ActiveChangeControl bool     `json:"activeChangeControl"`
}
type HolderLedger interface {
	HolderSnapshot(context.Context, []cardano.Ref, ...provider.Point) ([]cardano.UTxO, provider.Point, error)
}
type TierSchedule struct {
	Tier                  int    `json:"tier"`
	MinimumConfirmedCount int64  `json:"minimumConfirmedCount"`
	SingleLovelace        string `json:"singleLovelace"`
	BatchLovelace         string `json:"batchLovelace"`
}
type BenefitPresentation struct {
	ListingAvailability string         `json:"listingAvailability"`
	ID                  string         `json:"id"`
	PolicyID            string         `json:"policyId"`
	Title               string         `json:"title"`
	Eligibility         string         `json:"eligibility"`
	Collection          store.Document `json:"collection,omitempty"`
	Listing             store.Document `json:"listing,omitempty"`
}
type PaymentControl struct {
	ReceiptID           string    `json:"receiptId"`
	HoldingAddress      string    `json:"holdingAddress"`
	ActiveChangeAddress string    `json:"activeChangeAddress"`
	ExpiresAt           time.Time `json:"expiresAt"`
}

func Schedule() []TierSchedule {
	out := []TierSchedule{}
	for i := 0; i < 4; i++ {
		_, s := Fee(int64(i*100), 1)
		_, b := Fee(int64(i*100), 2)
		out = append(out, TierSchedule{i, int64(i * 100), strconv.FormatInt(s, 10), strconv.FormatInt(b, 10)})
	}
	return out
}
func HolderFee(count int64, assets, categories int) (tier int, final, discount int64) {
	tier, base := Fee(count, assets)
	if categories < 0 {
		categories = 0
	}
	if categories > 2 {
		categories = 2
	}
	discount = int64(categories) * 1000000
	if assets > 1 {
		discount *= 5
	}
	if discount > base {
		discount = base
	}
	return tier, base - discount, discount
}
func (s Service) benefitConfig(network string) config.Benefits {
	if s.Benefits.Version != "" {
		return s.Benefits
	}
	return config.HolderBenefits(network)
}
func emptyPricing(b config.Benefits, state string) HolderPricing {
	return HolderPricing{BenefitsConfigVersion: b.Version, HolderEligibility: state, HolderCategories: []string{}, HolderEvidence: []HolderEvidence{}, HolderDiscountLovelace: "0"}
}
func (s Service) sessionIdentity(ctx context.Context, network, session string) (actor, payment string, err error) {
	if len(session) != 64 {
		return "", "", ErrInvalid
	}
	err = s.DB.Pool.QueryRow(ctx, `SELECT actor,payment_address FROM loyalty_sessions WHERE token_hash=$1 AND network=$2 AND expires_at>clock_timestamp()`, digest(session), network).Scan(&actor, &payment)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrInvalid
	}
	return
}
func (s Service) PaymentChallenge(ctx context.Context, network string, w Wallet, session, holdingAddress string) (Challenge, error) {
	actor, payment, err := s.sessionIdentity(ctx, network, session)
	if err != nil {
		return Challenge{}, err
	}
	activeActor, _, err := identity(w, network)
	if err != nil {
		return Challenge{}, err
	}
	// The stake proof binds the exact active payment context. Changing it needs
	// a fresh stake challenge; an embedded stake credential plus payment proof
	// cannot relink a stolen bearer session. Enterprise HOLDINGS may be linked.
	if activeActor != actor || w.ChangeAddress != payment {
		return Challenge{}, ErrInvalid
	}
	if _, err = cardano.Address(holdingAddress, network, true); err != nil {
		return Challenge{}, ErrInvalid
	}
	id, err := token()
	if err != nil {
		return Challenge{}, err
	}
	expiry := time.Now().UTC().Add(5 * time.Minute)
	message := fmt.Sprintf("Aggro holder payment control\nPurpose: holder-benefit-and-active-change-control\nNetwork: %s\nSession: %s\nActor: %s\nActive payment: %s\nHolding address: %s\nNonce: %s\nExpires: %s", network, digest(session), actor, w.ChangeAddress, holdingAddress, id, expiry.Format(time.RFC3339Nano))
	_, err = s.DB.Pool.Exec(ctx, `INSERT INTO loyalty_payment_challenges(id,network,session_hash,actor,active_payment_address,holding_address,message,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, network, digest(session), actor, w.ChangeAddress, holdingAddress, message, expiry)
	return Challenge{id, message, holdingAddress, expiry}, err
}
func (s Service) VerifyPayment(ctx context.Context, network, id, signature, key string) (PaymentControl, error) {
	var out PaymentControl
	if len(id) != 64 || len(signature) > 20000 || len(key) > 5000 {
		return out, ErrInvalid
	}
	receipt, err := token()
	if err != nil {
		return out, err
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var session, actor, message string
		err := tx.QueryRow(ctx, `SELECT c.session_hash,c.actor,c.active_payment_address,c.holding_address,c.message,LEAST(s.expires_at,clock_timestamp()+interval '1 hour') FROM loyalty_payment_challenges c JOIN loyalty_sessions s ON s.token_hash=c.session_hash AND s.network=c.network AND s.actor=c.actor WHERE c.id=$1 AND c.network=$2 AND c.consumed_at IS NULL AND c.expires_at>clock_timestamp() AND s.expires_at>clock_timestamp() FOR UPDATE OF c`, id, network).Scan(&session, &actor, &out.ActiveChangeAddress, &out.HoldingAddress, &message, &out.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		if !cardano.VerifyCOSE(message, signature, key, out.HoldingAddress) {
			return ErrInvalid
		}
		a, err := cardano.Address(out.HoldingAddress, network, true)
		if err != nil {
			return ErrInvalid
		}
		if _, err = tx.Exec(ctx, `UPDATE loyalty_payment_challenges SET consumed_at=clock_timestamp() WHERE id=$1`, id); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO loyalty_payment_receipts(id,network,session_hash,actor,active_payment_address,holding_address,payment_key_hash,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(network,session_hash,active_payment_address,holding_address) DO UPDATE SET expires_at=EXCLUDED.expires_at RETURNING id`, receipt, network, session, actor, out.ActiveChangeAddress, out.HoldingAddress, a.PaymentKeyHash().String(), out.ExpiresAt).Scan(&out.ReceiptID)
		return err
	})
	return out, err
}
func (s Service) control(ctx context.Context, q store.Querier, network, sessionHash, active, address string) (string, bool, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT r.id FROM loyalty_payment_receipts r JOIN loyalty_sessions s ON s.token_hash=r.session_hash AND s.network=r.network AND s.actor=r.actor WHERE r.network=$1 AND r.session_hash=$2 AND r.active_payment_address=$3 AND r.holding_address=$4 AND r.expires_at>clock_timestamp() AND s.expires_at>clock_timestamp()`, network, sessionHash, active, address).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}
func validHint(h HolderHint) bool {
	return cardano.Hash.MatchString(h.OutRef.TxHash) && h.OutRef.Index <= 65535 && cardano.Unit.MatchString(h.Unit) && len(h.Unit) > 56 && !strings.HasPrefix(h.Unit[56:], "000643b0") && !strings.HasPrefix(h.Unit[56:], "0014df10") && !strings.HasPrefix(h.Unit[56:], "001bc280")
}
func (s Service) classification(ctx context.Context, q store.Querier, c config.BenefitCategory, unit string) (bool, error) {
	var covered int64
	err := q.QueryRow(ctx, `SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano'`).Scan(&covered)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrUnavailable
	}
	if err != nil {
		return false, err
	}
	if covered < c.MintCutoffSlot {
		return false, ErrUnavailable
	}
	var quantity string
	var first int64
	err = q.QueryRow(ctx, `SELECT quantity::text,first_slot FROM chain_history_assets WHERE unit=$1 AND policy_id=$2`, unit, c.PolicyID).Scan(&quantity, &first)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrUnavailable
	}
	if err != nil {
		return false, err
	}
	return quantity == "1" && first <= c.MintCutoffSlot, nil
}
func (s Service) evaluateHolders(ctx context.Context, network string, w Wallet, session, actor string, verified bool) (HolderPricing, error) {
	b := s.benefitConfig(network)
	out := emptyPricing(b, "not-held")
	if b.Network != network || b.Validate() != nil {
		return emptyPricing(b, "unavailable"), nil
	}
	if w.HolderOptOut {
		return emptyPricing(b, "opted-out"), nil
	}
	if len(w.HolderHints) > 4 {
		return out, ErrInvalid
	}
	if len(w.HolderHints) == 0 {
		return out, nil
	}
	// Payment-only identities retain loyalty progress, but holder pricing requires
	// stake ownership even when payment control and NFT ownership are proven.
	if !verified || !strings.HasPrefix(actor, "stake:") {
		return emptyPricing(b, "unverified"), nil
	}
	categories := map[string]config.BenefitCategory{}
	for _, c := range b.Categories {
		categories[c.PolicyID] = c
	}
	counts := map[string]int{}
	refs := []cardano.Ref{}
	seenRefs := map[string]bool{}
	seenHints := map[string]bool{}
	for _, h := range w.HolderHints {
		if !validHint(h) {
			return out, ErrInvalid
		}
		c, ok := categories[h.Unit[:56]]
		if !ok {
			return out, ErrInvalid
		}
		counts[c.ID]++
		k := h.OutRef.String() + ":" + h.Unit
		if counts[c.ID] > 2 || seenHints[k] {
			return out, ErrInvalid
		}
		seenHints[k] = true
		if !seenRefs[h.OutRef.String()] {
			refs = append(refs, h.OutRef)
			seenRefs[h.OutRef.String()] = true
		}
	}
	if s.Ledger == nil {
		return emptyPricing(b, "unavailable"), nil
	}
	checkpoint, err := s.historyCheckpoint(ctx, s.DB.Pool)
	if err != nil {
		return emptyPricing(b, "unavailable"), nil
	}
	utxos, point, err := s.Ledger.HolderSnapshot(ctx, refs, checkpoint)
	if err != nil {
		return emptyPricing(b, "unavailable"), nil
	}
	out.VerificationPoint = &VerificationPoint{strconv.FormatInt(point.Slot, 10), point.Hash}
	out.SessionHash = digest(session)
	activeReceipt, active, err := s.control(ctx, s.DB.Pool, network, out.SessionHash, w.ChangeAddress, w.ChangeAddress)
	if err != nil {
		return out, err
	}
	out.ActiveChangeControl = active
	if active {
		out.ReceiptIDs = append(out.ReceiptIDs, activeReceipt)
	}
	found := map[string]bool{}
	proofRequired := false
	unavailableCategories := map[string]bool{}
	requiredEvidence := map[string]HolderEvidence{}
	for _, h := range w.HolderHints {
		c := categories[h.Unit[:56]]
		if found[c.ID] {
			continue
		}
		var u *cardano.UTxO
		for i := range utxos {
			if utxos[i].Ref == h.OutRef {
				u = &utxos[i]
				break
			}
		}
		if u == nil {
			continue
		}
		a, e := cardano.Address(u.Address, network, true)
		if e != nil || (u.Datum != nil && u.Datum != "") || u.DatumHash != "" || u.ReferenceScript != nil {
			continue
		}
		quantity := ""
		for _, asset := range u.Assets {
			if asset.Unit == h.Unit {
				quantity = asset.Quantity
			}
		}
		if quantity != "1" {
			continue
		}
		nft, e := s.classification(ctx, s.DB.Pool, c, h.Unit)
		if errors.Is(e, ErrUnavailable) {
			unavailableCategories[c.ID] = true
			continue
		}
		if e != nil {
			return out, e
		}
		if !nft {
			continue
		}
		evidence := HolderEvidence{c.ID, c.PolicyID, h.Unit, h.OutRef, a.PaymentKeyHash().String(), u.Address}
		receipt, controlled, e := s.control(ctx, s.DB.Pool, network, out.SessionHash, w.ChangeAddress, u.Address)
		if e != nil {
			return out, e
		}
		if !controlled || !active {
			requiredEvidence[c.ID] = evidence
			continue
		}
		out.HolderCategories = append(out.HolderCategories, c.ID)
		out.HolderEvidence = append(out.HolderEvidence, evidence)
		out.ReceiptIDs = append(out.ReceiptIDs, receipt)
		found[c.ID] = true
	}
	for _, c := range b.Categories {
		if found[c.ID] {
			continue
		}
		if unavailableCategories[c.ID] {
			return emptyPricing(b, "unavailable"), nil
		}
		if evidence, ok := requiredEvidence[c.ID]; ok {
			proofRequired = true
			out.HolderEvidence = append(out.HolderEvidence, evidence)
		}
	}
	if proofRequired {
		out.HolderEligibility = "proof-required"
		out.HolderCategories = []string{}
		return out, nil
	}
	if len(out.HolderCategories) > 0 {
		out.HolderEligibility = "eligible"
		if !cardano.Policy.MatchString(s.FeeAuthorizationKeyHash) {
			out.HolderEligibility = "unavailable"
			out.HolderCategories = []string{}
		}
	}
	return out, nil
}
func (s Service) presentBenefits(ctx context.Context, network string, w Wallet, h HolderPricing) ([]BenefitPresentation, error) {
	out := []BenefitPresentation{}
	for _, c := range s.benefitConfig(network).Categories {
		state := h.HolderEligibility
		if state == "eligible" {
			state = "not-held"
			for _, id := range h.HolderCategories {
				if id == c.ID {
					state = "eligible"
				}
			}
		}
		p := BenefitPresentation{ID: c.ID, PolicyID: c.PolicyID, Title: c.Title, Eligibility: state, ListingAvailability: "none"}
		var err error
		p.Collection, err = s.DB.Collection(ctx, c.PolicyID)
		if err != nil {
			return nil, err
		}
		rows, err := s.DB.Documents(ctx, `SELECT l.body FROM listings l JOIN chain_history_assets a ON a.unit=l.unit JOIN chain_history_cursor h ON h.chain='cardano' WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND l.body->>'venue'='aggro' AND l.seller<>$2 AND (COALESCE(l.seller_stake,'')='' OR l.seller_stake<>$3) AND l.price_num>0 AND l.body->'asset'->>'quantity'='1' AND a.quantity=1 AND a.first_slot<=$4 AND h.covered_slot>=$4 AND left(substring(l.unit FROM 57),8) NOT IN ('000643b0','0014df10','001bc280') AND NOT EXISTS(SELECT FROM spent_market_outputs s WHERE s.outref=(l.body->'utxo'->>'txHash')||'#'||(l.body->'utxo'->>'index')) ORDER BY l.price_num,l.id LIMIT 100`, c.PolicyID, w.ChangeAddress, cardano.Stake(w.ChangeAddress), c.MintCutoffSlot)
		if err != nil {
			return nil, err
		}
		for _, listing := range rows {
			seller := store.String(listing, "seller")
			if cardano.Enterprise(seller) != "" && cardano.Enterprise(seller) == cardano.Enterprise(w.ChangeAddress) {
				continue
			}
			self := false
			for _, address := range w.Addresses {
				if cardano.Enterprise(address) != "" && cardano.Enterprise(address) == cardano.Enterprise(seller) {
					self = true
				}
			}
			if self {
				continue
			}
			p.Listing = listing
			p.ListingAvailability = "available"
			break
		}
		if p.Listing == nil && len(rows) == 100 {
			p.ListingAvailability = "unavailable"
		}
		out = append(out, p)
	}
	return out, nil
}
func snapshotJSON(q Quote) []byte {
	return store.JSON(privateSnapshot{q, q.SessionHash, q.ReceiptIDs, q.ActiveChangeControl})
}
func decodeSnapshot(raw []byte) (Quote, error) {
	var p privateSnapshot
	if err := json.Unmarshal(raw, &p); err != nil {
		return Quote{}, err
	}
	if p.Quote.ID == "" {
		var legacy Quote
		err := json.Unmarshal(raw, &legacy)
		return legacy, err
	}
	p.Quote.SessionHash = p.SessionHash
	p.Quote.ReceiptIDs = p.ReceiptIDs
	p.Quote.ActiveChangeControl = p.ActiveChangeControl
	return p.Quote, nil
}
func (s Service) revalidateHolderSnapshot(ctx context.Context, q store.Querier, network, active string, stored Quote) error {
	if len(stored.HolderCategories) == 0 {
		return nil
	}
	if !stored.IdentityVerified || !stored.ActiveChangeControl || stored.SessionHash == "" || s.Ledger == nil {
		return ErrInvalid
	}
	// Recheck the authenticated identity for persisted quotes too: a discounted
	// snapshot issued before the stake-only guard must not survive a deployment.
	var actor string
	err := q.QueryRow(ctx, `SELECT actor FROM loyalty_sessions WHERE token_hash=$1 AND network=$2 AND payment_address=$3 AND expires_at>clock_timestamp()`, stored.SessionHash, network, active).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalid
	}
	if err != nil {
		return err
	}
	if !strings.HasPrefix(actor, "stake:") {
		return ErrInvalid
	}
	refs := []cardano.Ref{}
	seen := map[string]bool{}
	for _, e := range stored.HolderEvidence {
		if !seen[e.OutRef.String()] {
			refs = append(refs, e.OutRef)
			seen[e.OutRef.String()] = true
		}
	}
	checkpoint, err := s.historyCheckpoint(ctx, q)
	if err != nil {
		return ErrUnavailable
	}
	outputs, _, err := s.Ledger.HolderSnapshot(ctx, refs, checkpoint)
	if err != nil {
		return ErrUnavailable
	}
	if _, ok, e := s.control(ctx, q, network, stored.SessionHash, active, active); e != nil {
		return e
	} else if !ok {
		return ErrInvalid
	}
	b := s.benefitConfig(network)
	for _, e := range stored.HolderEvidence {
		var found bool
		for _, u := range outputs {
			if u.Ref == e.OutRef && u.Address == e.HolderAddress && (u.Datum == nil || u.Datum == "") && u.DatumHash == "" && u.ReferenceScript == nil {
				a, err := cardano.Address(u.Address, network, true)
				if err != nil || a.PaymentKeyHash().String() != e.HolderPaymentKey {
					return ErrInvalid
				}
				for _, asset := range u.Assets {
					if asset.Unit == e.Unit && asset.Quantity == "1" {
						found = true
					}
				}
			}
		}
		if !found {
			return ErrInvalid
		}
		if _, ok, err := s.control(ctx, q, network, stored.SessionHash, active, e.HolderAddress); err != nil {
			return err
		} else if !ok {
			return ErrInvalid
		}
		var c config.BenefitCategory
		for _, v := range b.Categories {
			if v.ID == e.CategoryID && v.PolicyID == e.PolicyID {
				c = v
			}
		}
		if c.ID == "" {
			return ErrInvalid
		}
		ok, err := s.classification(ctx, q, c, e.Unit)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalid
		}
	}
	return nil
}

// CleanupExpired bounds each maintenance call and never removes candidate or
// authorization evidence required by counters, retry safety, or rollback.
func (s Service) CleanupExpired(ctx context.Context, limit int) (int64, error) {
	if limit < 1 || limit > 1000 {
		return 0, ErrInvalid
	}
	var n int64
	err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		for _, table := range []string{"loyalty_challenges", "loyalty_payment_challenges", "loyalty_payment_receipts"} {
			tag, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE id IN(SELECT id FROM `+table+` WHERE expires_at<clock_timestamp()-interval '24 hours' ORDER BY expires_at LIMIT $1 FOR UPDATE SKIP LOCKED)`, limit)
			if err != nil {
				return err
			}
			n += tag.RowsAffected()
		}
		return nil
	})
	return n, err
}

func (s Service) historyCheckpoint(ctx context.Context, q store.Querier) (provider.Point, error) {
	var p provider.Point
	err := q.QueryRow(ctx, `SELECT slot,block_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&p.Slot, &p.Hash)
	return p, err
}

// ExcludeOutgoingHolderUnits is used only with server-resolved operation units
// before pricing. The body validator still enforces retention at authorization.
func ExcludeOutgoingHolderUnits(w Wallet, units []string) Wallet {
	excluded := map[string]bool{}
	for _, u := range units {
		excluded[u] = true
	}
	hints := make([]HolderHint, 0, len(w.HolderHints))
	for _, h := range w.HolderHints {
		if !excluded[h.Unit] {
			hints = append(hints, h)
		}
	}
	w.HolderHints = hints
	return w
}
