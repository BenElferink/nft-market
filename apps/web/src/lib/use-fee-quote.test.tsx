import { afterEach, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { MockWalletSession, useWalletSession, WalletSessionContext } from "@/components/wallet-session";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { publicAPI } from "./public-api";
import { useFeeQuote } from "./use-fee-quote";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";

afterEach(() => { cleanup(); vi.restoreAllMocks(); });
const offer: Offer = { id: "external-offer", venue: "jamonbread", utxo: { txHash: "ab".repeat(32), index: 0 }, kind: "collection", policyId: "cd".repeat(28), amountLovelace: "100000000", offeror: "addr_offeror" };
const draft: TxIntent = { kind: "accept-offer", venue: "jamonbread", description: "Accept collection offer", aggroService: false, payouts: [], notes: [], build: { action: "accept-offer", offer, assetUnit: "cd".repeat(28) + "01" } };
const exactList: TxIntent = { kind: "list", venue: "aggro", chain: "cardano", description: "List recovered NFT", aggroService: true, notes: [], payouts: [{ address: "", lovelace: "10000000", label: "Ask", side: "info" }, { address: "addr_fee", lovelace: "5000000", label: "Aggro service fee" }], build: { action: "list", items: [{ name: "NFT", unit: "cd".repeat(28) + "01", quantity: "1", priceLovelace: "10000000", sourceUtxo: { txHash: "ab".repeat(32), index: 1 } }] } };
function wrapper({ children }: PropsWithChildren) { return <MockWalletSession address="addr_buyer" chain="cardano" networkId={1}>{children}</MockWalletSession>; }
function ProviderToken({ token, children }: PropsWithChildren<{ token: object }>) {
  const session = useWalletSession();
  return <WalletSessionContext.Provider value={{ ...session, sessionToken: token }}>{children}</WalletSessionContext.Provider>;
}

const mixedSources: Listing[] = (["aggro", "jpg-v3"] as const).map((venue, index) => ({ id: `source-${index}`, venue, utxo: { txHash: String(index).repeat(64), index }, asset: { policyId: "cd".repeat(28), assetName: `0${index}`, unit: "cd".repeat(28) + `0${index}`, quantity: "1" }, seller: "addr_seller", collectionPolicyId: "cd".repeat(28), name: `NFT ${index}`, image: "", priceLovelace: "10000000", ...(index ? { marketProfile: "jpg-v3-ask" } : {}) }));
const mixedTerms = { payouts: [], sellerLovelace: "9500000", royaltyLovelace: "500000", venueFeeLovelace: "0", depositLovelace: "2000000", escrowLovelace: "2000000", nftDepositLovelace: "2000000" };
const mixed: TxIntent = { kind: "buy", venue: "aggro", description: "Buy selected sources", aggroService: true, notes: [], payouts: [{ address: "fee", label: "Aggro service fee", lovelace: "25000000" }], build: { action: "buy", listings: mixedSources } };

it("reviews and quotes complete mixed source terms only after their exact preparation", async () => {
  mockBaseLoyalty();
  const canonical: TxIntent = { ...mixed, build: { action: "buy", listings: mixedSources.map(source => ({ ...source, marketTerms: mixedTerms })) } };
  const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockResolvedValue(canonical);
  const { result } = renderHook(() => useFeeQuote(mixed, true), { wrapper });
  expect(result.current.intent).toBeNull();
  await waitFor(() => expect(result.current.intent?.feeQuote).toBeDefined());
  expect(prepare.mock.calls[0][0].body.intent.build).toEqual(mixed.build);
  expect(publicAPI.loyaltyQuote).toHaveBeenCalledWith(expect.objectContaining({ body: expect.objectContaining({ intent: canonical }) }));
  expect(result.current.intent?.build).toEqual(canonical.build);
});

it.each(["missing terms", "changed outref", "missing source"])("keeps a mixed review disabled after preparation returns %s", async failure => {
  const canonical: TxIntent = { ...mixed, build: { action: "buy", listings: mixedSources.map(source => ({ ...source, marketTerms: mixedTerms })) } };
  if (canonical.build?.action !== "buy") throw new Error("Invalid test fixture");
  if (failure === "missing terms") canonical.build.listings[0].marketTerms = undefined;
  else if (failure === "changed outref") canonical.build.listings[0].utxo = { txHash: "replacement", index: 0 };
  else canonical.build.listings.pop();
  vi.spyOn(publicAPI, "prepareTransaction").mockResolvedValue(canonical);
  const quote = vi.spyOn(publicAPI, "loyaltyQuote");
  const { result } = renderHook(() => useFeeQuote(mixed, true), { wrapper });
  await waitFor(() => expect(result.current.errorStage).toBe("terms"));
  expect(result.current.intent).toBeUndefined();
  expect(result.current.error).toMatch(/selected source|selected sources/);
  expect(quote).not.toHaveBeenCalled();
});

it("discards old mixed amounts while refreshing a changed source settlement", async () => {
  mockBaseLoyalty();
  let royalty = "500000";
  vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async () => ({ ...mixed, build: { action: "buy", listings: mixedSources.map(source => ({ ...source, marketTerms: { ...mixedTerms, royaltyLovelace: royalty } })) } }));
  const { result } = renderHook(() => useFeeQuote(mixed, true), { wrapper });
  await waitFor(() => expect(result.current.intent?.feeQuote).toBeDefined());
  royalty = "750000";
  act(() => { result.current.refresh(); });
  expect(result.current.intent).toBeNull();
  await waitFor(() => expect(result.current.intent?.build?.action === "buy" && result.current.intent.build.listings[0].marketTerms?.royaltyLovelace).toBe("750000"));
});

