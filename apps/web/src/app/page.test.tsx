import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import type { Catalog } from "@aggro/api";
import type { CollectionRecord, Sale } from "@aggro/types";
import HomePage from "./page";
import { HomeMarket } from "@/components/home-market";

const io = vi.hoisted(() => ({ home: vi.fn(), collections: vi.fn(), mintImages: vi.fn() }));
vi.mock("@/lib/catalog-loaders", () => ({ loadShellCatalog: io.home, loadCollections: io.collections, loadLatestMintImages: io.mintImages }));
vi.mock("@/components/home-market", () => ({ HomeMarket: vi.fn(() => <div data-testid="market" />) }));
vi.mock("@/components/home-page-feeds", () => ({ HomePageFeeds: ({ children }: { children: ReactNode }) => <>{children}</> }));
vi.mock("@/components/home-activity-feeds", () => ({ HomeActivityFeeds: () => null }));
vi.mock("@/components/ui/unavailable-state", () => ({ UnavailableState: ({ title }: { title: string }) => <p role="alert">{title}</p> }));

const collection: CollectionRecord = { policyId: "aa", chain: "cardano", title: "Catalog collection", description: "", logo: "", banner: "", socials: {}, ownerAddress: "addr" };
const empty: Catalog = { collections: [], listings: [], sales: [], offers: [] };
beforeEach(() => {
  vi.clearAllMocks();
  io.home.mockResolvedValue(empty);
  io.collections.mockResolvedValue([collection]);
  io.mintImages.mockResolvedValue({});
});
afterEach(cleanup);
async function load(extra: Partial<Catalog> = {}) {
  io.home.mockResolvedValue({ ...empty, ...extra });
  render(await HomePage());
  return vi.mocked(HomeMarket).mock.calls[0]?.[0];
}

describe("home catalog fallback", () => {
  it("uses home-supplied collections without another catalog request", async () => {
    const props = await load({ collections: [collection], collectionCount: 23000 });
    expect(io.collections).not.toHaveBeenCalled();
    expect(props?.collections).toEqual([collection]);
    expect(props?.catalogUnavailable).toBe(false);
    expect(screen.queryByTestId("market-intro")).not.toBeInTheDocument();
  });
  it.each([23000, undefined])("loads one catalog page when home rows are omitted and count is %s", async collectionCount => {
    const props = await load({ collectionCount });
    expect(io.collections).toHaveBeenCalledExactlyOnceWith(10, { sort: "volume", dir: "desc" });
    expect(props?.collections).toEqual([collection]);
    expect(props?.stats.collectionCount).toBe(collectionCount ?? null);
    expect(props?.catalogUnavailable).toBe(false);
    expect(io.mintImages).toHaveBeenCalledExactlyOnceWith([]);
  });
  it("does not query for an explicitly empty catalog", async () => {
    const props = await load({ collectionCount: 0 });
    expect(io.collections).not.toHaveBeenCalled();
    expect(props?.collections).toEqual([]);
    expect(props?.catalogUnavailable).toBe(false);
  });
  it("preserves a successful empty catalog response as genuinely empty", async () => {
    io.collections.mockResolvedValue([]);
    const props = await load();
    expect(props?.collections).toEqual([]);
    expect(props?.catalogUnavailable).toBe(false);
  });
  it("distinguishes failed catalog reads from empty data", async () => {
    io.collections.mockRejectedValue(new Error("catalog unavailable"));
    const props = await load({ collectionCount: 23000 });
    expect(props?.catalogUnavailable).toBe(true);
    expect(props?.collections).toEqual([]);
    expect(props?.stats.collectionCount).toBe(23000);
  });
  it("keeps ranked candidates authoritative and excludes fallback rows from mint requests", async () => {
    const ranked = { ...collection, policyId: "bb", title: "Ranked collection" };
    const windows = { 1: [{ collection: ranked, salesCount: 2, volumeLovelace: "1000000" }], 7: [], 30: [], 90: [] };
    const props = await load({ topCollections: windows });
    expect(props?.windows).toEqual(windows);
    expect(props?.collections).toEqual([collection]);
    expect(io.mintImages).toHaveBeenCalledExactlyOnceWith([ranked]);
  });
  it("passes price-ranked sale windows through without substituting recent sales", async () => {
    const rankedSale: Sale = { id: "ranked", name: "Ranked asset", chain: "cardano", venue: "aggro", asset: { policyId: "aa", assetName: "asset", unit: "aa01", quantity: "1" }, priceLovelace: "900000000", soldAt: "2026-10-17T12:00:00Z", image: "" };
    const topSold = { 1: [rankedSale], 7: [], 30: [], 90: [] };
    const props = await load({ topSold, sales: [{ ...rankedSale, id: "recent", name: "Recent asset" }] });
    expect(props?.salesWindows).toEqual(topSold);
    expect(props?.stats).toEqual({ volume24hLovelace: null, offerTvlLovelace: null, listingCount: null, collectionCount: null });
  });
  it("stops on a home load error without querying catalog or mint providers", async () => {
    await load({ loadError: "Home unavailable" });
    expect(screen.getByRole("alert")).toHaveTextContent("The market could not be loaded");
    expect(io.collections).not.toHaveBeenCalled();
    expect(io.mintImages).not.toHaveBeenCalled();
    expect(HomeMarket).not.toHaveBeenCalled();
  });
});
