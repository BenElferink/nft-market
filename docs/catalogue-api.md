# NFT catalogue reads

NFT discovery uses the indexed outstanding supply of an asset, not the amount
held by one wallet, UTxO or listing. A current NFT has quantity exactly `1`.
Quantity greater than `1` is a coin; unknown quantity does not prove an NFT.
CIP-68 reference tokens (label 100), fungible tokens (333), and rich fungible
tokens (444) are excluded even when their current quantity is one. User NFTs
(222) remain eligible.

The collection list, collection batch, search, collection desks, listing feeds,
and ordinary asset/favourites resolution apply that boundary. A listing-only
legacy NFT can be shown from its quantity-one evidence only when no catalogue
row is available. A known catalogue row, including unknown supply, takes
precedence over the amount in a listing.

Historical sales/activity retain unknown or burned-supply history while removing
known coins from ordinary NFT cards. Raw multiasset orders, requested tokens,
collection bids and order-scoped economic events remain readable, with original
members, payment assets and amounts. A raw order containing a coin never makes
that coin an NFT. Wallet recovery and the internal asset ledger are not filtered
as discovery lists. See [activity and feed contracts](activity-api.md).

## Automatic collection names

Owner-selected titles take precedence. Otherwise, the indexer first uses its
existing exact shared asset-name stem, including edition-number removal. If
those stems disagree, it tries a meaningful whole-word prefix shared by every
nonempty observed live asset name. For example, `Berry Alba`, `Berry Amethyst`
and `Berry Aquamarine` infer `Berry`.

The fallback is case-sensitive and conservative: partial-word matches, generic
names such as `NFT`, very short prefixes and inconsistent separators do not
produce a title. Conflicting names fall back to `Policy <prefix>`. Empty names
and reference tokens do not determine the name. Mint/burn/metadata refreshes
recalculate the result under the collection lock; owner overrides survive.

## Metadata and owners

CIP-25 identity matching and CIP-68 datum projection use the shared
[history metadata rules](ogmios-history.md). Completeness is distinct from a
displayable name or image; local fixtures do not establish production coverage.

The owner endpoint needs a current, verified provider read. Historical supply
and a listing's seller are not current-owner proof. The Render broker can serve
these reads in its explicit [request-only mode](render-runtime.md), separately
from continuous ingestion. Standby returns unavailable. A valid enterprise or
Byron owner can have no stake credential; an unsupported script owner remains
unknown rather than borrowing a seller's or royalty recipient's stake key.
