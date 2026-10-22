import { describe, expect, it } from "vitest";
import type { Offer } from "@aggro/types";
import { collectionOfferDepth, depthPlot, offerMeetsFloor } from "./offer-depth";

const policy = "a".repeat(56);

function offer(overrides: Partial<Offer> & Pick<Offer, "id" | "amountLovelace">): Offer {
  return {
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    kind: "collection",
    policyId: policy,
    offeror: "addr",
    ...overrides,
  };
}

describe("collectionOfferDepth", () => {
  it("ignores asset bids and accumulates ADA at or above each collection price", () => {
    const levels = collectionOfferDepth([
      offer({ id: "top", amountLovelace: "35000000" }),
      offer({ id: "mid", amountLovelace: "20000000" }),
      offer({ id: "low", amountLovelace: "10000000" }),
      offer({ id: "asset", kind: "asset", assetName: "01", amountLovelace: "90000000" }),
      offer({ id: "dup", amountLovelace: "20000000" }),
      offer({ id: "recovery", amountLovelace: "1000000000", recoveryOnly: true }),
      offer({ id: "native", amountLovelace: "1000000000", amountAssets: [{ unit: policy, quantity: "500" }] }),
      offer({ id: "malformed", amountLovelace: "not-an-amount" }),
    ]);
    expect(levels.map((level) => level.priceLovelace)).toEqual(["35000000", "20000000", "10000000"]);
    expect(levels.map((level) => level.count)).toEqual([1, 2, 1]);
    expect(levels.map((level) => level.cumulativeLovelace)).toEqual(["35000000", "75000000", "85000000"]);
  });

  it("places the floor on the plot domain so the gap to best bid is visible", () => {
    const plot = depthPlot(
      collectionOfferDepth([offer({ id: "bid", amountLovelace: "35000000" })]),
      "42000000",
    );
    expect(plot.floorX).toBe(42);
    expect(plot.xMax).toBeGreaterThan(42);
    expect(plot.points[0]?.y).toBe(35);
  });

  it("marks bids at or above the floor", () => {
    expect(offerMeetsFloor("42000000", "42000000")).toBe(true);
    expect(offerMeetsFloor("43000000", "42000000")).toBe(true);
    expect(offerMeetsFloor("41000000", "42000000")).toBe(false);
    expect(offerMeetsFloor("42000000")).toBe(false);
  });
});
