# Aggro validators

Plutus V3 scripts compiled with Aiken 1.1. Blueprint: `plutus.json`.

| Validator | Purpose |
| --- | --- |
| `ask` | P2P listings. Buy and price-update require a live locked asset (`quantity > 0`). Quantity **1** is an NFT, **>1** is a token (the whole bag moves with the UTxO), **0** is burned (cancel still allowed so the seller can reclaim min ADA). Buy pays seller (price minus royalty), royalty from the registry reference input, and at least 2 ADA to the service address. Off-chain bulk buys pay 10 ADA, which still meets `>= 2 ADA`. |
| `bid` | Asset or collection offers (ADA locked; collection offer fills once). Fill requires an **NFT** (`has_nft`, quantity 1) and the current owner's signature. Only asset offers can be rejected; collection offers can be accepted by a holder or canceled by the offeror. Tokens cannot fill Aggro bids. |
| `registry` | One UTxO per policy: owner, royalty bps, metadata hash. Default owner can `Claim`. |
| `cip68` | Compiled but **out of product scope**. Market only. |

Lending and floor-pool validators are abandoned. Do not reintroduce them.

Parameters (compile-time, **not env**): service payment key (also default registry owner and unregistered royalty recipient). Must match `SERVICE_ADDRESS` in `packages/types/src/constants.ts`. After `aiken build`, commit `plutus.json`. Ask/Bid/registry addresses are derived from that blueprint. See `docs/deploy.md`. GitHub: `benelferink/nft-market`.

Do not copy third-party validators. Adapters in `@aggro/adapters` decode foreign UTxOs (including JPG Store) for buy, unlist, and migrate. New lists and new bids always hit Ask/Bid. Third-party bid scripts are read/settled when they exist; place-offer is Aggro-only.
