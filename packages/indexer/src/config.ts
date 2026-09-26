import { aggroWatchAddresses } from "@aggro/tx/scripts";
import { blockfrostBaseUrl, blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import { defaultWatchAddresses } from "@aggro/types";
import type { BlockfrostConfig } from "./blockfrost.ts";

export function indexerConfig(): BlockfrostConfig | null {
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const projectId = blockfrostProjectId(network);
  if (!projectId) return null;
  const extra = [
    ...aggroWatchAddresses(network),
    ...(process.env.MARKET_ADDRESSES ?? "")
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean),
  ];
  return {
    projectId,
    baseUrl: blockfrostBaseUrl(network),
    extraAddresses: extra,
  };
}

export function watchAddresses(cfg: BlockfrostConfig): string[] {
  return defaultWatchAddresses(cfg.extraAddresses);
}
