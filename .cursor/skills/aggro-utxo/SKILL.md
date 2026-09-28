---
name: aggro-utxo
description: >-
  Aggro is Cardano-focused (Cardano live, Midnight reserved). CIP-30 cannot
  sign other layers. Use when changing ChainId, LIVE_CHAINS, wallet connectors,
  UtxoChainPort, sign ports, chain badges, or connect-drawer chain targeting.
---

# Cardano layers

Live: Cardano only (`LIVE_CHAINS`). Reserved: Midnight and future Cardano layers.

Collection / asset / wallet desks are `/collections/[chain]/[policy]`, `/asset/[chain]/[unit]`, `/wallet/[chain]/[address]` (`packages/types/src/routes.ts`). URL chain must match the entity or the page 404s.

CIP-30 (`window.cardano`, Weld) signs Cardano Ed25519 txs. Midnight and other layers need native connectors when live. Do not fall back to CIP-30 for those desks.

Do not add a chain to `LIVE_CHAINS` until `UtxoChainPort`, a native connector, an indexer, and tx builders exist. See `docs/cross-chain.md`. Production Cardano index is Blockfrost, not a self-hosted node - [aggro-deploy](../aggro-deploy/SKILL.md).

`connectDrawerMode` → `cip30` | `chain-soon` | `native-soon`. `adaptersForChain` returns Cardano venue adapters or null. `cip30CanSignIntent` gates submit.

Cardano identity (stake / CIP-30 payment set) stays in [aggro-wallets](../aggro-wallets/SKILL.md). Other layers implement `controlsPayment` / `sameAccount` on their own port.
