import type { components, Validation } from "@aggro/api";
import { inferWalletNetwork, readAppNetwork, walletNetworkError, type Cip30NetworkId } from "@aggro/tx";
import { publicAPI } from "./public-api";
import { pendingTransaction, rememberPending, forgetPending, pendingConfirmed, definitiveRejection, type RecoveryLookup } from "./pending-transaction";

type Request = components["schemas"]["RegistryRequest"];
export async function submitRegistryTransaction(input: {
  request: Request;
  reviewedServiceLovelace?: string;
  address: string | null;
  addresses: string[];
  networkId: Cip30NetworkId | null;
  signTx: (cbor: string, partial: boolean) => Promise<string>;
  validate?: (request: Request) => Promise<Validation>;
  submit?: (request: Request) => Promise<{ txHash: string; pending?: boolean }>;
  transactionStatus?: (hash: string) => Promise<{ confirmed: boolean }>;
  recoverPending?: RecoveryLookup;
}) {
  const { request } = input;
  const mismatch = walletNetworkError(inferWalletNetwork(input.address, input.networkId), readAppNetwork());
  if (mismatch) throw new Error(mismatch);
  if (!input.address || request.wallet.changeAddress !== input.address || (request.wallet.addresses ?? [request.wallet.changeAddress]).some(address => !input.addresses.includes(address))) throw new Error("The wallet changed. Rebuild and review again.");
  if (!/^[a-f0-9]{64}$/.test(request.bodyHash ?? "") || request.witnesses) throw new Error("An unsigned transaction with its browser body hash is required.");
  const pending = pendingTransaction(input.address);
  if (pending) {
    if (await pendingConfirmed(pending,input.transactionStatus,input.recoverPending)) {
      if (pending.kind==="registry" && pending.hash===request.bodyHash) return {txHash:pending.hash};
      throw new Error("Previous transaction confirmed. Rebuild and review this operation.");
    }
    return {txHash:pending.hash,pending:true};
  }
  const validated = await (input.validate ?? (body => publicAPI.validateRegistry({ body })))(request);
  const feeValid = request.operation.action === "initialize" ? validated.confirmation.serviceLovelace === "0" : Boolean(request.feeQuoteId) && Boolean(input.reviewedServiceLovelace) && validated.confirmation.serviceLovelace === input.reviewedServiceLovelace;
  if (validated.bodyHash !== request.bodyHash || !validated.requiredKeys.length || !/^[0-9]+$/.test(validated.expiresAtSlot) || !feeValid) throw new Error("Registry validation differs from the reviewed browser transaction.");
  const witnesses = await input.signTx(request.cbor, true);
  const signed = {...request,witnesses};
  const entry = {kind:"registry" as const, hash:request.bodyHash!,wallet:input.address,request:signed};
  rememberPending(entry);
  let result: {txHash:string;pending?:boolean};
  try { result = await (input.submit ?? (body => publicAPI.submitRegistry({ body, deadlineMs:35000 })))(signed); }
  catch(error) {
    if (definitiveRejection(error)) {forgetPending(input.address,entry.hash);throw error;}
    return {txHash:entry.hash,pending:!await pendingConfirmed(entry,input.transactionStatus,input.recoverPending)};
  }
  if (result.txHash !== request.bodyHash) throw new Error("Submitted registry transaction body hash changed.");
  if (result.pending && !await pendingConfirmed(entry,input.transactionStatus,input.recoverPending)) return {txHash:entry.hash,pending:true};
  forgetPending(input.address,entry.hash);
  return result;
}
