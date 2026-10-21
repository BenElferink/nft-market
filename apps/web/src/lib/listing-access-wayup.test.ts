import { afterEach, describe, expect, it, vi } from "vitest";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { cardanoHexToBech32 } from "@aggro/tx/address";
import { listingAccess } from "./listing-access";

afterEach(() => vi.unstubAllEnvs());

const payment = "11".repeat(28), stake = "22".repeat(28), sellerPayment = "33".repeat(28);
const wallet = addressFromPaymentStake(payment, stake, "mainnet");
const seller = addressFromPaymentStake(sellerPayment, stake, "mainnet");
const scriptAddress = (hash: string, network: "mainnet" | "preview") => cardanoHexToBech32((network === "mainnet" ? "71" : "70") + hash)!;
const listing = {
  seller, venue: "wayup" as const, chain: "cardano" as const, marketProfile: "wayup-ask", marketOwnerKey: stake,
  marketAddress: scriptAddress("a76f0fb801a29f591e9871576508d85b0b5f3c38774f65032f58fdad", "mainnet"),
  priceLovelace: "10000000", asset: { quantity: "1", unit: "ab".repeat(28) },
};

describe("Wayup exact owner presentation", () => {
  it("permits stake-authorized recovery from another payout payment address and hides self-buy", () => {
    const result = listingAccess({ listing, connectedAddress: wallet, connectedChain: "cardano" });
    expect(result).toMatchObject({ ownAccount: true, isSeller: true, canBuy: false, canCart: false, canOffer: false, canUnlist: true, canMigrate: true, canUpdatePrice: false });
  });

  it("requires the actual datum owner key rather than sharing the payout stake", () => {
    for (const marketOwnerKey of [undefined, sellerPayment, "44".repeat(28)]) {
      const result = listingAccess({ listing: { ...listing, marketOwnerKey }, connectedAddress: wallet, connectedChain: "cardano" });
      expect(result).toMatchObject({ ownAccount: true, isSeller: false, canBuy: false, canUnlist: false, canMigrate: false });
    }
  });

  it("recognizes a payment-key owner and refuses unrelated, wrong-network and malformed addresses", () => {
    const paymentOwned = { ...listing, seller: wallet, marketOwnerKey: payment };
    expect(listingAccess({ listing: paymentOwned, connectedAddress: wallet, connectedChain: "cardano" }).canUnlist).toBe(true);
    for (const connectedAddress of [addressFromPaymentStake("44".repeat(28), "55".repeat(28), "mainnet"), addressFromPaymentStake(payment, stake, "preview"), "addr1invalid"]) {
      const result = listingAccess({ listing, connectedAddress, connectedChain: "cardano" });
      expect(result.canUnlist).toBe(false);
      expect(result.canMigrate).toBe(false);
    }
  });

  it("requires the exact approved profile, script credential and mainnet discovery identity", () => {
    for (const changed of [
      { marketProfile: "jpg-v3-ask" },
      { marketAddress: scriptAddress("44".repeat(28), "mainnet") },
      { marketAddress: scriptAddress("a76f0fb801a29f591e9871576508d85b0b5f3c38774f65032f58fdad", "preview") },
    ]) {
      const result = listingAccess({ listing: { ...listing, ...changed }, connectedAddress: wallet, connectedChain: "cardano" });
      expect(result.isSeller).toBe(false);
      expect(result.canUnlist).toBe(false);
    }
  });

  it("keeps payment-only recovery authority for sibling venues and respects network error states", () => {
    const jpg = listingAccess({ listing: { ...listing, venue: "jpg-v3", marketProfile: "jpg-v3-ask" }, connectedAddress: wallet, connectedChain: "cardano" });
    expect(jpg).toMatchObject({ ownAccount: true, isSeller: false, canUnlist: false });
    const error = listingAccess({ listing, connectedAddress: wallet, connectedChain: "cardano", networkError: "Wrong Cardano network" });
    expect(error).toMatchObject({ isSeller: false, canBuy: false, canUnlist: false, canMigrate: false });
    expect(listingAccess({ listing }).canUnlist).toBe(false);
  });
});
