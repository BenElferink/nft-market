---
name: aggro-utxo
description: >-
  Cross-chain is UTXO-only (Cardano, Bitcoin, Dogecoin). CIP-30 cannot
  sign other chains. Use when changing ChainId, LIVE_CHAINS, wallet connectors,
  UtxoChainPort, sign ports, chain badges, or connect-drawer chain targeting.
---

# UTXO cross-chain

Reserved desks: Bitcoin, Dogecoin. Live: Cardano only (`LIVE_CHAINS`).

Collection / asset / wallet desks are `/collections/[chain]/[policy]`, `/asset/[chain]/[unit]`, `/wallet/[chain]/[address]` (`packages/types/src/routes.ts`). URL chain must match the entity or the page 404s.

CIP-30 (`window.cardano`, Weld) signs Cardano Ed25519 txs. Bitcoin/Dogecoin need `psbt` (BIP-174). Do not fall back to CIP-30 for those chains. A same-seed multi-chain wallet is still two connectors.

Do not add a chain to `LIVE_CHAINS` until `UtxoChainPort`, a native connector, an indexer, and tx builders exist. See `docs/cross-chain.md`. Production Cardano index is Blockfrost, not a self-hosted node — [aggro-deploy](../aggro-deploy/SKILL.md).

`connectDrawerMode` → `cip30` | `chain-soon` | `native-soon`. `adaptersForChain` returns Cardano venue adapters or null. `cip30CanSignIntent` gates submit.

Cardano identity (stake / CIP-30 payment set) stays in [aggro-wallets](../aggro-wallets/SKILL.md). Other chains implement `controlsPayment` / `sameAccount` on their own port.
