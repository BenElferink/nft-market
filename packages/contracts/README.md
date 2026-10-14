# Aggro validators

Plutus V3 scripts compiled with Aiken 1.1.23. The checked-in blueprint is `plutus.json`.

Ask Buy requires one token-authenticated reference at the parameterized registry script. Royalty is paid to the owner's stored payment key and optional stake key. Seller, royalty, NFT, refund, owner, and service outputs each have a role and spent outref tag; one output cannot settle two script inputs or two roles. Every spent Aggro script requires its own tagged 2 ADA service output. Creation fees for new listings and bids remain an off-chain builder policy.

| Validator | Rules |
| --- | --- |
| `ask` | Buy and Update require positive locked asset quantity. Buy delivers the entire listed quantity, returns the input deposit and other native assets to the seller, and splits price into seller proceeds and royalty. The listed unit must have zero mint quantity and total transaction input quantity equal to the locked quantity. Update preserves the exact value and address stake credential and writes `Some(own_ref)` into the continuing datum. Cancel requires seller signature and its service fee. |
| `bid` | Accept requires exactly one quantity-1 name under the bid policy on a signed holder or Aggro Ask input. The same unit's total input quantity must be 1 and mint quantity must be 0. The ADA-only bid input must equal the datum amount. Accept delivers the authorized NFT and pays the holder `amount - royalty`; Cancel and Reject refund the entire bid value. Reject requires the signed asset holder and cannot reject a collection bid. |
| `registry` | A one-shot seed initializes a unique root. Publishing inserts a collection between adjacent policies in a sorted linked list, consuming and continuing its authenticated predecessor. Strict ordering prevents duplicates even when the existing collection record is omitted from the transaction. An owner can update royalty/metadata or transfer ownership; Claim requires the record still to belong to the service key. Ordinary record spends preserve the next link and keep exactly one registry token. |

The registry uses constant-size root and collection datums, with no inline publication history or fixed collection-count limit. Publication requires predecessor discovery and serializes writes that share a predecessor. A concurrent update/publication may invalidate a selected UTxO; the builder must refresh and rebuild rather than change the link or omit the predecessor. Token names are the 28-byte collection policy ids, with the distinct 13-byte root name `414747524f5f5245474953545259` (`AGGRO_REGISTRY`). Publication preserves the predecessor's full address, value, and owner/royalty fields and changes only its next link.

## On-chain schema

All records below use constructor 0. An `Option` uses Aiken's `Some` constructor 0 and `None` constructor 1. `OutputReference` is constructor 0 containing transaction hash bytes and output index.

- Ask datum: `[seller, policy_id, asset_name, price, stake, continuation]`. New listings use `None` continuation; Update uses `Some(spent_output_reference)`.
- Bid datum: `[offeror, amount, kind, stake]`; `Asset` kind constructor 0 is `[policy_id, asset_name]`, `Collection` constructor 1 is `[policy_id]`.
- Registry collection datum: `[policy_id, owner, royalty_bps, metadata_hash, owner_stake, next_policy]`.
- Registry root datum: `[next_policy]`.
- Settlement tag: `[transaction_hash, output_index, role]`. Roles have empty fields: Seller 0, Royalty 1, Refund 2, Nft 3, Owner 4, Service 5.
- Registry spend redeemers: Update 0 `[royalty_bps, metadata_hash]`; Transfer 1 and Claim 2 `[new_owner, new_owner_stake]`; Append 3 `[collection]`.
- Registry mint redeemers: Initialize 0 `[]`; Publish 1 `[collection, royalty_bps, metadata_hash, owner_stake]`. The new record takes the predecessor's previous next link; its initial owner is the service key.

Parameters are applied in this order: registry `(service_payment_key, seed_output_reference)`; Ask `(service_payment_key, registry_hash)`; Bid `(service_payment_key, ask_hash, registry_hash)`. The seed must name a real, unspent UTxO when initializing a deployment. Its bytes are part of the registry hash, which also changes Ask and Bid hashes. Freeze the seed and blueprint before locking value. These schemas are incompatible with older deployments; migration requires spending any older live UTxOs under their existing scripts.

