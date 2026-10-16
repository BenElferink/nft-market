// Loaded only when a wallet transaction starts. The SDK never enters SSR reads.
import { assertApprovedRelease } from "@aggro/tx/scripts";
import { buildUnsignedTx, type BuildWallet } from "@aggro/tx/build";
import { makePublicChainClient } from "@aggro/tx/public-provider";
import { readAppNetwork } from "@aggro/tx";
import type { TxIntent } from "@aggro/types";
import { publicAPI } from "./public-api";

export async function buildBrowserTransaction(input: { intent: TxIntent } & BuildWallet) {
  const network = readAppNetwork();
  const config = await publicAPI.publicConfig();
  if (config.network !== network) throw new Error("The public API belongs to a different Cardano network.");
  if (!config.tradingAvailable || !config.release) throw new Error("Aggro trading is unavailable until its contract release is initialized.");
  assertApprovedRelease(config.release, network);
  const client = makePublicChainClient(publicAPI, network);
  // This query independently verifies the provider's live network and checkpoint.
  await client.getProtocolParameters();
  return buildUnsignedTx({ intent: input.intent, wallet: input, client, network });
}

export async function buildBrowserRegistryTransaction(input: { operation: import("@aggro/api").components["schemas"]["RegistryOperation"]; feeQuote?: import("@aggro/tx").FeeQuote } & BuildWallet) {
  const network = readAppNetwork();
  const config = await publicAPI.publicConfig();
  if (config.network !== network || !config.release) throw new Error("An approved contract release must be installed before registry operations.");
  assertApprovedRelease(config.release, network);
  const client = makePublicChainClient(publicAPI, network);
  await client.getProtocolParameters();
  const wire = input.operation;
  const operation = wire.action === "publish" || wire.action === "update" ? { ...wire, royaltyBps: BigInt(wire.royaltyBps) } : wire;
  return (await import("@aggro/tx/registry-build")).buildUnsignedRegistryTx({ operation, wallet: input, client, network, feeQuote: input.feeQuote });
}