it.each(["complete", "missing terms", "changed outref"])("requires exact canonical mixed unlist sources: %s", async scenario => {
  mockBaseLoyalty();
  const intent: TxIntent = { ...mixed, kind: "unlist", build: { action: "unlist", listings: mixedSources } };
  const sources: Listing[] = mixedSources.map(source => ({ ...source, marketTerms: { ...mixedTerms, sellerLovelace: "0", royaltyLovelace: "0", depositLovelace: "3000000", escrowLovelace: "3000000", nftDepositLovelace: "0" } }));
  if (scenario === "missing terms") sources[1].marketTerms = undefined;
  if (scenario === "changed outref") sources[1].utxo = { txHash: "replacement", index: 0 };
  vi.spyOn(publicAPI, "prepareTransaction").mockResolvedValue({ ...intent, build: { action: "unlist", listings: sources } });
  const { result } = renderHook(() => useFeeQuote(intent, true), { wrapper });
  if (scenario === "complete") await waitFor(() => expect(result.current.intent?.feeQuote).toBeDefined());
  else {
    await waitFor(() => expect(result.current.errorStage).toBe("terms"));
    expect(result.current.intent).toBeUndefined();
    expect(publicAPI.loyaltyQuote).not.toHaveBeenCalled();
  }
});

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

it.each([draft, exactList])("prepares $kind using every controlled payment address, including a non-change owner", async (intent) => {
  mockBaseLoyalty();
  const change = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
  const owner = addressFromPaymentStake("33".repeat(28), "22".repeat(28), "mainnet");
  const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => {
    if (!body.wallet.addresses.includes(owner)) throw new Error("The connected wallet does not control the exact listing source.");
    return body.intent.build?.action === "list" ? { ...body.intent, build: { ...body.intent.build, items: body.intent.build.items.map(item => ({ ...item, maxRoyaltyBps: "500" })) } } : body.intent;
  });
  function hd({ children }: PropsWithChildren) { return <MockWalletSession address={change} addresses={[owner, change, owner]} chain="cardano" networkId={1}>{children}</MockWalletSession>; }
  const { result } = renderHook(() => useFeeQuote(intent, true), { wrapper: hd });
  await waitFor(() => expect(result.current.intent?.build?.action).toBe(intent.build?.action));
  expect(result.current.error).toBeUndefined();
  expect(prepare).toHaveBeenCalledWith(expect.objectContaining({ body: expect.objectContaining({ wallet: expect.objectContaining({ changeAddress: change, addresses: [change, owner] }) }) }));
  if (intent.aggroService) {
    expect(publicAPI.loyaltyQuote).toHaveBeenCalledWith(expect.objectContaining({ body: expect.objectContaining({ wallet: expect.objectContaining({ addresses: [change, owner] }), intent: expect.objectContaining({ build: expect.objectContaining({ items: [expect.objectContaining({ sourceUtxo: { txHash: "ab".repeat(32), index: 1 }, maxRoyaltyBps: "500" })] }) }) }) }));
    expect(result.current.intent?.feeQuote).toBeDefined();
  }
});

