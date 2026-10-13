import type { components, Validation } from "@aggro/api";
import { inferWalletNetwork, readAppNetwork, walletNetworkError, type Cip30NetworkId } from "@aggro/tx";
import { publicAPI } from "./public-api";

type Request = components["schemas"]["RegistryRequest"];
export async function submitRegistryTransaction(input: {
  request: Request;
  address: string | null;
  addresses: string[];
  networkId: Cip30NetworkId | null;
  signTx: (cbor: string, partial: boolean) => Promise<string>;
  validate?: (request: Request) => Promise<Validation>;
  submit?: (request: Request) => Promise<{ txHash: string }>;
}) {
  const { request } = input;
  const mismatch = walletNetworkError(inferWalletNetwork(input.address, input.networkId), readAppNetwork());
  if (mismatch) throw new Error(mismatch);
  if (!input.address || request.wallet.changeAddress !== input.address || (request.wallet.addresses ?? [request.wallet.changeAddress]).some(address => !input.addresses.includes(address))) throw new Error("The wallet changed. Rebuild and review again.");
  if (!/^[a-f0-9]{64}$/.test(request.bodyHash ?? "") || request.witnesses) throw new Error("An unsigned transaction with its browser body hash is required.");
  const validated = await (input.validate ?? (body => publicAPI.validateRegistry({ body })))(request);
  const expectedFee = request.operation.action === "initialize" ? "0" : "2000000";
  if (validated.bodyHash !== request.bodyHash || !validated.requiredKeys.length || !/^[0-9]+$/.test(validated.expiresAtSlot) || validated.confirmation.serviceLovelace !== expectedFee) throw new Error("Registry validation differs from the reviewed browser transaction.");
  const witnesses = await input.signTx(request.cbor, true);
  const result = await (input.submit ?? (body => publicAPI.submitRegistry({ body })))({ ...request, witnesses });
  if (result.txHash !== request.bodyHash) throw new Error("Submitted registry transaction body hash changed.");
  return result;
}
