import { afterEach, expect, it, vi } from "vitest";
import { cleanup, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import type { Offer, TxIntent } from "@aggro/types";
import { MockWalletSession } from "@/components/wallet-session";
import { publicAPI } from "./public-api";
import { useFeeQuote } from "./use-fee-quote";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";

afterEach(() => { cleanup(); vi.restoreAllMocks(); });
const offer: Offer = { id: "external-offer", venue: "jamonbread", utxo: { txHash: "ab".repeat(32), index: 0 }, kind: "collection", policyId: "cd".repeat(28), amountLovelace: "100000000", offeror: "addr_offeror" };
const draft: TxIntent = { kind: "accept-offer", venue: "jamonbread", description: "Accept collection offer", aggroService: false, payouts: [], notes: [], build: { action: "accept-offer", offer, assetUnit: "cd".repeat(28) + "01" } };
function wrapper({ children }: PropsWithChildren) { return <MockWalletSession address="addr_buyer" chain="cardano" networkId={1}>{children}</MockWalletSession>; }

it("requests a wallet before presenting foreign settlement as current", () => {
  const prepare = vi.spyOn(publicAPI, "prepareTransaction");
  function guest({ children }: PropsWithChildren) { return <MockWalletSession address={null} chain={null}>{children}</MockWalletSession>; }
  const { result } = renderHook(() => useFeeQuote(draft, true), { wrapper: guest });
  expect(result.current.needsWallet).toBe(true);
  expect(result.current.loading).toBe(false);
  expect(prepare).not.toHaveBeenCalled();
});

it("prepares service-free offer terms before enabling confirmation and never requests a fee", async () => {
  const canonical = { ...draft, payouts: [{ address: "addr_buyer", lovelace: "97000000", label: "Seller", side: "credit" as const }] };
  let finish!: (intent: TxIntent) => void;
  const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const quote = vi.spyOn(publicAPI, "loyaltyQuote");
  const { result } = renderHook(() => useFeeQuote(draft, true), { wrapper });
  expect(result.current.intent).toBeNull();
  await waitFor(() => expect(prepare).toHaveBeenCalledTimes(1));
  expect(prepare.mock.calls[0][0].body.intent.build).toMatchObject({ assetUnit: "cd".repeat(28) + "01" });
  finish(canonical);
  await waitFor(() => expect(result.current.intent).toEqual(canonical));
  expect(quote).not.toHaveBeenCalled();
});

it("quotes only after live venue terms arrive, and quotes the prepared intent", async () => {
  mockBaseLoyalty();
  const order: TxIntent = { ...draft, kind: "migrate", aggroService: true, payouts: [{ address: "addr_fee", label: "Aggro service fee", lovelace: "5000000" }], build: { action: "migrate", listing: { id: "ask", venue: "jamonbread", utxo: offer.utxo, asset: { policyId: offer.policyId, assetName: "01", unit: offer.policyId + "01" }, name: "NFT", image: "", priceLovelace: "100000000", seller: "addr_buyer", collectionPolicyId: offer.policyId } } };
  const canonical = { ...order, notes: ["Current live venue terms"] };
  const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockResolvedValue(canonical);
  const { result } = renderHook(() => useFeeQuote(order, true), { wrapper });
  await waitFor(() => expect(result.current.intent?.feeQuote).toBeDefined());
  expect(prepare).toHaveBeenCalledTimes(1);
  expect(publicAPI.loyaltyQuote).toHaveBeenCalledWith(expect.objectContaining({ body: expect.objectContaining({ intent: canonical }) }));
  expect(result.current.intent?.notes).toContain("Current live venue terms");
});

it("does not re-enable a closed review when a late preparation returns", async () => {
  let finish!: (intent: TxIntent) => void;
  vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const { result, rerender } = renderHook(({ enabled }) => useFeeQuote(draft, enabled), { initialProps: { enabled: true }, wrapper });
  await waitFor(() => expect(publicAPI.prepareTransaction).toHaveBeenCalledTimes(1));
  rerender({ enabled: false });
  finish({ ...draft, description: "Stale response" });
  await waitFor(() => expect(result.current.intent?.description).toBe(draft.description));
  expect(result.current.loading).toBe(false);
});

it("keeps signing unavailable after a failed preparation", async () => {
  vi.spyOn(publicAPI, "prepareTransaction").mockRejectedValue(new Error("Order was already spent. Refresh the market."));
  const { result } = renderHook(() => useFeeQuote(draft, true), { wrapper });
  await waitFor(() => expect(result.current.error).toMatch(/already spent/));
  expect(result.current.intent).toBeUndefined();
  expect(result.current.loading).toBe(false);
  expect(result.current.errorStage).toBe("terms");
});