it("rejects an oversized CIP-30 address set before preparation or quoting", async () => {
  const prepare = vi.spyOn(publicAPI, "prepareTransaction");
  const quote = vi.spyOn(publicAPI, "loyaltyQuote");
  const addresses = Array.from({ length: 200 }, (_, index) => `addr_owner_${index}`);
  function oversized({ children }: PropsWithChildren) { return <MockWalletSession address="addr_change" addresses={addresses} chain="cardano" networkId={1}>{children}</MockWalletSession>; }
  const { result } = renderHook(() => useFeeQuote(exactList, true), { wrapper: oversized });
  await waitFor(() => expect(result.current.error).toMatch(/addresses exceed/));
  expect(result.current.intent).toBeUndefined();
  expect(prepare).not.toHaveBeenCalled();
  expect(quote).not.toHaveBeenCalled();
});

it.each(["provider", "address-set", "away-and-back"])("ignores a late fee quote after a %s session change", async (change) => {
  mockBaseLoyalty();
  vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => body.intent);
  type Quote = Awaited<ReturnType<typeof publicAPI.loyaltyQuote>>;
  const calls: { finish: (quote: Quote) => void; changeAddress: string; signal?: AbortSignal }[] = [];
  vi.spyOn(publicAPI, "loyaltyQuote").mockImplementation(({ body, signal }) => new Promise(resolve => { calls.push({ finish: resolve, changeAddress: body.wallet.changeAddress, signal }); }));
  let token = {}, address = "addr_buyer", addresses = [address];
  function scoped({ children }: PropsWithChildren) { return <MockWalletSession address={address} addresses={addresses} chain="cardano" networkId={1}><ProviderToken token={token}>{children}</ProviderToken></MockWalletSession>; }
  const { result, rerender } = renderHook(() => useFeeQuote(exactList, true), { wrapper: scoped });
  await waitFor(() => expect(calls).toHaveLength(1));
  if (change === "address-set") addresses = [address, "addr_another_owner"];
  else token = {};
  if (change === "away-and-back") {
    address = "addr_other"; addresses = [address];
    rerender();
    await waitFor(() => expect(calls).toHaveLength(2));
    address = "addr_buyer"; addresses = [address]; token = {};
  }
  rerender();
  const expectedCalls = change === "away-and-back" ? 3 : 2;
  await waitFor(() => expect(calls).toHaveLength(expectedCalls));
  const quote = (id: string, owner: string): Quote => ({ id, programId: "test-program", network: "mainnet", releaseId: "test-release", changeAddress: owner, action: "list", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: "5000000", expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: "999999999", identityVerified: false });
  await act(async () => { for (const call of calls.slice(0, -1)) call.finish(quote("stale", call.changeAddress)); });
  expect(result.current.intent?.feeQuote).toBeUndefined();
  expect(calls[0]?.signal?.aborted).toBe(true);
  const latest = calls.at(-1)!;
  await act(async () => { latest.finish(quote("current", latest.changeAddress)); });
  await waitFor(() => expect(result.current.intent?.feeQuote?.id).toBe("current"));
});

it("keeps ordinary Aggro fee quotes compatible without a preparation request", async () => {
  mockBaseLoyalty();
  const prepare = vi.spyOn(publicAPI, "prepareTransaction");
  const ordinary: TxIntent = { ...exactList, build: { action: "list", items: [{ name: "NFT", unit: "cd".repeat(28) + "01", quantity: "1", priceLovelace: "10000000" }] } };
  const { result } = renderHook(() => useFeeQuote(ordinary, true), { wrapper });
  await waitFor(() => expect(result.current.intent?.feeQuote).toBeDefined());
  expect(prepare).not.toHaveBeenCalled();
});
