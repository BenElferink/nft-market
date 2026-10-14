import { describe, expect, it } from "vitest";
import type { CollectionRecord, Listing } from "@aggro/types";
import {
  filterAssets,
  filterCollections,
  sortAssets,
  sortCollections,
  sortListingsByRecent,
  traitFacets,
} from "./catalog-sort";

function collection(overrides: Partial<CollectionRecord>): CollectionRecord {
  return {
    policyId: "aa",
    chain: "cardano",
    title: "A",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    assetCount: 1,
    nftCount: 1,
    ...overrides,
  };
}

function listing(overrides: Partial<Listing> & Pick<Listing, "id" | "name" | "priceLovelace">): Listing {
  return {
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    asset: { quantity: "1",  policyId: "p", assetName: overrides.id, unit: `p${overrides.id}` },
    image: "",
    seller: "addr",
    collectionPolicyId: "p",
    ...overrides,
  };
}

describe("catalog sort", () => {
  it("orders collections by volume descending by default", () => {
    const rows = [
      collection({ policyId: "low", title: "Low", volumeLovelace: "1" }),
      collection({ policyId: "high", title: "High", volumeLovelace: "9" }),
      collection({ policyId: "mid", title: "Mid", volumeLovelace: "4" }),
    ];
    expect(sortCollections(rows).map((row) => row.title)).toEqual(["High", "Mid", "Low"]);
    expect(sortCollections(rows, "volume", "asc").map((row) => row.title)).toEqual(["Low", "Mid", "High"]);
  });

  it("sorts collections by floor with a direction, not a second floor option", () => {
    const rows = [
      collection({ policyId: "low", title: "Cheap", floorLovelace: "1" }),
      collection({ policyId: "high", title: "Dear", floorLovelace: "9" }),
    ];
    expect(sortCollections(rows, "floor", "asc").map((row) => row.title)).toEqual(["Cheap", "Dear"]);
    expect(sortCollections(rows, "floor", "desc").map((row) => row.title)).toEqual(["Dear", "Cheap"]);
  });

  it("keeps locked collections when that policy filter is on", () => {
    const rows = [
      collection({ policyId: "a", title: "Open", policyLocked: false, volumeLovelace: "9" }),
      collection({ policyId: "b", title: "Locked", policyLocked: true, volumeLovelace: "1" }),
    ];
    expect(filterCollections(rows, { policy: "locked" }).map((row) => row.title)).toEqual(["Locked"]);
  });

  it("orders assets cheapest first and filters on metadata traits", () => {
    const rows = [
      listing({
        id: "2",
        name: "Bravo",
        priceLovelace: "100",
        traits: [
          { trait: "Class", value: "Captain" },
          { trait: "Collection", value: "Heroes" },
        ],
      }),
      listing({
        id: "1",
        name: "Alpha",
        priceLovelace: "40",
        traits: [
          { trait: "Class", value: "Scout" },
          { trait: "Collection", value: "Heroes" },
        ],
      }),
    ];
    expect(sortAssets(rows).map((row) => row.name)).toEqual(["Alpha", "Bravo"]);
    const withStub = [
      ...rows,
      listing({ id: "0", name: "Stub", priceLovelace: "0", seller: "" }),
    ];
    expect(sortAssets(withStub).map((row) => row.name)).toEqual(["Alpha", "Bravo", "Stub"]);
    expect(sortAssets(withStub, "price", "desc").map((row) => row.name)).toEqual(["Bravo", "Alpha", "Stub"]);
    expect(sortAssets(rows, "price", "desc").map((row) => row.name)).toEqual(["Bravo", "Alpha"]);
    expect(filterAssets(rows, { traits: { Class: "Captain" } }).map((row) => row.name)).toEqual(["Bravo"]);
    expect(traitFacets(rows).map((facet) => facet.trait)).toEqual(["Class"]);
  });

  it("lists collections that have catalog NFTs even when the catalog is still open", () => {
    const rows = [
      collection({ policyId: "open", title: "Open", nftCount: 4, assetsComplete: false }),
      collection({ policyId: "done", title: "Done", nftCount: 2, assetsComplete: true }),
      collection({ policyId: "empty", title: "Empty", nftCount: 0, assetsComplete: true }),
      collection({ policyId: "missing", title: "Missing", nftCount: undefined }),
    ];
    expect(filterCollections(rows, {}).map((row) => row.title)).toEqual(["Open", "Done"]);
  });

  it("filters collections and assets by chain, treating omit as Cardano", () => {
    const rows = [
      collection({ policyId: "ada", title: "Ada", chain: "cardano" }),
      collection({ policyId: "btc", title: "Btc", chain: "midnight" }),
    ];
    expect(filterCollections(rows, {}).map((row) => row.title)).toEqual(["Ada", "Btc"]);
    expect(filterCollections(rows, { chain: "cardano" }).map((row) => row.title)).toEqual(["Ada"]);
    expect(filterCollections(rows, { chain: "midnight" }).map((row) => row.title)).toEqual(["Btc"]);
    const listings = [
      listing({ id: "1", name: "Alpha", priceLovelace: "40" }),
      listing({ id: "2", name: "Ordinal", priceLovelace: "1", chain: "midnight" }),
    ];
    expect(filterAssets(listings, { chain: "cardano" }).map((row) => row.name)).toEqual(["Alpha"]);
    expect(filterAssets(listings, {}).map((row) => row.name)).toEqual(["Alpha", "Ordinal"]);
  });

  it("orders listings by listedAt newest first", () => {
    const rows = [
      listing({ id: "1", name: "Alpha", priceLovelace: "40", listedAt: "2026-09-21T10:00:00.000Z" }),
      listing({ id: "2", name: "Bravo", priceLovelace: "100", listedAt: "2026-09-21T12:00:00.000Z" }),
      listing({ id: "3", name: "Charlie", priceLovelace: "50" }),
    ];
    expect(sortListingsByRecent(rows).map((row) => row.name)).toEqual(["Bravo", "Alpha", "Charlie"]);
  });
});