The seed is a public `transaction-hash#output-index`, not a wallet recovery phrase. Initialization consumes it and requires the service wallet's signature; consuming a unique output makes initialization one-shot. The current builder and Go validation require that output to be held by the service payment key. Keep it unspent until initialization. Before initialization, a different output can be selected through a new release with newly applied script hashes/addresses; never silently overwrite an already frozen manifest. After initialization, changing the seed means a new contract deployment and migration of live positions. Normal trading never needs the consumed seed again. GKE, the API and external indexing can run with no release installed; Aggro trading remains unavailable until its registry is initialized.

`aiken check` runs both arithmetic/helper tests and crafted Ask/Bid/registry handler contexts in `validators/validator_context.test.ak`, including malicious royalty, signer, continuation, fee reuse, same-transaction mint, duplicate publication, linked-list mutation, and refund cases. These contexts exercise validator behavior on the Plutus VM; they are not evidence of submission on mainnet, ledger-wide transaction balancing, or execution under current mainnet protocol parameters. `aiken build` regenerates the blueprint; CI must reject blueprint drift.

`archive/cip68.ak` is retained as historical source and is outside the compiler's validator tree and product scope. The blueprint contains only Ask, Bid, and registry entry points. Lending and floor-pool validators remain abandoned.

Do not copy third-party validators. Foreign venue builders must fail closed unless a script hash, datum, and redeemer are pinned to a verified supported integration. New listings and bids always use Aggro.

## Unsigned registry operator workflow

Use `buildUnsignedRegistryTx` from `@aggro/tx/registry-build`. It shares the market builder's finite TTL and live protocol minimum checks and returns `{ cbor, hash }` for wallet review; it never signs or submits. The operator wallet supplies its change address and complete connected address set. Initialize and Publish require the service payment key; Update and Transfer require the current record owner; Claim requires the service payment key and a service-owned record.

1. Choose and recheck a real unspent UTxO held by the service wallet. Apply the Aiken blueprint offline with `pnpm contracts:release --network mainnet --seed HASH#INDEX --id mainnet-v1 --output packages/contracts/releases/mainnet.json`. Review and version that immutable public manifest, install it through the GKE release record and build the storefront against the same file. There is no default production seed and no registry seed environment variable. Go and the browser verify identical applied scripts, hashes and addresses.
2. Open `/operator/registry`, or build `operation: { action: "initialize" }`, inspect and sign through the operator wallet, and verify the resulting canonical root before publishing any collection. Initialization consumes the seed and mints only one root token.
3. Publish with `{ action: "publish", policyId, royaltyBps, metadataHash, predecessor: { txHash, index } }`. Metadata hash is exactly 32 bytes; royalty is 0–10000 bps. Choose the live root or collection immediately preceding the new policy in bytewise order. The builder validates its authenticated token and strict bounds and rejects duplicates, stale outrefs, or malformed links. It derives the new record's owner payment/stake from the configured service address.
4. Update with `{ action: "update", policyId, royaltyBps, metadataHash }`, or transfer/claim with `{ action: "transfer" | "claim", policyId, newOwnerAddress }`. The new owner must be a payment-key address on the selected network. Both payment and optional stake are persisted together, and the registry successor remains unchanged.

Registry predecessor selection should use the indexed sorted policy order plus a current on-chain outref. A publication changes that predecessor outref, and an owner's update can race with publication; refresh and rebuild after a spent-input response. The builder preserves the predecessor's value exactly, including a reference script, and checks the finished continuation and new token before returning CBOR. Registry records always use the canonical enterprise script address; `owner_stake` describes the royalty recipient and does not alter the registry address.

The operator regression tests serialize and decode unsigned transactions with a provider-boundary fixture. They cover token mints, seed possession, sorted insertion, successor preservation, owner authorization, stake transfer, fee tags, TTL, and a mutated finished continuation. Actual browser construction through Go validation and mocked wallet signatures is covered by cross-language tests. Live unsigned mainnet evaluation and operator-reviewed mainnet lifecycle confirmation remain deployment checks; evaluation does not establish ledger settlement.
