import type { ChainId, TxIntent, WalletConnector } from "@aggro/types";
import {
  CONNECTOR_FOR_CHAIN,
  chainCanUseCardanoWallet,
  resolveChain,
} from "@aggro/types";

/**
 * Which browser API signs this intent. CIP-30 is Cardano only.
 *
 * Midnight and other Cardano layers will use native connectors when live.
 */
export function signConnectorFor(chain: ChainId | undefined): WalletConnector {
  return CONNECTOR_FOR_CHAIN[resolveChain(chain)];
}

export function cip30CanSignIntent(intent: Pick<TxIntent, "chain">): boolean {
  return chainCanUseCardanoWallet(resolveChain(intent.chain));
}
