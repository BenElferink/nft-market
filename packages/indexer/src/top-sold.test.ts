import { describe, expect, it } from "vitest";
import { listingsFromSales, rankCollectionsBySales, saleWindowLabel, topSoldSales } from "./top-sold.ts";
import type { CollectionRecord, Listing, Sale } from "@aggro/types";

const now = Date.parse("2026-09-21T12:00:00.000Z");
const hour = 60 * 60 * 1000;

function sale(opts: { id: string; unit: string; price: string; hoursAgo: number; chain?: Sale["chain"] }): Sale {
  return {
    id: opts.id,
    venue: "aggro",
    chain: opts.chain ?? "cardano",
    asset: { policyId: "aa", assetName: opts.unit, unit: opts.unit },
    name: opts.unit,
    image: "",
    priceLovelace: opts.price,
    soldAt: new Date(now - opts.hoursAgo * hour).toISOString(),
    collectionPolicyId: "aa",
  };
}

describe("topSoldSales", () => {
  it("uses 24h when that window has fills, ranked by price", () => {
    const result = topSoldSales(
      [
        sale({ id: "low", unit: "a", price: "1000000", hoursAgo: 2 }),
        sale({ id: "high", unit: "b", price: "9000000", hoursAgo: 3 }),
        sale({ id: "old", unit: "c", price: "99000000", hoursAgo: 48 }),
      ],
      { now, limit: 5 },
    );
    expect(saleWindowLabel(result.windowDays)).toBe("24h");
    expect(result.sales.map((item) => item.id)).toEqual(["high", "low"]);
  });

  it("widens to 30d when shorter windows are empty", () => {
    const result = topSoldSales(
      [sale({ id: "month", unit: "e", price: "8000000", hoursAgo: 200 })],
      { now, limit: 5 },
    );
    expect(saleWindowLabel(result.windowDays)).toBe("30d");
    expect(result.sales.map((item) => item.id)).toEqual(["month"]);
  });

  it("widens to 7d when 24h is empty", () => {
    const result = topSoldSales(
      [
        sale({ id: "week", unit: "d", price: "5000000", hoursAgo: 40 }),
        sale({ id: "month", unit: "e", price: "8000000", hoursAgo: 200 }),
      ],
      { now, limit: 5 },
    );
    expect(saleWindowLabel(result.windowDays)).toBe("7d");
    expect(result.sales.map((item) => item.id)).toEqual(["week"]);
  });

  it("stays in a pinned window even when it is empty", () => {
    const result = topSoldSales(
      [sale({ id: "week", unit: "d", price: "5000000", hoursAgo: 40 })],
      { now, limit: 10, windowDays: 1 },
    );
    expect(result.windowDays).toBe(1);
    expect(result.sales).toHaveLength(0);
  });

  it("includes shorter fills when ranking a longer pinned range", () => {
    const result = topSoldSales(
      [
        sale({ id: "day", unit: "a", price: "2000000", hoursAgo: 2 }),
        sale({ id: "week", unit: "d", price: "9000000", hoursAgo: 40 }),
      ],
      { now, limit: 10, windowDays: 7 },
    );
    expect(result.sales.map((item) => item.id)).toEqual(["week", "day"]);
  });

  it("keeps the highest sale per asset in the window", () => {
    const result = topSoldSales(
      [
        sale({ id: "first", unit: "same", price: "2000000", hoursAgo: 1 }),
        sale({ id: "second", unit: "same", price: "8000000", hoursAgo: 2 }),
      ],
      { now, limit: 5 },
    );
    expect(result.sales).toHaveLength(1);
    expect(result.sales[0]?.id).toBe("second");
  });
});

describe("listingsFromSales", () => {
  it("overlays sale price onto a live listing when the unit is still on the book", () => {
    const live: Listing = {
      id: "ask",
      venue: "jpg-v3",
      chain: "cardano",
      utxo: { txHash: "tx", index: 0 },
      asset: { policyId: "aa", assetName: "a", unit: "a" },
      name: "Alpha",
      image: "/x",
      priceLovelace: "42000000",
      seller: "addr",
      collectionPolicyId: "aa",
    };
    const sold = sale({ id: "fill", unit: "a", price: "88000000", hoursAgo: 1 });
    expect(listingsFromSales([sold], [live])[0]?.priceLovelace).toBe("88000000");
    expect(listingsFromSales([sold], [live])[0]?.id).toBe("ask");
  });
});

function collection(policyId: string, title: string): CollectionRecord {
  return {
    policyId,
    chain: "cardano",
    title,
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    royaltyBps: 0,
  };
}

describe("rankCollectionsBySales", () => {
  it("sorts by window volume and drops collections with no fills", () => {
    const heroes = collection("aa", "Heroes");
    const relics = collection("bb", "Relics");
    const idle = collection("cc", "Idle");
    const ranked = rankCollectionsBySales(
      [idle, relics, heroes],
      [
        { ...sale({ id: "h1", unit: "a", price: "1000000", hoursAgo: 2 }), collectionPolicyId: "aa" },
        { ...sale({ id: "h2", unit: "b", price: "1000000", hoursAgo: 3 }), collectionPolicyId: "aa" },
        { ...sale({ id: "r1", unit: "c", price: "9000000", hoursAgo: 4 }), collectionPolicyId: "bb" },
        { ...sale({ id: "old", unit: "d", price: "99000000", hoursAgo: 48 }), collectionPolicyId: "bb" },
      ],
      { now, windowDays: 1 },
    );
    expect(ranked.map((row) => row.collection.title)).toEqual(["Relics", "Heroes"]);
    expect(ranked.map((row) => row.salesCount)).toEqual([1, 2]);
    expect(ranked.map((row) => row.volumeLovelace)).toEqual(["9000000", "2000000"]);
  });

  it("keeps only the top N collections with fills", () => {
    const many = Array.from({ length: 12 }, (_, index) => collection(`p${index}`, `C${String(index).padStart(2, "0")}`));
    const fills = many.map((item, index) => ({
      ...sale({
        id: `s${index}`,
        unit: `u${index}`,
        price: "1000000",
        hoursAgo: 2,
      }),
      collectionPolicyId: item.policyId,
    }));
    const ranked = rankCollectionsBySales(many, fills, { now, windowDays: 1, limit: 10 });
    expect(ranked).toHaveLength(10);
    expect(ranked[0]?.collection.title).toBe("C00");
    expect(ranked.at(-1)?.collection.title).toBe("C09");
  });

  it("breaks volume ties with fill count", () => {
    const low = collection("aa", "Low");
    const high = collection("bb", "High");
    const ranked = rankCollectionsBySales(
      [low, high],
      [
        { ...sale({ id: "l1", unit: "a", price: "9000000", hoursAgo: 2 }), collectionPolicyId: "aa" },
        { ...sale({ id: "h1", unit: "b", price: "4000000", hoursAgo: 2 }), collectionPolicyId: "bb" },
        { ...sale({ id: "h2", unit: "c", price: "5000000", hoursAgo: 2 }), collectionPolicyId: "bb" },
      ],
      { now, windowDays: 1 },
    );
    expect(ranked.map((row) => row.collection.title)).toEqual(["High", "Low"]);
    expect(ranked.map((row) => row.salesCount)).toEqual([2, 1]);
  });
});
