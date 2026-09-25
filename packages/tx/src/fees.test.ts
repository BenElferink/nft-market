import { describe, expect, it } from "vitest";
import { THEME_STORAGE_KEY } from "@aggro/types";
import { resolveTheme, themeBlockingScript } from "@aggro/types";
import {
  aggroServiceFee,
  compactNumber,
  formatUsd,
  formatUsdHint,
  saleBuyerExtra,
  sellerProceeds,
  royaltyAmount,
  TX_SERVICE_FEE,
  BULK_TX_SERVICE_FEE,
  parseRoyaltyBps,
} from "../src/fees.ts";
import {
  buyIntent,
  collectionRoyalty,
  listIntent,
  updatePriceIntent,
} from "../src/intents.ts";
import type { Listing } from "@aggro/types";

const listing = (overrides: Partial<Listing> = {}): Listing => ({
  id: "1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: {
    policyId: "p".repeat(56),
    assetName: "01",
    unit: `${"p".repeat(56)}01`,
  },
  name: "Hero",
  image: "",
  priceLovelace: "200000000",
  seller:
    "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
  collectionPolicyId: "p".repeat(56),
  ...overrides,
});

describe("service fee", () => {
  it("is 2 ADA for a single asset and 10 ADA for bulk", () => {
    expect(aggroServiceFee(1)).toBe(TX_SERVICE_FEE);
    expect(aggroServiceFee(2)).toBe(BULK_TX_SERVICE_FEE);
    expect(saleBuyerExtra()).toBe(TX_SERVICE_FEE);
    expect(saleBuyerExtra(4)).toBe(BULK_TX_SERVICE_FEE);
  });

  it("takes royalty from listed price for the seller and leaves the service on top", () => {
    expect(royaltyAmount(100_000_000n, 500n)).toBe(5_000_000n);
    expect(sellerProceeds(100_000_000n, 500n)).toBe(95_000_000n);
    expect(sellerProceeds(200_000_000n, 0n)).toBe(200_000_000n);
    expect(sellerProceeds(200_000_000n, 500n)).toBe(190_000_000n);
  });

  it("treats missing or blank royalties as none", () => {
    expect(parseRoyaltyBps(undefined)).toBe(0n);
    expect(parseRoyaltyBps(null)).toBe(0n);
    expect(parseRoyaltyBps("")).toBe(0n);
    expect(parseRoyaltyBps("not-a-number")).toBe(0n);
    expect(parseRoyaltyBps(0)).toBe(0n);
    expect(parseRoyaltyBps(500)).toBe(500n);
    expect(royaltyAmount(200_000_000n)).toBe(0n);
    expect(sellerProceeds(200_000_000n, undefined)).toBe(200_000_000n);
  });
});

describe("theme", () => {
  it("uses a stored manual choice", () => {
    expect(resolveTheme("light", () => ({ matches: true }))).toBe("light");
    expect(resolveTheme("dark", () => ({ matches: false }))).toBe("dark");
  });

  it("follows system dark", () => {
    expect(
      resolveTheme("system", (q) => ({ matches: q.includes("dark") })),
    ).toBe("dark");
  });

  it("follows system light", () => {
    expect(resolveTheme(null, (q) => ({ matches: q.includes("light") }))).toBe(
      "light",
    );
  });

  it("falls back to dark when matchMedia is missing", () => {
    expect(resolveTheme("system", null)).toBe("dark");
    expect(resolveTheme(undefined, undefined)).toBe("dark");
  });

  it("falls back to dark when matchMedia throws", () => {
    expect(
      resolveTheme("system", () => {
        throw new Error("nope");
      }),
    ).toBe("dark");
  });

  it("embeds the storage key in the blocking script", () => {
    expect(themeBlockingScript(THEME_STORAGE_KEY)).toContain(THEME_STORAGE_KEY);
  });
});

