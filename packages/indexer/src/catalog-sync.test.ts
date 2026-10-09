import { describe, expect, it } from "vitest";
import { CIP67_LABEL } from "@aggro/types";
import {
  assetsFullyHandled,
  policyStoredAssetsComplete,
  canTriggerManualResync,
  catalogCaughtUp,
  findCip68ReferenceMatch,
  findMatchForUnit,
  listingStubFromAsset,
  needsChainPolicySync,
  policiesFromMatches,
  syncAssetMatchRef,
} from "./catalog-sync.ts";
import { unitsFromMatches, unitFromKupoAssetKey } from "./kupo.ts";

describe("collection sync gates", () => {
  it("routes chain sync and manual resync by completion and lock state", () => {
    expect(needsChainPolicySync({ assetsComplete: false })).toBe(true);
    expect(needsChainPolicySync({ assetsComplete: false, catalogGapParked: true })).toBe(false);
    expect(
      needsChainPolicySync({
        assetsComplete: true,
        policyLocked: true,
        catalogRetryableErrors: 3,
      }),
    ).toBe(true);
    expect(
      needsChainPolicySync(
        { assetsComplete: true, policyLocked: true, catalogCursorSlot: 0 },
        1_000_000,
      ),
    ).toBe(false);
    expect(
      needsChainPolicySync(
        { assetsComplete: true, policyLocked: false, catalogCursorSlot: 1 },
        1_000_000,
      ),
    ).toBe(true);
    expect(
      needsChainPolicySync(
        { assetsComplete: true, policyLocked: false, catalogCursorSlot: 900_000 },
        1_000_000,
      ),
    ).toBe(false);

    expect(canTriggerManualResync({ assetsComplete: true })).toBe(true);
    expect(canTriggerManualResync({ assetsComplete: true, catalogRetryableErrors: 2 })).toBe(false);
    expect(canTriggerManualResync({ assetsComplete: true, syncStatus: "queued" })).toBe(false);
  });
});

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
  it("builds an unlisted desk row from an asset row", () => {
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

  it("passes on-chain quantity into the desk stub", () => {
    const policy = "ab".repeat(28);
    const listing = listingStubFromAsset({
      unit: `${policy}01`,
      policyId: policy,
      assetName: "01",
      quantity: "5000000",
      fetchedAt: 1,
    });
    expect(listing.asset.quantity).toBe("5000000");
  });

  it("passes token decimals into the desk stub", () => {
    const policy = "ab".repeat(28);
    const listing = listingStubFromAsset({
      unit: `${policy}01`,
      policyId: policy,
      assetName: "01",
      quantity: "1500000",
      decimals: 6,
      fetchedAt: 1,
    });
    expect(listing.asset.decimals).toBe(6);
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

describe("sync asset match helpers", () => {
  it("pairs CIP-68 user and fungible tokens with their reference NFT", () => {
    const policy = "ab".repeat(28);
    const userName = `${CIP67_LABEL.userNft}beef`;
    const ftName = `${CIP67_LABEL.ft}beef`;
    const refName = `${CIP67_LABEL.referenceNft}beef`;
    const userUnit = `${policy}${userName}`;
    const ftUnit = `${policy}${ftName}`;
    const refMatch = {
      transaction_id: "txref",
      output_index: 0,
      address: "addr1",
      value: { coins: 1, assets: { [`${policy}.${refName}`]: 1 } },
    };
    const matches = [
      {
        transaction_id: "txuser",
        output_index: 1,
        address: "addr1",
        value: { coins: 1, assets: { [`${policy}.${userName}`]: 1 } },
      },
      {
        transaction_id: "txft",
        output_index: 2,
        address: "addr1",
        value: { coins: 1, assets: { [`${policy}.${ftName}`]: 1_000_000 } },
      },
      refMatch,
    ];
    expect(findCip68ReferenceMatch(userUnit, matches)).toBe(refMatch);
    expect(findCip68ReferenceMatch(ftUnit, matches)).toBe(refMatch);
  });

  it("finds the Kupo row for a unit and serializes match refs", () => {
    const policy = "ab".repeat(28);
    const unit = `${policy}01`;
    const match = {
      transaction_id: "txhash",
      output_index: 2,
      address: "addr1",
      value: { coins: 1, assets: { [`${policy}.01`]: 1 } },
      created_at: { slot_no: 42, header_hash: "hh" },
    };
    expect(findMatchForUnit(unit, [match])).toBe(match);
    expect(syncAssetMatchRef(match)).toEqual({
      transactionId: "txhash",
      outputIndex: 2,
      slot: 42,
    });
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

  it("validates policy rows before treating catalog as complete", () => {
    expect(
      policyStoredAssetsComplete([
        { complete: true },
        { complete: true },
      ]),
    ).toBe(true);
    expect(
      policyStoredAssetsComplete([
        { complete: true },
        { complete: false },
      ]),
    ).toBe(false);
    expect(policyStoredAssetsComplete([], 0)).toBe(true);
    expect(policyStoredAssetsComplete([], 3)).toBe(false);
  });
});
