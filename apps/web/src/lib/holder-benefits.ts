import { readAppNetwork } from "@aggro/tx";
import type { WalletSession } from "@/components/wallet-session";
import { publicAPI } from "./public-api";
const loyaltyKey = (session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) => JSON.stringify([readAppNetwork(), session.networkId, session.address, session.stakeAddress]);

export const BAD_FOX_POLICY = "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164";
export type HolderHint = { outRef: { txHash: string; index: number }; unit: string; address?: string };
type Discovery = { hints: HolderHint[]; expires: number; optedOut?: boolean; error?: string; request?: Promise<void>; controller?: AbortController; consumers?: number };
// Discovery is a bounded wallet hint, never proof of ownership or payment control.
const hints = new Map<string, Discovery>();
const confirmations = new Map<string, { controller: AbortController; policies: string[]; wallet: string | null }>();
export const BENEFITS_CHANGED = "aggro-benefits-changed";
const changed = () => window.dispatchEvent(new Event(BENEFITS_CHANGED));
export function holderWalletFields(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  const found = hints.get(loyaltyKey(session));
  return found?.optedOut ? { holderOptOut: true } : session.stakeAddress && found && (found.expires > 0 || found.hints.length) ? { holderHints: found.hints.map(({ outRef, unit }) => ({ outRef, unit })) } : {};
}
export function discardHolderHints(session: WalletSession) { const key = loyaltyKey(session); hints.get(key)?.controller?.abort(); hints.delete(key); }
export function discoveredHolderHints(session: WalletSession): HolderHint[] { return hints.get(loyaltyKey(session))?.hints ?? []; }
export function saveHolderHints(session: WalletSession, rows: HolderHint[]) {
  const key = loyaltyKey(session);
  hints.get(key)?.controller?.abort();
  hints.set(key, { hints: rows, expires: Date.now() + 60_000 });
}
export function skipHolderBenefits(session: WalletSession) {
  const key = loyaltyKey(session);
  hints.get(key)?.controller?.abort();
  hints.set(key, { hints: [], expires: 0, optedOut: true });
  changed();
}
export function clearHolderBenefits() {
  for (const entry of hints.values()) entry.controller?.abort();
  for (const entry of confirmations.values()) entry.controller.abort();
  hints.clear(); confirmations.clear();
}
/** A confirmed action changes outrefs, but must never turn verified discovery into absent hints. */
export function refreshWalletBenefits(session: WalletSession, notify = true) {
  const key = loyaltyKey(session), previous = hints.get(key);
  if (!previous?.optedOut) {
    previous?.controller?.abort();
    hints.set(key, { hints: previous?.hints ?? [], expires: 0 });
  }
  if (notify) changed();
}
export function requireFreshHolderDiscovery(session: Pick<WalletSession, "address" | "stakeAddress" | "networkId">) {
  if (!session.stakeAddress) return;
  const found = hints.get(loyaltyKey(session));
  if (found && !found.optedOut && (found.error || found.expires <= Date.now())) throw new Error(found.error ?? "Holder discovery expired. Verify holdings again or explicitly continue without the holder benefit at your loyalty fee.");
}
/** Coalesce summary/quote reads. Cancelling the last reader also cancels the shared discovery. */
export async function ensureFreshHolderDiscovery(session: WalletSession, signal?: AbortSignal) {
  if (signal?.aborted) throw new DOMException("Holder verification cancelled.", "AbortError");
  // Payment identities keep loyalty pricing, but cannot qualify for holder savings.
  if (!session.stakeAddress) return;
  const key = loyaltyKey(session);
  let found = hints.get(key);
  if (found?.optedOut || found && found.expires > Date.now()) return;
  if (found?.error) throw new Error(found.error);
  if (!found?.request) {
    if (!session.discoverHolderHints && !found) return;
    if (!session.discoverHolderHints) throw new Error("Reconnect your wallet to discover holdings, or continue without the holder benefit.");
    const controller = new AbortController();
    const entry: Discovery = { hints: found?.hints ?? [], expires: 0, controller, consumers: 0 };
    hints.set(key, entry); found = entry;
    entry.request = (async () => {
      let timeout: ReturnType<typeof setTimeout> | undefined;
      let abort: (() => void) | undefined;
      try {
        const cancelled = new Promise<never>((_, reject) => {
          abort = () => reject(controller.signal.reason ?? new DOMException("Holder verification cancelled.", "AbortError"));
          controller.signal.addEventListener("abort", abort, { once: true });
          timeout = setTimeout(() => controller.abort(new Error("Wallet discovery timed out. Retry verification or continue without the holder benefit.")), 10_000);
        });
        const rows = await Promise.race([session.discoverHolderHints!(controller.signal), cancelled]);
        if (controller.signal.aborted || hints.get(key) !== entry) throw new DOMException("Holder verification cancelled.", "AbortError");
        entry.hints = rows; entry.expires = Date.now() + 60_000;
      } catch (cause) {
        if (hints.get(key) === entry && !(cause instanceof DOMException && cause.name === "AbortError")) {
          entry.error = `Couldn't verify holdings. ${cause instanceof Error ? cause.message : "Retry or continue without the holder benefit."}`;
          throw new Error(entry.error);
        }
        throw cause;
      } finally {
        clearTimeout(timeout);
        if (abort) controller.signal.removeEventListener("abort", abort);
        entry.request = undefined; entry.controller = undefined;
      }
    })();
  }
  const entry = found;
  entry.consumers = (entry.consumers ?? 0) + 1;
  let released = false;
  const release = () => {
    if (released) return;
    released = true;
    entry.consumers = (entry.consumers ?? 1) - 1;
    if (!entry.consumers && entry.request) entry.controller?.abort(new DOMException("Holder verification cancelled.", "AbortError"));
  };
  try {
    await new Promise<void>((resolve, reject) => {
      const abort = () => { cleanup(); release(); reject(new DOMException("Holder verification cancelled.", "AbortError")); };
      const cleanup = () => signal?.removeEventListener("abort", abort);
      signal?.addEventListener("abort", abort, { once: true });
      entry.request!.then(() => { cleanup(); resolve(); }, error => { cleanup(); reject(error); });
    });
  } finally {
    release();
  }
}
/** Observe the exact submitted body, including successful submissions awaiting confirmation.
 * No builder or signing API is used by this observer. Wallet changes abort it. */
