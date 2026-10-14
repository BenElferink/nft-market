---
name: aggro-venues
description: >-
  Routes Aggro list/unlist/buy/offer/migrate intents to the correct Cardano
  scripts, gates third-party venue capabilities, classifies NFT vs token vs
  burned by quantity, and keeps foreign-venue spending disabled. Use when
  changing listing or offer buttons, TX intents, adapters, Ask/Bid validators,
  venue badges, wallet migrate, native-asset quantity, or listingAccess spend
  vs same-stake view.
---

# Aggro venues, contracts, quantity

## Intents

- **List** and **in-place update-price** are Aggro Ask only (`venue: "aggro"`).
- **Buy/unlist/update-price** require supported Aggro capabilities. Foreign buy/unlist/migrate remain disabled in both browser and Go validation.
- **New offers**: always Aggro Bid (`offerIntent` ignores `parties.venue`). Asset and collection bids both lock on Aggro, even if the NFT is listed on a third-party ask.
- **Accept / reject / cancel** retain `offer.venue`; foreign spending remains disabled.
- Venue labels and indexing support do not grant transaction-spending capability.

`VENUE_CAPABILITIES` in `packages/types/src/venues.ts` gates supported storefront actions; Go watched addresses are in `backend/registry/venues.json`. `venueCan` / `venueActionUnavailable` still gate buy/unlist/migrate/update-price. Place-offer is gated on Aggro Bid + NFT quantity, not `listing.venue`.

## UI

- `listingAccess` sets `canOffer` / `showOffer` / `offerDisabledReason`, `canMigrate`, `canUpdatePrice`.
- Asset and collection `OfferForm` place on Aggro. Rows badge `offer.venue` for live third-party bids.
- Foreign listings remain visible with unavailable spending/migration states.
- Spend buttons (unlist / migrate / update-price / cancel own bid) require `controlsPayment` (CIP-30 payment set). Same-stake sibling (`identitySameAccount` only) hides self-buy but must not spend. See [aggro-wallets](../aggro-wallets/SKILL.md).

## Quantity

Cardano native assets: **1 = NFT**, **>1 = token**, **0 = burned** (`assetKindFromQuantity`). Missing quantity is NFT.

- Ask Buy/Update require `quantity > 0`. Cancel of a burned UTxO may still reclaim ADA.
- Bid fill is NFT-only (`assets.has_nft`). Tokens cannot place or fill Aggro bids.
- Adapters skip qty 0; decode qty > 1 with `asset.quantity`.
- Badge via `AssetKindBadge` on listing cards, asset page, wallet.

Never mention competitor brand names except as `VenueBadge` labels (JPG Store, etc.).

These adapters and validators are **Cardano**. Other UTXO desks get a separate `UtxoChainPort` - see [aggro-utxo](../aggro-utxo/SKILL.md). Mainnet watch addresses are in `backend/registry/venues.json`; Aggro Ask/Bid/registry come from the approved public release manifest - [aggro-deploy](../aggro-deploy/SKILL.md).

Sign: lazy-load the public Evolution builder in the browser, construct unsigned CBOR from current Go chain queries, obtain Go `/transactions/validate`, match body hash and confirmation amounts, then CIP-30 sign. Submit unsigned CBOR plus key witnesses to Go `/transactions/submit`; it rechecks availability/expiry and exact settlement before submitting. Foreign-venue spending remains disabled.

## Change verification

- Trace each affected action from its UI eligibility state through intent
  construction, API validation, transaction building/signing, adapter or
  contract decoding, and the resulting listing/offer state. Search for every
  producer and consumer of changed intent, venue, and quantity rules.
- Cover owned and unowned listings, Aggro and foreign venues, same-account
  wallets, accepted/rejected/cancelled offers, and native-asset quantities 0,
  1, and greater than 1 when those cases apply. Assert that invalid actions
  stay unavailable and cannot bypass server-side validation.
- When contract code, redeemers, or serialized data change, run the relevant
  contract checks and compatibility tests. Review untrusted datum decoding,
  spend-time price derivation, and authorization at the transaction boundary.
- Update UI explanations and venue/contract docs with behavior changes. Use
  mocked wallets and private synthetic fixtures for automated QA; operator-reviewed
  mainnet lifecycle checks remain a separate launch gate.
