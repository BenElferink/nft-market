import { describe, expect, it } from "vitest";
import { parseIndexerJob } from "./jobs.ts";
import { buildHomeRollup } from "./home.ts";
import { listingDocFrom, listingFromDoc } from "./db/index.ts";
import { mergeCollectionCms } from "./collections.ts";
import { sellerStakeOf } from "./stake.ts";
import { SERVICE_ADDRESS } from "@aggro/types";
import { SHELL_LISTING_CAP } from "./shell.ts";

describe("parseIndexerJob", () => {
  it("accepts start and address jobs", () => {
    expect(parseIndexerJob({ type: "start" })).toEqual({ type: "chain-start" });
    expect(parseIndexerJob({ type: "chain-start", chain: "cardano", cronFlow: true })).toEqual({
      type: "chain-start",
      chain: "cardano",
      cronFlow: true,
    });
    expect(parseIndexerJob({ type: "market-start", chain: "cardano", cronFlow: true })).toEqual({
      type: "market-start",
      chain: "cardano",
      cronFlow: true,
    });
    expect(parseIndexerJob({ type: "discover-blocks", runId: "1", fromHeight: -1, cronFlow: true })).toEqual({
      type: "discover-blocks",
      chain: "cardano",
      runId: "1",
      fromHeight: -1,
      cronFlow: true,
    });
    expect(parseIndexerJob({ type: "finish-policy", runId: "1", policyId: "ab", epoch: 3 })).toEqual({
      type: "finish-policy",
      chain: "cardano",
      runId: "1",
      policyId: "ab",
      epoch: 3,
    });
    expect(parseIndexerJob({ type: "discover-mints", runId: "1", offset: 1000 })).toEqual({
      type: "discover-mints",
      chain: "cardano",
      runId: "1",
      offset: 1000,
    });
    expect(
      parseIndexerJob({
        type: "discover-mints",
        runId: "1",
        phase: "plutus",
        nativeOffset: 100,
        plutusOffset: 2000,
      }),
    ).toEqual({
      type: "discover-mints",
      chain: "cardano",
      runId: "1",
      phase: "plutus",
      nativeOffset: 100,
      plutusOffset: 2000,
    });
    expect(parseIndexerJob({ type: "sync-policy", runId: "1", policyId: "ab" })).toEqual({
      type: "sync-policy",
      chain: "cardano",
      runId: "1",
      policyId: "ab",
    });
    expect(
      parseIndexerJob({
        type: "sync-asset",
        runId: "1",
        policyId: "ab",
        unit: `${"ab".repeat(28)}01`,
        createdAfter: 100,
        createdBefore: 10_000_100,
        match: { transactionId: "tx", outputIndex: 0, slot: 100 },
      }),
    ).toEqual({
      type: "sync-asset",
      chain: "cardano",
      runId: "1",
      policyId: "ab",
      unit: `${"ab".repeat(28)}01`,
      createdAfter: 100,
      createdBefore: 10_000_100,
      match: { transactionId: "tx", outputIndex: 0, slot: 100 },
    });
    expect(
      parseIndexerJob({
        type: "sync-policy",
        runId: "1",
        policyId: "ab",
        forceRefresh: true,
        resyncMarket: true,
      }),
    ).toEqual({
      type: "sync-policy",
      chain: "cardano",
      runId: "1",
      policyId: "ab",
      forceRefresh: true,
      resyncMarket: true,
    });
    expect(
      parseIndexerJob({
        type: "sync-market-policy",
        runId: "1",
        policyId: "ab",
        addressIndex: 1,
        kind: "sales",
        cursor: 42,
        cronFlow: true,
      }),
    ).toEqual({
      type: "sync-market-policy",
      chain: "cardano",
      runId: "1",
      policyId: "ab",
      addressIndex: 1,
      kind: "sales",
      cursor: 42,
      cronFlow: true,
    });
    expect(parseIndexerJob({ type: "scan-listings", runId: "1", address: "addr1" })).toEqual({
      type: "scan-listings",
      chain: "cardano",
      runId: "1",
      address: "addr1",
    });
    expect(parseIndexerJob({ type: "discover-address", runId: "1", page: 5 })).toEqual({
      type: "discover-mints",
      chain: "cardano",
      runId: "1",
      offset: 5,
    });
    expect(
      parseIndexerJob({ type: "scan-listings", runId: "1", address: "addr1", createdAfter: 5_000_001 }),
    ).toEqual({
      type: "scan-listings",
      chain: "cardano",
      runId: "1",
      address: "addr1",
      createdAfter: 5_000_001,
    });
    expect(parseIndexerJob({ type: "scan-address", runId: "1", address: "addr1", page: 2 })).toEqual({
      type: "scan-listings",
      chain: "cardano",
      runId: "1",
      address: "addr1",
    });
    expect(parseIndexerJob({ type: "start", chain: "midnight" })).toEqual({
      type: "chain-start",
      chain: "midnight",
    });
    expect(
      parseIndexerJob({
        type: "sync-asset",
        runId: "1",
        policyId: "ab",
        unit: `${"ab".repeat(28)}01`,
        createdAfter: 100,
        createdBefore: 10_000_100,
        match: { transactionId: "tx", outputIndex: 0, slot: 100 },
        gapFill: true,
      }),
    ).toEqual({
      type: "sync-asset",
      chain: "cardano",
      runId: "1",
      policyId: "ab",
      unit: `${"ab".repeat(28)}01`,
      createdAfter: 100,
      createdBefore: 10_000_100,
      match: { transactionId: "tx", outputIndex: 0, slot: 100 },
      gapFill: true,
    });
    expect(
      parseIndexerJob({
        type: "scan-listing",
        runId: "1",
        address: "addr1",
        createdAfter: 100,
        createdBefore: 200,
        match: { transactionId: "tx", outputIndex: 0, slot: 100 },
        gapFill: true,
      }),
    ).toMatchObject({ type: "scan-listing", gapFill: true });
  });
});

