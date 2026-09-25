import type { ChainId, TxIntent, WalletConnector } from "@aggro/types";
import {
  CONNECTOR_FOR_CHAIN,
  chainCanUseCardanoWallet,
  resolveChain,
} from "@aggro/types";

/**
 * Which browser API signs this intent. CIP-30 is Cardano only.
 *
 * Bitcoin / Dogecoin: BIP-174 PSBT (and BIP-322 for proofs).
 *
 * A Cardano wallet that also holds BIP-84 keys is still two connectors, not
 * `window.cardano.signTx` on a PSBT.
 */
export function signConnectorFor(chain: ChainId | undefined): WalletConnector {
  return CONNECTOR_FOR_CHAIN[resolveChain(chain)];
}

export function cip30CanSignIntent(intent: Pick<TxIntent, "chain">): boolean {
  return chainCanUseCardanoWallet(resolveChain(intent.chain));
}
