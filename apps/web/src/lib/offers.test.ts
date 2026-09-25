import { describe, expect, it } from "vitest";
import type { Offer } from "@aggro/types";
import { assetOfferMatches, assetUnit, offersForAsset, offersForCollection } from "./offers";

const policy = "a".repeat(56);

const offer = (overrides: Partial<Offer> = {}): Offer => ({
  id: "o1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  kind: "asset",
  policyId: policy,
  assetName: "416c706861",
  amountLovelace: "70000000",
  offeror: "addr_offeror",
  ...overrides,
});

describe("offersForAsset", () => {
  const asset = { policyId: policy, assetName: "416c706861" };

  it("keeps only matching asset bids and sorts high to low", () => {
    const rows = offersForAsset(
      [
        offer({ id: "low", amountLovelace: "1000000" }),
        offer({ id: "col", kind: "collection", assetName: undefined }),
        offer({ id: "other", assetName: "01" }),
        offer({ id: "high", amountLovelace: "90000000" }),
      ],
      asset,
    );
    expect(rows.map((row) => row.id)).toEqual(["high", "low"]);
  });

  it("does not treat a collection bid as an asset bid", () => {
    expect(assetOfferMatches(offer({ kind: "collection" }), asset)).toBe(false);
    expect(assetUnit(policy, "416c706861")).toBe(`${policy}416c706861`);
  });
});

describe("offersForCollection", () => {
  it("keeps collection bids for one policy, highest first", () => {
    const rows = offersForCollection(
      [
        offer({ id: "asset", kind: "asset", amountLovelace: "90000000" }),
        offer({ id: "low", kind: "collection", assetName: undefined, amountLovelace: "10000000" }),
        offer({
          id: "other",
          kind: "collection",
          assetName: undefined,
          policyId: "b".repeat(56),
          amountLovelace: "80000000",
        }),
        offer({ id: "high", kind: "collection", assetName: undefined, amountLovelace: "35000000" }),
      ],
      policy,
    );
    expect(rows.map((row) => row.id)).toEqual(["high", "low"]);
  });
});
