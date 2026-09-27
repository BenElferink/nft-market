import { describe, expect, it } from "vitest";
import { assetsFullyHandled, catalogCaughtUp, extraPolicyIds, listingStubFromAsset, policiesFromMatches } from "./catalog-sync.ts";
import { unitsFromMatches, unitFromKupoAssetKey } from "./kupo.ts";

describe("policiesFromMatches", () => {
  it("collects unique policy ids from Kupo asset keys", () => {
    const policy = "ab".repeat(28);
    const other = "cd".repeat(28);
    const policies = policiesFromMatches([
      {
        transaction_id: "aa",
        output_index: 0,
        address: "addr1",
        value: {
          coins: 1,
          assets: {
            [`${policy}.01`]: 1,
            [`${other}.ff`]: 1,
          },
        },
      },
    ]);
    expect(policies.sort()).toEqual([other, policy].sort());
  });
});

describe("listingStubFromAsset", () => {
  it("builds an unlisted desk row from an asset doc", () => {
    const policy = "ab".repeat(28);
    const listing = listingStubFromAsset({
      unit: `${policy}01`,
      policyId: policy,
      assetName: "01",
      name: "Bud #1",
      image: "ipfs://x",
      fetchedAt: 1,
    });
    expect(listing.priceLovelace).toBe("0");
    expect(listing.collectionPolicyId).toBe(policy);
    expect(listing.name).toBe("Bud #1");
  });
});

describe("unitsFromMatches", () => {
  it("joins Kupo policy.asset keys", () => {
    const policy = "ab".repeat(28);
    expect(unitFromKupoAssetKey(`${policy}.dead`)).toBe(`${policy}dead`);
    expect(
      unitsFromMatches(
        [
          {
            transaction_id: "aa",
            output_index: 0,
            address: "addr1",
            value: { coins: 2, assets: { [`${policy}.01`]: 1 } },
          },
        ],
        policy,
      ),
    ).toEqual([`${policy}01`]);
  });
});

describe("extraPolicyIds", () => {
  it("reads MARKET_POLICIES", () => {
    const prev = process.env.MARKET_POLICIES;
    process.env.MARKET_POLICIES = `${"aa".repeat(28)}, not-a-policy`;
    expect(extraPolicyIds()).toEqual(["aa".repeat(28)]);
    if (prev === undefined) delete process.env.MARKET_POLICIES;
    else process.env.MARKET_POLICIES = prev;
  });
});

describe("catalog window", () => {
  it("keeps walking after an empty page that has not reached the tip", () => {
    expect(catalogCaughtUp(30_000_000, 198_000_000)).toBe(false);
    expect(catalogCaughtUp(198_000_000, 198_000_000)).toBe(true);
  });

  it("treats a complete flag as handled only when every stored asset is complete", () => {
    expect(assetsFullyHandled({ onChainAssetCount: 4, stored: 4, storedComplete: 4 })).toBe(true);
    expect(assetsFullyHandled({ onChainAssetCount: 4, stored: 4, storedComplete: 1 })).toBe(false);
    expect(assetsFullyHandled({ onChainAssetCount: 0, stored: 0, storedComplete: 0 })).toBe(false);
    expect(assetsFullyHandled({ onChainAssetCount: 4, stored: 2, storedComplete: 2 })).toBe(false);
  });
});
