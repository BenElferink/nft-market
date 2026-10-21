package feeauthorizer

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/transactions"
)

// A latest block can lag the ledger clock through ordinary empty slots. Both
// quote bounds must describe the same authenticated current clock instant.
func loyaltyQuoteClock(clock provider.ChainContext, network string) (int64, time.Time, error) {
	slot, err := strconv.ParseInt(clock.Slot, 10, 64)
	if err != nil || slot <= 0 || clock.Network != network {
		return 0, time.Time{}, loyalty.ErrUnavailable
	}
	ms, err := strconv.ParseInt(clock.UnixTimeMS, 10, 64)
	if err != nil {
		return 0, time.Time{}, loyalty.ErrUnavailable
	}
	instant := time.UnixMilli(ms).UTC()
	expected, err := provider.CurrentSlot(network, instant)
	if err != nil || expected != slot {
		return 0, time.Time{}, loyalty.ErrUnavailable
	}
	return slot, instant, nil
}

func loyaltyError(err error) error {
	if errors.Is(err, loyalty.ErrInvalid) {
		return invalid("Wallet verification or fee quote is invalid or expired. Verify and rebuild.")
	}
	if errors.Is(err, loyalty.ErrUnavailable) {
		return unavailable("Loyalty accounting is unavailable. Retry after the stable chain is verified.")
	}
	return err
}
func (s *Server) loyaltyChallenge(r *http.Request) (any, error) {
	var b struct {
		Wallet loyalty.Wallet `json:"wallet"`
	}
	if e := readJSON(r, &b, 30000); e != nil {
		return nil, e
	}
	out, e := s.Loyalty.Challenge(r.Context(), s.Config.Public.Network, b.Wallet)
	return out, loyaltyError(e)
}
func (s *Server) loyaltyVerify(r *http.Request) (any, error) {
	var b struct {
		ChallengeID string `json:"challengeId"`
		Signature   string `json:"signature"`
		Key         string `json:"key"`
	}
	if e := readJSON(r, &b, 30000); e != nil {
		return nil, e
	}
	out, e := s.Loyalty.Verify(r.Context(), s.Config.Public.Network, b.ChallengeID, b.Signature, b.Key)
	return out, loyaltyError(e)
}
func (s *Server) loyaltySummary(r *http.Request) (any, error) {
	var b struct {
		Wallet       loyalty.Wallet `json:"wallet"`
		SessionToken string         `json:"sessionToken,omitempty"`
	}
	if e := readJSON(r, &b, 30000); e != nil {
		return nil, e
	}
	out, e := s.Loyalty.Summary(r.Context(), s.Config.Public.Network, b.Wallet, b.SessionToken)
	return out, loyaltyError(e)
}
func (s *Server) loyaltyQuote(r *http.Request) (any, error) {
	var b struct {
		Wallet       loyalty.Wallet                  `json:"wallet"`
		SessionToken string                          `json:"sessionToken,omitempty"`
		Intent       *transactions.Intent            `json:"intent,omitempty"`
		Operation    *transactions.RegistryOperation `json:"operation,omitempty"`
	}
	if e := readJSON(r, &b, 300000); e != nil {
		return nil, e
	}
	if (b.Intent == nil) == (b.Operation == nil) {
		return nil, invalid("Provide one marketplace intent or registry operation.")
	}
	var operation any
	action := ""
	count := 1
	if b.Intent != nil {
		i := b.Intent
		if i.Build == nil || i.Venue != "aggro" || !i.AggroService || i.Build.Action != i.Kind {
			return nil, invalid("Invalid Aggro fee operation.")
		}
		action = i.Build.Action
		operation = i.Build
		switch action {
		case "list":
			count = len(i.Build.Items)
			seen := map[string]bool{}
			for _, item := range i.Build.Items {
				if !cardano.Unit.MatchString(item.Unit) || seen[item.Unit] {
					return nil, invalid("Invalid or duplicate fee asset.")
				}
				seen[item.Unit] = true
			}
		case "buy", "unlist":
			count = len(i.Build.Listings)
			seen := map[string]bool{}
			for _, item := range i.Build.Listings {
				if !cardano.Unit.MatchString(item.Asset.Unit) || seen[item.Asset.Unit] {
					return nil, invalid("Invalid or duplicate fee asset.")
				}
				seen[item.Asset.Unit] = true
			}
		case "offer", "update-price", "cancel-offer", "accept-offer", "reject-offer", "migrate":
		default:
			return nil, invalid("Unsupported fee action.")
		}
	} else {
		operation = b.Operation
		action = b.Operation.Action
		switch action {
		case "publish", "update", "transfer", "claim":
		default:
			return nil, invalid("Unsupported registry fee action.")
		}
	}
	if count < 1 || count > 10 {
		return nil, invalid("A fee quote supports one to ten distinct assets.")
	}
	if s.Config.Public.Release == nil || s.Config.Public.Release.ID == "" {
		return nil, unavailable("An installed contract release is required for a fee quote.")
	}
	// The fee for outgoing wallet NFTs excludes those units before selecting
	// evidence. A backup retained NFT may still qualify; a first purchase cannot.
	outgoing := []string{}
	if b.Intent != nil {
		switch b.Intent.Build.Action {
		case "list":
			for _, item := range b.Intent.Build.Items {
				outgoing = append(outgoing, item.Unit)
			}
		case "accept-offer":
			outgoing = append(outgoing, b.Intent.Build.AssetUnit)
		}
	}
	b.Wallet = loyalty.ExcludeOutgoingHolderUnits(b.Wallet, outgoing)
	fingerprint, e := loyalty.Fingerprint(operation)
	if e != nil {
		return nil, e
	}
	if e = s.verify(r.Context()); e != nil {
		return nil, e
	}
	// Exact-point proof catches a rollback even while the durable watermark is fresh.
	if s.Engine == nil {
		return nil, unavailable("Stable chain verification is unavailable.")
	}
	if _, e = s.Engine.HistoryPoint(r.Context()); e != nil {
		return nil, unavailable("Stable chain verification is unavailable.")
	}
	clock, e := s.Provider.ChainContext(r.Context())
	if e != nil {
		return nil, e
	}
	slot, instant, e := loyaltyQuoteClock(clock, s.Config.Public.Network)
	if e != nil {
		return nil, loyaltyError(e)
	}
	out, e := s.Loyalty.Quote(r.Context(), s.Config.Public.Network, s.Config.Public.Release.ID, b.Wallet, b.SessionToken, action, fingerprint, count, slot, instant)
	return out, loyaltyError(e)
}
