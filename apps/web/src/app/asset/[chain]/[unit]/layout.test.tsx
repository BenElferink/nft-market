import { describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ load: vi.fn(), available: vi.fn() }));
vi.mock("next/navigation", () => ({ notFound: () => { throw new Error("NEXT_NOT_FOUND"); } }));
vi.mock("@/lib/catalog-loaders", () => ({ loadAssetPage: mocks.load }));
vi.mock("@/lib/market-asset-route", () => ({ marketAssetRouteAvailable: mocks.available }));
import AssetLayout from "./layout";

const params = Promise.resolve({ chain: "cardano", unit: "a".repeat(56) });
const page = (over: object) => ({ catalog: { offers: [] }, resolved: null, story: { events: [] }, ...over });

describe("asset layout", () => {
  it("404s an unknown asset above the loading boundary", async () => {
    mocks.load.mockResolvedValue(page({}));
    await expect(AssetLayout({ children: "x", params })).rejects.toThrow("NEXT_NOT_FOUND");
    mocks.load.mockResolvedValue(page({ resolved: { listing: {} } }));
    mocks.available.mockReturnValue(false);
    await expect(AssetLayout({ children: "x", params })).rejects.toThrow("NEXT_NOT_FOUND");
  });
  it("renders a known asset, and leaves an outage to the page's unavailable state", async () => {
    mocks.load.mockResolvedValue(page({ resolved: { listing: {} } }));
    mocks.available.mockReturnValue(true);
    await expect(AssetLayout({ children: "x", params })).resolves.toBe("x");
    mocks.load.mockResolvedValue(page({ catalog: { offers: [], loadError: "down" } }));
    await expect(AssetLayout({ children: "x", params })).resolves.toBe("x");
  });
});
