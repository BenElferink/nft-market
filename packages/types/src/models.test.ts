import { describe, expect, it } from "vitest";
import { listingHasAsk } from "./models.ts";
import { marketOrderCan } from "./market-profile.ts";
import { VENUE_ADDRESSES } from "./venues.ts";

describe("explicit native price and owner recovery rows", () => {
  it("distinguishes zero ADA recovery and token asks from unlisted stubs", () => {
    const base = { seller: "owner", priceLovelace: "0" };
    expect(listingHasAsk(base)).toBe(false);
    expect(listingHasAsk({ ...base, recoveryOnly: true })).toBe(true);
    expect(listingHasAsk({ ...base, nativePrice: { policyId: "ab".repeat(28), assetName: "", quantity: "100", anyToken: false } })).toBe(true);
    expect(listingHasAsk({ ...base, seller: "", recoveryOnly: true })).toBe(false);
    expect(listingHasAsk({ ...base, nativePrice: { policyId: "ab", assetName: "", quantity: "100", anyToken: false } })).toBe(false);
    expect(listingHasAsk({ ...base, priceAssets: [{ unit: "ab".repeat(28), quantity: "100" }] })).toBe(true);
    expect(listingHasAsk({ ...base, priceAssets: [{ unit: "ab".repeat(28), quantity: "0" }] })).toBe(false);
    expect(listingHasAsk({ ...base, priceAssets: [{ unit: "ab".repeat(28), quantity: "100" }, { unit: "ab".repeat(28), quantity: "100" }] })).toBe(false);
  });
  it("never turns recovery decoding into purchase, migration or fill permission", () => {
    const row = { venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], recoveryOnly: true };
    expect(marketOrderCan(row,"unlist")).toBe(true);
    for (const action of ["buy","migrate","acceptOffer"] as const) expect(marketOrderCan(row,action)).toBe(false);
  });
});
