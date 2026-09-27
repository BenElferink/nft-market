import { describe, expect, it } from "vitest";
import { synthesizeCollections, mergeCollectionCms } from "./collections.ts";
import { emptyCatalog } from "./seed.ts";
import { DEFAULT_COLLECTION_OWNER } from "@aggro/types";

describe("synthesizeCollections", () => {
  it("groups policies from listings and keeps CMS title", () => {
    const policy = "ab".repeat(28);
    const catalog = emptyCatalog();
    catalog.listings = [
      {
        id: "1",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "aa", index: 0 },
        asset: { policyId: policy, assetName: "01", unit: `${policy}01` },
        name: "SpaceBud #1",
        image: "https://ipfs.io/ipfs/QmA",
        priceLovelace: "50000000",
        seller: "addr",
        collectionPolicyId: policy,
      },
      {
        id: "2",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "bb", index: 0 },
        asset: { policyId: policy, assetName: "02", unit: `${policy}02` },
        name: "SpaceBud #2",
        image: "",
        priceLovelace: "40000000",
        seller: "addr",
        collectionPolicyId: policy,
      },
    ];
    catalog.collections = [
      {
        policyId: policy,
        title: "SpaceBudz",
        description: "CMS",
        logo: "logo.png",
        banner: "banner.png",
        socials: { twitter: "spacebudz" },
        ownerAddress: DEFAULT_COLLECTION_OWNER,
        royaltyBps: 200,
      },
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.title).toBe("SpaceBudz");
    expect(row?.floorLovelace).toBe("40000000");
    expect(row?.logo).toBe("logo.png");
    expect(row?.description).toBe("CMS");
  });

  it("owner CMS merge does not clobber derived stats", () => {
    const policy = "ab".repeat(28);
    const existing = {
      policyId: policy,
      title: "SpaceBudz",
      description: "CMS",
      logo: "logo.png",
      banner: "banner.png",
      socials: { twitter: "spacebudz" },
      ownerAddress: DEFAULT_COLLECTION_OWNER,
      royaltyBps: 200,
      floorLovelace: "40000000",
      volumeLovelace: "120000000",
      assetsComplete: true,
    };
    const saved = mergeCollectionCms(existing, { ...existing, title: "Renamed", floorLovelace: "1" });
    expect(saved.title).toBe("Renamed");
    expect(saved.floorLovelace).toBe("40000000");
    expect(saved.volumeLovelace).toBe("120000000");
    expect(saved.royaltyBps).toBe(200);
    expect(saved.assetsComplete).toBe(true);
  });
});
