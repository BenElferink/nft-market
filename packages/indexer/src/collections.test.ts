import { describe, expect, it } from "vitest";
import { synthesizeCollections, mergeCollectionCms, mergeCollectionDerived } from "./collections.ts";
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
        logo: "/media/logo",
        banner: "/media/banner",
        socials: { twitter: "spacebudz" },
        ownerAddress: DEFAULT_COLLECTION_OWNER,
        royaltyBps: 200,
      },
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.title).toBe("SpaceBudz");
    expect(row?.floorLovelace).toBe("40000000");
    expect(row?.logo).toBe("/media/logo");
    expect(row?.description).toBe("CMS");
  });

  it("owner CMS merge does not clobber derived stats", () => {
    const policy = "ab".repeat(28);
    const existing = {
      policyId: policy,
      title: "SpaceBudz",
      description: "CMS",
      logo: "/media/logo",
      banner: "/media/banner",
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

  it("does not persist listing images or generated art on collection docs", () => {
    const policy = "cd".repeat(28);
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
    ];
    const [row] = synthesizeCollections(catalog);
    expect(row?.logo).toBe("");
    expect(row?.banner).toBe("");
  });

  it("strips indexer art leftovers on derived writes", () => {
    const policy = "ef".repeat(28);
    const next = mergeCollectionDerived(
      {
        policyId: policy,
        title: "X",
        description: "",
        logo: "/api/art/x?kind=logo",
        banner: "https://ipfs.io/ipfs/QmFloor",
        socials: {},
        ownerAddress: DEFAULT_COLLECTION_OWNER,
        floorLovelace: "1",
      },
      { floorLovelace: "2" },
    );
    expect(next.logo).toBe("");
    expect(next.banner).toBe("");
    expect(next.floorLovelace).toBe("2");
  });
});
