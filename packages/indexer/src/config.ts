import { aggroWatchAddresses } from "@aggro/tx/scripts";
import { blockfrostBaseUrl, blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import { defaultWatchAddresses } from "@aggro/types";
import type { BlockfrostConfig } from "./blockfrost.ts";
import { kupoConfig as readKupoConfig, type KupoConfig } from "./kupo.ts";

/** Indexer pods set NODE_ENV=production and do not run inside a Next build. */
export function assertIndexerNetwork(): void {
  if (process.env.NODE_ENV !== "production") return;
  const raw = process.env.NEXT_PUBLIC_NETWORK;
  if (raw === "mainnet" || raw === "preprod" || raw === "preview") return;
  throw new Error("Set NEXT_PUBLIC_NETWORK to mainnet, preprod, or preview before boot.");
}

export function extraWatchAddresses(): string[] {
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  return aggroWatchAddresses(network);
}

export function indexerConfig(): BlockfrostConfig | null {
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const projectId = blockfrostProjectId(network);
  if (!projectId) return null;
  return {
    projectId,
    baseUrl: blockfrostBaseUrl(network),
    extraAddresses: extraWatchAddresses(),
  };
}

export function watchAddresses(cfg: BlockfrostConfig): string[] {
  return defaultWatchAddresses(cfg.extraAddresses);
}

export function marketWatchAddresses(): string[] {
  return defaultWatchAddresses(extraWatchAddresses());
}

export function kupoConfig(env: NodeJS.ProcessEnv = process.env): KupoConfig | null {
  return readKupoConfig(env);
}
