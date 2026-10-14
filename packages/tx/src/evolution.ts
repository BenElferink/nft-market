import { mainnet, preprod, preview } from "@evolution-sdk/evolution";
import type { NetworkId } from "./network.ts";
export type { NetworkId };
export type ChainClient = import("./public-provider.ts").PublicChainClient;
export function evolutionChain(network: NetworkId) { return network === "mainnet" ? mainnet : network === "preprod" ? preprod : preview; }