describe("intents", () => {
  it("adds 2 ADA service on a single list and no seller tax", () => {
    const intent = listIntent([{ priceLovelace: "10000000", name: "x" }]);
    expect(intent.payouts.find((payout) => payout.label === "Ask")?.lovelace).toBe("10000000");
    expect(intent.payouts.find((payout) => payout.label === "Aggro service fee")?.lovelace).toBe(
      TX_SERVICE_FEE.toString(),
    );
    expect(
      intent.notes.some((n) => n.toLowerCase().includes("service fee")),
    ).toBe(false);
  });

  it("does not rewrite a foreign buy beyond attaching the service fee", () => {
    const intent = buyIntent([listing({ venue: "jpg-v3" })], 500n, "addr_royalty");
    expect(intent.notes.some((n) => n.includes("third-party contract"))).toBe(true);
    expect(intent.payouts.find((p) => p.label === "Seller")?.lovelace).toBe("190000000");
  });

  it("gives the seller the full listing minus royalties and adds 2 ADA for the buyer", () => {
    const intent = buyIntent([listing()], 0n, "addr_royalty");
    expect(intent.payouts.find((p) => p.label === "Seller")?.lovelace).toBe("200000000");
    expect(intent.payouts.find((p) => p.label === "Aggro service fee")?.lovelace).toBe(
      TX_SERVICE_FEE.toString(),
    );
  });

  it("applies each listing's collection royalty in a bulk buy", () => {
    const hero = listing({ priceLovelace: "100000000" });
    const relic = listing({
      id: "2",
      name: "Relic",
      collectionPolicyId: "b".repeat(56),
      priceLovelace: "100000000",
    });
    const intent = buyIntent([hero, relic], (item) =>
      collectionRoyalty(item, [
        { policyId: "p".repeat(56), royaltyBps: 500, ownerAddress: "addr_hero" },
        { policyId: "b".repeat(56), royaltyBps: 200, ownerAddress: "addr_relic" },
      ]),
    );
    expect(intent.payouts.filter((payout) => payout.label === "Collection royalties")).toEqual([
      expect.objectContaining({ address: "addr_hero", lovelace: "5000000" }),
      expect.objectContaining({ address: "addr_relic", lovelace: "2000000" }),
    ]);
  });

  it("rejects bulk over the tx cap", () => {
    expect(() =>
      listIntent(
        Array.from({ length: 11 }, () => ({ priceLovelace: "1", name: "x" })),
      ),
    ).toThrow(/10/);
  });

  it("updates price in place on Aggro and refuses third-party price updates", () => {
    const aggro = updatePriceIntent(listing({ priceLovelace: "42000000" }), "88000000");
    expect(aggro.kind).toBe("update-price");
    expect(aggro.venue).toBe("aggro");
    expect(aggro.notes.some((note) => note.includes("Update redeemer"))).toBe(true);
    expect(() =>
      updatePriceIntent(listing({ venue: "jpg-v3", priceLovelace: "42000000" }), "88000000"),
    ).toThrow(/not available on JPG Store/);
  });
});

describe("compactNumber", () => {
  it("shortens thousands, millions, billions, and trillions", () => {
    expect(compactNumber(0)).toBe("0");
    expect(compactNumber(999)).toBe("999");
    expect(compactNumber(1000)).toBe("1k");
    expect(compactNumber(2300)).toBe("2.3k");
    expect(compactNumber(1_150_000)).toBe("1.15m");
    expect(compactNumber(2_000_000_000)).toBe("2b");
    expect(compactNumber(3_400_000_000_000)).toBe("3.4t");
    expect(compactNumber(-2300)).toBe("-2.3k");
  });
});

describe("USD from ADA", () => {
  it("formats a compact dollar hint next to lovelace", () => {
    expect(formatUsd(21)).toBe("$21.00");
    expect(formatUsd(0.004)).toBe("<$0.01");
    expect(formatUsd(1234)).toBe("$1.23k");
    expect(formatUsdHint("42000000", 0.5)).toBe("($21.00)");
    expect(formatUsdHint(90_000_000n, 0.5)).toBe("($45.00)");
    expect(formatUsdHint("0", 0.5)).toBeNull();
    expect(formatUsdHint("42000000", 0)).toBeNull();
  });
});
