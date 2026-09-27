import { Client, mainnet, preprod, preview } from "@evolution-sdk/evolution";
import { blockfrostBaseUrl, blockfrostProjectId, type NetworkId } from "./network.ts";

export type { NetworkId };
export { blockfrostBaseUrl };

export function evolutionChain(network: NetworkId) {
  if (network === "mainnet") return mainnet;
  if (network === "preprod") return preprod;
  return preview;
}

/** Cardano Evolution query client - Blockfrost only, no wallet keys in this process. */
export function makeBlockfrostClient(network: NetworkId, projectId: string) {
  return Client.make(evolutionChain(network)).withBlockfrost({
    baseUrl: blockfrostBaseUrl(network),
    projectId,
  });
}

export type ChainClient = ReturnType<typeof makeBlockfrostClient>;

function header(apiKey?: string): Record<string, string> | undefined {
  const key = apiKey?.trim();
  return key ? { "dmtr-api-key": key } : undefined;
}

/** Kupo + Ogmios (Demeter) when both URLs are set; otherwise Blockfrost. */
export function makeChainClient(network: NetworkId, env: NodeJS.ProcessEnv = process.env): ChainClient | null {
  const kupoUrl = env.KUPO_URL?.trim().replace(/\/+$/, "");
  const ogmiosUrl = env.OGMIOS_URL?.trim().replace(/\/+$/, "");
  if (kupoUrl && ogmiosUrl) {
    return Client.make(evolutionChain(network)).withKupmios({
      kupoUrl,
      ogmiosUrl,
      headers: {
        kupoHeader: header(env.KUPO_API_KEY),
        ogmiosHeader: header(env.OGMIOS_API_KEY),
      },
    }) as ChainClient;
  }
  const projectId = blockfrostProjectId(network, env);
  if (!projectId) return null;
  return makeBlockfrostClient(network, projectId);
}
