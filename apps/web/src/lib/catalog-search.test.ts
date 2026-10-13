import { describe, expect, it } from "vitest";
import { searchCatalog } from "./catalog-search";
import type { CollectionRecord, Listing } from "@aggro/types";

const policy = "a".repeat(56);
const collections: CollectionRecord[] = [
  {
    policyId: policy,
    title: "Aggro Heroes",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    assetCount: 4,
    nftCount: 4,
  },
];
const listings: Listing[] = [
  {
    id: "1",
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    asset: { quantity: "1",  policyId: policy, assetName: "416c706861", unit: `${policy}416c706861` },
    name: "Alpha",
    image: "",
    priceLovelace: "1",
    seller: "addr",
    collectionPolicyId: policy,
  },
];

describe("searchCatalog", () => {
  it("matches collection name, policy id, asset name, and asset id without case", () => {
    expect(searchCatalog({ listings, collections }, "aggro heroes")[0]?.kind).toBe("collection");
    expect(searchCatalog({ listings, collections }, policy.toUpperCase())[0]?.href).toContain("/collections/cardano/");
    expect(searchCatalog({ listings, collections }, "AlPhA").some((hit) => hit.kind === "asset")).toBe(true);
    expect(searchCatalog({ listings, collections }, `${policy}416c706861`).some((hit) => hit.href.endsWith(`${policy}416c706861`)),
    ).toBe(true);
    expect(searchCatalog({ listings, collections }, `0x${policy}`)[0]?.kind).toBe("collection");
    expect(searchCatalog({ listings, collections }, `  ${policy}  `)[0]?.kind).toBe("collection");
  });

  it("skips token-only collections and still lists one that has catalog NFTs", () => {
    const open = { ...collections[0], policyId: "b".repeat(56), title: "Still indexing", nftCount: 2, assetsComplete: false };
    const empty = { ...collections[0], policyId: "c".repeat(56), title: "Empty policy", nftCount: 0, assetsComplete: true };
    const hits = searchCatalog({ listings, collections: [open, empty] }, "policy");
    expect(hits.map((hit) => hit.title)).toEqual([]);
    expect(searchCatalog({ listings, collections: [open, empty] }, "still")[0]?.title).toBe("Still indexing");
    expect(searchCatalog({ listings, collections: [open, empty] }, "empty")).toEqual([]);
  });

  it("returns nothing for empty, whitespace, or miss queries", () => {
    expect(searchCatalog({ listings, collections }, "")).toEqual([]);
    expect(searchCatalog({ listings, collections }, "   ")).toEqual([]);
    expect(searchCatalog({ listings, collections }, "zzzz")).toEqual([]);
    expect(searchCatalog({ listings, collections }, "<script>")).toEqual([]);
  });
});
