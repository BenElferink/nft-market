import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { CollectionRecord } from "@aggro/types";
import { CollectionMarket } from "./collection-market";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "@/components/toast";
import { publicAPI } from "@/lib/public-api";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh: vi.fn() }),
  useSearchParams: () => new URLSearchParams(),
}));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const policy = "a".repeat(56);
const collection: CollectionRecord = {
  policyId: policy, chain: "cardano", title: "Aggro Heroes", description: "", logo: "", banner: "",
  socials: {}, ownerAddress: "addr", royaltyBps: 500, floorLovelace: "42000000", nftCount: 161306,
};
const desk = { collection, listings: [], offers: [], sales: [], latestMintImage: "", hasMore: false, hasMoreOffers: false, facets: [] };
const events = [{ id: "e1", label: "Collection bid ₳35", venue: "aggro", ago: "3m ago", at: 1, kind: "bid", policyId: policy }];

function mount(props: Parameters<typeof CollectionMarket>[0]) {
  return render(<ToastProvider><CartProvider><CollectionMarket {...props} /></CartProvider></ToastProvider>);
}

describe("CollectionMarket", () => {
  it("renders the header with a grid skeleton while the desk is streaming", () => {
    mount({ collection });
    expect(screen.getByRole("heading", { name: "Aggro Heroes" })).toBeInTheDocument();
    expect(screen.getByTestId("assets-loading")).toBeInTheDocument();
  });

  it("keeps the header when the desk fails, then recovers on Retry", async () => {
    const spy = vi.spyOn(publicAPI, "collectionDesk").mockResolvedValue(desk as never);
    mount({ collection, initial: { events: events as never } });
    expect(screen.getByRole("heading", { name: "Aggro Heroes" })).toBeInTheDocument();
    expect(screen.getByTestId("assets-error")).toHaveAttribute("role", "alert");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.queryByTestId("assets-error")).not.toBeInTheDocument());
    expect(spy.mock.calls[0]?.[0]?.query).toMatchObject({ view: "all", limit: 48 });
    expect(screen.queryByTestId("assets-loading")).not.toBeInTheDocument();
  });

  it("retries with the collection's chain and skips the Cardano desk for other chains", async () => {
    const spy = vi.spyOn(publicAPI, "collectionDesk").mockResolvedValue(desk as never);
    mount({ collection, initial: {} });
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    expect(spy.mock.calls[0]?.[0]?.path).toEqual({ chain: collection.chain, policy });
    cleanup();
    spy.mockClear();
    mount({ collection: { ...collection, chain: "other" as never }, initial: {} });
    spy.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    // Retry itself must not hit the Cardano desk; it resolves to the empty path.
    await waitFor(() => expect(screen.queryByTestId("assets-error")).not.toBeInTheDocument());
    expect(spy.mock.calls.filter(([input]) => input.query?.view === "all")).toEqual([]);
  });

  it("stays in the error state when Retry fails again", async () => {
    vi.spyOn(publicAPI, "collectionDesk").mockRejectedValue(new Error("503"));
    mount({ collection, initial: {} });
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.getByTestId("assets-error")).toBeInTheDocument());
  });

  it("shows a retryable activity error without hiding the grid", async () => {
    const spy = vi.spyOn(publicAPI, "activity").mockResolvedValue(events as never);
    mount({ collection, initial: { desk: desk as never } });
    expect(screen.queryByTestId("assets-error")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("collection-activity-open"));
    await waitFor(() => expect(screen.getByTestId("activity-error")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.getByText("Collection bid ₳35")).toBeInTheDocument());
    expect(spy).toHaveBeenCalledOnce();
  });

  it("pages the assets by the assets' own flag, not by whether offers have more", async () => {
    const spy = vi.spyOn(publicAPI, "collectionDesk").mockResolvedValue(desk as never);
    const listing = {
      id: "l1", name: "Alpha", venue: "aggro", chain: "cardano", utxo: { txHash: "aa", index: 0 }, priceLovelace: "40000000",
      asset: { quantity: "1", policyId: policy, assetName: "alpha", unit: `${policy}alpha` }, image: "", seller: "addr", collectionPolicyId: policy,
    };
    mount({ collection, initial: { desk: { ...desk, listings: [listing], hasMore: true, hasMoreAssets: false, hasMoreOffers: true } as never, events: [] } });
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(await screen.findByText(/reached the end of recorded/)).toBeInTheDocument();
    expect(spy.mock.calls.filter(([input]) => input.query?.view === "assets")).toEqual([]);
  });

  it("pages the assets by the assets' own flag, not by whether offers have more", async () => {
    const spy = vi.spyOn(publicAPI, "collectionDesk").mockResolvedValue(desk as never);
    const listing = {
      id: "l1", name: "Alpha", venue: "aggro", chain: "cardano", utxo: { txHash: "aa", index: 0 }, priceLovelace: "40000000",
      asset: { quantity: "1", policyId: policy, assetName: "alpha", unit: `${policy}alpha` }, image: "", seller: "addr", collectionPolicyId: policy,
    };
    mount({ collection, initial: { desk: { ...desk, listings: [listing], hasMore: true, hasMoreAssets: false, hasMoreOffers: true } as never, events: [] } });
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(spy.mock.calls.filter(([input]) => input.query?.view === "all")).toEqual([]);
  });
});
