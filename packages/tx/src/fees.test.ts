import {
  SERVICE_ADDRESS,
  THEME_STORAGE_KEY,
  resolveTheme,
  themeBlockingScript,
  type Listing,
} from "@aggro/types";
import { describe, expect, it } from "vitest";
import {
  aggroServiceFee,
  loyaltyTier,
  feeQuoteServiceFee,
  applyFeeQuote,
  type FeeQuote,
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

const listing = (overrides: Partial<Listing> = {}): Listing => ({
  id: "1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: {
    policyId: "p".repeat(56),
    assetName: "01",
    unit: `${"p".repeat(56)}01`,
    quantity: "1",
  },
  name: "Hero",
  image: "",
  priceLovelace: "200000000",
  seller: SERVICE_ADDRESS,
  collectionPolicyId: "p".repeat(56),
  ...overrides,
});

describe("service fee", () => {
  it("is 5 ADA for a single asset and 25 ADA for bulk", () => {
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
  it("adds 5 ADA service on a single list and no seller tax", () => {
    const intent = listIntent([{ priceLovelace: "10000000", name: "x" }]);
    expect(intent.payouts.find((payout) => payout.label === "Ask")?.lovelace).toBe("10000000");
    expect(intent.payouts.find((payout) => payout.label === "Aggro service fee")?.lovelace).toBe(
      TX_SERVICE_FEE.toString(),
    );
    expect(
      intent.notes.some((n) => n.toLowerCase().includes("service fee")),
    ).toBe(false);
  });

  it("refuses a foreign buy without a verified script-hash spending profile", () => {
    expect(() => buyIntent([listing({ venue: "cnftio" })], 0n, "")).toThrow(/verified contract profile/);
  });

  it("gives the seller the full listing minus royalties and adds 5 ADA for the buyer", () => {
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


describe("loyalty fee snapshots", () => {
  const quote = (patch: Partial<FeeQuote> = {}): FeeQuote => ({ id: "quote", programId: "program", network: "mainnet", releaseId: "release", changeAddress: SERVICE_ADDRESS, action: "list", assetCount: 1, confirmedCount: 100, tier: 1, serviceLovelace: "4000000", expiresAt: new Date(Date.now() + 60_000).toISOString(), expiresAtSlot: "9999999999", identityVerified: true, ...patch });
  it.each([[0,0,5,25],[99,0,5,25],[100,1,4,20],[199,1,4,20],[200,2,3,15],[299,2,3,15],[300,3,2,10],[1000,3,2,10]])("uses confirmed boundary %s", (count,tier,single,batch) => {
    expect(loyaltyTier(count)).toBe(tier);
    expect(aggroServiceFee(1,count)).toBe(BigInt(single) * 1_000_000n);
    expect(aggroServiceFee(2,count)).toBe(BigInt(batch) * 1_000_000n);
    expect(aggroServiceFee(10,count)).toBe(BigInt(batch) * 1_000_000n);
  });
  it.each([-1, 0.5, NaN, Infinity, Number.MAX_SAFE_INTEGER + 1])("rejects invalid confirmed count %s", count => expect(() => aggroServiceFee(1,count)).toThrow(/count/));
  it.each([0, -1, 1.5, 11, NaN])("rejects invalid asset count %s", count => expect(() => aggroServiceFee(count)).toThrow(/assets/));
  it("applies the quoted amount to the existing confirmation line", () => {
    const intent = applyFeeQuote(listIntent([{ priceLovelace: "10000000", name: "x" }]), quote());
    expect(intent.payouts.find(row => row.label === "Aggro service fee")?.lovelace).toBe("4000000");
    expect(intent.feeQuote.tier).toBe(1);
  });
  it.each([{ assetCount: 2 },{ tier: 2 },{ serviceLovelace: "2000000" },{ expiresAt: "invalid" },{ expiresAt: "2000-01-01T00:00:00Z" },{ expiresAtSlot: "0" },{ identityVerified: false }])("rejects invalid snapshot %j", patch => expect(() => feeQuoteServiceFee(quote(patch), { assetCount: 1 })).toThrow());
  it("accepts the explicit base breakdown for an unverified wallet with no holder benefits", () => {
    expect(feeQuoteServiceFee(quote({confirmedCount:0,tier:0,identityVerified:false,baseServiceLovelace:"5000000",serviceLovelace:"5000000",holderDiscountLovelace:"0",holderCategories:[],holderEvidence:[],benefitsConfigVersion:"v1"}),{assetCount:1})).toBe(5_000_000n);
  });
  it.each(["network", "releaseId", "changeAddress", "action"] as const)("binds %s", key => expect(() => feeQuoteServiceFee(quote(), { assetCount: 1, [key]: "different" })).toThrow(/differs/));
});


describe("holder category fee ladder", () => {
  it("applies each category once after all four base tiers for one, two and ten assets", () => {
    for (const assetCount of [1, 2, 10]) for (let tier = 0; tier < 4; tier++) for (let categories = 0; categories <= 2; categories++) {
      const base = BigInt(5 - tier) * (assetCount === 1 ? 1_000_000n : 5_000_000n);
      const discount = BigInt(categories) * (assetCount === 1 ? 1_000_000n : 5_000_000n);
      expect(aggroServiceFee(assetCount, tier * 100, categories)).toBe(base > discount ? base - discount : 0n);
    }
    expect(aggroServiceFee(1, 300, 1)).toBe(1_000_000n);
    expect(aggroServiceFee(1, 300, 2)).toBe(0n);
    expect(aggroServiceFee(10, 300, 2)).toBe(0n);
    expect(() => aggroServiceFee(1, 300, 3)).toThrow(/category/);
  });
});
