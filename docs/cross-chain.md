# Cardano layers

Aggro is a **Cardano-focused** NFT aggregator. Cardano is the only live L1 today. **Midnight** (Cardano’s privacy layer) and other Cardano layers are reserved for future support.

Account-model networks and non-Cardano UTXO chains (Bitcoin, Dogecoin, etc.) are out of product scope.

## Can a Cardano wallet operate Midnight?

**Not through CIP-30 alone.** When Aggro adds Midnight support it will need a **native connector** and indexer, the same way Cardano uses CIP-30 plus Kupo and Ogmios. Do not route Midnight spends through `window.cardano.signTx` until that port exists.

## Scale-out checklist

Do not add a chain to `LIVE_CHAINS` until all of these exist:

1. **`UtxoChainPort`** - parse addresses, `controlsPayment`, `sameAccount` (`packages/types/src/chain-port.ts`).
2. **Native connector** - `cip30` (Cardano), `native` (Midnight and future layers). Wire a connect drawer branch; do not list CIP-30 wallets for desks that are not live.
3. **Indexer** - Cardano indexing reads Kupo and Ogmios over HTTP. Midnight needs its own index when that network is available. Go jobs and catalog rows remain chain-scoped; catalog primary keys include the chain.
4. **Tx builders** - Evolution SDK is Cardano. Other layers get their own constructors behind `signConnectorFor` (`packages/tx/src/sign-port.ts`).
5. **Venue decoding** - Go `backend/internal/cardano` and `backend/registry/venues.json` own Cardano venue decoding. Other layers need their own backend boundary.

`listingAccess` uses Cardano CIP-30 identity while `chainCanUseCardanoWallet` is true. Midnight stays “soon” until its port is plugged in.

## Code map

| Seam                      | Where                                        |
| ------------------------- | -------------------------------------------- |
| `ChainId` / `LIVE_CHAINS` | `packages/types/src/chains.ts`               |
| Catalog ids           | `packages/types/src/catalog-id.ts`           |
| Entity URLs               | `packages/types/src/routes.ts`               |
| Connectors                | `packages/types/src/wallets.ts`              |
| Ports + drawer mode       | `packages/types/src/chain-port.ts`           |
| Sign routing              | `packages/tx/src/sign-port.ts`               |
| Venue adapters            | `backend/internal/cardano`, `backend/registry`       |
| Connect UI                | `apps/web/src/components/wallet-session.tsx` |
