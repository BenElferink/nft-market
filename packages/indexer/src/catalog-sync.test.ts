import { describe, expect, it } from "vitest";
import { policiesFromMatches, listingStubFromAsset, extraPolicyIds } from "./catalog-sync.ts";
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
