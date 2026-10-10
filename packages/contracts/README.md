# Aggro validators

Plutus V3 scripts compiled with Aiken 1.1. Blueprint: `plutus.json`.

Ask buys require exactly one registry reference input for the listing policy. That input must sit at the registry script and hold exactly one registry token, and the same transaction must not mint another. Royalty is paid to the datum owner. Each spent outref has exactly one output per role, so a second seller tag cannot carry the bundled assets. Buy returns the ADA locked in the ask to the seller on top of the price split. Bid accept pays the holder `amount - royalty` and the royalty leg, pins the NFT to the authorizing input, and requires the bid UTxO to hold ADA only. Cancel and Reject return the whole bid value, including any min-ADA above the datum. Price updates must continue the same Ask value at `new_price`. The service fee is one untagged output of at least 2 ADA for the whole transaction. A tagged royalty or seller output cannot satisfy it. The extra 2 ADA charged when creating a list or offer is a builder policy. The scripts do not enforce it at mint time. Publishing a second registry token for the same collection is still possible if the service key signs a transaction that simply omits the existing token. That is an operator control until a one-shot seed UTxO is compiled into the mint policy.

| Validator | Purpose |
| --- | --- |
| `ask` | P2P listings. Buy and price-update require a live locked asset (`quantity > 0`). Quantity **1** is an NFT, **>1** is a token (the whole bag moves with the UTxO), **0** is burned (cancel still allowed so the seller can reclaim min ADA). Buy pays the seller the price minus royalty, plus the lovelace that was locked in the ask. Royalty comes from the registry reference input. The service fee is an untagged output of at least 2 ADA. Off-chain bulk buys pay 10 ADA, which still meets that minimum. |
| `bid` | Asset or collection offers (ADA locked; collection offer fills once). Fill requires an **NFT** (`has_nft`, quantity 1) and the current owner's signature. Accept pays the holder and the royalty, and only when the bid UTxO holds ADA equal to the datum. Cancel and Reject refund that whole UTxO to the offeror. Only asset offers can be rejected; collection offers can be accepted by a holder or canceled by the offeror. Tokens cannot fill Aggro bids. A second quantity-1 asset of the same policy on the authorizing input fails the fill closed. |
| `registry` | One UTxO per policy: owner, royalty bps, metadata hash. The service key publishes it. The current owner can update or transfer. Claim moves it off the service key. |
| `cip68` | Compiled but **out of product scope**. Market only. |

Lending and floor-pool validators are abandoned. Do not reintroduce them.

Parameters (compile-time, **not env**): service payment key (also default registry owner and unregistered royalty recipient). Must match `SERVICE_ADDRESS` in `packages/types/src/constants.ts`. After `aiken build`, commit `plutus.json`. Ask/Bid/registry addresses are derived from that blueprint. See `docs/deploy.md`. GitHub: `benelferink/nft-market`.

Do not copy third-party validators. Adapters in `@aggro/adapters` decode foreign UTxOs (including JPG Store) for buy, unlist, and migrate. New lists and new bids always hit Ask/Bid. Third-party bid scripts are read/settled when they exist; place-offer is Aggro-only.
