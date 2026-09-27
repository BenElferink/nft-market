import { LIVE_CHAINS, resolveChain, type ChainId } from "@aggro/types";
import { kupoConfig } from "./config.ts";

/** True when this desk has an indexer port ready to consume queue jobs. */
export function chainIndexerReady(chain: ChainId): boolean {
  if (resolveChain(chain) === "cardano") return Boolean(kupoConfig());
  return false;
}

export function readyIndexerChains(): ChainId[] {
  return LIVE_CHAINS.filter(chainIndexerReady);
}
