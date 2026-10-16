import { readAppNetwork } from "@aggro/tx";
import type { WalletSession } from "@/components/wallet-session";
const loyaltyKey = (session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) => JSON.stringify([readAppNetwork(), session.networkId, session.address, session.stakeAddress]);

export const BAD_FOX_POLICY = "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164";
export type HolderHint = { outRef: { txHash: string; index: number }; unit: string; address?: string };
// Hints never establish ownership: the server resolves outputs and verifies control anew.
const hints = new Map<string, { hints: HolderHint[]; expires: number; optedOut?: boolean }>();
export const BENEFITS_CHANGED = "aggro-benefits-changed";
export function holderWalletFields(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  const found = hints.get(loyaltyKey(session));
  return found?.optedOut ? { holderOptOut: true } : found ? { holderHints: found.hints.map(({ outRef, unit }) => ({ outRef, unit })) } : {};
}
export function saveHolderHints(session: WalletSession, rows: HolderHint[]) {
  hints.set(loyaltyKey(session), { hints: rows, expires: Date.now() + 60_000 });
}
export function skipHolderBenefits(session: WalletSession) {
  hints.set(loyaltyKey(session), { hints: [], expires: 0, optedOut: true });
  window.dispatchEvent(new Event(BENEFITS_CHANGED));
}
export function clearHolderBenefits() { hints.clear(); }
export function refreshWalletBenefits() {
  hints.clear();
  window.dispatchEvent(new Event(BENEFITS_CHANGED));
}

export function requireFreshHolderDiscovery(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  const found = hints.get(loyaltyKey(session));
  if (found && !found.optedOut && found.expires <= Date.now()) throw new Error("Holder discovery expired. Verify holdings again or explicitly continue without the holder benefit at your loyalty fee.");
}
