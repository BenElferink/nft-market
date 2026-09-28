import { describe, expect, it } from "vitest";
import { sumOfferTvlLovelace, sumSaleVolumeLovelace } from "./stats.ts";

describe("market summary stats", () => {
  it("sums ADA locked in asset and collection offers", () => {
    const tvl = sumOfferTvlLovelace([
      {
        id: "1",
        venue: "aggro",
        chain: "cardano",
        utxo: { txHash: "aa", index: 0 },
        kind: "asset",
        policyId: "a".repeat(56),
        amountLovelace: "10000000",
        offeror: "addr",
      },
      {
        id: "2",
        venue: "jpg-v2",
        chain: "cardano",
        utxo: { txHash: "bb", index: 0 },
        kind: "collection",
        policyId: "b".repeat(56),
        amountLovelace: "25000000",
        offeror: "addr",
      },
    ]);
    expect(tvl).toBe("35000000");
  });

  it("sums sale volume inside a window", () => {
    const now = Date.parse("2026-09-21T12:00:00.000Z");
    const volume = sumSaleVolumeLovelace(
      [
        {
          id: "s1",
          venue: "aggro",
          chain: "cardano",
          asset: {
            policyId: "a".repeat(56),
            assetName: "01",
            unit: `${"a".repeat(56)}01`,
          },
          name: "Alpha",
          image: "",
          priceLovelace: "50000000",
          seller: "addr",
          buyer: "addr2",
          collectionPolicyId: "a".repeat(56),
          soldAt: "2026-09-21T10:00:00.000Z",
        },
        {
          id: "s2",
          venue: "jpg-v3",
          chain: "cardano",
          asset: {
            policyId: "a".repeat(56),
            assetName: "02",
            unit: `${"a".repeat(56)}02`,
          },
          name: "Beta",
          image: "",
          priceLovelace: "9000000",
          seller: "addr",
          buyer: "addr2",
          collectionPolicyId: "a".repeat(56),
          soldAt: "2026-09-19T10:00:00.000Z",
        },
      ],
      1,
      now,
    );
    expect(volume).toBe("50000000");
  });
});
