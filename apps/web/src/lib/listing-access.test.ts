import { SERVICE_ADDRESS, VENUE_ADDRESSES } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { listingAccess, listingAccessForSession, sameAddress } from "./listing-access";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";

afterEach(() => { vi.unstubAllEnvs(); vi.restoreAllMocks(); });

const listing = {
  seller: "addr1seller",
  asset: { quantity: "1", unit: "a".repeat(56) + "01" },
  venue: "jpg-v3" as const,
  chain: "cardano" as const,
};

describe("listingAccess", () => {
  it("rejects receipt listing, cart and offer actions even if a caller claims wallet ownership", () => {
    const key = "ab".repeat(28), policy = legacyFeePolicy(key);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    const receipt = { ...listing, venue: "aggro" as const, priceLovelace: "1000000", asset: { quantity: "1", unit: policy + "01".repeat(32) } };
    for (const access of [listingAccess({ listing: receipt }), listingAccess({ listing: receipt, connectedAddress: "addr1buyer", connectedChain: "cardano", holdsAsset: true })]) {
      expect(access).toMatchObject({ canBuy: false, canList: false, canCart: false, canOffer: false, showOffer: false, canMigrate: false, canUpdatePrice: false });
    }
    expect(listingAccess({ listing: receipt, connectedAddress: receipt.seller, connectedChain: "cardano", networkError: "Wrong network" }).canUnlist).toBe(false);
  });

  it("lets a guest offer on a JPG listing and buy an escrow listing", () => {
    const access = listingAccess({ listing });
    expect(access.canBuy).toBe(false);
    expect(access.buyDisabledReason).toMatch(/unavailable/i);
    expect(access.canOffer).toBe(true);
    expect(access.showOffer).toBe(true);
    expect(access.offerDisabledReason).toBeUndefined();
    expect(access.canCart).toBe(false);
    const escrow = listingAccess({ listing: { ...listing, venue: "cnftio" } });
    expect(escrow.canBuy).toBe(false);
    expect(escrow.canCart).toBe(false);
    expect(access.canUnlist).toBe(false);
    expect(access.canMigrate).toBe(false);
    expect(access.canUpdatePrice).toBe(false);
    expect(access.reason).toBe("guest");
  });

  it("lets a guest offer on any Cardano listing venue", () => {
    expect(listingAccess({ listing: { ...listing, venue: "aggro" } }).canOffer).toBe(true);
    expect(listingAccess({ listing: { ...listing, venue: "jpg-v2" } }).canOffer).toBe(true);
    expect(listingAccess({ listing: { ...listing, venue: "jamonbread" } }).canOffer).toBe(true);
    expect(listingAccess({ listing: { ...listing, venue: "crashr" } }).canOffer).toBe(true);
    expect(listingAccess({ listing: { ...listing, venue: "cnftio" } }).canOffer).toBe(true);
    expect(listingAccess({ listing: { ...listing, venue: "genesishouse" } }).canOffer).toBe(true);
    expect(listingAccess({ listing: { ...listing, venue: "tokenriot" } }).canOffer).toBe(true);
  });

  it("blocks buy and offer for the listing seller and allows unlist/migrate", () => {
    const access = listingAccess({
      listing: { ...listing, venue: "cnftio" },
      connectedAddress: "addr1seller",
      connectedChain: "cardano",
    });
    expect(access.isSeller).toBe(true);
    expect(access.canBuy).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.showOffer).toBe(false);
    expect(access.canUnlist).toBe(false);
    expect(access.canMigrate).toBe(false);
    expect(access.canUpdatePrice).toBe(false);
    expect(access.canCart).toBe(false);
  });

  it("does not offer migrate on an Aggro listing the wallet owns", () => {
    const access = listingAccess({
      listing: { ...listing, venue: "aggro" },
      connectedAddress: "addr1seller",
      connectedChain: "cardano",
    });
    expect(access.canUnlist).toBe(true);
    expect(access.canMigrate).toBe(false);
    expect(access.canUpdatePrice).toBe(true);
  });

  it("is view-only when the connected wallet is on another chain", () => {
    const access = listingAccess({
      listing,
      connectedAddress: "bc1qaggro000000000000000000000000000000",
      connectedChain: "midnight",
    });
    expect(access.reason).toBe("wrong-chain");
    expect(access.canBuy).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.canUnlist).toBe(false);
    expect(access.canMigrate).toBe(false);
    expect(access.canCart).toBe(false);
  });

  it("is view-only when the listing chain is not live yet", () => {
    const access = listingAccess({ listing: { ...listing, chain: "midnight" } });
    expect(access.reason).toBe("soon");
    expect(access.canBuy).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.canCart).toBe(false);
  });

  it("lets a connected buyer offer on a third-party listing", () => {
    const access = listingAccess({
      listing: { ...listing, venue: "jpg-v2" },
      connectedAddress: "addr1buyer",
      connectedChain: "cardano",
    });
    expect(access.reason).toBe("buyer");
    expect(access.canBuy).toBe(false);
    expect(access.canOffer).toBe(true);
    expect(access.isSeller).toBe(false);
  });

  it("disables buy and offer on a burned asset", () => {
    const access = listingAccess({
      listing: { ...listing, venue: "aggro", asset: { quantity: "0" } },
    });
    expect(access.canBuy).toBe(false);
    expect(access.canCart).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.showOffer).toBe(true);
    expect(access.buyDisabledReason).toMatch(/burned/i);
    expect(access.offerDisabledReason).toMatch(/burned/i);
  });

  it("lets a guest buy a token but not offer", () => {
    const access = listingAccess({
      listing: { ...listing, venue: "aggro", asset: { quantity: "1000" } },
    });
    expect(access.canBuy).toBe(true);
    expect(access.canOffer).toBe(false);
    expect(access.offerDisabledReason).toMatch(/NFT-only/);
  });

  it("does not let a guest buy or cart an unlisted stub", () => {
    const access = listingAccess({
      listing: { ...listing, seller: "", priceLovelace: "0", venue: "aggro" },
    });
    expect(access.canBuy).toBe(false);
    expect(access.canCart).toBe(false);
    expect(access.canOffer).toBe(true);
    expect(access.showOffer).toBe(true);
  });

  it("compares addresses without case", () => {
    expect(sameAddress("Addr1ABC", "addr1abc")).toBe(true);
    expect(sameAddress(null, "addr1abc")).toBe(false);
  });

  it("hides buy on another payment address of the same stake, but only unlists CIP-30 keys", () => {
    const owner = SERVICE_ADDRESS;
    const sibling =
      "addr1qxfrw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsy4cypg";
    const sameStake = listingAccess({
      listing: { ...listing, seller: sibling },
      connectedAddress: owner,
      connectedChain: "cardano",
    });
    expect(sameStake.ownAccount).toBe(true);
    expect(sameStake.isSeller).toBe(false);
    expect(sameStake.canBuy).toBe(false);
    expect(sameStake.canUnlist).toBe(false);

    const withKeys = listingAccess({
      listing: { ...listing, venue: "cnftio", seller: sibling },
      connectedAddress: owner,
      connectedAddresses: [owner, sibling],
      connectedChain: "cardano",
    });
    expect(withKeys.isSeller).toBe(true);
    expect(withKeys.canUnlist).toBe(false);
    expect(withKeys.canMigrate).toBe(false);
  });

  it("blocks a mainnet wallet while the app is on preview", () => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "preview");
    const access = listingAccessForSession(
      { ...listing, venue: "aggro" },
      { address: "addr1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq", connectedChain: "cardano", isConnected: true, networkId: 1 },
    );
    expect(access.canBuy).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.buyDisabledReason).toMatch(/mainnet/i);
  });

  it("disables trades when the connected wallet is on another network", () => {
    const access = listingAccess({
      listing,
      connectedAddress: "addr1buyer",
      connectedChain: "cardano",
      networkError: "This market is on Cardano preview. Your wallet is on Cardano mainnet.",
    });
    expect(access.canBuy).toBe(false);
    expect(access.canList).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.canCart).toBe(false);
    expect(access.buyDisabledReason).toMatch(/mainnet/i);
  });

  it("lets a wallet that holds the nft list it, and hides buy", () => {
    const access = listingAccess({
      listing: { ...listing, asset: { unit: "ab", quantity: "1" } },
      connectedAddress: "addr1buyer",
      connectedChain: "cardano",
      holdsAsset: true,
    });
    expect(access.ownAccount).toBe(true);
    expect(access.isSeller).toBe(false);
    expect(access.canList).toBe(true);
    expect(access.canBuy).toBe(false);
    expect(access.canCart).toBe(false);
    expect(access.canUnlist).toBe(false);
    expect(access.canOffer).toBe(false);
    expect(access.reason).toBe("seller");
  });

  it("does not treat a venue script as the listing seller", () => {
    const access = listingAccess({
      listing: { ...listing, seller: VENUE_ADDRESSES["jpg-v3"] },
      connectedAddress: "addr1seller",
      connectedChain: "cardano",
    });
    expect(access.isSeller).toBe(false);
    expect(access.ownAccount).toBe(false);
    expect(access.reason).toBe("buyer");
  });
});
