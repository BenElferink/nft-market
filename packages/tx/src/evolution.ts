import { Client, mainnet, preprod, preview } from "@evolution-sdk/evolution";
import { blockfrostBaseUrl, type NetworkId } from "./network.ts";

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
