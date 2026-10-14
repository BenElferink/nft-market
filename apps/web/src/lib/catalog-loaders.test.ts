// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CollectionRecord } from "@aggro/types";

const io = vi.hoisted(() => ({ connection: vi.fn(), fetcher: vi.fn<typeof fetch>() }));
vi.mock("next/server", () => ({ connection: io.connection }));
vi.mock("server-only", () => ({}));

let loaders: typeof import("./catalog-loaders");
function json(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
}
function collection(policyId: string, extra: Partial<CollectionRecord> = {}): CollectionRecord {
  return { policyId, chain: "cardano", title: "Collection", description: "", logo: "", banner: "", socials: {}, ownerAddress: "addr1owner", nftCount: 1, ...extra };
}

beforeEach(async () => {
  vi.resetModules();
  vi.resetAllMocks();
  vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example");
  vi.stubGlobal("fetch", io.fetcher);
  io.connection.mockResolvedValue(undefined);
  loaders = await import("./catalog-loaders");
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.unstubAllEnvs(); });

describe("request-time storefront catalog reads", () => {
  it("coalesces public shell reads but propagates failures after hard expiry", async () => {
    const clock = vi.spyOn(Date, "now").mockReturnValue(1000);
    io.fetcher.mockResolvedValueOnce(json(loaders.EMPTY_CATALOG));
    await Promise.all([loaders.loadShellCatalog(), loaders.loadShellCatalog()]);
    await loaders.loadShellCatalog();
    expect(io.fetcher).toHaveBeenCalledOnce();
    clock.mockReturnValue(6001);
    io.fetcher.mockRejectedValueOnce(new Error("API down"));
    expect((await loaders.loadShellCatalog()).loadError).toBeTruthy();
    // A failed read is not cached as either stale data or successful emptiness.
    io.fetcher.mockResolvedValueOnce(json(loaders.EMPTY_CATALOG));
    expect(await loaders.loadShellCatalog()).not.toHaveProperty("loadError");
    expect(io.fetcher).toHaveBeenCalledTimes(3);
  });
  it("waits for a request before contacting the API", async () => {
    let connected!: () => void;
    io.connection.mockReturnValue(new Promise<void>(resolve => { connected = resolve; }));
    io.fetcher.mockResolvedValue(json({ listings: [], offers: [], sales: [], collections: [] }));
    const result = loaders.loadShellCatalog();
    await Promise.resolve();
    expect(io.fetcher).not.toHaveBeenCalled();
    connected();
    await expect(result).resolves.toEqual(loaders.EMPTY_CATALOG);
    expect(io.fetcher).toHaveBeenCalledOnce();
    expect(String(io.fetcher.mock.calls[0][0])).toBe("https://api.qa.example/home");
    expect(io.fetcher.mock.calls[0][1]).toMatchObject({ cache: "no-store" });
  });

  it("distinguishes an API outage from an empty home market", async () => {
    io.fetcher.mockRejectedValueOnce(new Error("Connection refused"));
    const unavailable = await loaders.loadShellCatalog();
    expect(unavailable.loadError).toMatch(/could not be loaded/);
    expect(unavailable.listings).toEqual([]);
    io.fetcher.mockResolvedValueOnce(json(loaders.EMPTY_CATALOG));
    expect(await loaders.loadShellCatalog()).not.toHaveProperty("loadError");
  });

  it("preserves the unavailable marker for asset reads instead of producing a plain miss", async () => {
    io.fetcher.mockResolvedValueOnce(json({ error: "Chain is unavailable." }, 503));
    const unavailable = await loaders.loadAssetPage("a".repeat(56));
    expect(unavailable.resolved).toBeNull();
    expect(unavailable.catalog.loadError).toMatch(/could not be loaded/);
    io.fetcher.mockResolvedValueOnce(json({ catalog: loaders.EMPTY_CATALOG, resolved: null, story: { events: [], headline: "No recorded market activity yet." } }));
    const missing = await loaders.loadAssetPage("a".repeat(56));
    expect(missing.resolved).toBeNull();
    expect(missing.catalog).not.toHaveProperty("loadError");
  });

  it("keeps collection pagination cached while holdings and transaction-related asset reads stay live", async () => {
    io.fetcher.mockImplementation(async () => json([]));
    await loaders.loadCollections(101, { afterPolicyId: "b".repeat(56) });
    const [raw, cached] = io.fetcher.mock.calls[0];
    const url = new URL(String(raw));
    expect(url.searchParams.get("limit")).toBe("101");
    expect(url.searchParams.get("after")).toBe("b".repeat(56));
    expect(cached).toMatchObject({ next: { revalidate: 30 } });
    expect(cached).not.toHaveProperty("cache");
    await loaders.loadWalletListings("stake1wallet");
    expect(io.fetcher.mock.calls[1][1]).toMatchObject({ cache: "no-store" });
    await loaders.loadAssetActivity("c".repeat(58));
    expect(io.fetcher.mock.calls[2][1]).toMatchObject({ cache: "no-store" });
  });

  it("does not replace collection or wallet failures with successful empty results", async () => {
    io.fetcher.mockImplementation(async () => json({ error: "Market is unavailable." }, 503));
    await expect(loaders.loadCollectionDesk("a".repeat(56))).rejects.toMatchObject({ status: 503 });
    await expect(loaders.loadCollections()).rejects.toMatchObject({ status: 503 });
    await expect(loaders.loadWalletListings("stake1wallet")).rejects.toMatchObject({ status: 503 });
  });

  it("uses bounded deduplicated collection batches", async () => {
    io.fetcher.mockResolvedValueOnce(json({ collections: [] }));
    const ids = Array.from({ length: 250 }, (_, i) => i.toString(16).padStart(56, "0"));
    await loaders.loadCollectionsByPolicyIds([ids[0], ids[0], ...ids]);
    const request = io.fetcher.mock.calls[0][1];
    expect(JSON.parse(String(request?.body))).toEqual({ policyIds: ids.slice(0, 240) });
  });

  it("keeps unsupported chain desks empty without querying Cardano", async () => {
    expect(await loaders.loadCollections(20, { chain: "midnight" })).toEqual([]);
    expect(await loaders.loadCollectionByPolicy("a".repeat(56), "midnight")).toBeUndefined();
    expect((await loaders.loadAssetPage("a".repeat(56), "midnight")).resolved).toBeNull();
    expect(await loaders.loadWalletListings("wallet", "midnight")).toEqual([]);
    expect(io.fetcher).not.toHaveBeenCalled();
  });

  it("bounds mint-image concurrency and keeps owner artwork intact", async () => {
    const releases: (() => void)[] = [];
    let active = 0;
    let maximum = 0;
    io.fetcher.mockImplementation(async raw => {
      active++;
      maximum = Math.max(maximum, active);
      await new Promise<void>(resolve => { releases.push(resolve); });
      active--;
      const policy = new URL(String(raw)).pathname.split("/")[3];
      return json({ image: `https://images.example/${policy}.png` });
    });
    const policies = Array.from({ length: 12 }, (_, i) => i.toString(16).padStart(56, "0"));
    const rows = policies.map(policy => collection(policy));
    const result = loaders.loadLatestMintImages([...rows, rows[0], collection("owner-art", { logo: "https://images.example/logo.png", banner: "https://images.example/banner.png", mediaOwnerSet: true })]);
    await vi.waitFor(() => expect(releases).toHaveLength(8));
    expect(maximum).toBe(8);
    releases.splice(0).forEach(resolve => resolve());
    await vi.waitFor(() => expect(releases).toHaveLength(4));
    releases.splice(0).forEach(resolve => resolve());
    const images = await result;
    expect(Object.keys(images)).toHaveLength(12);
    expect(images[policies[0]]).toBe(`https://images.example/${policies[0]}.png`);
    expect(images).not.toHaveProperty("owner-art");
    expect(io.fetcher.mock.calls.every(([, request]) => (request as RequestInit & { next?: { revalidate?: number } }).next?.revalidate === 120)).toBe(true);
  });
});
