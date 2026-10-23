// Package transactions checks actual ledger inputs and outputs independently of
// the browser builder. Its test providers are private dependencies, never API
// parameters or synthetic evaluation inputs.
package transactions

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"math/big"
)

type Payout struct {
	Address  string          `json:"address"`
	Lovelace string          `json:"lovelace"`
	Label    string          `json:"label,omitempty"`
	Side     string          `json:"side,omitempty"`
	Assets   []cardano.Asset `json:"assets,omitempty"`
}
type Asset struct {
	PolicyID string `json:"policyId"`
	Name     string `json:"assetName"`
	Unit     string `json:"unit"`
	Quantity string `json:"quantity,omitempty"`
	Decimals *int   `json:"decimals,omitempty"`
}
type MarketTerms struct {
	Escrow     string   `json:"escrowLovelace"`
	NFTDeposit string   `json:"nftDepositLovelace"`
	Payouts    []Payout `json:"payouts"`
	Seller     string   `json:"sellerLovelace"`
	Royalty    string   `json:"royaltyLovelace"`
	VenueFee   string   `json:"venueFeeLovelace"`
	Deposit    string   `json:"depositLovelace"`
}
type PrepareRequest struct {
	Intent Intent `json:"intent"`
	Wallet Wallet `json:"wallet"`
}
type Listing struct {
	CNFTClose      *cardano.CNFTCloseState      `json:"cnftClose,omitempty"`
	ProjectionID   string                       `json:"projectionId,omitempty"`
	PriceScope     string                       `json:"priceScope,omitempty"`
	Auction        *cardano.MarketAuctionState  `json:"auction,omitempty"`
	MarketOrder    *cardano.MarketOrderManifest `json:"marketOrder,omitempty"`
	RecoveryOnly   bool                         `json:"recoveryOnly,omitempty"`
	NativePrice    *cardano.NativePrice         `json:"nativePrice,omitempty"`
	PriceAssets    []cardano.Asset              `json:"priceAssets,omitempty"`
	MarketOwnerKey string                       `json:"marketOwnerKey,omitempty"`
	MarketProfile  string                       `json:"marketProfile,omitempty"`
	MarketAddress  string                       `json:"marketAddress,omitempty"`
	MarketTerms    *MarketTerms                 `json:"marketTerms,omitempty"`
	ID             string                       `json:"id"`
	Venue          string                       `json:"venue"`
	Chain          string                       `json:"chain,omitempty"`
	UTxO           cardano.Ref                  `json:"utxo"`
	Asset          Asset                        `json:"asset"`
	Name           string                       `json:"name"`
	Image          string                       `json:"image"`
	Price          string                       `json:"priceLovelace"`
	Seller         string                       `json:"seller"`
	PolicyID       string                       `json:"collectionPolicyId"`
	ListedAt       string                       `json:"listedAt,omitempty"`
	Description    string                       `json:"description,omitempty"`
	Files          []struct {
		Src  string `json:"src"`
		Mime string `json:"mime,omitempty"`
		Name string `json:"name,omitempty"`
	} `json:"files,omitempty"`
	Traits []struct {
		Trait string `json:"trait"`
		Value string `json:"value"`
	} `json:"traits,omitempty"`
}
type Offer struct {
	TargetSourceOrder *cardano.MarketOrderManifest `json:"targetSourceOrder,omitempty"`
	CNFTClose         *cardano.CNFTCloseState      `json:"cnftClose,omitempty"`
	ProjectionID      string                       `json:"projectionId,omitempty"`
	PriceScope        string                       `json:"priceScope,omitempty"`
	AuctionBid        *cardano.MarketAuctionBid    `json:"auctionBid,omitempty"`
	MarketOrder       *cardano.MarketOrderManifest `json:"marketOrder,omitempty"`
	RecoveryOnly      bool                         `json:"recoveryOnly,omitempty"`
	AmountAssets      []cardano.Asset              `json:"amountAssets,omitempty"`
	TargetListing     *cardano.Ref                 `json:"targetListing,omitempty"`
	MarketProfile     string                       `json:"marketProfile,omitempty"`
	MarketAddress     string                       `json:"marketAddress,omitempty"`
	MarketTerms       *MarketTerms                 `json:"marketTerms,omitempty"`
	ID                string                       `json:"id"`
	Venue             string                       `json:"venue"`
	Chain             string                       `json:"chain,omitempty"`
	UTxO              cardano.Ref                  `json:"utxo"`
	Kind              string                       `json:"kind"`
	PolicyID          string                       `json:"policyId"`
	Name              string                       `json:"assetName,omitempty"`
	Amount            string                       `json:"amountLovelace"`
	Offeror           string                       `json:"offeror"`
}
type Item struct {
	Unit          string       `json:"unit"`
	Price         string       `json:"priceLovelace"`
	Quantity      string       `json:"quantity,omitempty"`
	Name          string       `json:"name,omitempty"`
	SourceUTxO    *cardano.Ref `json:"sourceUtxo,omitempty"`
	MaxRoyaltyBPS string       `json:"maxRoyaltyBps,omitempty"`
}
type Target struct {
	Kind     string `json:"kind"`
	PolicyID string `json:"policyId"`
	Name     string `json:"assetName,omitempty"`
}
type Build struct {
	JPGCancelSource     *cardano.MarketOrderManifest          `json:"jpgCancelSource,omitempty"`
	SourceOrder         *cardano.MarketOrderManifest          `json:"sourceOrder,omitempty"`
	Escrows             []Offer                               `json:"escrows,omitempty"`
	ExchangeCounter     *cardano.CNFTExchangeCounter          `json:"exchangeCounter,omitempty"`
	Offers              []Offer                               `json:"offers,omitempty"`
	CNFTAction          string                                `json:"cnftAction,omitempty"`
	MigrationOrder      *cardano.MarketOrderManifest          `json:"migrationOrder,omitempty"`
	Auction             *Listing                              `json:"auction,omitempty"`
	AuctionAction       string                                `json:"auctionAction,omitempty"`
	Bids                []Offer                               `json:"bids,omitempty"`
	SelectedPayments    []cardano.MarketOrderPaymentSelection `json:"selectedPayments,omitempty"`
	SelectedReceives    []cardano.Asset                       `json:"selectedReceives,omitempty"`
	SelectedPaymentUnit string                                `json:"selectedPaymentUnit,omitempty"`
	Action              string                                `json:"action"`
	Items               []Item                                `json:"items,omitempty"`
	Listings            []Listing                             `json:"listings,omitempty"`
	Listing             *Listing                              `json:"listing,omitempty"`
	Offer               *Offer                                `json:"offer,omitempty"`
	AssetUnit           string                                `json:"assetUnit,omitempty"`
	NewPrice            string                                `json:"newPriceLovelace,omitempty"`
	Amount              string                                `json:"amountLovelace,omitempty"`
	Target              *Target                               `json:"target,omitempty"`
	Offeror             string                                `json:"offeror,omitempty"`
}
type Intent struct {
	Kind         string   `json:"kind"`
	Venue        string   `json:"venue"`
	Description  string   `json:"description"`
	Chain        string   `json:"chain,omitempty"`
	AggroService bool     `json:"aggroService"`
	Payouts      []Payout `json:"payouts"`
	Notes        []string `json:"notes"`
	Build        *Build   `json:"build"`
	// Display/build metadata only. The persisted quote identified by FeeQuoteID
	// remains authoritative; client-supplied tier or count never grants a fee.
	FeeQuote any `json:"feeQuote,omitempty"`
}
type Wallet struct {
	ChangeAddress string   `json:"changeAddress"`
	Addresses     []string `json:"addresses,omitempty"`
	StakeAddress  *string  `json:"stakeAddress,omitempty"`
}
type Request struct {
	FeeQuoteID string `json:"feeQuoteId,omitempty"`
	CBOR       string `json:"cbor"`
	Intent     Intent `json:"intent"`
	Wallet     Wallet `json:"wallet"`
	BodyHash   string `json:"bodyHash,omitempty"`
	Witnesses  string `json:"witnesses,omitempty"`
}
type Confirmation struct {
	VenueFee           string `json:"venueFeeLovelace,omitempty"`
	EscrowContribution string `json:"escrowContributionLovelace,omitempty"`
	Service            string `json:"serviceLovelace"`
	Seller             string `json:"sellerLovelace"`
	Royalty            string `json:"royaltyLovelace"`
	NFTDeposit         string `json:"nftDepositLovelace"`
	Ask                string `json:"askLovelace"`
	Bid                string `json:"bidLovelace"`
}
type Validation struct {
	BodyHash      string       `json:"bodyHash"`
	Confirmation  Confirmation `json:"confirmation"`
	ExpiresAtSlot string       `json:"expiresAtSlot"`
	RequiredKeys  []string     `json:"requiredKeys"`
}
type Provider interface {
	Resolve(context.Context, []cardano.Ref) ([]cardano.UTxO, error)
	ByUnit(context.Context, string) ([]cardano.UTxO, error)
	Datum(context.Context, string) (string, error)
	Protocol(context.Context) (provider.Protocol, error)
	Tip(context.Context) (int64, error)
	Evaluate(context.Context, string) ([]provider.Evaluation, error)
	Submit(context.Context, string) (string, error)
}

