import { describe, expect, it } from "vitest";
import { activityForAsset, catalogActivity, assetMarketStory } from "./activity.ts";
import { attachCollectionStats, searchCatalog, collectionMarketStats } from "./stats.ts";
import { seedCatalog, HERO_POLICY } from "./seed.ts";

describe("catalogActivity", () => {
  it("includes sales, bids, and lists so the tape can scroll", () => {
    const events = catalogActivity(seedCatalog());
    expect(events.length).toBeGreaterThan(40);
    expect(events.some((event) => event.kind === "list")).toBe(true);
    expect(events.some((event) => event.kind === "bid")).toBe(true);
    expect(events.some((event) => event.kind === "sale")).toBe(true);
    expect(new Set(events.map((event) => event.id)).size).toBe(events.length);
    expect(events.every((event) => event.at > 0 && event.ago.length > 0)).toBe(true);
    expect(events.filter((event) => event.kind === "list").every((event) => Boolean(event.image))).toBe(true);
  });

  it("tells the Alpha buyer the last sale and relists since", () => {
    const catalog = seedCatalog();
    const alpha = catalog.listings.find((listing) => listing.name === "Alpha")!;
    const story = assetMarketStory(activityForAsset(catalogActivity(catalog), alpha.asset.unit), catalog, alpha.asset.unit);
    expect(story.headline).toMatch(/last sold/i);
    expect(story.headline).toMatch(/relisted/i);
    expect(story.headline).toMatch(/no completed sale/i);
    expect(story.events.some((event) => event.kind === "sale")).toBe(true);
    expect(story.events.every((event) => event.unit === alpha.asset.unit)).toBe(true);
  });

  it("skips unlisted desk stubs priced at zero", () => {
    const catalog = seedCatalog();
    const base = catalog.listings[0]!;
    const stub = {
      ...base,
      id: "asset:never-listed",
      name: "Never Listed",
      seller: "",
      priceLovelace: "0",
    };
    const events = catalogActivity({
      listings: [stub, base],
      offers: [],
      sales: [],
      collections: catalog.collections,
    });
    expect(events.some((event) => event.label.includes("Never Listed"))).toBe(false);
    expect(events.some((event) => event.label.includes("₳0"))).toBe(false);
    expect(events.some((event) => event.kind === "list" && event.label.includes(base.name))).toBe(true);

    const scoped = { listings: [stub], offers: [], sales: [], collections: catalog.collections };
    const story = assetMarketStory(
      activityForAsset(catalogActivity(scoped), stub.asset.unit),
      scoped,
      stub.asset.unit,
    );
    expect(story.headline).toBe("No recorded market activity yet.");
    expect(story.events.some((event) => event.kind === "list")).toBe(false);
  });

  it("labels amounts with the listing chain currency", () => {
    const catalog = seedCatalog();
    const listing = { ...catalog.listings[0]!, chain: "midnight" as const, priceLovelace: "42000000" };
    const events = catalogActivity({ ...catalog, listings: [listing], offers: [], sales: [] });
    expect(events.some((event) => event.label.includes("◆42"))).toBe(true);
    expect(events.every((event) => !event.label.includes("₳"))).toBe(true);
  });
});

describe("collectionMarketStats", () => {
  it("counts unique listed assets and sums volume from every venue", () => {
    const catalog = seedCatalog();
    const stats = collectionMarketStats(HERO_POLICY, catalog.listings, catalog.sales);
    expect(stats.assetCount).toBeGreaterThan(1);
    expect(BigInt(stats.volumeLovelace)).toBeGreaterThan(0n);
    expect(stats.metadataStandard).toBe("cip-25");
    expect(stats.onChainAssetCount).toBe(stats.assetCount);
  });

  it("counts a CIP-68 user and reference token as one NFT", () => {
    const policy = "d".repeat(56);
    const suffix = "416c706861";
    const stats = collectionMarketStats(
      policy,
      [
        {
          id: "1",
          venue: "aggro",
          utxo: { txHash: "aa", index: 0 },
          asset: {
            policyId: policy,
            assetName: `000de140${suffix}`,
            unit: `${policy}000de140${suffix}`,
          },
          name: "Alpha",
          image: "",
          priceLovelace: "1",
          seller: "addr",
          collectionPolicyId: policy,
        },
        {
          id: "2",
          venue: "aggro",
          utxo: { txHash: "bb", index: 0 },
          asset: {
            policyId: policy,
            assetName: `000643b0${suffix}`,
            unit: `${policy}000643b0${suffix}`,
          },
          name: "Alpha ref",
          image: "",
          priceLovelace: "1",
          seller: "addr",
          collectionPolicyId: policy,
        },
      ],
      [],
    );
    expect(stats.assetCount).toBe(1);
    expect(stats.onChainAssetCount).toBe(2);
    expect(stats.metadataStandard).toBe("cip-68");
  });
});

describe("searchCatalog", () => {
  it("matches collection title, policy id, asset name, and asset id without case", () => {
    const catalog = attachCollectionStats(seedCatalog());
    expect(searchCatalog(catalog, "aggro heroes")[0]?.kind).toBe("collection");
    expect(searchCatalog(catalog, HERO_POLICY.toUpperCase())[0]?.href).toContain("/collections/cardano/");
    const byName = searchCatalog(catalog, "AlPhA");
    expect(byName.some((hit) => hit.title === "Alpha" && hit.kind === "asset")).toBe(true);
    const unit = catalog.listings.find((listing) => listing.name === "Alpha")!.asset.unit;
    expect(searchCatalog(catalog, unit).some((hit) => hit.href.endsWith(unit))).toBe(true);
  });
});
