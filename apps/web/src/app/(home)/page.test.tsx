import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import type { Catalog } from "@aggro/api";
import type { CollectionRecord, Sale } from "@aggro/types";
import HomePage from "./page";
import { HomeMarket } from "@/components/home-market";

const io = vi.hoisted(() => ({ home: vi.fn(), collections: vi.fn(), mintImages: vi.fn(), activity: vi.fn() }));
vi.mock("@/lib/catalog-loaders", () => ({ loadShellCatalog: io.home, loadActivityFirstPage: io.activity, loadCollections: io.collections, loadLatestMintImages: io.mintImages, loadCollectionsByPolicyIds: async () => [] }));
vi.mock("@/components/home-market", () => ({ HomeMarket: vi.fn(() => <div data-testid="market" />) }));
vi.mock("@/components/home-page-feeds", () => ({ HomePageFeeds: ({ children }: { children: ReactNode }) => <>{children}</> }));
vi.mock("@/components/home-activity-grid", () => ({ HomeActivityGrid: () => <div data-testid="activity-grid" /> }));
vi.mock("@/components/ui/unavailable-state", () => ({ UnavailableState: ({ title }: { title: string }) => <p role="alert">{title}</p> }));

const collection: CollectionRecord = { policyId: "aa", chain: "cardano", title: "Catalog collection", description: "", logo: "", banner: "", socials: {}, ownerAddress: "addr" };
const empty: Catalog = { collections: [], listings: [], sales: [], offers: [] };
beforeEach(() => {
  vi.clearAllMocks();
  io.home.mockResolvedValue(empty);
  io.collections.mockResolvedValue([collection]);
  io.mintImages.mockResolvedValue({});
  io.activity.mockResolvedValue(null);
});
afterEach(cleanup);
async function load(extra: Partial<Catalog> = {}) {
  io.home.mockResolvedValue({ ...empty, ...extra });
  render(await HomePage({}));
  return vi.mocked(HomeMarket).mock.calls[0]?.[0];
}

describe("redesigned homepage data", () => {
  it("does not fetch an unrelated catalog fallback when volume rankings are empty", async () => {
    const props = await load({ collections: [collection], collectionCount: 23000 });
    expect(io.collections).not.toHaveBeenCalled();
    expect(props?.windows).toEqual({ 1: [], 7: [], 30: [], 90: [] });
    expect(props?.stats.collectionCount).toBe(23000);
    expect(io.mintImages).toHaveBeenCalledExactlyOnceWith([]);
    expect(screen.getByTestId("activity-grid")).toBeInTheDocument();
  });
  it("reads the first activity page for the chain and venue in the address", async () => {
    io.home.mockResolvedValue(empty);
    render(await HomePage({ searchParams: Promise.resolve({ chain: "cardano", venue: "aggro", extra: "x" }) }));
    expect(io.activity).toHaveBeenCalledExactlyOnceWith("cardano", "aggro", 48);
    io.activity.mockClear();
    render(await HomePage({ searchParams: Promise.resolve({ chain: "nope", venue: ["jpg-v3", "aggro"] }) }));
    expect(io.activity).toHaveBeenCalledExactlyOnceWith(undefined, "jpg-v3", 48);
    io.activity.mockClear();
    render(await HomePage({}));
    expect(io.activity).toHaveBeenCalledExactlyOnceWith(undefined, undefined, 48);
  });
  it("loads artwork only for actual ranked candidates", async () => {
    const ranked = { ...collection, policyId: "bb", title: "Ranked collection" };
    const windows = { 1: [{ collection: ranked, salesCount: 2, volumeLovelace: "1000000" }], 7: [], 30: [], 90: [] };
    const props = await load({ topCollections: windows, collections: [collection] });
    expect(props?.windows).toEqual(windows);
    expect(io.mintImages).toHaveBeenCalledExactlyOnceWith([ranked]);
    expect(io.collections).not.toHaveBeenCalled();
  });
  it("passes price-ranked sale windows without substituting recent sales", async () => {
    const rankedSale: Sale = { id: "ranked", name: "Ranked asset", chain: "cardano", venue: "aggro", asset: { policyId: "aa", assetName: "asset", unit: "aa01", quantity: "1" }, priceLovelace: "900000000", soldAt: "2026-10-17T12:00:00Z", image: "" };
    const topSold = { 1: [rankedSale], 7: [], 30: [], 90: [] };
    const props = await load({ topSold, sales: [{ ...rankedSale, id: "recent", name: "Recent asset" }] });
    expect(props?.salesWindows).toEqual(topSold);
    expect(props?.stats).toEqual({ volume24hLovelace: null, offerTvlLovelace: null, listingCount: null, collectionCount: null, lastSaleAt: null });
  });
  it("preserves real zero stats", async () => {
    const props = await load({ volume24hLovelace: "0", offerTvlLovelace: "0", listingCount: 0, collectionCount: 0, lastSaleAt: null });
    expect(props?.stats).toEqual({ volume24hLovelace: "0", offerTvlLovelace: "0", listingCount: 0, collectionCount: 0, lastSaleAt: null });
  });
  it("stops on a home load error without querying catalog or mint providers", async () => {
    await load({ loadError: "Home unavailable" });
    expect(screen.getByRole("alert")).toHaveTextContent("The market could not be loaded");
    expect(io.collections).not.toHaveBeenCalled();
    expect(io.mintImages).not.toHaveBeenCalled();
    expect(HomeMarket).not.toHaveBeenCalled();
    expect(screen.queryByTestId("activity-grid")).not.toBeInTheDocument();
  });
});
