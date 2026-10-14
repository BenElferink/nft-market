import { SERVICE_ADDRESS, type Listing } from "@aggro/types";
import { describe, expect, it } from "vitest";
import { holdingFromUnit, collectNativeHolding, hexAssetLabel, splitWalletInventory } from "./wallet-inventory";

const listing: Listing = {
  id: "t1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: { quantity: "1",
    policyId: "a".repeat(56),
    assetName: "416c706861",
    unit: `${"a".repeat(56)}416c706861`,
  },
  name: "Alpha",
  image: "",
  priceLovelace: "88000000",
  seller: "addr_test1mine",
  collectionPolicyId: "a".repeat(56),
};

describe("wallet inventory", () => {
  it("decodes printable asset names", () => {
    expect(hexAssetLabel("416c706861")).toBe("Alpha");
    expect(hexAssetLabel("zz")).toBe("zz");
  });

  it("splits listed asks from leftover holdings", () => {
    const extra = holdingFromUnit(`${"b".repeat(56)}01`);
    const { listed, unlisted } = splitWalletInventory(
      [listing],
      "addr_test1mine",
      [holdingFromUnit(listing.asset.unit), extra],
    );
    expect(listed).toHaveLength(1);
    expect(listed[0]?.listing.name).toBe("Alpha");
    expect(unlisted).toHaveLength(1);
    expect(unlisted[0]?.holding.unit).toBe(extra.unit);
  });

  it("keeps token quantities and drops burned assets", () => {
    const assets = new Map();
    collectNativeHolding(assets, `${"c".repeat(56)}01`, "50");
    collectNativeHolding(assets, `${"c".repeat(56)}01`, "25");
    collectNativeHolding(assets, `${"c".repeat(56)}00`, "0");
    expect(assets.get(`${"c".repeat(56)}01`)?.quantity).toBe("75");
    expect(assets.size).toBe(1);
  });

  it("hides inventory when no wallet is connected", () => {
    const { listed, unlisted } = splitWalletInventory([listing], null, [holdingFromUnit(listing.asset.unit)]);
    expect(listed).toHaveLength(0);
    expect(unlisted).toHaveLength(0);
  });

  it("groups listed asks across payment addresses that share a stake key", () => {
    const sibling =
      "addr1qxfrw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsy4cypg";
    const { listed } = splitWalletInventory([{ ...listing, seller: SERVICE_ADDRESS }], sibling);
    expect(listed).toHaveLength(1);
  });
});
