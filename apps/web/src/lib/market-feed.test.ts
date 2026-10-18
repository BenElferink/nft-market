import { describe, expect, it } from "vitest";
import type { Listing, Sale } from "@aggro/types";
import { filterMarketFeed } from "./market-feed";

const asOf = Date.parse("2026-10-17T12:00:00Z");
const asset = {
  policyId: "aabb",
  assetName: "01",
  unit: "aabb01",
  quantity: "1",
};
function listing(id: string, delta = 0): Listing {
  return {
    id,
    asset,
    name: id,
    collectionPolicyId: "aabb",
    venue: "aggro",
    priceLovelace: "1000000",
    seller: "seller",
    image: "",
    utxo: { txHash: "ab", index: 0 },
    listedAt: new Date(asOf - delta).toISOString(),
  };
}
function sale(id: string, delta = 0): Sale {
  return {
    ...listing(id, delta),
    soldAt: new Date(asOf - delta).toISOString(),
  };
}
const defaults = { query: "", range: 1, asOf };

describe("matching compact market feeds", () => {
  it.each([listing, sale])(
    "uses inclusive snapshot and cutoff boundaries, excludes future/invalid dates and orders chronologically",
    (create) => {
      const rows = [
        create("Cutoff", 86_400_000),
        create("Newest"),
        create("Older", 1000),
        create("Too old", 86_400_001),
        create("Future", -1),
      ];
      expect(filterMarketFeed(rows, defaults).map((row) => row.id)).toEqual([
        "Newest",
        "Older",
        "Cutoff",
      ]);
      expect(rows.map((row) => row.id)).toEqual([
        "Cutoff",
        "Newest",
        "Older",
        "Too old",
        "Future",
      ]);
    },
  );
  it("combines query, chain, venue and range identically for listings and sales, including legacy absent chain", () => {
    for (const create of [listing, sale]) {
      const rows = [
        create("Alpha", 2 * 86_400_000),
        { ...create("Beta"), chain: "midnight" as const },
        { ...create("Gamma"), venue: "jpg-v3" as const },
      ];
      expect(
        filterMarketFeed(rows, {
          ...defaults,
          query: "  ALPHA ",
          chain: "cardano",
          venue: "aggro",
          range: 7,
        }).map((row) => row.id),
      ).toEqual(["Alpha"]);
      expect(
        filterMarketFeed(rows, {
          ...defaults,
          query: "JPG Store",
          venue: "jpg-v3",
        }).map((row) => row.id),
      ).toEqual(["Gamma"]);
      expect(
        filterMarketFeed(rows, {
          ...defaults,
          query: "AABB01",
          chain: "midnight",
        }).map((row) => row.id),
      ).toEqual(["Beta"]);
    }
  });
  it("retains every eligible result beyond ten and does not turn undated listings into recent activity", () => {
    const rows = Array.from({ length: 500 }, (_, index) =>
      listing(`${index}`, index),
    );
    expect(filterMarketFeed(rows, defaults)).toHaveLength(500);
    expect(
      filterMarketFeed(
        [
          { ...listing("missing"), listedAt: undefined },
          { ...listing("bad"), listedAt: "invalid" },
        ],
        defaults,
      ),
    ).toEqual([]);
  });
  it.each([listing, sale])(
    "All time retains old and undated rows, sorts undated last, and excludes known future rows",
    (create) => {
      const undatedA = {
        ...create("Undated A"),
        listedAt: undefined,
        ...("soldAt" in create("x") ? { soldAt: "invalid" } : {}),
      };
      const undatedB = {
        ...create("Undated B"),
        listedAt: "invalid",
        ...("soldAt" in create("x") ? { soldAt: "" } : {}),
      };
      const rows = [
        undatedB,
        create("Old active", 365 * 86_400_000),
        create("Future", -1),
        undatedA,
        create("Latest"),
      ];
      expect(
        filterMarketFeed(rows, { ...defaults, range: "all" }).map(
          (item) => item.id,
        ),
      ).toEqual(["Latest", "Old active", "Undated A", "Undated B"]);
      expect(
        filterMarketFeed(rows, { ...defaults, range: 1 }).map(
          (item) => item.id,
        ),
      ).toEqual(["Latest"]);
    },
  );
});
