import { describe, expect, it } from "vitest";
import {
  getCatalog,
  loadCatalog,
  loadCollectionsByPolicyIds,
  resetCatalog,
  upsertCollection,
} from "./store.ts";
import { DEFAULT_COLLECTION_OWNER, DEFAULT_COLLECTION_TWITTER } from "@aggro/types";
import { HERO_POLICY } from "./seed.ts";
import { saleWindowLabel, topSoldSales } from "./top-sold.ts";

describe("catalog store", () => {
  it("seeds aggregated listings across venues", () => {
    resetCatalog();
    const catalog = getCatalog();
    const venues = new Set(catalog.listings.map((l) => l.venue));
    expect(venues.has("aggro")).toBe(true);
    expect(venues.has("jpg-v3")).toBe(true);
    expect(venues.has("wayup")).toBe(true);
    expect(venues.has("flipr")).toBe(true);
    expect(venues.has("jamonbread")).toBe(true);
    expect(venues.has("crashr")).toBe(true);
    expect(venues.has("tokhun")).toBe(true);
    expect(venues.has("cnftio")).toBe(true);
    expect(venues.has("genesishouse")).toBe(true);
    expect(venues.has("tokenriot")).toBe(true);
    expect(catalog.offers.some((o) => o.kind === "collection")).toBe(true);
    const alphaBid = catalog.offers.find((o) => o.kind === "asset" && o.assetName === "416c706861");
    expect(alphaBid?.amountLovelace).toBe("70000000");
    expect(alphaBid?.offeror).toBe(
      "addr1q4p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqoffer1",
    );
    expect(alphaBid?.offeror).not.toBe(DEFAULT_COLLECTION_OWNER);
    expect(catalog.listings.every((l) => l.chain === "cardano")).toBe(true);
    expect(catalog.listings.every((l) => Boolean(l.listedAt))).toBe(true);
    expect(catalog.listings.every((l) => (l.traits?.length ?? 0) > 0)).toBe(true);
    expect(catalog.listings[0]?.description).toMatch(/CIP-25/);
    expect(catalog.listings[0]?.traits?.some((trait) => trait.trait === "Collection")).toBe(true);
    const alpha = catalog.listings.find((listing) => listing.name === "Alpha");
    expect(alpha?.files?.map((file) => file.mime)).toEqual([
      "image/svg+xml",
      "text/html",
      "audio/wav",
    ]);
    expect(catalog.collections.every((c) => c.chain === "cardano")).toBe(true);
    expect(catalog.collections.every((c) => (c.assetCount ?? 0) > 0)).toBe(true);
    expect(catalog.collections.every((c) => BigInt(c.volumeLovelace ?? "0") >= 0n)).toBe(true);
    const heroes = catalog.collections.find((c) => c.policyId === HERO_POLICY);
    expect(heroes?.assetCount).toBeGreaterThan(0);
    expect(BigInt(heroes?.volumeLovelace ?? "0")).toBeGreaterThan(0n);
    expect(catalog.offers.every((o) => o.chain === "cardano")).toBe(true);
    expect(catalog.sales.length).toBeGreaterThanOrEqual(10);
    const day = topSoldSales(catalog.sales, { windowDays: 1, limit: 10 });
    expect(saleWindowLabel(day.windowDays)).toBe("24h");
    expect(day.sales).toHaveLength(10);
    expect(day.sales[0]?.name).toBe("Delta");
    expect(day.sales.some((sale) => sale.name === "Charlie")).toBe(false);
    expect(topSoldSales(catalog.sales, { windowDays: 7, limit: 10 }).sales[0]?.name).toBe(
      "Charlie",
    );
    expect(topSoldSales(catalog.sales, { windowDays: 30, limit: 10 }).sales[0]?.name).toBe(
      "Relic #1",
    );
  });

  it("does not seed listings on mainnet or Vercel production", () => {
    const previous = process.env.NEXT_PUBLIC_NETWORK;
    process.env.NEXT_PUBLIC_NETWORK = "mainnet";
    resetCatalog();
    expect(getCatalog().listings).toEqual([]);
    expect(getCatalog().offers).toEqual([]);
    if (previous === undefined) delete process.env.NEXT_PUBLIC_NETWORK;
    else process.env.NEXT_PUBLIC_NETWORK = previous;
    delete process.env.VERCEL_ENV;
    resetCatalog();
    expect(getCatalog().listings.length).toBeGreaterThan(0);
  });

  it("loadCatalog on production does not scan Blockfrost", async () => {
    const previous = process.env.NEXT_PUBLIC_NETWORK;
    process.env.NEXT_PUBLIC_NETWORK = "mainnet";
    process.env.VERCEL_ENV = "production";
    process.env.BLOCKFROST_PROJECT_ID_MAINNET = "mainnetWontBeCalled";
    resetCatalog();
    const started = Date.now();
    const catalog = await loadCatalog();
    expect(Date.now() - started).toBeLessThan(2_000);
    expect(catalog.listings).toEqual([]);
    if (previous === undefined) delete process.env.NEXT_PUBLIC_NETWORK;
    else process.env.NEXT_PUBLIC_NETWORK = previous;
    delete process.env.VERCEL_ENV;
    delete process.env.BLOCKFROST_PROJECT_ID_MAINNET;
    resetCatalog();
  });

  it("defaults collection owner to the platform address", () => {
    resetCatalog();
    const hero = getCatalog().collections.find((c) => c.policyId === HERO_POLICY);
    expect(hero?.ownerAddress).toBe(DEFAULT_COLLECTION_OWNER);
    expect(hero?.socials.twitter).toBe(DEFAULT_COLLECTION_TWITTER);
  });

  it("loadCollectionsByPolicyIds returns only matching seed collections", async () => {
    resetCatalog();
    const hero = getCatalog().collections.find((row) => row.policyId === HERO_POLICY);
    expect(hero).toBeTruthy();
    const found = await loadCollectionsByPolicyIds([HERO_POLICY.toUpperCase(), "deadbeef", HERO_POLICY]);
    expect(found.map((row) => row.policyId)).toEqual([HERO_POLICY]);
    expect(await loadCollectionsByPolicyIds([])).toEqual([]);
  });

  it("upserts owner CMS fields", () => {
    resetCatalog();
    const next = upsertCollection({
      policyId: HERO_POLICY,
      title: "Renamed",
      description: "Updated",
      logo: "logo.png",
      banner: "banner.png",
      socials: { twitter: "aggro" },
      ownerAddress: DEFAULT_COLLECTION_OWNER,
      royaltyBps: 250,
    });
    expect(next.title).toBe("Renamed");
    expect(getCatalog().collections.find((c) => c.policyId === HERO_POLICY)?.royaltyBps).toBe(250);
  });

  it("does not fabricate CIP-25 traits on mainnet listings", () => {
    const previous = process.env.NEXT_PUBLIC_NETWORK;
    process.env.NEXT_PUBLIC_NETWORK = "mainnet";
    resetCatalog({
      listings: [
        {
          id: "1",
          venue: "aggro",
          utxo: { txHash: "aa", index: 0 },
          asset: {
            policyId: "p".repeat(56),
            assetName: "416c706861",
            unit: `${"p".repeat(56)}416c706861`,
          },
          name: "Alpha",
          image: "",
          priceLovelace: "1000000",
          seller: "addr",
          collectionPolicyId: "p".repeat(56),
        },
      ],
      offers: [],
      collections: [],
      sales: [],
    });
    expect(getCatalog().listings[0]?.traits).toBeUndefined();
    expect(getCatalog().listings[0]?.description).toBeUndefined();
    if (previous === undefined) delete process.env.NEXT_PUBLIC_NETWORK;
    else process.env.NEXT_PUBLIC_NETWORK = previous;
    resetCatalog();
  });
});
