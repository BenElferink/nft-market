import { APIError } from "@aggro/api";
import { publicAPI } from "./public-api";
import { releaseExpiredAcquisition } from "./holder-benefits";

export type PendingTransaction = { kind: "market" | "registry"; hash: string; wallet: string; request: unknown };
const keyFor = (wallet: string) => `aggro.pending.v1:${wallet}`;
export class ExpiredSubmissionError extends Error {
  constructor() { super("The signed transaction expired with all inputs still unspent. Review the action again before signing a replacement."); }
}
export function pendingTransaction(wallet: string): PendingTransaction | null {
  const raw = sessionStorage.getItem(keyFor(wallet));
  if (raw === null) return null;
  if (raw.length > 500_000) throw new Error("Pending transaction record exceeds its recovery limit.");
  const entry = JSON.parse(raw) as PendingTransaction;
  if (!entry || entry.wallet !== wallet || !/^[a-f0-9]{64}$/.test(entry.hash) || !["market", "registry"].includes(entry.kind) || !entry.request || typeof entry.request !== "object") throw new Error("Pending transaction record is invalid. Check its ledger status before another signature.");
  return entry;
}
export function rememberPending(entry: PendingTransaction) {
  const encoded = JSON.stringify(entry);
  if (encoded.length > 500_000) throw new Error("Signed transaction exceeds the local recovery limit. No submission was attempted.");
  try { sessionStorage.setItem(keyFor(entry.wallet), encoded); }
  catch { throw new Error("Signed transaction could not be saved for recovery. No submission was attempted."); }
}
export function forgetPending(wallet: string, hash: string) {
  // A delayed status response must not erase a newer transaction's recovery data.
  const current = pendingTransaction(wallet);
  if (current?.hash === hash) sessionStorage.removeItem(keyFor(wallet));
}
const lookupStatus = (hash: string) => publicAPI.transactionStatus({ path: { hash }, deadlineMs: 5000 });
const lookupRecovery = (entry: PendingTransaction) => {
  const request = entry.request as { cbor: string };
  return publicAPI.recoverTransaction({ path: { hash: entry.hash }, body: { cbor: request.cbor }, deadlineMs: 5000 });
};
export type RecoveryLookup = (entry: PendingTransaction) => Promise<{ txHash: string; expiredUnspent: boolean }>;
export async function pendingConfirmed(entry: PendingTransaction, status: (hash: string) => Promise<{ confirmed: boolean; txHash?: string }> = lookupStatus, recover: RecoveryLookup | undefined = status === lookupStatus ? lookupRecovery : undefined) {
  try {
    const observed = await status(entry.hash);
    if (observed.txHash !== undefined && observed.txHash !== entry.hash) return false;
    if (observed.confirmed) { forgetPending(entry.wallet, entry.hash); return true; }
    if (recover) {
      const result = await recover(entry);
      if (result.txHash === entry.hash && result.expiredUnspent) {
        forgetPending(entry.wallet, entry.hash);
        releaseExpiredAcquisition(entry.wallet, entry.hash);
        throw new ExpiredSubmissionError();
      }
    }
  } catch (error) {
    if (error instanceof ExpiredSubmissionError) throw error;
    // Neither a failed lookup nor an unconfirmed index entry establishes absence.
  }
  return false;
}
/** Explicit retry sends the saved body and witnesses. Never call a builder or
 * wallet here, and keep recovery data until ledger confirmation/expiry proof. */
export async function retryPending(entry: PendingTransaction) {
  const result = entry.kind === "market"
    ? await publicAPI.submitTransaction({ body: entry.request as Parameters<typeof publicAPI.submitTransaction>[0]["body"], deadlineMs: 35000 })
    : await publicAPI.submitRegistry({ body: entry.request as Parameters<typeof publicAPI.submitRegistry>[0]["body"], deadlineMs: 35000 });
  if (result.txHash !== entry.hash) throw new Error("Retried transaction body hash changed. Keep checking the original hash.");
  return `Signed transaction resent (${entry.hash}). Waiting for ledger confirmation.`;
}
export function definitiveRejection(error: unknown) { return error instanceof APIError && [400, 401, 403, 404, 409, 422].includes(error.status); }
export function pendingMessage(hash: string) { return `Signed transaction pending (${hash}). Checking ledger status; do not sign a replacement.`; }
