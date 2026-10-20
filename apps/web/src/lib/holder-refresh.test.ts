import { afterEach, expect, it, vi } from "vitest";
import type { WalletSession } from "@/components/wallet-session";
const api = vi.hoisted(() => ({ status: vi.fn(), recover: vi.fn() }));
vi.mock("./public-api", () => ({ publicAPI: { transactionStatus: api.status, recoverTransaction: api.recover } }));
import { pendingConfirmed, rememberPending } from "./pending-transaction";
import { clearHolderBenefits, ensureFreshHolderDiscovery, holderAcquisitionPending, holderWalletFields, refreshWalletBenefits, saveHolderHints, skipHolderBenefits, watchWalletBenefits } from "./holder-benefits";
const row = (index: number) => ({ outRef: { txHash: "aa".repeat(32), index }, unit: "bb".repeat(28) + "01", address: "addr1held" });
const wallet = (discoverHolderHints?: WalletSession["discoverHolderHints"]) => ({ address: "addr1refresh", stakeAddress: "stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7", networkId: 1, discoverHolderHints } as WalletSession);
afterEach(() => { clearHolderBenefits(); vi.useRealTimers(); vi.clearAllMocks(); });
it("replaces spent hints on the next quote read and coalesces concurrent summary discovery", async () => {
  let resolve!: (rows: ReturnType<typeof row>[]) => void;
  const discover = vi.fn(() => new Promise<ReturnType<typeof row>[]>(done => { resolve = done; }));
  const session = wallet(discover); saveHolderHints(session, [row(0)]); refreshWalletBenefits(session);
  const first = ensureFreshHolderDiscovery(session), second = ensureFreshHolderDiscovery(session);
  expect(discover).toHaveBeenCalledTimes(1); resolve([row(1)]); await Promise.all([first, second]);
  expect(holderWalletFields(session)).toEqual({ holderHints: [{ outRef: row(1).outRef, unit: row(1).unit }] });
});
it("retains a discovery failure until explicit retry or holder opt-out", async () => {
  const discover = vi.fn().mockRejectedValueOnce(new Error("Wallet response unavailable")).mockResolvedValue([row(1)]);
  const session = wallet(discover); saveHolderHints(session, [row(0)]); refreshWalletBenefits(session);
  await expect(ensureFreshHolderDiscovery(session)).rejects.toThrow("Wallet response unavailable");
  await expect(ensureFreshHolderDiscovery(session)).rejects.toThrow("Wallet response unavailable"); expect(discover).toHaveBeenCalledTimes(1);
  refreshWalletBenefits(session); await ensureFreshHolderDiscovery(session); expect(discover).toHaveBeenCalledTimes(2);
  skipHolderBenefits(session); refreshWalletBenefits(session); await ensureFreshHolderDiscovery(session);
  expect(holderWalletFields(session)).toEqual({ holderOptOut: true }); expect(discover).toHaveBeenCalledTimes(2);
});
it("cancels a shared wallet call only after its last reader leaves and ignores late results", async () => {
  let resolve!: (rows: ReturnType<typeof row>[]) => void; let source!: AbortSignal;
  const session = wallet(signal => { source = signal!; return new Promise(done => { resolve = done; }); });
  const a = new AbortController(), b = new AbortController();
  const first = ensureFreshHolderDiscovery(session, a.signal), second = ensureFreshHolderDiscovery(session, b.signal);
  const rejectedA = expect(first).rejects.toMatchObject({ name: "AbortError" });
  const rejectedB = expect(second).rejects.toMatchObject({ name: "AbortError" });
  a.abort(); expect(source.aborted).toBe(false); b.abort(); expect(source.aborted).toBe(true);
  resolve([row(1)]); await Promise.all([rejectedA, rejectedB]); expect(holderWalletFields(session)).toEqual({});
});
it("bounds a hung CIP-30 call and never silently falls through to empty hints", async () => {
  vi.useFakeTimers(); const session = wallet(() => new Promise(() => {}));
  const discovery = ensureFreshHolderDiscovery(session); const rejected = expect(discovery).rejects.toThrow("timed out");
  await vi.advanceTimersByTimeAsync(10_001); await rejected;
  await expect(ensureFreshHolderDiscovery(session)).rejects.toThrow("timed out");
});
it("observes the exact successful submission hash and discovers the first acquisition only after confirmation", async () => {
  vi.useFakeTimers(); const discover = vi.fn().mockResolvedValue([row(1)]), session = wallet(discover), hash = "cc".repeat(32), policy = "bb".repeat(28);
  api.status.mockResolvedValueOnce({ confirmed: false, txHash: hash }).mockResolvedValueOnce({ confirmed: true, txHash: hash });
  watchWalletBenefits(session, hash, [policy]); await Promise.resolve(); await Promise.resolve();
  expect(holderAcquisitionPending(session, policy)).toBe(true); expect(discover).not.toHaveBeenCalled();
  expect(api.status).toHaveBeenCalledWith({ path: { hash }, signal: expect.any(AbortSignal), deadlineMs: 5000 });
  await vi.advanceTimersByTimeAsync(5000);
  expect(discover).toHaveBeenCalledTimes(1); expect(holderAcquisitionPending(session, policy)).toBe(false);
  expect(holderWalletFields(session)).toEqual({ holderHints: [{ outRef: row(1).outRef, unit: row(1).unit }] });
});
it("releases only the authenticated expired body's acquisition observer", async () => {
  const session = wallet(vi.fn().mockResolvedValue([]));
  const hash = "cc".repeat(32), other = "dd".repeat(32);
  api.status.mockResolvedValue({ confirmed: false, txHash: hash });
  api.recover.mockResolvedValue({ txHash: hash, expiredUnspent: true });
  watchWalletBenefits(session, hash, ["bb".repeat(28)]);
  watchWalletBenefits(session, other, ["ee".repeat(28)]);
  const entry = { kind: "market" as const, wallet: session.address!, hash, request: { cbor: "00" } };
  rememberPending(entry);
  await expect(pendingConfirmed(entry)).rejects.toThrow("expired with all inputs still unspent");
  expect(holderAcquisitionPending(session, "bb".repeat(28))).toBe(false);
  expect(holderAcquisitionPending(session, "ee".repeat(28))).toBe(true);
  expect(sessionStorage.getItem(`aggro.pending.v1:${session.address}`)).toBeNull();
});
it("wallet cancellation stops confirmation refresh and base-only wallets remain usable", async () => {
  let resolve!: (value: { confirmed: boolean }) => void; api.status.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  const discover = vi.fn().mockResolvedValue([row(1)]), session = wallet(discover);
  watchWalletBenefits(session, "cc".repeat(32)); clearHolderBenefits(); resolve({ confirmed: true });
  await Promise.resolve(); await Promise.resolve(); expect(discover).not.toHaveBeenCalled(); expect(holderWalletFields(session)).toEqual({});
  await expect(ensureFreshHolderDiscovery(wallet())).resolves.toBeUndefined();
  refreshWalletBenefits(wallet()); await expect(ensureFreshHolderDiscovery(wallet())).rejects.toThrow("Reconnect");
});

it("a substituted confirmation hash cannot refresh acquisition hints", async () => {
  vi.useFakeTimers(); const discover = vi.fn().mockResolvedValue([row(1)]), session = wallet(discover);
  api.status.mockResolvedValue({ confirmed: true, txHash: "dd".repeat(32) });
  watchWalletBenefits(session, "cc".repeat(32)); await vi.advanceTimersByTimeAsync(5000);
  expect(discover).not.toHaveBeenCalled();
});

it("never discovers payment-only holdings, even with stale hints and repeated reads", async () => {
  const discover = vi.fn().mockRejectedValue(new Error("Wallet discovery must not run"));
  const session = {...wallet(discover),stakeAddress:null};
  saveHolderHints(session,[row(0)]); refreshWalletBenefits(session);
  await expect(ensureFreshHolderDiscovery(session)).resolves.toBeUndefined();
  await expect(ensureFreshHolderDiscovery(session)).resolves.toBeUndefined();
  expect(discover).not.toHaveBeenCalled(); expect(holderWalletFields(session)).toEqual({});
});
