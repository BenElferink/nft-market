import { aggroWatchAddresses } from "@aggro/tx/scripts";
import { blockfrostBaseUrl, blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import { indexOnce } from "./blockfrost.ts";
import { loadCatalog } from "./store.ts";

export async function runIndexer(): Promise<
  { scanned: number; listings: number } | { skipped: true }
> {
  // Cardano Blockfrost today. Other UTXO chains need their own node/indexer
  // behind `UtxoChainPort` - do not point this worker at a non-Cardano API.
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const projectId = blockfrostProjectId(network);
  if (!projectId) {
    return { skipped: true };
  }
  await loadCatalog();
  const extra = [
    ...aggroWatchAddresses(network),
    ...(process.env.MARKET_ADDRESSES ?? "")
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean),
  ];
  return indexOnce({
    projectId,
    baseUrl: blockfrostBaseUrl(network),
    extraAddresses: extra,
  });
}