describe("listing docs", () => {
  it("denormalizes unit, price, and run for queries", () => {
    const listing = {
      id: "jpg-v3:aa#1",
      venue: "jpg-v3" as const,
      chain: "cardano" as const,
      utxo: { txHash: "aa", index: 1 },
      asset: { policyId: "p".repeat(56), assetName: "01", unit: `${"p".repeat(56)}01` },
      name: "Bud",
      image: "",
      priceLovelace: "40000000",
      seller: SERVICE_ADDRESS,
      collectionPolicyId: "p".repeat(56),
      listedAt: "2026-01-01T00:00:00.000Z",
    };
    const doc = listingDocFrom(listing, "run-1", true);
    expect(doc.chain).toBe("cardano");
    expect(doc.unit).toBe(listing.asset.unit);
    expect(doc.priceNum).toBe(40_000_000);
    expect(doc.needsMeta).toBe(true);
    expect(doc.sellerStake).toBe("stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7");
    expect(listingFromDoc(doc).id).toBe(listing.id);
    expect(listingFromDoc(doc).priceLovelace).toBe("40000000");
    expect(listingFromDoc(doc).listedAt).toBe(listing.listedAt);
  });

  it("omits listedAt when the listing has no on-chain time yet", () => {
    const doc = listingDocFrom(
      {
        id: "jpg-v3:aa#1",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "aa", index: 1 },
        asset: { policyId: "p".repeat(56), assetName: "01", unit: `${"p".repeat(56)}01` },
        name: "Bud",
        image: "",
        priceLovelace: "40000000",
        seller: SERVICE_ADDRESS,
        collectionPolicyId: "p".repeat(56),
      },
      "run-1",
      false,
    );
    expect(doc.listedAt).toBeUndefined();
    expect(doc.listedAtMs).toBeTypeOf("number");
    expect(listingFromDoc(doc).listedAt).toBe(new Date(doc.listedAtMs).toISOString());
  });

  it("reconstructs listedAt from listedAtMs when the string field is missing", () => {
    const doc = listingDocFrom(
      {
        id: "jpg-v3:aa#1",
        venue: "jpg-v3",
        chain: "cardano",
        utxo: { txHash: "aa", index: 1 },
        asset: { policyId: "p".repeat(56), assetName: "01", unit: `${"p".repeat(56)}01` },
        name: "Bud",
        image: "",
        priceLovelace: "40000000",
        seller: SERVICE_ADDRESS,
        collectionPolicyId: "p".repeat(56),
      },
      "run-1",
      false,
    );
    delete doc.listedAt;
    expect(listingFromDoc(doc).listedAt).toBe(new Date(doc.listedAtMs).toISOString());
  });
});

describe("buildHomeRollup", () => {
  it("caps listings and precomputes top sold windows", () => {
    const policy = "ab".repeat(28);
    const listings = Array.from({ length: SHELL_LISTING_CAP + 5 }, (_, i) => ({
      id: `l${i}`,
      venue: "aggro" as const,
      chain: "cardano" as const,
      utxo: { txHash: `${i}`, index: 0 },
      asset: { policyId: policy, assetName: `${i}`, unit: `${policy}${i}` },
      name: `N${i}`,
      image: "",
      priceLovelace: "1000000",
      seller: "addr",
      collectionPolicyId: policy,
      listedAt: new Date(Date.now() - i * 1000).toISOString(),
    }));
    const sales = [
      {
        id: "sale:1",
        venue: "aggro" as const,
        chain: "cardano" as const,
        asset: listings[0]!.asset,
        name: "N0",
        image: "",
        priceLovelace: "5000000",
        soldAt: new Date().toISOString(),
        collectionPolicyId: policy,
      },
    ];
    const collections = [
      {
        policyId: policy,
        title: "Demo",
        description: "",
        logo: "",
        banner: "",
        socials: {},
        ownerAddress: SERVICE_ADDRESS,
        nftCount: 1,
      },
    ];
    const home = buildHomeRollup({
      listings,
      offers: [],
      sales,
      collections,
      offerCount: 0,
      collectionBidCount: 0,
    });
    expect(home.topSold[1][0]?.name).toBe("N0");
    expect(home.topCollections[1][0]?.collection.title).toBe("Demo");
    expect(home.offerTvlLovelace).toBe("0");
    expect(home.volume24hLovelace).toBe("5000000");
    expect(home.listingCount).toBe(listings.length);
    expect(home.collectionCount).toBe(1);
    expect("listings" in home).toBe(false);
  });
});

describe("mergeCollectionCms", () => {
  it("keeps indexer floor and volume when the owner edits title", () => {
    const policy = "cd".repeat(28);
    const existing = {
      policyId: policy,
      title: "Old",
      description: "",
      logo: "/media/logo.png",
      banner: "",
      socials: { twitter: "x" },
      ownerAddress: SERVICE_ADDRESS,
      floorLovelace: "2000000",
      volumeLovelace: "9000000",
    };
    const next = mergeCollectionCms(existing, { ...existing, title: "New", floorLovelace: "1" });
    expect(next.title).toBe("New");
    expect(next.floorLovelace).toBe("2000000");
    expect(next.volumeLovelace).toBe("9000000");
  });
});

describe("sellerStakeOf", () => {
  it("derives stake from a base payment address", () => {
    expect(sellerStakeOf(SERVICE_ADDRESS)).toBe(
      "stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7",
    );
    expect(sellerStakeOf("unknown")).toBeUndefined();
  });
});