export function holderAcquisitionPending(session: WalletSession, policy: string) {
  const prefix = `${loyaltyKey(session)}:`;
  return [...confirmations].some(([key, entry]) => key.startsWith(prefix) && entry.policies.includes(policy));
}
/** Authenticated expiry releases only this body's acquisition observation. */
export function releaseExpiredAcquisition(wallet: string, hash: string) {
  let released = false;
  for (const [id, entry] of confirmations) {
    if (entry.wallet !== wallet || !id.endsWith(`:${hash}`)) continue;
    entry.controller.abort();
    confirmations.delete(id);
    released = true;
  }
  if (released) changed();
}
export function watchWalletBenefits(session: WalletSession, hash: string, policies: string[] = []) {
  if (!/^[a-f0-9]{64}$/.test(hash)) return;
  const key = loyaltyKey(session), id = `${key}:${hash}`;
  if (confirmations.has(id)) return;
  const controller = new AbortController(); confirmations.set(id, { controller, policies, wallet: session.address });
  refreshWalletBenefits(session);
  void (async () => {
    try {
      // Ten minutes bounds the observer; manual fee refresh still discovers later arrivals.
      const deadline = Date.now() + 10 * 60_000;
      for (let attempt = 0; attempt < 120 && Date.now() < deadline && !controller.signal.aborted; attempt++) {
        try {
          const status = await publicAPI.transactionStatus({ path: { hash }, signal: controller.signal, deadlineMs: 5000 });
          if (status.txHash === hash && status.confirmed && !controller.signal.aborted) {
            refreshWalletBenefits(session);
            try { await ensureFreshHolderDiscovery(session, controller.signal); } catch { /* Stored failure blocks quotes until explicit retry/opt-out. */ }
            if (!controller.signal.aborted) changed();
            return;
          }
        } catch { if (controller.signal.aborted) return; }
        await new Promise<void>(resolve => {
          const abort = () => { clearTimeout(timer); resolve(); };
          const timer = setTimeout(() => { controller.signal.removeEventListener("abort", abort); resolve(); }, 5000);
          controller.signal.addEventListener("abort", abort, { once: true });
        });
      }
    } finally { if (confirmations.get(id)?.controller === controller) { confirmations.delete(id); if (!controller.signal.aborted) changed(); } }
  })();
}
