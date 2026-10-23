package api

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
	if _, e := cardano.Address(b.Wallet.ChangeAddress, s.Config.Public.Network, true); e != nil {
		return nil, invalid("Invalid wallet address.")
	}
	return s.forwardFee(r, "/loyalty/challenge", b)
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
	if len(b.ChallengeID) != 64 {
		return nil, invalid("Invalid wallet challenge.")
	}
	return s.forwardFee(r, "/loyalty/verify", b)
}
func (s *Server) loyaltySummary(r *http.Request) (any, error) {
	var b struct {
		Wallet       loyalty.Wallet `json:"wallet"`
		SessionToken string         `json:"sessionToken,omitempty"`
	}
	if e := readJSON(r, &b, 30000); e != nil {
		return nil, e
	}
	if _, e := cardano.Address(b.Wallet.ChangeAddress, s.Config.Public.Network, true); e != nil {
		return nil, invalid("Invalid wallet address.")
	}
	return s.forwardFee(r, "/loyalty/summary", b)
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
			refs := map[cardano.Ref]bool{}
			for _, item := range i.Build.Listings {
				if !cardano.Unit.MatchString(item.Asset.Unit) || refs[item.UTxO] {
					return nil, invalid("Invalid asset or duplicate fee order.")
				}
				refs[item.UTxO] = true
			}
		case "offer", "update-price", "cancel-offer", "accept-offer", "reject-offer", "migrate":
		default:
			return nil, invalid("Unsupported fee action.")
		}
		count = transactions.BuildFeeAssetCount(i.Build)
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
		return nil, invalid("A fee quote supports one to ten source orders or new Aggro listings.")
	}
	if s.Config.Public.Release == nil || s.Config.Public.Release.ID == "" {
		return nil, unavailable("An installed contract release is required for a fee quote.")
	}
	_ = operation // The private authorizer independently classifies and fingerprints it.
	return s.forwardFee(r, "/loyalty/quote", b)
}
