# Cross-chain (UTXO only)

Aggro desks **UTXO-model chains** only: Cardano (live), Bitcoin, Dogecoin (reserved). Account-model networks are out of product scope.

## Can a Cardano wallet operate the other chains?

**Not through CIP-30.** `window.cardano.signTx` signs Cardano CBOR with **Ed25519** payment keys. Bitcoin and Dogecoin spend **secp256k1** keys, with different address encodings and serializers (PSBT). CIP-30 has no `signPsbt`.

A wallet vendor may derive CIP-1852 and BIP-84 from one mnemonic. That product still exposes **two** browser APIs. Aggro must not route a Bitcoin spend through Weld.

Hashed-timelock atomic swaps between UTXO chains are a later protocol concern. They still need a native signer on each side.

## Scale-out checklist

Do not add a chain to `LIVE_CHAINS` until all of these exist:

1. **`UtxoChainPort`** - parse addresses, `controlsPayment`, `sameAccount` (`packages/types/src/chain-port.ts`). Cardano stake keys are not Bitcoin xpubs.
2. **Native connector** - `cip30` (Cardano), `psbt` (Bitcoin / Dogecoin). Wire a connect drawer branch; do not list CIP-30 wallets for the other desks.
3. **Indexer** - Cardano is Kupo/Blockfrost HTTP (no self-hosted node on the default path). Bitcoin/Dogecoin need an Electrs/Esplora-style UTXO index. Do not add a chain to `LIVE_CHAINS` until that port exists. Cron/queues/Firestore are already **chain-scoped** (`start` jobs carry `chain`, docs are `{chain}:{id}`, index state is `{chain}-run|cursor|home`) so a second desk does not rewrite Cardano data. See `docs/deploy.md`.
4. **Tx builders** - Evolution SDK is Cardano. Other chains get their own constructors behind `signConnectorFor` (`packages/tx/src/sign-port.ts`).
5. **Venue adapters** - `adaptersForChain("cardano")` is the Plutus script map. Other chains register a separate decoder map.

`listingAccess` uses Cardano CIP-30 identity only while `chainCanUseCardanoWallet` is true. Other live desks stay “soon” until their port is plugged in.

## Code map

| Seam                      | Where                                         |
| ------------------------- | --------------------------------------------- | ----- | ------------------ |
| `ChainId` / `LIVE_CHAINS` | `packages/types/src/chains.ts`                |
| Catalog doc ids           | `packages/types/src/catalog-id.ts`            |
| Entity URLs               | `packages/types/src/routes.ts` (`/collections | asset | wallet/[chain]/…`) |
| Connectors                | `packages/types/src/wallets.ts`               |
| Ports + drawer mode       | `packages/types/src/chain-port.ts`            |
| Sign routing              | `packages/tx/src/sign-port.ts`                |
| Venue adapters            | `packages/adapters` `adaptersForChain`        |
| Connect UI                | `apps/web/src/components/wallet-session.tsx`  |
