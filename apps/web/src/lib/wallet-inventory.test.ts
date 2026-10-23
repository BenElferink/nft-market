import { SERVICE_ADDRESS, type Listing } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { cardanoHexToBech32, controlsPayment, identityFromAddresses, stakeAddressFrom } from "@/lib/cardano-address";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";
import { holdingFromUnit, collectNativeHolding, hexAssetLabel, splitWalletInventory, mergeWalletListings, walletDiscoveryAddresses, walletInventoryListing } from "./wallet-inventory";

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

afterEach(() => vi.restoreAllMocks());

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

  it("hides reviewed receipts from collectible inventory without dropping wallet assets", () => {
    const key = "ab".repeat(28), policyId = legacyFeePolicy(key), unit = policyId + "01".repeat(32);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    const holdings = new Map<string, ReturnType<typeof holdingFromUnit>>();
    collectNativeHolding(holdings, unit, "1");
    collectNativeHolding(holdings, listing.asset.unit, "1");
    expect(holdings.get(unit)?.quantity).toBe("1");
    const receipt = { ...listing, id: "receipt", asset: { quantity: "1", policyId, assetName: unit.slice(56), unit } };
    const inventory = splitWalletInventory([receipt], listing.seller, [...holdings.values()]);
    expect(inventory.listed).toEqual([]);
    expect(inventory.unlisted.map(item => item.status === "unlisted" && item.holding.unit)).toEqual([listing.asset.unit]);
    expect(holdings.size).toBe(2);
  });
});


describe("bounded wallet owner discovery", () => {
  const payment = "11".repeat(28), stake = "22".repeat(28);
  const base = addressFromPaymentStake(payment, stake, "mainnet");
  const enterprise = addressFromPaymentStake(payment, null, "mainnet");
  const pointer = cardanoHexToBech32("41" + payment + "010203")!;

  it("accepts network key-payment base, enterprise and pointer forms but rejects stake/script/foreign hints", () => {
    const testnet = addressFromPaymentStake(payment, stake, "preprod");
    const script = cardanoHexToBech32("71" + payment)!;
    expect(walletDiscoveryAddresses([base, enterprise, pointer, base.toUpperCase(), stakeAddressFrom(base)!, script, testnet, "bad"], 1)).toEqual({ addresses: [base, enterprise, pointer], truncated: false });
    expect(walletDiscoveryAddresses([base, testnet], 0).addresses).toEqual([testnet]);
  });

  it("caps address lookups at 200 and explicitly identifies incomplete discovery", () => {
    const addresses = Array.from({ length: 201 }, (_, i) => addressFromPaymentStake(i.toString(16).padStart(56, "0"), null, "mainnet"));
    expect(walletDiscoveryAddresses(addresses, 1)).toEqual({ addresses: addresses.slice(0, 200), truncated: true });
  });

  it("preserves every recovery field and full seller while including token-only escrow", () => {
    const recovery: Listing = { ...listing, seller: enterprise, recoveryOnly: true, priceLovelace: "0", marketProfile: "jab-instant-buy", marketAddress: "source-script", marketOwnerKey: payment, asset: { ...listing.asset, quantity: "500" } };
    expect(walletInventoryListing(recovery)).toBe(true);
    expect(walletInventoryListing({ ...recovery, recoveryOnly: false })).toBe(false);
    const merged = mergeWalletListings([listing], [recovery]);
    expect(merged).toEqual([recovery]);
    const inventory = splitWalletInventory(merged, { address: stakeAddressFrom(base), addresses: [base], stakeAddress: stakeAddressFrom(base) });
    expect(inventory.listed).toEqual([{ status: "listed", listing: recovery }]);
    expect(merged[0]).toBe(recovery);
    expect(merged[0]?.seller).toBe(enterprise);
  });

  it("keeps public discovery separate from payment control", () => {
    const wrong = addressFromPaymentStake("33".repeat(28), stake, "mainnet");
    const recovery = { ...listing, seller: enterprise, recoveryOnly: true, priceLovelace: "0" };
    expect(splitWalletInventory([recovery], { address: stakeAddressFrom(base), addresses: [base], stakeAddress: stakeAddressFrom(base) }).listed).toHaveLength(1);
    expect(controlsPayment(identityFromAddresses({ address: wrong }), enterprise)).toBe(false);
    expect(controlsPayment(identityFromAddresses({ address: stakeAddressFrom(base) }), enterprise)).toBe(false);
    expect(controlsPayment(identityFromAddresses({ address: base }), enterprise)).toBe(true);
    expect(controlsPayment(identityFromAddresses({ address: base }), pointer)).toBe(true);
  });
});
