---
name: aggro-wallets
description: >-
  Cardano CIP-1852 HD wallets expose many payment addresses that share one
  stake key. Use this skill when changing wallet connect, CIP-30 address sets,
  stake derivation, listingAccess, unlist/migrate, offeror/seller checks,
  /wallet vs /inventory, holdings lookup, truncated addresses, or MockWalletSession.
---

# Cardano wallet identity

Weld CIP-30 (`@ada-anvil/weld`). No Mesh. Helpers live in `apps/web/src/lib/cardano-address.ts`.

A Shelley **base** address (header type 0–3) is payment key + stake credential. CIP-1852 wallets rotate payment addresses; they still share one **stake** (`stake1` / `stake_test1`). **Enterprise** (type 6/7) has no stake - `stakeAddressFrom` is null; match payment only. Header types 14/15 are already stake.

Never invent unused HD children. The spendable set is CIP-30 `changeAddress` plus `getUsedAddresses` / `getUnusedAddresses` (cap 200, skip stake HRPs). Convert CIP-30 hex with `cardanoHexToBech32`.

## Three predicates - do not collapse them

| Fn                    | True when                                                                  | Use for                                                         |
| --------------------- | -------------------------------------------------------------------------- | --------------------------------------------------------------- |
| `controlsPayment`     | Exact match in the CIP-30 **payment** set                                  | Unlist, migrate, update-price, cancel own bid, sign/spend       |
| `identitySameAccount` | Same stake (or exact match if no stake)                                    | Hide self-buy/self-offer, group portfolio, owner chrome only |
| `ownsWalletPage`      | CIP-30 set includes the page addr, **or** the page **is** the stake bech32 | Owner chrome on `/wallet/[chain]/[address]`                     |

Same-stake sibling that is **not** in CIP-30: `ownAccount` true, `isSeller` false - hide Buy/Offer/Cart, do **not** Unlist/Migrate. A mangled address (someone else’s payment + this stake) shares the stake for view grouping; it is not spendable.

`listingAccess`: `ownAccount` ← `identitySameAccount`; `isSeller` ← `controlsPayment`. Spend actions require `isSeller`.

Button ownership on cards uses the connected CIP-30 balance (`session.heldUnits`, quantity 1 only). A held NFT can be listed and cannot be bought or carted. A listed ask is not in that balance: unlist / migrate / update-price still require `controlsPayment` on `listing.seller`. Do not look up every asset's holder to decide those buttons.

The asset page displays the current holder with one request, Go `GET /assets/{chain}/{unit}/owner` through the generated public client (Kupo discovery resolved against current Ogmios inputs). That result is not written to the index. The indexed seller is only the fallback when the lookup misses.

Offer **place** blocks `identitySameAccount` with the listing seller (cannot bid on your own NFT from another payment addr). Offer **cancel** requires `controlsPayment` on `offer.offeror`.

## Routes and lookup

- `/wallet/[chain]/[address]` is the public wallet (listed + unlisted). Truncated addrs (`shortAddr`: `slice(0,8)…slice(-6)` when length ≥ 16) link here - including stake bech32. `walletPath(address)` infers `chain` from the address.
- `/inventory` is a connect-gate stub; after connect, replace to `walletPath(changeAddress)`.
- Holdings: Go `/wallet/{chain}/holdings?address=...`. Cardano uses bounded managed-provider queries behind the Go API so stake-address pages include the whole account. No stake → that address’s UTxOs only. Other desks return empty holdings until a native indexer exists. Any optional Blockfrost fallback key stays in the backend Secrets - [aggro-deploy](../aggro-deploy/SKILL.md).
- `splitWalletInventory` groups **listed** asks with `identitySameAccount` against `listing.seller` (datum wallet, never the venue script).

`MockWalletSession` must pass `addresses` (and `stakeAddress` when needed) to test spend vs same-stake view. A single `address` is only the change key.

## Change verification

- Trace wallet behavior from connector events and CIP-30 address retrieval
  through normalization, identity predicates, route/holdings lookup, UI
  eligibility, server validation, and signing. Find all callers before changing
  an identity helper or wallet-session contract.
- Test a payment address in the connected set, a same-stake sibling outside
  the set, an enterprise address with no stake, a stake-page route, disconnect,
  and unavailable/malformed address data where relevant. Verify that view
  ownership never grants spend authority.
- Review network/chain matching, address parsing, request bounds, personal data
  exposure, and logging for wallet or holdings changes. Use mock sessions and
  test data; never request or log seed phrases, signing keys, or production
  signatures.
- Update wallet-flow documentation and user-facing ownership explanations when
  predicates or routes change. Run the focused address/identity/session tests
  plus affected web and package checks.

## Other Cardano layers

CIP-30 is Cardano-only. Midnight and future layers need native connectors when live. See [aggro-utxo](../aggro-utxo/SKILL.md).
