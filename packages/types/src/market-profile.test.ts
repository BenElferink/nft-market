import { describe, expect, it } from "vitest";
import { MARKET_PROFILES, marketComposition, marketOrderCan, marketProfileByHash, marketProfileById } from "./market-profile.ts";
import { marketAddressIdentity } from "./market-address.ts";
import { VENUE_ADDRESSES, defaultWatchAddresses, venueFromAddress } from "./venues.ts";

describe("reviewed marketplace deployments", () => {
  it("pins every version and separates dependencies from order contracts", () => {
    expect(MARKET_PROFILES).toHaveLength(25);
    const ask = marketProfileById("jpg-v3-ask")!;
    expect(marketProfileByHash(ask.paymentHash, "PlutusV2", "mainnet")).toBe(ask);
    expect(marketProfileByHash(ask.paymentHash, "PlutusV1", "mainnet")).toBeNull();
    expect(marketProfileByHash(ask.paymentHash, "PlutusV2", "preprod")).toBeNull();
    for (const p of MARKET_PROFILES) {
      expect(Object.keys(p.actions).sort()).toEqual(["acceptOffer", "buy", "cancelOffer", "migrate", "unlist"]);
      expect(p.evidence.ticket).toMatch(/^NFT-\d+$/);
      if (["fee", "treasury", "configuration", "mint"].includes(p.role)) expect(Object.values(p.actions)).not.toContain(true);
    }
    expect(marketProfileById("jpg-fee-collector")?.role).toBe("fee");
    expect(venueFromAddress("addr1xxzvcf02fs5e282qk3pmjkau2emtcsj5wrukxak3np90n2evjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8eksg6pw3p")).toBeNull();
  });

  it("never exposes mutable capability or provenance state", () => {
    const p = marketProfileById("tokhun-v1")!;
    expect(() => Reflect.set(p.actions, "buy", true)).not.toThrow();
    expect(p.actions.buy).toBe(false);
    expect(Object.isFrozen(p.evidence.vectors)).toBe(true);
    expect(Object.isFrozen(MARKET_PROFILES)).toBe(true);
  });

  it("matches complete checksummed credentials and rejects address prefixes", () => {
    const base = VENUE_ADDRESSES["jpg-v3"], enterprise = VENUE_ADDRESSES["jpg-v3-ask-v1"];
    expect(marketAddressIdentity(base)).toEqual(marketAddressIdentity(enterprise));
    expect(venueFromAddress(base)).toBe("jpg-v3");
    expect(venueFromAddress(base.toUpperCase())).toBe("jpg-v3");
    expect(marketAddressIdentity(base.slice(0, -1) + "q")).toBeNull();
    expect(marketAddressIdentity("addr_test" + base.slice(4))).toBeNull();
    expect(marketAddressIdentity(base.slice(0, 40) + "q".repeat(63))).toBeNull();
    expect(marketAddressIdentity("ADDR" + base.slice(4))).toBeNull();
    for (const address of defaultWatchAddresses()) expect(marketAddressIdentity(address)).not.toBeNull();
  });

  it("fails closed for missing, mismatched and unverified order identities", () => {
    expect(marketOrderCan({ venue: "jpg-v3" }, "buy")).toBe(false);
    expect(marketOrderCan({ venue: "aggro" }, "migrate")).toBe(false);
    expect(marketOrderCan({ venue: "aggro" }, "acceptOffer")).toBe(true);
    expect(marketOrderCan({ venue: "tokhun", marketProfile: "tokhun-v1", marketAddress: VENUE_ADDRESSES.tokhun }, "buy")).toBe(false);
    expect(marketOrderCan({ venue: "jpg-v3", marketProfile: "jpg-v3-ask", marketAddress: VENUE_ADDRESSES["jpg-v2"] }, "buy")).toBe(false);
  });

  it("enforces input restrictions for cancellations as well as fills", () => {
    const swap = { venue: "jpg-v2", marketProfile: "jpg-v2-swap" };
    const ask = { venue: "jpg-v3", marketProfile: "jpg-v3-ask" };
    for (const action of ["buy", "unlist", "cancelOffer"] as const) {
      expect(marketComposition([swap, ask], action).compatible).toBe(false);
      expect(marketComposition([swap, swap], action).compatible).toBe(true);
    }
    expect(marketComposition([ask, { venue: "aggro" }], "buy").compatible).toBe(false);
    expect(marketComposition([swap, swap, swap], "buy").compatible).toBe(false);
    expect(marketComposition(Array.from({ length: 10 }, () => ask), "buy").compatible).toBe(true);
    expect(marketComposition([{ venue: "jamonbread", marketProfile: "jab-instant-buy" }, { venue: "jamonbread", marketProfile: "jab-instant-buy" }], "unlist").compatible).toBe(false);
  });
});
