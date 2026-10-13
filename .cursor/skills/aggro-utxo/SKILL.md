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

Do not add a chain to `LIVE_CHAINS` until `UtxoChainPort`, a native connector, an indexer, and tx builders exist. See `docs/cross-chain.md`. Production Cardano indexing uses Go in GKE with managed Kupo/Ogmios ports; optional Blockfrost fallback credentials remain backend-only - [aggro-deploy](../aggro-deploy/SKILL.md).

`connectDrawerMode` → `cip30` | `chain-soon` | `native-soon`. Go Cardano decoding lives behind `backend/internal/cardano`; future layers need a separate boundary. `cip30CanSignIntent` gates submit.

Cardano identity (stake / CIP-30 payment set) stays in [aggro-wallets](../aggro-wallets/SKILL.md). Other layers implement `controlsPayment` / `sameAccount` on their own port.

## Change verification

- Trace a chain change through route parsing, entity-chain validation, chain
  availability, connector selection, signing ports, adapters, and badges. Find
  every caller of the changed chain contract before editing it.
- Verify Cardano behavior and the relevant reserved/unsupported-chain behavior;
  a reserved chain must fail clearly and must never silently fall back to
  Cardano signing. If a chain becomes live, verify the indexer and transaction
  path end to end before changing `LIVE_CHAINS`.
- Add regression tests for route mismatch, unsupported connector/signing, and
  any new live capability. Update [docs/cross-chain.md](../../../docs/cross-chain.md)
  or other affected architecture guidance when the supported workflow changes.
- Review wallet address and signing changes for identity confusion, incorrect
  network selection, accidental transaction submission, and sensitive data in
  logs. Run the scoped wallet/adapter tests and package checks described by the
  repository `AGENTS.md`.