// FeeSigner is private to the authorizer process. Sign receives raw body-hash
// bytes only after independent transaction and wallet-witness validation.
type FeeSigner interface {
	KeyHash() string
	Sign(context.Context, []byte) ([]byte, []byte, error)
}
type Service struct {
	Signer   FeeSigner
	Provider Provider
	Release  *config.Release
	Network  string
	// Production endpoints always provide Loyalty. Nil is reserved for isolated
	// transaction-library fixtures which exercise base pricing without a database.
	Loyalty *loyalty.Service
}

// A provider call may have reached the node even if its response is lost. The
// original body hash remains the only safe status/retry identity after signing.
type PendingSubmissionError struct{ Hash string }

func (e *PendingSubmissionError) Error() string {
	return "signed transaction submission outcome is pending"
}

type amounts struct{ Service, Seller, Royalty, NFTDeposit, Ask, Bid, VenueFee, EscrowContribution *big.Int }

func newAmounts() amounts {
	return amounts{new(big.Int), new(big.Int), new(big.Int), new(big.Int), new(big.Int), new(big.Int), new(big.Int), new(big.Int)}
}
func (a amounts) confirmation() Confirmation {
	return Confirmation{Service: a.Service.String(), Seller: a.Seller.String(), Royalty: a.Royalty.String(), NFTDeposit: a.NFTDeposit.String(), Ask: a.Ask.String(), Bid: a.Bid.String(), VenueFee: a.VenueFee.String(), EscrowContribution: a.EscrowContribution.String()}
}
